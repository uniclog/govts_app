package io.uniclog.sonoryx.app.voice

import kotlinx.serialization.Serializable

// JSON shapes of the Sonoryx SDK (README.md of android-sdk.zip, "Форматы JSON").
// Only the fields the app uses; unknown fields are ignored on decode.
// IDs are decimal strings: session IDs use all 64 bits and do not fit a Long.

@Serializable
data class State(
    val status: String = Status.DISCONNECTED,
    val server: ServerInfo? = null,
    val fresh: Boolean = false,
    val sessionId: String = "",
    val userId: String = "",
    val channelId: String = "",
    val joinLevel: Int = 0,
    val permissions: Int = 0,
    val chatRevision: String = "0",
    val channels: List<Channel> = emptyList(),
    val participants: List<Participant> = emptyList(),
    val audio: AudioState = AudioState(),
    val screenStreams: List<ScreenStream> = emptyList(),
) {
    /** Screens shown in our channel. */
    val roomScreens: List<ScreenStream> get() = screenStreams.filter { it.channelId == channelId }
    val isOnline: Boolean get() = status == Status.CONNECTED || status == Status.RECONNECTING
    val room: Channel? get() = channels.firstOrNull { it.id == channelId }
    val self: Participant? get() = participants.firstOrNull { it.sessionId == sessionId }
    val members: List<Participant> get() = participants.filter { it.channelId == channelId }

    val canKick: Boolean get() = permissions and Permission.KICK != 0
    val canBan: Boolean get() = permissions and Permission.BAN != 0
    val canMove: Boolean get() = permissions and Permission.MOVE != 0
    val canAdmin: Boolean get() = permissions and (Permission.ADMIN or Permission.OWNER) != 0
}

object Status {
    const val DISCONNECTED = "disconnected"
    const val CONNECTING = "connecting"
    const val CONNECTED = "connected"
    const val RECONNECTING = "reconnecting"
}

object Permission {
    const val KICK = 1
    const val BAN = 2
    const val MOVE = 4
    const val ADMIN = 8
    const val OWNER = 16
}

@Serializable
data class ServerInfo(
    val name: String = "",
    val version: String = "",
    val defaultChannelId: String = "",
)

@Serializable
data class Channel(
    val id: String,
    val parentId: String = "0",
    val name: String = "",
    val topic: String = "",
    val description: String = "",
    val position: Int = 0,
    val maxUsers: Int = 0,
    val minJoinLevel: Int = 0,
    val audio: ChannelAudio = ChannelAudio(),
)

@Serializable
data class ChannelAudio(
    val codec: String = "opus",
    val sampleRate: Int = 48000,
    val bitrate: Int = 0,
    val application: String = "voip",
)

@Serializable
data class Participant(
    val sessionId: String,
    val userId: String = "",
    val name: String = "",
    val channelId: String = "",
    val self: Boolean = false,
    val muted: Boolean = false,
    val deafened: Boolean = false,
    val away: Boolean = false,
    val speaking: Boolean = false,
    val volume: Float = 1f,
) {
    /** Speaking that others actually hear. */
    val audible: Boolean get() = speaking && !muted && !deafened && !away
}

@Serializable
data class AudioState(
    val muted: Boolean = false,
    val deafened: Boolean = false,
    val captureAvailable: Boolean = true,
    val noiseSuppression: Boolean = true,
    val noiseStrength: Float = 1f,
    val microphoneGain: Float = 1f,
    val vadEnabled: Boolean = true,
    val vadMode: String = "hybrid",
    val vadSensitivity: Float = 0.5f,
    val vadOpen: Boolean = false,
    val soundPack: String = "soft",
    val soundVolume: Float = 0.7f,
    val muteOnAway: Boolean = true,
    val deafenOnAway: Boolean = false,
)

@Serializable
data class ServerKeyChange(
    val endpoint: String,
    val previousFingerprint: String = "",
    val newFingerprint: String = "",
)

@Serializable
data class LogEvent(
    val sequence: String = "",
    val timeMs: Long = 0,
    val kind: String = "",
    val code: String = "",
    val params: Map<String, String> = emptyMap(),
    val message: String = "",
)

@Serializable
data class MemberEvent(
    val kind: String = "",
    val sessionId: String = "",
    val name: String = "",
    val channelId: String = "",
)

@Serializable
data class Preferences(
    val displayName: String = "",
    val locale: String = "",
    val deafened: Boolean = false,
)

@Serializable
data class ServerEntry(
    val address: String,
    val alias: String = "",
    val version: String = "",
    val favorite: Boolean = false,
    val lastVisited: Long = 0,
    val current: Boolean = false,
) {
    val title: String get() = alias.ifEmpty { address }
}

@Serializable
data class ServerStatus(
    val online: Boolean = false,
    val participants: Int = 0,
    val version: String = "",
    val pingMs: Double = 0.0,
)

@Serializable
data class Stats(
    val status: String = "",
    val pingMs: Double = 0.0,
    val pingVariationMs: Double = 0.0,
    val pingAvailable: Boolean = false,
    val pingVariationAvailable: Boolean = false,
    val incomingLoss: Double = 0.0,
    val incomingKnown: Boolean = false,
    val outgoingLoss: Double = 0.0,
    val outgoingKnown: Boolean = false,
    val recoveredLoss: Double = 0.0,
    val concealedLoss: Double = 0.0,
)

@Serializable
data class AudioMeter(
    val input: Float = 0f,
    val processed: Float = 0f,
    val transmitted: Float = 0f,
)

/** A channel with its depth in the tree, for an indented list. */
data class ChannelNode(val channel: Channel, val depth: Int)

/** Channels as a tree in display order: by parentId, then position and name. */
fun List<Channel>.tree(): List<ChannelNode> {
    val ids = mapTo(HashSet()) { it.id }
    val byParent = groupBy { if (it.parentId in ids && it.parentId != it.id) it.parentId else "0" }
    val out = ArrayList<ChannelNode>(size)
    val seen = HashSet<String>()
    fun walk(parent: String, depth: Int) {
        byParent[parent].orEmpty()
            .sortedWith(compareBy<Channel> { it.position }.thenBy { it.name })
            .forEach { ch ->
                if (!seen.add(ch.id)) return@forEach
                out += ChannelNode(ch, depth)
                walk(ch.id, depth + 1)
            }
    }
    walk("0", 0)
    return out
}

/** A screen someone shows (State.screenStreams). */
@Serializable
data class ScreenStream(val id: String, val ownerSessionId: String = "0", val channelId: String = "0")

/** The media server's key (screen.Identity): screens need it pinned first. */
@Serializable
data class MediaIdentity(
    val server: String = "",
    val sessionId: String = "0",
    val fingerprint: String = "",
    val previousFingerprint: String = "",
    val trusted: Boolean = false,
    val known: Boolean = false,
)
