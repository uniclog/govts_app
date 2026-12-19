package io.uniclog.sonoryx.app.chat

import kotlinx.serialization.Serializable

// Chat JSON of the Sonoryx SDK: Request in, Page out ("Форматы JSON": Request, Page).

@Serializable
data class ChatTarget(val kind: String, val id: String) {
    val key: String get() = "$kind:$id"

    companion object {
        fun channel(id: String) = ChatTarget("channel", id)
        fun direct(userId: String) = ChatTarget("direct", userId)
    }
}

@Serializable
data class ChatRequest(
    val operation: String,
    val target: ChatTarget? = null,
    val cursor: String? = null,
    val forward: Boolean? = null,
    val clientId: String? = null,
    val text: String? = null,
    // JSON numbers, not strings: chat.Request.AttachmentIDs is []int64 without ",string".
    val attachmentIds: List<Long>? = null,
)

@Serializable
data class ChatPage(
    val userId: String = "",
    val unread: Int = 0,
    val latestId: String = "0",
    val readId: String = "0",
    val cursor: String = "0",
    val hasMore: Boolean = false,
    val messages: List<ChatMessage> = emptyList(),
    val dialogs: List<Dialog> = emptyList(),
    val pinnedIds: List<String> = emptyList(),
)

@Serializable
data class ChatMessage(
    val id: String,
    val revision: String = "0",
    val channelId: String = "0",
    val senderId: String = "0",
    val recipientId: String = "0",
    val clientId: String = "",
    val senderName: String = "",
    val text: String = "",
    val sentAtMs: Long = 0,
    val deleted: Boolean = false,
    val attachmentIds: List<Long> = emptyList(),
    val reactions: List<Reaction> = emptyList(),
)

@Serializable
data class Reaction(val emoji: String, val count: Int = 0, val mine: Boolean = false)

@Serializable
data class Dialog(
    val userId: String,
    val displayName: String = "",
    val latestId: String = "0",
    val readId: String = "0",
    val unread: Int = 0,
)

/** The reaction row of the desktop chat (apps/desktop/frontend/src/features/chat/emoji.ts). */
val REACTION_EMOJI = listOf("👍", "❤️", "😂", "😮", "😢", "🔥", "👏", "🎉")

/** IDs are unsigned decimal strings; compare them as numbers. */
fun idLess(a: String, b: String): Boolean =
    if (a.length != b.length) a.length < b.length else a < b

fun maxId(a: String, b: String): String = if (idLess(a, b)) b else a
