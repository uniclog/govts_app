package io.uniclog.sonoryx.app.screen

import android.content.Context
import android.content.Intent
import android.media.projection.MediaProjection
import android.util.Log
import io.uniclog.sonoryx.Client
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.voice.MediaIdentity
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import io.uniclog.sonoryx.app.voice.VoiceService
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import org.webrtc.DataChannel
import org.webrtc.DefaultVideoDecoderFactory
import org.webrtc.DefaultVideoEncoderFactory
import org.webrtc.EglBase
import org.webrtc.IceCandidate
import org.webrtc.MediaConstraints
import org.webrtc.MediaStream
import org.webrtc.MediaStreamTrack
import org.webrtc.PeerConnection
import org.webrtc.PeerConnectionFactory
import org.webrtc.RtpReceiver
import org.webrtc.RtpTransceiver
import org.webrtc.ScreenCapturerAndroid
import org.webrtc.SdpObserver
import org.webrtc.SessionDescription
import org.webrtc.SurfaceTextureHelper
import org.webrtc.VideoSource
import org.webrtc.VideoTrack
import org.webrtc.audio.JavaAudioDeviceModule
import java.util.UUID
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException

/** What the screen UI shows. */
data class ScreenUi(
    /** The stream being watched, or null. */
    val watching: String? = null,
    val video: VideoTrack? = null,
    val live: Boolean = false,
    /** Our own stream while we share, or null; [starting] before it exists. */
    val sharing: String? = null,
    val starting: Boolean = false,
    val error: String = "",
)

/**
 * Screens over WebRTC (like screenMedia.ts of the desktop client).
 *
 * The SDK only signals: the app makes a non-trickle offer (all candidates
 * gathered, no ICE servers: the media server is reachable directly), the
 * SDK returns the server's answer. Watching uses a receive-only peer;
 * sharing captures the display through MediaProjection into a send-only
 * peer while the voice service runs with the mediaProjection type.
 */
class ScreenRepository(
    private val context: Context,
    private val client: Client,
    private val state: StateFlow<State>,
    private val scope: CoroutineScope,
) {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }
    private val lock = Mutex()

    private val _ui = MutableStateFlow(ScreenUi())
    val ui: StateFlow<ScreenUi> = _ui.asStateFlow()

    private val _trustRequest = MutableStateFlow<MediaIdentity?>(null)
    /** The media server key waiting for the user's decision. */
    val trustRequest: StateFlow<MediaIdentity?> = _trustRequest.asStateFlow()
    private var trustAnswer: CompletableDeferred<Boolean>? = null

    /** Shared GL context for decoders and renderers. */
    val egl: EglBase by lazy { EglBase.create() }
    private val factory: PeerConnectionFactory by lazy {
        PeerConnectionFactory.initialize(PeerConnectionFactory.InitializationOptions.builder(context).createInitializationOptions())
        PeerConnectionFactory.builder()
            .setVideoEncoderFactory(DefaultVideoEncoderFactory(egl.eglBaseContext, true, true))
            .setVideoDecoderFactory(DefaultVideoDecoderFactory(egl.eglBaseContext))
            // Plays the sound of a watched screen; never records (we send no audio).
            .setAudioDeviceModule(
                JavaAudioDeviceModule.builder(context)
                    .setUseHardwareAcousticEchoCanceler(false)
                    .setUseHardwareNoiseSuppressor(false)
                    .createAudioDeviceModule()
            )
            .createPeerConnectionFactory()
    }

    private var viewer: Peer? = null
    private var viewerSubscriber = ""
    private var viewerStream = ""
    private var publisher: Peer? = null
    private var capturer: ScreenCapturerAndroid? = null
    private var captureHelper: SurfaceTextureHelper? = null
    private var captureSource: VideoSource? = null
    private var captureTrack: VideoTrack? = null
    private var watchJob: Job? = null

    init {
        scope.launch {
            state.collect { s ->
                val ui = _ui.value
                // The stream ended, we left the channel or the connection dropped.
                if (ui.watching != null && (s.status != Status.CONNECTED || s.screenStreams.none { it.id == ui.watching })) stopWatching()
                if (ui.sharing != null && s.status == Status.DISCONNECTED) stopSharing()
            }
        }
    }

    /** Answer to [trustRequest]. */
    fun answerTrust(trust: Boolean) {
        _trustRequest.value = null
        trustAnswer?.complete(trust)
    }

    fun clearError() = _ui.update { it.copy(error = "") }

    fun watch(streamId: String) {
        watchJob?.cancel()
        watchJob = scope.launch {
            lock.withLock {
                closeViewer()
                _ui.update { it.copy(watching = streamId, video = null, live = false, error = "") }
                try {
                    if (!ensureTrusted()) { _ui.update { it.copy(watching = null) }; return@withLock }
                    val peer = Peer(factory)
                    viewer = peer
                    viewerSubscriber = UUID.randomUUID().toString()
                    viewerStream = streamId
                    val video = peer.pc.addTransceiver(
                        MediaStreamTrack.MediaType.MEDIA_TYPE_VIDEO,
                        RtpTransceiver.RtpTransceiverInit(RtpTransceiver.RtpTransceiverDirection.RECV_ONLY),
                    )
                    // The stream's sound shares its stream; silent streams leave it inactive.
                    peer.pc.addTransceiver(
                        MediaStreamTrack.MediaType.MEDIA_TYPE_AUDIO,
                        RtpTransceiver.RtpTransceiverInit(RtpTransceiver.RtpTransceiverDirection.RECV_ONLY),
                    )
                    _ui.update { it.copy(video = video.receiver.track() as? VideoTrack) }
                    val offer = peer.offer()
                    val answerJson = withContext(Dispatchers.IO) { client.watchScreen(streamId, viewerSubscriber, offer) }
                    peer.answer(json.decodeFromString(Description.serializer(), answerJson).sdp)
                    withTimeout(CONNECT_TIMEOUT) { peer.connection.first { it == PeerConnection.PeerConnectionState.CONNECTED } }
                    _ui.update { it.copy(live = true) }
                    // Watch for a later failure.
                    scope.launch {
                        peer.connection.first { it == PeerConnection.PeerConnectionState.FAILED || it == PeerConnection.PeerConnectionState.CLOSED }
                        if (viewer === peer) _ui.update { it.copy(live = false, error = "connection lost") }
                    }
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (e: Exception) {
                    Log.w(TAG, "watch $streamId: ${e.message}")
                    closeViewer()
                    _ui.update { it.copy(watching = null, video = null, live = false, error = e.message.orEmpty()) }
                }
            }
        }
    }

    fun stopWatching() {
        watchJob?.cancel()
        scope.launch { lock.withLock { closeViewer() } }
        _ui.update { it.copy(watching = null, video = null, live = false) }
    }

    /** Starts sharing with the result of MediaProjectionManager.createScreenCaptureIntent. */
    fun share(projection: Intent, width: Int, height: Int) {
        scope.launch {
            lock.withLock {
                if (publisher != null) return@withLock
                _ui.update { it.copy(starting = true, error = "") }
                try {
                    if (!ensureTrusted()) { _ui.update { it.copy(starting = false) }; return@withLock }
                    // Android 14+: the capture may start only inside a mediaProjection service.
                    VoiceService.share(context, true)
                    withTimeout(5_000) { VoiceService.projection.first { it } }

                    val helper = SurfaceTextureHelper.create("screen", egl.eglBaseContext)
                    val source = factory.createVideoSource(true)
                    val cap = ScreenCapturerAndroid(projection, object : MediaProjection.Callback() {
                        override fun onStop() { scope.launch { stopSharing() } }
                    })
                    cap.initialize(helper, context, source.capturerObserver)
                    val (w, h) = fit(width, height, MAX_SIDE)
                    cap.startCapture(w, h, FPS)
                    val track = factory.createVideoTrack("screen", source)
                    capturer = cap; captureHelper = helper; captureSource = source; captureTrack = track

                    val peer = Peer(factory)
                    publisher = peer
                    val transceiver = peer.pc.addTransceiver(
                        track,
                        RtpTransceiver.RtpTransceiverInit(RtpTransceiver.RtpTransceiverDirection.SEND_ONLY, listOf("screen")),
                    )
                    transceiver.sender.parameters?.let { p ->
                        p.encodings.forEach { it.maxBitrateBps = MAX_BITRATE; it.maxFramerate = FPS }
                        transceiver.sender.parameters = p
                    }
                    val offer = peer.offer()
                    val result = withContext(Dispatchers.IO) { client.shareScreen(offer) }
                    val shared = json.decodeFromString(Shared.serializer(), result)
                    peer.answer(shared.answer.sdp)
                    _ui.update { it.copy(sharing = shared.streamId, starting = false) }
                    withTimeout(CONNECT_TIMEOUT) { peer.connection.first { it == PeerConnection.PeerConnectionState.CONNECTED } }
                } catch (e: Exception) {
                    Log.w(TAG, "share: ${e.message}")
                    val id = _ui.value.sharing
                    closePublisher()
                    if (id != null) withContext(Dispatchers.IO) { bestEffort("Stop sharing") { client.stopSharing(id) } }
                    _ui.update { it.copy(sharing = null, starting = false, error = e.message.orEmpty()) }
                }
            }
        }
    }

    fun stopSharing() {
        scope.launch {
            lock.withLock {
                val id = _ui.value.sharing
                closePublisher()
                _ui.update { it.copy(sharing = null, starting = false) }
                if (id != null) withContext(Dispatchers.IO) { bestEffort("Stop sharing") { client.stopSharing(id) } }
            }
        }
    }

    private suspend fun ensureTrusted(): Boolean {
        val identity = withContext(Dispatchers.IO) { json.decodeFromString(MediaIdentity.serializer(), client.mediaIdentity()) }
        if (identity.trusted) return true
        val answer = CompletableDeferred<Boolean>()
        trustAnswer = answer
        _trustRequest.value = identity
        if (!answer.await()) return false
        // The confirmation is bound to the voice session; a reconnect in between
        // expires it. The same key in the new session is what the user confirmed.
        var current = identity
        repeat(3) { attempt ->
            try {
                withContext(Dispatchers.IO) { client.trustMediaServer(json.encodeToString(MediaIdentity.serializer(), current)) }
                return true
            } catch (e: Exception) {
                if (attempt == 2 || e.message?.contains("expired") != true) throw e
                val fresh = withContext(Dispatchers.IO) { json.decodeFromString(MediaIdentity.serializer(), client.mediaIdentity()) }
                if (fresh.trusted) return true
                if (fresh.fingerprint != identity.fingerprint) throw e
                current = fresh
            }
        }
        return true
    }

    private suspend fun closeViewer() {
        val peer = viewer ?: return
        viewer = null
        val streamId = viewerStream.ifEmpty { null }
        peer.close()
        if (streamId != null && viewerSubscriber.isNotEmpty()) {
            val subscriber = viewerSubscriber
            withContext(Dispatchers.IO) { bestEffort("Stop watching") { client.stopWatching(streamId, subscriber) } }
        }
    }

    private fun closePublisher() {
        bestEffort("Stop capture") { capturer?.stopCapture() }
        capturer?.dispose(); capturer = null
        publisher?.close(); publisher = null
        captureTrack?.dispose(); captureTrack = null
        captureSource?.dispose(); captureSource = null
        captureHelper?.dispose(); captureHelper = null
        VoiceService.share(context, false)
    }

    /** One peer connection with suspend offer/answer and a connection state flow. */
    private class Peer(factory: PeerConnectionFactory) {
        val gathering = MutableStateFlow(PeerConnection.IceGatheringState.NEW)
        val connection = MutableStateFlow(PeerConnection.PeerConnectionState.NEW)
        val pc: PeerConnection = requireNotNull(
            factory.createPeerConnection(
                PeerConnection.RTCConfiguration(emptyList()).apply {
                    sdpSemantics = PeerConnection.SdpSemantics.UNIFIED_PLAN
                    continualGatheringPolicy = PeerConnection.ContinualGatheringPolicy.GATHER_ONCE
                    bundlePolicy = PeerConnection.BundlePolicy.MAXBUNDLE
                },
                object : PeerConnection.Observer {
                    override fun onSignalingChange(state: PeerConnection.SignalingState?) = Unit
                    override fun onIceConnectionChange(state: PeerConnection.IceConnectionState?) = Unit
                    override fun onIceConnectionReceivingChange(receiving: Boolean) = Unit
                    override fun onIceGatheringChange(state: PeerConnection.IceGatheringState?) { if (state != null) gathering.value = state }
                    override fun onIceCandidate(candidate: IceCandidate?) = Unit
                    override fun onIceCandidatesRemoved(candidates: Array<out IceCandidate>?) = Unit
                    override fun onAddStream(stream: MediaStream?) = Unit
                    override fun onRemoveStream(stream: MediaStream?) = Unit
                    override fun onDataChannel(channel: DataChannel?) = Unit
                    override fun onRenegotiationNeeded() = Unit
                    override fun onAddTrack(receiver: RtpReceiver?, streams: Array<out MediaStream>?) = Unit
                    override fun onConnectionChange(state: PeerConnection.PeerConnectionState?) { if (state != null) connection.value = state }
                },
            )
        ) { "cannot create a peer connection" }

        /** A full offer as JSON {"type","sdp"}, after every candidate is gathered. */
        suspend fun offer(): String {
            val offer = suspendCancellableCoroutine { cont ->
                pc.createOffer(object : SdpAdapter() {
                    override fun onCreateSuccess(description: SessionDescription?) { cont.resume(requireNotNull(description)) }
                    override fun onCreateFailure(error: String?) { cont.resumeWithException(IllegalStateException(error ?: "offer failed")) }
                }, MediaConstraints())
            }
            setLocal(offer)
            withTimeout(10_000) { gathering.first { it == PeerConnection.IceGatheringState.COMPLETE } }
            val sdp = pc.localDescription?.description ?: error("no local description")
            return Json.encodeToString(Description.serializer(), Description("offer", sdp))
        }

        suspend fun answer(sdp: String) = suspendCancellableCoroutine { cont ->
            pc.setRemoteDescription(object : SdpAdapter() {
                override fun onSetSuccess() { cont.resume(Unit) }
                override fun onSetFailure(error: String?) { cont.resumeWithException(IllegalStateException(error ?: "answer rejected")) }
            }, SessionDescription(SessionDescription.Type.ANSWER, sdp))
        }

        private suspend fun setLocal(description: SessionDescription) = suspendCancellableCoroutine { cont ->
            pc.setLocalDescription(object : SdpAdapter() {
                override fun onSetSuccess() { cont.resume(Unit) }
                override fun onSetFailure(error: String?) { cont.resumeWithException(IllegalStateException(error ?: "offer rejected")) }
            }, description)
        }

        fun close() {
            bestEffort("Close peer connection") { pc.close() }
            bestEffort("Dispose peer connection") { pc.dispose() }
        }
    }

    private open class SdpAdapter : SdpObserver {
        override fun onCreateSuccess(description: SessionDescription?) = Unit
        override fun onSetSuccess() = Unit
        override fun onCreateFailure(error: String?) = Unit
        override fun onSetFailure(error: String?) = Unit
    }

    @Serializable
    private data class Description(val type: String, val sdp: String)

    @Serializable
    private data class Shared(val streamId: String, val answer: Description)

    private companion object {
        const val TAG = "ScreenRepository"
        const val CONNECT_TIMEOUT = 20_000L
        const val MAX_SIDE = 1280
        const val FPS = 15
        const val MAX_BITRATE = 2_500_000

        /** Scales the display down to at most [max] on the long side, even sizes. */
        fun fit(width: Int, height: Int, max: Int): Pair<Int, Int> {
            val long = maxOf(width, height).coerceAtLeast(1)
            val scale = if (long > max) max.toFloat() / long else 1f
            return ((width * scale).toInt() and 1.inv()) to ((height * scale).toInt() and 1.inv())
        }
    }
}
