package io.uniclog.sonoryx.app.voice

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.media.AudioManager
import android.net.ConnectivityManager
import android.net.Network
import android.util.Log
import androidx.core.content.ContextCompat
import io.uniclog.sonoryx.Client
import io.uniclog.sonoryx.Listener
import io.uniclog.sonoryx.Sonoryx
import io.uniclog.sonoryx.app.bestEffort
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import java.util.Locale

/** Result of a wake request: sent, or paused by the rate limit until [until] (ms). */
sealed interface WakeResult {
    data object Sent : WakeResult
    data class Paused(val until: Long) : WakeResult
}

/**
 * Owns the Sonoryx client and turns its callbacks into flows for the UI.
 *
 * Listener methods arrive on SDK threads; StateFlow is thread-safe, so they
 * only decode JSON and publish. Calls that reach the server block for up to
 * 10 s and run on Dispatchers.IO.
 */
class VoiceRepository(context: Context, val scope: CoroutineScope) {
    private val app = context.applicationContext
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }

    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state.asStateFlow()

    private val _serverKeyChange = MutableStateFlow<ServerKeyChange?>(null)
    /** A changed server key waiting for the user's decision, or null. */
    val serverKeyChange: StateFlow<ServerKeyChange?> = _serverKeyChange.asStateFlow()

    private val _lastError = MutableStateFlow("")
    /** Why the last connection ended (raw SDK text), or "". */
    val lastError: StateFlow<String> = _lastError.asStateFlow()

    private val _events = MutableStateFlow<List<LogEvent>>(emptyList())
    /** Event log of the current connection, newest last. */
    val events: StateFlow<List<LogEvent>> = _events.asStateFlow()

    /** The file queue changed (SDK thread). */
    var onFilesChanged: ((String) -> Unit)? = null

    /** Another participant entered our channel (for presence notifications). */
    var onMemberJoined: ((MemberEvent) -> Unit)? = null

    private val wakeGate = WakeGate()

    /** Loudspeaker, earpiece or headset for the call. */
    val output = AudioRouter(app)

    private val listener = object : Listener {
        override fun onStateChanged(stateJSON: String) {
            decode(State.serializer(), stateJSON)?.let { _state.value = it }
        }

        override fun onEvent(eventJSON: String) {
            val event = decode(LogEvent.serializer(), eventJSON) ?: return
            _events.update { (it + event).takeLast(MAX_EVENTS) }
        }

        override fun onMemberJoined(eventJSON: String) {
            decode(MemberEvent.serializer(), eventJSON)?.let { onMemberJoined?.invoke(it) }
        }

        override fun onServerKeyChanged(changeJSON: String) {
            _serverKeyChange.value = decode(ServerKeyChange.serializer(), changeJSON)
        }

        override fun onFilesChanged(tasksJSON: String) { onFilesChanged?.invoke(tasksJSON) }
    }

    // The client key is wrapped by the Android Keystore (KeystoreSeed).
    val client: Client = Sonoryx.newClient(app.filesDir.absolutePath, AndroidAudioDevice(), KeystoreSeed(app.filesDir), listener)

    val version: String = Sonoryx.version()
    val noiseSuppressionAvailable: Boolean = Sonoryx.noiseSuppressionAvailable()

    init {
        decode(State.serializer(), client.state())?.let { _state.value = it }
        bestEffort("Set locale") { client.setLocale(appLocale()) }
        scope.launch {
            state.map { it.status }.distinctUntilChanged().collect(::onStatusChanged)
        }
        scope.launch {
            state.map { it.sessionId }.distinctUntilChanged().collect { wakeGate.reset() }
        }
        registerNetworkCallback()
    }

    val hasMicrophonePermission: Boolean
        get() = ContextCompat.checkSelfPermission(app, Manifest.permission.RECORD_AUDIO) ==
            PackageManager.PERMISSION_GRANTED

    fun preferences(): Preferences = decode(Preferences.serializer(), client.preferences()) ?: Preferences()

    fun servers(): List<ServerEntry> = decode(ListSerializer(ServerEntry.serializer()), client.servers()) ?: emptyList()

    /** Server status without connecting; never throws, up to 2 s. */
    suspend fun queryServer(address: String): ServerStatus = withContext(Dispatchers.IO) {
        runCatching { decode(ServerStatus.serializer(), Sonoryx.queryServer(address)) }.getOrNull() ?: ServerStatus()
    }

    suspend fun setServerFavorite(address: String, favorite: Boolean) = io { client.setServerFavorite(address, favorite) }
    suspend fun setServerAlias(address: String, alias: String) = io { client.setServerAlias(address, alias) }
    suspend fun deleteServer(address: String) = io { client.deleteServer(address) }

    /** Starts connecting; the result arrives in [state]. Throws for a bad address. */
    suspend fun connect(name: String, server: String, password: String) = withContext(Dispatchers.IO) {
        Sonoryx.validateServerAddress(server)
        _lastError.value = ""
        _events.value = emptyList()
        client.setMicrophoneAvailable(hasMicrophonePermission)
        client.connect(name, server, password)
    }

    suspend fun disconnect() = io { client.disconnect() }
    suspend fun joinChannel(channelId: String) = io { client.joinChannel(channelId) }
    suspend fun setMuted(muted: Boolean) = io { client.setMuted(muted) }
    suspend fun setDeafened(deafened: Boolean) = io { client.setDeafened(deafened) }
    suspend fun setAway(away: Boolean) = io { client.setAway(away) }
    suspend fun setParticipantVolume(sessionId: String, volume: Float) = io { client.setParticipantVolume(sessionId, volume) }
    suspend fun kick(sessionId: String) = io { client.kick(sessionId) }
    suspend fun ban(sessionId: String) = io { client.ban(sessionId) }
    suspend fun move(sessionId: String, channelId: String) = io { client.move(sessionId, channelId) }

    /** Calls a participant with a sound, within the server's rate limit. */
    suspend fun wake(sessionId: String): WakeResult {
        val now = System.currentTimeMillis()
        if (wakeGate.decide(now) != null) return WakeResult.Paused(wakeGate.until)
        return try {
            io { client.wake(sessionId) }
            wakeGate.sent(System.currentTimeMillis())
            WakeResult.Sent
        } catch (e: Exception) {
            val locked = attentionLockSeconds(e.message)
            if (locked != null) {
                wakeGate.rejected(System.currentTimeMillis(), locked)
                WakeResult.Paused(wakeGate.until)
            } else {
                wakeGate.failed()
                throw e
            }
        }
    }

    fun stats(): Stats = decode(Stats.serializer(), client.stats()) ?: Stats()
    fun audioMeter(): AudioMeter = decode(AudioMeter.serializer(), client.audioMeter()) ?: AudioMeter()

    // Voice settings: the SDK saves them in settings.json and reports them in State.audio.
    suspend fun setNoiseSuppression(on: Boolean) = io { client.setNoiseSuppression(on) }
    suspend fun setNoiseStrength(value: Float) = io { client.setNoiseStrength(value) }
    suspend fun setMicrophoneGain(value: Float) = io { client.setMicrophoneGain(value) }
    suspend fun setVadEnabled(on: Boolean) = io { client.setVADEnabled(on) }
    suspend fun setVadMode(mode: String) = io { client.setVADMode(mode) }
    suspend fun setVadSensitivity(value: Float) = io { client.setVADSensitivity(value) }
    suspend fun setSoundVolume(value: Float) = io { client.setSoundVolume(value) }
    suspend fun setSoundPack(id: String) = io { client.setSoundPack(id) }
    suspend fun setMuteOnAway(on: Boolean) = io { client.setMuteOnAway(on) }
    suspend fun setDeafenOnAway(on: Boolean) = io { client.setDeafenOnAway(on) }

    suspend fun trustServerKey(change: ServerKeyChange) = io {
        client.trustServerKey(change.endpoint, change.newFingerprint)
        _serverKeyChange.value = null
    }

    suspend fun rejectServerKey() = io {
        _serverKeyChange.value = null
        client.disconnect()
    }

    /** Call when the app goes to the background: writes delayed settings. */
    fun flushPreferences() {
        scope.launch(Dispatchers.IO) { bestEffort("Save preferences") { client.flushPreferences() } }
    }

    private suspend fun <T> io(block: () -> T): T = withContext(Dispatchers.IO) { block() }

    private fun onStatusChanged(status: String) {
        val audio = app.getSystemService(AudioManager::class.java)
        if (status == Status.DISCONNECTED) {
            _lastError.value = client.lastError()
            output.stop()
            audio.mode = AudioManager.MODE_NORMAL
        } else {
            audio.mode = AudioManager.MODE_IN_COMMUNICATION
            output.start()
            // A microphone-type foreground service needs RECORD_AUDIO; without it
            // the app listens only while it is on screen.
            if (hasMicrophonePermission) VoiceService.start(app)
        }
    }

    private fun registerNetworkCallback() {
        val cm = app.getSystemService(ConnectivityManager::class.java)
        cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) = networkChanged()
            override fun onLost(network: Network) = networkChanged()
        })
    }

    /** Wi-Fi <-> mobile: reconnect on a new socket instead of waiting for a timeout. */
    private fun networkChanged() {
        if (state.value.status == Status.DISCONNECTED) return
        scope.launch(Dispatchers.IO) { bestEffort("Update network") { client.networkChanged() } }
    }

    private fun appLocale(): String = when (Locale.getDefault().language) {
        "ru", "be", "uk" -> "ru"
        "ky" -> "ky"
        else -> "en"
    }

    private fun <T> decode(serializer: kotlinx.serialization.KSerializer<T>, text: String): T? {
        if (text.isEmpty()) return null
        return try {
            json.decodeFromString(serializer, text)
        } catch (e: Exception) {
            Log.w(TAG, "cannot decode ${serializer.descriptor.serialName}: ${e.message}")
            null
        }
    }

    private companion object {
        const val TAG = "VoiceRepository"
        const val MAX_EVENTS = 200
    }
}
