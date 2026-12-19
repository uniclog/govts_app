package io.uniclog.sonoryx.app.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.chat.ChatTarget
import io.uniclog.sonoryx.app.chat.Dialog
import io.uniclog.sonoryx.app.ui.components.Avatar
import io.uniclog.sonoryx.app.ui.components.CountBadge
import io.uniclog.sonoryx.app.ui.components.EmptyState
import io.uniclog.sonoryx.app.ui.components.StatusDot
import io.uniclog.sonoryx.app.ui.components.SxField
import io.uniclog.sonoryx.app.ui.lobby.EventLine
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.ui.workspace.HeaderButton
import io.uniclog.sonoryx.app.ui.workspace.PageHeader
import io.uniclog.sonoryx.app.ui.workspace.SettingsButton
import io.uniclog.sonoryx.app.ui.workspace.WorkspaceController
import io.uniclog.sonoryx.app.voice.Status
import io.uniclog.sonoryx.app.voice.State

private enum class ChatTab { CHANNEL, DIALOGS, EVENTS }

private data class DirectChat(val userId: String, val name: String)

/** Channel chat, direct conversations and the event log behind one tab bar (ChatWorkspace). */
@Composable
fun ChatPage(controller: WorkspaceController, state: State, inset: PaddingValues, visible: Boolean) {
    val app = controller.app
    var tab by rememberSaveable { mutableStateOf(ChatTab.CHANNEL) }
    var transfers by rememberSaveable { mutableStateOf(false) }
    val fileTasks by controller.app.files.tasks.collectAsStateWithLifecycle()
    val activeTransfers = fileTasks.count { it.active }
    var direct by remember { mutableStateOf<DirectChat?>(null) }
    val dialogs by app.chat.dialogs.collectAsStateWithLifecycle()
    val room = state.room

    // "Message" in a participant menu opens that conversation here.
    val request = controller.direct
    LaunchedEffect(request) {
        if (request != null && request.userId != "0" && request.userId != state.userId) {
            direct = DirectChat(request.userId, request.name)
            tab = ChatTab.DIALOGS
            controller.direct = null
        }
    }
    LaunchedEffect(visible, tab) { if (visible && tab == ChatTab.DIALOGS) app.chat.loadDialogs() }
    BackHandler(visible && tab == ChatTab.DIALOGS && direct != null) { direct = null }

    val channelThread = room?.let { ChatTarget.channel(it.id) }
    Column(Modifier.fillMaxSize()) {
        PageHeader(
            state.server?.name?.ifEmpty { null } ?: stringResource(R.string.connection_server),
            stringResource(R.string.chat_title),
            online = state.status == Status.CONNECTED,
        ) {
            Box {
                HeaderButton(SxIcons.Download, stringResource(R.string.transfers_title), if (activeTransfers > 0) Sonoryx.colors.accentBlue else Sonoryx.colors.muted) { transfers = true }
                if (activeTransfers > 0) CountBadge(activeTransfers, Modifier.align(Alignment.TopEnd))
            }
            SettingsButton(controller)
        }
        if (transfers) TransfersSheet(controller.app) { transfers = false }
        Row(
            Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 10.dp).clip(RoundedCornerShape(16.dp))
                .background(Sonoryx.colors.card).padding(4.dp),
        ) {
            TabButton(SxIcons.Chat, stringResource(R.string.chat_tab_channel), tab == ChatTab.CHANNEL, 0, Modifier.weight(1f)) { tab = ChatTab.CHANNEL }
            TabButton(SxIcons.Mail, stringResource(R.string.chat_tab_dialogs), tab == ChatTab.DIALOGS, dialogs.sumOf { it.unread }, Modifier.weight(1f)) {
                if (tab == ChatTab.DIALOGS) direct = null else tab = ChatTab.DIALOGS
            }
            TabButton(SxIcons.History, stringResource(R.string.chat_tab_events), tab == ChatTab.EVENTS, 0, Modifier.weight(1f)) { tab = ChatTab.EVENTS }
        }
        AnimatedContent(tab to direct, Modifier.weight(1f), transitionSpec = { fadeIn() togetherWith fadeOut() }, label = "chat") { (current, conversation) ->
            when (current) {
                ChatTab.CHANNEL -> if (channelThread != null && room != null) {
                    ChatThread(
                        app = app, target = channelThread, state = state,
                        title = stringResource(R.string.chat_channel_title, room.name), subtitle = null,
                        visible = visible && tab == ChatTab.CHANNEL, inset = inset, onBack = null,
                    )
                } else {
                    EmptyState(SxIcons.Chat, stringResource(R.string.chat_waiting_channel))
                }
                ChatTab.DIALOGS -> if (conversation != null) {
                    val online = state.participants.any { it.userId == conversation.userId }
                    ChatThread(
                        app = app, target = ChatTarget.direct(conversation.userId), state = state,
                        title = state.participants.firstOrNull { it.userId == conversation.userId }?.name ?: conversation.name,
                        subtitle = stringResource(if (online) R.string.chat_online else R.string.chat_offline),
                        visible = visible && tab == ChatTab.DIALOGS, inset = inset, onBack = { direct = null },
                    )
                } else {
                    DialogList(dialogs, state, inset) { direct = DirectChat(it.userId, it.displayName) }
                }
                ChatTab.EVENTS -> EventsList(controller, inset)
            }
        }
    }
}

@Composable
private fun TabButton(icon: ImageVector, label: String, selected: Boolean, badge: Int, modifier: Modifier, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val bg by animateColorAsState(if (selected) colors.cardStrong else colors.card, label = "tab")
    Row(
        modifier.clip(RoundedCornerShape(12.dp)).background(bg).clickable(role = Role.Tab, onClick = onClick).padding(vertical = 9.dp, horizontal = 6.dp),
        horizontalArrangement = Arrangement.Center,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(icon, null, Modifier.size(17.dp), tint = if (selected) colors.accentBlue else colors.muted)
        Spacer(Modifier.width(6.dp))
        Text(
            label, style = MaterialTheme.typography.labelLarge, maxLines = 1, overflow = TextOverflow.Ellipsis,
            color = if (selected) colors.text else colors.muted, fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
            modifier = Modifier.weight(1f, fill = false),
        )
        if (badge > 0) { Spacer(Modifier.width(5.dp)); CountBadge(badge) }
    }
}

@Composable
private fun DialogList(dialogs: List<Dialog>, state: State, inset: PaddingValues, onOpen: (Dialog) -> Unit) {
    val colors = Sonoryx.colors
    var query by rememberSaveable { mutableStateOf("") }
    val online = state.participants.filter { it.userId != "0" }.associate { it.userId to it.name }
    val needle = query.trim().lowercase()
    val items = dialogs.filter { it.userId != state.userId }
        .map { it.copy(displayName = online[it.userId] ?: it.displayName) }
        .filter { needle.isEmpty() || it.displayName.lowercase().contains(needle) }

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 14.dp, end = 14.dp, bottom = inset.calculateBottomPadding()),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (dialogs.isNotEmpty()) item(key = "search") {
            SxField(query, { query = it }, stringResource(R.string.chat_dialog_search), leading = SxIcons.Search)
            Spacer(Modifier.size(6.dp))
        }
        if (dialogs.isEmpty()) item(key = "empty") {
            EmptyState(SxIcons.Mail, stringResource(R.string.chat_dialogs_empty), stringResource(R.string.chat_dialogs_hint))
        } else if (items.isEmpty()) item(key = "none") {
            EmptyState(SxIcons.Search, stringResource(R.string.chat_dialogs_no_match))
        }
        items(items, key = { it.userId }) { d ->
            val isOnline = d.userId in online
            Row(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(if (d.unread > 0) colors.accentBlueSoft else colors.card)
                    .clickable { onOpen(d) }.padding(12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Box {
                    Avatar(d.displayName, 42.dp)
                    if (isOnline) StatusDot(colors.accent, Modifier.align(Alignment.BottomEnd), size = 12.dp)
                }
                Spacer(Modifier.width(12.dp))
                Column(Modifier.weight(1f)) {
                    Text(d.displayName, style = MaterialTheme.typography.bodyLarge, fontWeight = if (d.unread > 0) FontWeight.SemiBold else FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(
                        stringResource(if (isOnline) R.string.chat_online else R.string.chat_offline),
                        style = MaterialTheme.typography.bodySmall, color = if (isOnline) colors.accent else colors.muted,
                    )
                }
                CountBadge(d.unread)
            }
        }
    }
}

@Composable
private fun EventsList(controller: WorkspaceController, inset: PaddingValues) {
    val events by controller.voice.events.collectAsStateWithLifecycle()
    if (events.isEmpty()) {
        EmptyState(SxIcons.History, stringResource(R.string.events_empty))
        return
    }
    val list = rememberLazyListState()
    LaunchedEffect(events.size) { list.scrollToItem(0) }
    LazyColumn(
        Modifier.fillMaxSize(),
        state = list,
        reverseLayout = true,
        contentPadding = PaddingValues(start = 18.dp, end = 18.dp, top = 4.dp, bottom = inset.calculateBottomPadding()),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        items(events.asReversed()) { EventLine(it) }
    }
}
