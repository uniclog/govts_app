package io.uniclog.sonoryx.app.ui.chat

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.ClipEntry
import androidx.compose.ui.platform.LocalClipboard
import android.content.ClipData
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.chat.ChatMessage
import io.uniclog.sonoryx.app.chat.ChatTarget
import io.uniclog.sonoryx.app.chat.PendingMessage
import io.uniclog.sonoryx.app.chat.REACTION_EMOJI
import io.uniclog.sonoryx.app.files.Attachment
import io.uniclog.sonoryx.app.files.FileTask
import io.uniclog.sonoryx.app.ui.components.Avatar
import io.uniclog.sonoryx.app.ui.components.EmptyState
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.ui.theme.avatarColour
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.util.Calendar
import java.util.Date

/** One conversation: header, message list with reactions and pins, composer (ChatPanel). */
@Composable
fun ChatThread(
    app: SonoryxApp,
    target: ChatTarget,
    state: State,
    title: String,
    subtitle: String?,
    visible: Boolean,
    inset: PaddingValues,
    onBack: (() -> Unit)?,
) {
    val colors = Sonoryx.colors
    val scope = rememberCoroutineScope()
    val thread by remember(target) { app.chat.threadState(target) }.collectAsStateWithLifecycle()
    val connected = state.status == Status.CONNECTED
    val list = rememberLazyListState()
    var draft by rememberSaveable(target.key) { mutableStateOf("") }
    var actionsFor by remember { mutableStateOf<ChatMessage?>(null) }
    var confirmLink by remember { mutableStateOf<String?>(null) }
    var viewing by remember { mutableStateOf<Attachment?>(null) }

    // Files for the next message: upload task IDs, pickers still copying, last error.
    var attached by rememberSaveable(target.key) { mutableStateOf(listOf<String>()) }
    var uploading by remember(target.key) { mutableIntStateOf(0) }
    var uploadError by remember(target.key) { mutableStateOf("") }
    val tasks by app.files.tasks.collectAsStateWithLifecycle()
    val attachedTasks = remember(attached, tasks) { attached.mapNotNull { id -> tasks.firstOrNull { it.id == id } } }
    val limitText = pluralStringResource(R.plurals.chat_attach_limit, MAX_ATTACHMENTS, MAX_ATTACHMENTS)
    val addFiles: (List<android.net.Uri>) -> Unit = { uris ->
        val room = MAX_ATTACHMENTS - attached.size - uploading
        if (uris.size > room) uploadError = limitText else if (uris.isNotEmpty()) uploadError = ""
        uris.take(room.coerceAtLeast(0)).forEach { uri ->
            uploading++
            scope.launch {
                runCatching { app.files.upload(target, uri) }
                    .onSuccess { task -> attached = attached + task.id }
                    .onFailure { e -> uploadError = e.message.orEmpty() }
                uploading--
            }
        }
    }
    val pickMedia = rememberLauncherForActivityResult(ActivityResultContracts.PickMultipleVisualMedia(MAX_ATTACHMENTS)) { addFiles(it) }
    val pickFiles = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { addFiles(it) }

    // Metadata of the attachments on screen, in one request.
    LaunchedEffect(thread.messages) {
        app.files.need(thread.messages.flatMap { m -> m.attachmentIds.map { it.toString() } })
    }

    DisposableEffect(target) {
        app.chat.open(target)
        onDispose { app.chat.close(target) }
    }
    val newest = thread.messages.lastOrNull()?.id
    LaunchedEffect(visible, newest) {
        if (visible && newest != null) {
            app.chat.markRead(target)
            app.clearChatNotification(target)
        }
    }
    // Stick to the newest message when it arrives and we are near the bottom.
    LaunchedEffect(newest, thread.pending.size) {
        if (list.firstVisibleItemIndex <= 2) list.animateScrollToItem(0)
    }
    // Older pages load when the top of the history comes into view.
    val nearTop by remember { derivedStateOf { list.layoutInfo.visibleItemsInfo.lastOrNull()?.index?.let { it >= list.layoutInfo.totalItemsCount - 3 } == true } }
    LaunchedEffect(nearTop, thread.hasOlder) { if (nearTop && thread.hasOlder) app.chat.loadOlder(target) }

    val rows = remember(thread.messages) { buildRows(thread.messages) }

    Column(Modifier.fillMaxSize().imePadding()) {
        if (onBack != null) {
            Row(Modifier.fillMaxWidth().padding(start = 4.dp, end = 14.dp), verticalAlignment = Alignment.CenterVertically) {
                IconButton(onClick = onBack) { Icon(SxIcons.ArrowLeft, stringResource(R.string.chat_back), tint = colors.text) }
                Avatar(title, 34.dp)
                Spacer(Modifier.width(10.dp))
                Column(Modifier.weight(1f)) {
                    Text(title, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    if (subtitle != null) Text(subtitle, style = MaterialTheme.typography.labelSmall, color = colors.muted)
                }
            }
        }

        Box(Modifier.weight(1f).fillMaxWidth()) {
            if (!thread.loaded) {
                CircularProgressIndicator(Modifier.align(Alignment.Center).size(28.dp), color = colors.accentBlue, strokeWidth = 2.dp)
            } else if (thread.messages.isEmpty() && thread.pending.isEmpty()) {
                EmptyState(SxIcons.Chat, stringResource(R.string.chat_empty), Modifier.align(Alignment.Center), hint = title)
            }
            LazyColumn(
                Modifier.fillMaxSize(),
                state = list,
                reverseLayout = true,
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
            ) {
                items(thread.pending.asReversed(), key = { "p" + it.clientId }) { pending ->
                    PendingRow(pending,
                        onRetry = { scope.launch { app.chat.retry(target, pending) } },
                        onDrop = { app.chat.dropPending(target, pending.clientId) })
                }
                items(rows.asReversed(), key = { it.key }) { row ->
                    when (row) {
                        is ChatRow.Day -> DaySeparator(row.label)
                        is ChatRow.Message -> MessageRow(
                            message = row.message,
                            own = row.message.senderId == state.userId,
                            first = row.first,
                            pinned = row.message.id in thread.pinnedIds,
                            connected = connected,
                            onLong = { actionsFor = row.message },
                            onReact = { emoji, mine -> scope.launch { bestEffort("Toggle reaction") { app.chat.react(target, row.message.id, emoji, !mine) } } },
                            onLink = { confirmLink = it },
                            attachment = { id -> AttachmentView(app, id.toString()) { viewing = it } },
                        )
                    }
                }
                if (thread.loadingOlder) item(key = "older") {
                    Box(Modifier.fillMaxWidth().padding(12.dp), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator(Modifier.size(20.dp), color = colors.muted, strokeWidth = 2.dp)
                    }
                }
            }
            val showJump by remember { derivedStateOf { list.firstVisibleItemIndex > 4 } }
            androidx.compose.animation.AnimatedVisibility(showJump, Modifier.align(Alignment.BottomEnd).padding(12.dp), enter = scaleIn() + fadeIn(), exit = scaleOut() + fadeOut()) {
                Box(
                    Modifier.size(42.dp).clip(CircleShape).background(colors.cardStrong).border(1.dp, colors.line, CircleShape)
                        .clickable(role = androidx.compose.ui.semantics.Role.Button) { scope.launch { list.animateScrollToItem(0) } },
                    contentAlignment = Alignment.Center,
                ) { Icon(SxIcons.ChevronDown, stringResource(R.string.chat_jump), Modifier.size(22.dp), tint = colors.text) }
            }
        }

        ComposerAttachments(attachedTasks, uploading, uploadError) { task ->
            attached = attached - task.id
            scope.launch { bestEffort("Remove transfer") { app.files.control(task.id, "cancel"); app.files.control(task.id, "remove") } }
        }
        val filesReady = uploading == 0 && attachedTasks.size == attached.size && attachedTasks.all { it.state == "ready" }
        Composer(
            draft = draft,
            onDraft = { draft = it },
            enabled = connected,
            hasFiles = attached.isNotEmpty(),
            filesReady = filesReady,
            canAttach = connected && attached.size + uploading < MAX_ATTACHMENTS,
            bottom = inset.calculateBottomPadding(),
            onPhoto = { pickMedia.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo)) },
            onFile = { pickFiles.launch(arrayOf("*/*")) },
            onSend = {
                val text = draft
                val ids = attachedTasks.mapNotNull { it.attachmentId.toLongOrNull()?.takeIf { id -> id > 0 } }
                draft = ""
                attached = emptyList()
                uploadError = ""
                scope.launch { app.chat.send(target, text, ids) }
            },
        )
    }

    viewing?.let { ImageViewer(app, it) { viewing = null } }

    actionsFor?.let { message ->
        MessageActions(
            message = message,
            own = message.senderId == state.userId,
            pinned = message.id in thread.pinnedIds,
            onDismiss = { actionsFor = null },
            onReact = { emoji ->
                val mine = message.reactions.any { it.emoji == emoji && it.mine }
                scope.launch { bestEffort("Toggle reaction") { app.chat.react(target, message.id, emoji, !mine) } }
            },
            onPin = { scope.launch { bestEffort("Toggle pin") { app.chat.pin(target, message.id, message.id !in thread.pinnedIds) } } },
            onDelete = { scope.launch { bestEffort("Delete message") { app.chat.delete(target, message.id) } } },
        )
    }

    confirmLink?.let { url ->
        val uri = LocalUriHandler.current
        AlertDialog(
            onDismissRequest = { confirmLink = null },
            containerColor = colors.card,
            title = { Text(stringResource(R.string.chat_open_link)) },
            text = { Text(url, color = colors.accentBlue) },
            confirmButton = { TextButton(onClick = { confirmLink = null; bestEffort("Open link") { uri.openUri(url) } }) { Text(stringResource(R.string.chat_open_link_go)) } },
            dismissButton = { TextButton(onClick = { confirmLink = null }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

private sealed interface ChatRow {
    val key: String
    data class Day(val label: String, override val key: String) : ChatRow
    data class Message(val message: ChatMessage, val first: Boolean) : ChatRow { override val key get() = message.id }
}

/** Day separators and grouping: a run from one sender within five minutes shows the name once. */
private fun buildRows(messages: List<ChatMessage>): List<ChatRow> {
    val out = ArrayList<ChatRow>(messages.size + 8)
    val cal = Calendar.getInstance()
    var lastDay = -1
    var previous: ChatMessage? = null
    for (m in messages) {
        cal.timeInMillis = m.sentAtMs
        val day = cal.get(Calendar.YEAR) * 1000 + cal.get(Calendar.DAY_OF_YEAR)
        if (day != lastDay) {
            out += ChatRow.Day(DateFormat.getDateInstance(DateFormat.LONG).format(Date(m.sentAtMs)), "d$day")
            lastDay = day
            previous = null
        }
        val first = previous == null || previous.senderId != m.senderId || m.sentAtMs - previous.sentAtMs > 5 * 60_000
        out += ChatRow.Message(m, first)
        previous = m
    }
    return out
}

@Composable
private fun DaySeparator(label: String) {
    val colors = Sonoryx.colors
    Box(Modifier.fillMaxWidth().padding(vertical = 10.dp), contentAlignment = Alignment.Center) {
        Text(
            label, style = MaterialTheme.typography.labelSmall, color = colors.muted,
            modifier = Modifier.clip(RoundedCornerShape(10.dp)).background(colors.card).padding(horizontal = 10.dp, vertical = 3.dp),
        )
    }
}

/** sdk/files.MaxAttachments. */
private const val MAX_ATTACHMENTS = 4

private val urlPattern = Regex("""https?://[^\s<>"']+[^\s<>"'.,;:!?)\]]""")

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun MessageRow(
    message: ChatMessage,
    own: Boolean,
    first: Boolean,
    pinned: Boolean,
    connected: Boolean,
    onLong: () -> Unit,
    onReact: (String, Boolean) -> Unit,
    onLink: (String) -> Unit,
    attachment: @Composable (Long) -> Unit,
) {
    val colors = Sonoryx.colors
    val time = remember(message.sentAtMs) { DateFormat.getTimeInstance(DateFormat.SHORT).format(Date(message.sentAtMs)) }
    val emojiOnly = remember(message.text) { message.attachmentIds.isEmpty() && isEmojiOnly(message.text) }
    val actionsLabel = stringResource(R.string.chat_actions)
    val bubble = RoundedCornerShape(
        topStart = if (!own && !first) 6.dp else 18.dp, topEnd = if (own && !first) 6.dp else 18.dp,
        bottomStart = if (own) 18.dp else 6.dp, bottomEnd = if (own) 6.dp else 18.dp,
    )
    Row(
        Modifier.fillMaxWidth().padding(top = if (first) 8.dp else 2.dp),
        horizontalArrangement = if (own) Arrangement.End else Arrangement.Start,
        verticalAlignment = Alignment.Bottom,
    ) {
        if (!own) {
            if (first) Avatar(message.senderName, 32.dp) else Spacer(Modifier.width(32.dp))
            Spacer(Modifier.width(8.dp))
        }
        Column(Modifier.widthIn(max = 300.dp), horizontalAlignment = if (own) Alignment.End else Alignment.Start) {
            if (first && !own) {
                Text(
                    message.senderName, style = MaterialTheme.typography.labelMedium, fontWeight = FontWeight.SemiBold,
                    color = avatarColour(message.senderName), modifier = Modifier.padding(start = 4.dp, bottom = 2.dp),
                )
            }
            val content: @Composable () -> Unit = {
                Column(Modifier.padding(horizontal = if (emojiOnly) 2.dp else 12.dp, vertical = if (emojiOnly) 0.dp else 8.dp)) {
                    if (message.deleted) {
                        Text(stringResource(R.string.chat_deleted), fontStyle = FontStyle.Italic, color = colors.muted, style = MaterialTheme.typography.bodyMedium)
                    } else {
                        if (message.text.isNotEmpty()) {
                            val linkColor = if (own) colors.text else colors.accentBlue
                            val text = remember(message.text, linkColor) { linkify(message.text, linkColor, onLink) }
                            Text(text, style = if (emojiOnly) MaterialTheme.typography.displaySmall else MaterialTheme.typography.bodyLarge, color = colors.text)
                        }
                        message.attachmentIds.forEach { id -> attachment(id) }
                    }
                    Row(Modifier.align(Alignment.End).padding(top = 2.dp), verticalAlignment = Alignment.CenterVertically) {
                        if (pinned && !message.deleted) {
                            Icon(SxIcons.Pin, stringResource(R.string.chat_pinned), Modifier.size(12.dp), tint = colors.warning)
                            Spacer(Modifier.width(4.dp))
                        }
                        Text(time, fontSize = 11.sp, color = colors.muted)
                    }
                }
            }
            Box(
                Modifier
                    .clip(bubble)
                    .then(if (emojiOnly && !message.deleted) Modifier else Modifier.background(if (own) colors.accentBlueSoft else colors.card))
                    .combinedClickable(enabled = connected && !message.deleted, onClick = {}, onLongClickLabel = actionsLabel, onLongClick = onLong)
                    .semantics(mergeDescendants = true) {},
            ) { content() }
            if (message.reactions.isNotEmpty() && !message.deleted) {
                Row(Modifier.padding(top = 4.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    message.reactions.forEach { r ->
                        Row(
                            Modifier
                                .clip(RoundedCornerShape(12.dp))
                                .background(if (r.mine) colors.accentBlueSoft else colors.cardStrong)
                                .border(1.dp, if (r.mine) colors.accentBlue.copy(alpha = 0.5f) else colors.line, RoundedCornerShape(12.dp))
                                .clickable(enabled = connected, role = androidx.compose.ui.semantics.Role.Button) { onReact(r.emoji, r.mine) }
                                .semantics(mergeDescendants = true) { selected = r.mine; contentDescription = "${r.emoji} ${r.count}" }
                                .padding(horizontal = 8.dp, vertical = 2.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(r.emoji, fontSize = 14.sp)
                            Spacer(Modifier.width(4.dp))
                            Text(r.count.toString(), style = MaterialTheme.typography.labelSmall, color = if (r.mine) colors.accentBlue else colors.muted)
                        }
                    }
                }
            }
        }
    }
}

private fun linkify(text: String, color: androidx.compose.ui.graphics.Color, onLink: (String) -> Unit): AnnotatedString = buildAnnotatedString {
    var at = 0
    for (match in urlPattern.findAll(text)) {
        append(text.substring(at, match.range.first))
        val url = match.value
        withLink(
            LinkAnnotation.Clickable(
                tag = url,
                styles = TextLinkStyles(SpanStyle(color = color, textDecoration = TextDecoration.Underline)),
                linkInteractionListener = { onLink(url) },
            )
        ) { append(url) }
        at = match.range.last + 1
    }
    append(text.substring(at))
}

private fun isEmojiOnly(text: String): Boolean {
    val t = text.trim()
    if (t.isEmpty() || t.length > 24) return false
    var i = 0
    var count = 0
    while (i < t.length) {
        val cp = t.codePointAt(i)
        val ok = Character.getType(cp) == Character.OTHER_SYMBOL.toInt() || cp == 0x200D || cp == 0xFE0F ||
            cp in 0x1F3FB..0x1F3FF || cp in 0x1F1E6..0x1F1FF || Character.isWhitespace(cp)
        if (!ok) return false
        if (Character.getType(cp) == Character.OTHER_SYMBOL.toInt()) count++
        i += Character.charCount(cp)
    }
    return count in 1..6
}

@Composable
private fun PendingRow(pending: PendingMessage, onRetry: () -> Unit, onDrop: () -> Unit) {
    val colors = Sonoryx.colors
    Column(Modifier.fillMaxWidth().padding(top = 4.dp), horizontalAlignment = Alignment.End) {
        Box(
            Modifier.widthIn(max = 300.dp).clip(RoundedCornerShape(18.dp, 18.dp, 6.dp, 18.dp))
                .background(if (pending.error.isEmpty()) colors.accentBlueSoft.copy(alpha = 0.55f) else colors.dangerSoft)
                .padding(horizontal = 12.dp, vertical = 8.dp),
        ) {
            Column {
                if (pending.text.isNotEmpty()) Text(pending.text, color = colors.text.copy(alpha = 0.75f), style = MaterialTheme.typography.bodyLarge)
                if (pending.attachmentIds.isNotEmpty()) Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(SxIcons.Attachment, null, Modifier.size(14.dp), tint = colors.muted)
                    Spacer(Modifier.width(4.dp))
                    Text(stringResource(R.string.chat_files, pending.attachmentIds.size), style = MaterialTheme.typography.labelMedium, color = colors.muted)
                }
            }
        }
        if (pending.error.isEmpty()) {
            Text(stringResource(R.string.chat_sending), fontSize = 11.sp, color = colors.muted, modifier = Modifier.padding(top = 2.dp, end = 4.dp))
        } else {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(pending.error, fontSize = 11.sp, color = colors.dangerText, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                TextButton(onClick = onRetry) { Text(stringResource(R.string.chat_retry)) }
                TextButton(onClick = onDrop) { Text(stringResource(R.string.action_cancel), color = colors.muted) }
            }
        }
    }
}

@Composable
private fun Composer(
    draft: String,
    onDraft: (String) -> Unit,
    enabled: Boolean,
    hasFiles: Boolean,
    filesReady: Boolean,
    canAttach: Boolean,
    bottom: androidx.compose.ui.unit.Dp,
    onPhoto: () -> Unit,
    onFile: () -> Unit,
    onSend: () -> Unit,
) {
    val colors = Sonoryx.colors
    val canSend = enabled && (draft.isNotBlank() || hasFiles) && filesReady && draft.toByteArray().size <= 4000
    var menu by remember { mutableStateOf(false) }
    Row(
        Modifier.fillMaxWidth().padding(start = 8.dp, end = 12.dp, top = 6.dp, bottom = bottom.coerceAtLeast(8.dp)),
        verticalAlignment = Alignment.Bottom,
    ) {
        Box {
            Box(
                Modifier.size(48.dp).clip(CircleShape).clickable(enabled = canAttach, role = androidx.compose.ui.semantics.Role.Button) { menu = true },
                contentAlignment = Alignment.Center,
            ) { Icon(SxIcons.Attachment, stringResource(R.string.chat_attach), Modifier.size(22.dp), tint = if (canAttach) colors.muted else colors.line) }
            DropdownMenu(menu, onDismissRequest = { menu = false }, containerColor = colors.cardStrong) {
                DropdownMenuItem(
                    text = { Text(stringResource(R.string.chat_attach_photo)) },
                    leadingIcon = { Icon(SxIcons.Image, null, Modifier.size(20.dp), tint = colors.muted) },
                    onClick = { menu = false; onPhoto() },
                )
                DropdownMenuItem(
                    text = { Text(stringResource(R.string.chat_attach_file)) },
                    leadingIcon = { Icon(SxIcons.File, null, Modifier.size(20.dp), tint = colors.muted) },
                    onClick = { menu = false; onFile() },
                )
            }
        }
        Spacer(Modifier.width(4.dp))
        TextField(
            value = draft,
            onValueChange = onDraft,
            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
            placeholder = { Text(stringResource(if (enabled) R.string.chat_placeholder else R.string.chat_waiting), color = colors.muted) },
            enabled = enabled,
            maxLines = 5,
            shape = RoundedCornerShape(24.dp),
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            colors = TextFieldDefaults.colors(
                focusedContainerColor = colors.card, unfocusedContainerColor = colors.card, disabledContainerColor = colors.card,
                focusedIndicatorColor = colors.card.copy(alpha = 0f), unfocusedIndicatorColor = colors.card.copy(alpha = 0f),
                disabledIndicatorColor = colors.card.copy(alpha = 0f), cursorColor = colors.accentBlue,
            ),
        )
        Spacer(Modifier.width(8.dp))
        Box(
            Modifier.size(48.dp).clip(CircleShape).background(if (canSend) colors.accentBlue else colors.cardStrong)
                .clickable(enabled = canSend, role = androidx.compose.ui.semantics.Role.Button, onClick = onSend),
            contentAlignment = Alignment.Center,
        ) { Icon(SxIcons.Send, stringResource(R.string.chat_send), Modifier.size(22.dp), tint = if (canSend) colors.onAccent else colors.muted) }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun MessageActions(
    message: ChatMessage,
    own: Boolean,
    pinned: Boolean,
    onDismiss: () -> Unit,
    onReact: (String) -> Unit,
    onPin: () -> Unit,
    onDelete: () -> Unit,
) {
    val colors = Sonoryx.colors
    val clipboard = LocalClipboard.current
    val scope = rememberCoroutineScope()
    var confirmDelete by remember { mutableStateOf(false) }
    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.card) {
        Row(
            Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            REACTION_EMOJI.forEach { emoji ->
                val mine = message.reactions.any { it.emoji == emoji && it.mine }
                Box(
                    Modifier.size(48.dp).clip(CircleShape).background(if (mine) colors.accentBlueSoft else colors.cardStrong)
                        .clickable(role = androidx.compose.ui.semantics.Role.Button) { onReact(emoji); onDismiss() },
                    contentAlignment = Alignment.Center,
                ) { Text(emoji, fontSize = 24.sp) }
            }
        }
        Spacer(Modifier.height(10.dp))
        HorizontalDivider(color = colors.line)
        if (message.text.isNotBlank()) {
            io.uniclog.sonoryx.app.ui.components.ActionRow(SxIcons.Copy, stringResource(R.string.chat_copy), onClick = {
                scope.launch {
                    clipboard.setClipEntry(ClipEntry(ClipData.newPlainText(null, message.text)))
                    onDismiss()
                }
            })
        }
        io.uniclog.sonoryx.app.ui.components.ActionRow(SxIcons.Pin, stringResource(if (pinned) R.string.chat_unpin else R.string.chat_pin), onClick = { onPin(); onDismiss() })
        if (own) io.uniclog.sonoryx.app.ui.components.ActionRow(SxIcons.Trash, stringResource(R.string.chat_delete), tint = colors.dangerText, onClick = { confirmDelete = true })
        Spacer(Modifier.height(24.dp))
    }
    if (confirmDelete) {
        AlertDialog(
            onDismissRequest = { confirmDelete = false },
            containerColor = colors.card,
            title = { Text(stringResource(R.string.chat_delete_confirm)) },
            confirmButton = { TextButton(onClick = { confirmDelete = false; onDelete(); onDismiss() }) { Text(stringResource(R.string.chat_delete), color = colors.dangerText) } },
            dismissButton = { TextButton(onClick = { confirmDelete = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}
