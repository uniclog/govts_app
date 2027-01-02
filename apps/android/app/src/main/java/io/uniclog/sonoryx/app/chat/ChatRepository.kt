package io.uniclog.sonoryx.app.chat

import android.util.Log
import io.uniclog.sonoryx.Client
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.Json
import java.security.SecureRandom

/** What a chat screen shows for one conversation. */
data class ThreadState(
    val messages: List<ChatMessage> = emptyList(),
    val pending: List<PendingMessage> = emptyList(),
    val loaded: Boolean = false,
    val loadingOlder: Boolean = false,
    val hasOlder: Boolean = false,
    val pinnedIds: Set<String> = emptySet(),
    val error: String = "",
)

/** A message on its way to the server, shown dimmed until it lands. */
data class PendingMessage(val clientId: String, val text: String, val error: String = "", val attachmentIds: List<Long> = emptyList())

/** Called for a new message from someone else. */
fun interface IncomingListener {
    fun onIncoming(target: ChatTarget, message: ChatMessage)
}

/**
 * Chat on top of client.chat(Request) -> Page.
 *
 * Messages do not arrive as events: when chatRevision in State grows, every
 * open thread asks for history after its newest message and for changes
 * (edits, deletions, reactions) after its last change revision. The current
 * channel is followed even while the chat page is off screen, so unread
 * counts and notifications work.
 */
class ChatRepository(
    private val client: Client,
    private val state: StateFlow<State>,
    private val scope: CoroutineScope,
) {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true; explicitNulls = false }
    private val lock = Mutex()
    private val threads = HashMap<String, Thread>()
    private val random = SecureRandom()

    var incoming: IncomingListener? = null

    private val _dialogs = MutableStateFlow<List<Dialog>>(emptyList())
    val dialogs: StateFlow<List<Dialog>> = _dialogs.asStateFlow()

    private val _dialogsLoaded = MutableStateFlow(false)
    val dialogsLoaded: StateFlow<Boolean> = _dialogsLoaded.asStateFlow()

    private class Thread(val target: ChatTarget) {
        val state = MutableStateFlow(ThreadState())
        var newestId = "0"
        var olderCursor = "0"
        var changesCursor = ""
        @Volatile var followed = false
        @Volatile var loading = false
    }

    init {
        scope.launch {
            // Another server or account: cached conversations belong to the old one.
            state.map { it.userId to it.server?.name }.distinctUntilChanged().collect {
                synchronized(threads) { threads.clear() }
                _dialogs.value = emptyList()
                _dialogsLoaded.value = false
            }
        }
        scope.launch {
            state.map { Triple(it.status, it.chatRevision, it.channelId) }.distinctUntilChanged().collect { (status, _, channelId) ->
                if (status != Status.CONNECTED) return@collect
                if (channelId.isNotEmpty() && channelId != "0") {
                    val channel = raw(ChatTarget.channel(channelId))
                    channel.followed = true
                    if (!channel.state.value.loaded) load(channel)
                }
                refreshAll()
            }
        }
    }

    fun threadState(target: ChatTarget): StateFlow<ThreadState> = raw(target).state.asStateFlow()

    /** Starts following a conversation: loads it and keeps it fresh. */
    fun open(target: ChatTarget) {
        val t = raw(target)
        t.followed = true
        scope.launch { if (t.state.value.loaded) refresh(t) else load(t) }
    }

    /** Stops refreshing a direct conversation that left the screen. */
    fun close(target: ChatTarget) {
        if (target.kind == "direct") raw(target).followed = false
    }

    fun loadOlder(target: ChatTarget) {
        val t = raw(target)
        val s = t.state.value
        if (!s.hasOlder || s.loadingOlder) return
        t.state.update { it.copy(loadingOlder = true) }
        scope.launch {
            lock.withLock {
                runCatching { request(ChatRequest("history", target, cursor = t.olderCursor, forward = false)) }
                    .onSuccess { page ->
                        t.olderCursor = page.cursor
                        t.state.update { it.copy(messages = merge(it.messages, page.messages), hasOlder = page.hasMore, loadingOlder = false) }
                    }
                    .onFailure { e -> t.state.update { it.copy(loadingOlder = false, error = e.message.orEmpty()) } }
            }
        }
    }

    suspend fun send(target: ChatTarget, text: String, attachmentIds: List<Long> = emptyList()) {
        val clean = text.trim()
        if (clean.isEmpty() && attachmentIds.isEmpty()) return
        val clientId = ByteArray(16).also(random::nextBytes).joinToString("") { "%02x".format(it) }
        sendWithId(target, clientId, clean, attachmentIds)
    }

    /** Repeats a failed send with the same clientId: the server will not duplicate it. */
    suspend fun retry(target: ChatTarget, pending: PendingMessage) = sendWithId(target, pending.clientId, pending.text, pending.attachmentIds)

    private suspend fun sendWithId(target: ChatTarget, clientId: String, text: String, attachmentIds: List<Long>) {
        val t = raw(target)
        t.state.update { s -> s.copy(pending = s.pending.filterNot { it.clientId == clientId } + PendingMessage(clientId, text, attachmentIds = attachmentIds)) }
        try {
            lock.withLock { request(ChatRequest("send", target, clientId = clientId, text = text, attachmentIds = attachmentIds.ifEmpty { null })) }
        } catch (e: Exception) {
            t.state.update { s -> s.copy(pending = s.pending.map { if (it.clientId == clientId) it.copy(error = e.message.orEmpty()) else it }) }
            return
        }
        refresh(t)
        t.state.update { s -> s.copy(pending = s.pending.filterNot { it.clientId == clientId }) }
    }

    fun dropPending(target: ChatTarget, clientId: String) {
        raw(target).state.update { s -> s.copy(pending = s.pending.filterNot { it.clientId == clientId }) }
    }

    suspend fun react(target: ChatTarget, messageId: String, emoji: String, add: Boolean) =
        mutate(target, ChatRequest("react", target, cursor = messageId, text = emoji, forward = add))

    suspend fun pin(target: ChatTarget, messageId: String, pinned: Boolean) {
        mutate(target, ChatRequest("pin", target, cursor = messageId, forward = pinned))
        raw(target).state.update { s -> s.copy(pinnedIds = if (pinned) s.pinnedIds + messageId else s.pinnedIds - messageId) }
    }

    suspend fun delete(target: ChatTarget, messageId: String) =
        mutate(target, ChatRequest("delete", target, cursor = messageId))

    /** Marks the thread read up to its newest message. */
    fun markRead(target: ChatTarget) {
        val t = raw(target)
        val upTo = t.newestId
        if (upTo == "0") return
        if (target.kind == "direct") _dialogs.update { list -> list.map { if (it.userId == target.id) it.copy(unread = 0, readId = upTo) else it } }
        scope.launch { lock.withLock { bestEffort("Mark chat as read") { request(ChatRequest("read", target, cursor = upTo)) } } }
    }

    fun loadDialogs() {
        scope.launch { lock.withLock { loadDialogsLocked() } }
    }

    private fun raw(target: ChatTarget): Thread = synchronized(threads) { threads.getOrPut(target.key) { Thread(target) } }

    private suspend fun load(t: Thread) {
        if (t.loading) return
        t.loading = true
        try {
            lock.withLock {
                if (t.state.value.loaded) return@withLock
                runCatching {
                    val page = request(ChatRequest("history", t.target, cursor = "0", forward = false))
                    val changes = request(ChatRequest("changes", t.target, cursor = "0", forward = true))
                    val pins = runCatching { request(ChatRequest("pins", t.target, cursor = "0", forward = true)) }.getOrNull()
                    t.changesCursor = changes.cursor
                    t.olderCursor = page.cursor
                    t.newestId = page.messages.fold("0") { acc, m -> maxId(acc, m.id) }
                    t.state.update {
                        it.copy(
                            messages = merge(it.messages, page.messages), loaded = true, hasOlder = page.hasMore,
                            pinnedIds = pins?.pinnedIds?.toSet() ?: it.pinnedIds, error = "",
                        )
                    }
                }.onFailure { e -> t.state.update { it.copy(error = e.message.orEmpty()) } }
            }
        } finally {
            t.loading = false
        }
    }

    private suspend fun mutate(target: ChatTarget, request: ChatRequest) {
        lock.withLock { request(request) }
        refresh(raw(target))
    }

    private suspend fun refreshAll() {
        val open = synchronized(threads) { threads.values.filter { it.followed && it.state.value.loaded } }
        for (t in open) refresh(t)
        lock.withLock { loadDialogsLocked() }
    }

    private suspend fun refresh(t: Thread) = lock.withLock {
        if (!t.state.value.loaded) return@withLock
        runCatching {
            // New messages after the newest one we have.
            val fresh = ArrayList<ChatMessage>()
            var cursor = t.newestId
            for (i in 0 until 10) {
                val page = request(ChatRequest("history", t.target, cursor = cursor, forward = true))
                fresh += page.messages
                if (!page.hasMore || page.cursor == cursor) break
                cursor = page.cursor
            }
            // Edits, deletions and reactions since the last change revision.
            val changed = ArrayList<ChatMessage>()
            if (t.changesCursor.isNotEmpty()) {
                for (i in 0 until 10) {
                    val rev = t.changesCursor
                    val page = request(ChatRequest("changes", t.target, cursor = rev, forward = false))
                    changed += page.messages
                    if (page.cursor.isNotEmpty()) t.changesCursor = page.cursor
                    if (!page.hasMore || page.cursor == rev) break
                }
            }
            val previousNewest = t.newestId
            t.newestId = fresh.fold(t.newestId) { acc, m -> maxId(acc, m.id) }
            val landed = fresh.mapTo(HashSet()) { it.clientId }
            t.state.update { s ->
                s.copy(messages = merge(s.messages, fresh + changed), pending = s.pending.filterNot { it.clientId in landed }, error = "")
            }
            val me = state.value.userId
            if (previousNewest != "0") {
                fresh.filter { idLess(previousNewest, it.id) && it.senderId != me }
                    .forEach { incoming?.onIncoming(t.target, it) }
            }
        }.onFailure { Log.w(TAG, "refresh ${t.target.key}: ${it.message}") }
    }

    private suspend fun loadDialogsLocked() {
        runCatching {
            val page = request(ChatRequest("dialogs"))
            val before = _dialogs.value.associateBy { it.userId }
            val wasLoaded = _dialogsLoaded.value
            _dialogs.value = page.dialogs.sortedWith { a, b -> if (a.latestId == b.latestId) 0 else if (idLess(a.latestId, b.latestId)) 1 else -1 }
            _dialogsLoaded.value = true
            // A direct message from someone whose conversation is not open still rings.
            if (wasLoaded) page.dialogs.forEach { d ->
                val old = before[d.userId]
                val followed = synchronized(threads) { threads[ChatTarget.direct(d.userId).key]?.followed == true }
                if (d.unread > (old?.unread ?: 0) && !followed) {
                    incoming?.onIncoming(ChatTarget.direct(d.userId), ChatMessage(id = d.latestId, senderId = d.userId, senderName = d.displayName))
                }
            }
        }.onFailure { Log.w(TAG, "dialogs: ${it.message}") }
    }

    private suspend fun request(request: ChatRequest): ChatPage = withContext(Dispatchers.IO) {
        val text = client.chat(json.encodeToString(ChatRequest.serializer(), request))
        if (text.isEmpty()) ChatPage() else json.decodeFromString(ChatPage.serializer(), text)
    }

    private fun merge(current: List<ChatMessage>, incoming: List<ChatMessage>): List<ChatMessage> {
        if (incoming.isEmpty()) return current
        val byId = LinkedHashMap<String, ChatMessage>(current.size + incoming.size)
        current.forEach { byId[it.id] = it }
        incoming.forEach { m ->
            val old = byId[m.id]
            if (old == null || !idLess(m.revision, old.revision)) byId[m.id] = m
        }
        return byId.values.sortedWith { a, b -> if (a.id == b.id) 0 else if (idLess(a.id, b.id)) -1 else 1 }
    }

    private companion object {
        const val TAG = "ChatRepository"
    }
}
