package io.uniclog.sonoryx.app

import android.app.Application
import io.uniclog.sonoryx.app.chat.ChatRepository
import io.uniclog.sonoryx.app.chat.ChatTarget
import io.uniclog.sonoryx.app.data.AppSettings
import io.uniclog.sonoryx.app.data.Notifier
import io.uniclog.sonoryx.app.voice.VoiceRepository
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/** One Sonoryx client per process, created with the application. */
class SonoryxApp : Application() {
    lateinit var voice: VoiceRepository
        private set
    lateinit var chat: ChatRepository
        private set
    lateinit var files: io.uniclog.sonoryx.app.files.FileRepository
        private set
    lateinit var screen: io.uniclog.sonoryx.app.screen.ScreenRepository
        private set
    lateinit var settings: AppSettings
        private set
    lateinit var notifier: Notifier
        private set

    override fun onCreate() {
        super.onCreate()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        settings = AppSettings(this)
        notifier = Notifier(this)
        voice = VoiceRepository(this, scope)
        chat = ChatRepository(voice.client, voice.state, scope)
        files = io.uniclog.sonoryx.app.files.FileRepository(this, voice.client, scope)
        voice.onFilesChanged = files::onTasks
        screen = io.uniclog.sonoryx.app.screen.ScreenRepository(this, voice.client, voice.state, scope)
        bestEffort("Refresh files") { files.refresh() }
        // Another server or account has its own queue.
        scope.launch {
            voice.state.map { it.status to it.userId }.distinctUntilChanged().collect { bestEffort("Refresh files") { files.refresh() } }
        }

        // Presence: someone entered our channel while the app is in the background.
        voice.onMemberJoined = { event ->
            val state = voice.state.value
            val channel = state.channels.firstOrNull { it.id == event.channelId }
            val ui = settings.ui.value
            if (channel != null && ui.memberNotifications && channel.id !in ui.mutedChannels) {
                notifier.presence("presence-${channel.id}", event.name, getString(R.string.notify_arrived, channel.name))
            }
        }

        // Messages: a sound cue always, a notification while the app is hidden.
        chat.incoming = io.uniclog.sonoryx.app.chat.IncomingListener { target, message ->
            val state = voice.state.value
            if (target.kind == "channel" && target.id in settings.ui.value.mutedChannels) return@IncomingListener
            voice.client.messageReceived()
            val preview = message.text.replace(Regex("\\s+"), " ").trim()
                .ifEmpty { if (message.attachmentIds.isNotEmpty()) "📎 " + getString(R.string.chat_attachment) else getString(R.string.chat_new_message) }
                .let { if (it.length > 120) it.take(119) + "…" else it }
            val title = when (target.kind) {
                "channel" -> "${message.senderName} · ${state.channels.firstOrNull { it.id == target.id }?.name.orEmpty()}"
                else -> getString(R.string.chat_direct_title, message.senderName)
            }
            notifier.message("chat-${target.key}", title, preview)
        }
    }

    fun clearChatNotification(target: ChatTarget) = notifier.clear("chat-${target.key}")
}
