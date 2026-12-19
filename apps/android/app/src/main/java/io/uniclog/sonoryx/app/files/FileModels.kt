package io.uniclog.sonoryx.app.files

import io.uniclog.sonoryx.app.chat.ChatTarget
import kotlinx.serialization.Serializable

// File JSON of the Sonoryx SDK (sdk/files: Task, Attachment).

/** A queued upload or download. State: queued, running, paused, verifying, ready, done, cancelled, error. */
@Serializable
data class FileTask(
    val id: String,
    val direction: String = "",
    val target: ChatTarget? = null,
    val name: String = "",
    val path: String = "",
    val size: Long = 0,
    val offset: Long = 0,
    val attachmentId: String = "0",
    val state: String = "",
    val error: String = "",
    val attempts: Int = 0,
    val retryAt: Long = 0,
) {
    val upload: Boolean get() = direction == "upload"
    val active: Boolean get() = state in ACTIVE
    val progress: Float get() = if (size > 0) (offset.toFloat() / size).coerceIn(0f, 1f) else 0f

    companion object {
        val ACTIVE = setOf("queued", "running", "paused", "verifying")
    }
}

/** A file attached to a chat message. */
@Serializable
data class Attachment(
    val id: String,
    val userId: String = "0",
    val name: String = "",
    val size: Long = 0,
    val sha256: String = "",
    val messageId: String = "0",
    val deleted: Boolean = false,
    val created: Long = 0,
) {
    val image: Boolean get() = name.substringAfterLast('.', "").lowercase() in IMAGE_EXTENSIONS
}

private val IMAGE_EXTENSIONS = setOf("png", "jpg", "jpeg", "webp")

/** 1.2 MB, 340 KB, 12 B. */
fun formatBytes(bytes: Long): String {
    if (bytes < 1024) return "$bytes B"
    val units = listOf("KB", "MB", "GB", "TB")
    var value = bytes / 1024.0
    var unit = 0
    while (value >= 1024 && unit < units.lastIndex) { value /= 1024; unit++ }
    return if (value >= 100) "%.0f %s".format(value, units[unit]) else "%.1f %s".format(value, units[unit])
}
