package io.uniclog.sonoryx.app.ui.chat

import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.rememberTransformableState
import androidx.compose.foundation.gestures.transformable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.files.Attachment
import io.uniclog.sonoryx.app.files.FileTask
import io.uniclog.sonoryx.app.files.formatBytes
import io.uniclog.sonoryx.app.ui.components.EmptyState
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import kotlinx.coroutines.launch

/** An attachment inside a message: an image preview, or a file card with download and open. */
@Composable
fun AttachmentView(app: SonoryxApp, id: String, onImage: (Attachment) -> Unit) {
    val colors = Sonoryx.colors
    val scope = rememberCoroutineScope()
    val metadata by app.files.metadata.collectAsStateWithLifecycle()
    val tasks by app.files.tasks.collectAsStateWithLifecycle()
    val attachment = metadata[id]
    val shape = RoundedCornerShape(12.dp)

    if (attachment == null) {
        FileRow(SxIcons.Attachment, stringResource(R.string.chat_attachment), null, shape) {}
        return
    }
    if (attachment.deleted) {
        FileRow(SxIcons.File, attachment.name, stringResource(R.string.file_unavailable), shape) {}
        return
    }
    if (attachment.image) {
        val preview by produceState<ImageBitmap?>(null, id) { value = app.files.preview(id) }
        val image = preview
        if (image != null) {
            val ratio = (image.width.toFloat() / image.height.coerceAtLeast(1)).coerceIn(0.5f, 2.2f)
            Image(
                image, attachment.name,
                Modifier.padding(top = 6.dp).widthIn(max = 260.dp).fillMaxWidth()
                    .heightIn(max = 320.dp).clip(shape)
                    .background(colors.window)
                    .clickable(role = Role.Image) { onImage(attachment) },
                contentScale = if (ratio < 0.8f) ContentScale.Crop else ContentScale.Fit,
            )
            return
        }
    }
    val task = app.files.downloadOf(id, tasks)
    val exported by app.files.exported.collectAsStateWithLifecycle()
    val detail = when {
        task == null -> formatBytes(attachment.size)
        task.active -> stateLabel(task)
        task.state == "done" -> stringResource(if (task.id in exported) R.string.file_saved_downloads else R.string.file_saved)
        task.state == "error" -> task.error.ifBlank { stringResource(R.string.file_state_error) }
        else -> formatBytes(attachment.size)
    }
    FileRow(
        if (attachment.image) SxIcons.Image else SxIcons.File, attachment.name, detail, shape,
        progress = task?.takeIf { it.active }?.progress,
        action = when {
            task?.state == "done" -> SxIcons.ChevronRight
            task?.active == true -> null
            else -> SxIcons.Download
        },
        actionLabel = stringResource(if (task?.state == "done") R.string.file_open else R.string.file_download),
    ) {
        when {
            task?.state == "done" -> if (!app.files.open(task)) scope.launch { bestEffort("Download attachment") { app.files.download(attachment) } }
            task?.active == true -> Unit
            else -> scope.launch { bestEffort("Download attachment") { app.files.download(attachment) } }
        }
    }
}

@Composable
private fun FileRow(
    icon: ImageVector,
    name: String,
    detail: String?,
    shape: RoundedCornerShape,
    progress: Float? = null,
    action: ImageVector? = null,
    actionLabel: String? = null,
    onClick: () -> Unit,
) {
    val colors = Sonoryx.colors
    Column(
        Modifier.padding(top = 6.dp).widthIn(min = 200.dp, max = 280.dp).clip(shape)
            .background(colors.window.copy(alpha = 0.35f)).clickable(onClick = onClick)
            .padding(horizontal = 10.dp, vertical = 8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(36.dp).clip(RoundedCornerShape(10.dp)).background(colors.cardStrong), contentAlignment = Alignment.Center) {
                Icon(icon, null, Modifier.size(20.dp), tint = colors.accentBlue)
            }
            Spacer(Modifier.width(10.dp))
            Column(Modifier.weight(1f)) {
                Text(name, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                if (detail != null) Text(detail, style = MaterialTheme.typography.labelSmall, color = colors.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            if (action != null) {
                Spacer(Modifier.width(6.dp))
                Icon(action, actionLabel, Modifier.size(20.dp), tint = colors.muted)
            } else if (progress != null) {
                Spacer(Modifier.width(6.dp))
                CircularProgressIndicator(Modifier.size(18.dp), color = colors.accentBlue, strokeWidth = 2.dp)
            }
        }
        if (progress != null) {
            LinearProgressIndicator(
                progress = { progress }, Modifier.fillMaxWidth().padding(top = 6.dp).height(3.dp).clip(CircleShape),
                color = colors.accentBlue, trackColor = colors.line,
            )
        }
    }
}

/** Full-screen image with pinch zoom; the full file is checked against its hash. */
@Composable
fun ImageViewer(app: SonoryxApp, attachment: Attachment, onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    val preview by produceState<ImageBitmap?>(null, attachment.id) { value = app.files.preview(attachment.id) }
    val full by produceState<ImageBitmap?>(null, attachment.id) { value = app.files.image(attachment.id) }
    var scale by remember { mutableFloatStateOf(1f) }
    var offsetX by remember { mutableFloatStateOf(0f) }
    var offsetY by remember { mutableFloatStateOf(0f) }
    val transform = rememberTransformableState { _, zoom, pan, _ ->
        scale = (scale * zoom).coerceIn(1f, 6f)
        if (scale == 1f) { offsetX = 0f; offsetY = 0f } else { offsetX += pan.x * scale; offsetY += pan.y * scale }
    }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            val image = full ?: preview
            if (image != null) {
                Image(
                    image, attachment.name,
                    Modifier.fillMaxSize()
                        .pointerInput(Unit) { detectTapGestures(onDoubleTap = { scale = if (scale > 1f) 1f else 2.5f; offsetX = 0f; offsetY = 0f }) }
                        .transformable(transform)
                        .graphicsLayer { scaleX = scale; scaleY = scale; translationX = offsetX; translationY = offsetY },
                    contentScale = ContentScale.Fit,
                )
            }
            if (full == null) {
                CircularProgressIndicator(Modifier.align(Alignment.Center).size(32.dp), color = Color.White, strokeWidth = 2.dp)
            }
            Row(
                Modifier.fillMaxWidth().statusBarsPadding().padding(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                ViewerButton(SxIcons.Close, stringResource(R.string.action_close), onDismiss)
                Text(
                    attachment.name, Modifier.weight(1f).padding(horizontal = 8.dp), color = Color.White,
                    style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                ViewerButton(SxIcons.Download, stringResource(R.string.file_download)) {
                    scope.launch { bestEffort("Download attachment") { app.files.download(attachment) } }
                    onDismiss()
                }
            }
        }
    }
}

@Composable
private fun ViewerButton(icon: ImageVector, label: String, onClick: () -> Unit) {
    Box(
        Modifier.size(44.dp).clip(CircleShape).background(Color.Black.copy(alpha = 0.5f)).clickable(role = Role.Button, onClick = onClick),
        contentAlignment = Alignment.Center,
    ) { Icon(icon, label, Modifier.size(22.dp), tint = Color.White) }
}

/** Files waiting to go with the next message, above the composer. */
@Composable
fun ComposerAttachments(tasks: List<FileTask>, uploading: Int, error: String, onRemove: (FileTask) -> Unit) {
    val colors = Sonoryx.colors
    if (tasks.isEmpty() && uploading == 0 && error.isEmpty()) return
    Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp).padding(top = 6.dp)) {
        Row(Modifier.horizontalScroll(rememberScrollState()), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            tasks.forEach { task ->
                Row(
                    Modifier.clip(RoundedCornerShape(12.dp)).background(colors.card).border(1.dp, colors.line, RoundedCornerShape(12.dp))
                        .padding(start = 10.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (task.state == "ready") Icon(SxIcons.Check, null, Modifier.size(16.dp), tint = colors.accent)
                    else if (task.state == "error") Icon(SxIcons.Info, null, Modifier.size(16.dp), tint = colors.dangerText)
                    else CircularProgressIndicator(progress = { task.progress }, Modifier.size(16.dp), color = colors.accentBlue, strokeWidth = 2.dp, trackColor = colors.line)
                    Spacer(Modifier.width(6.dp))
                    Column {
                        Text(task.name, Modifier.widthIn(max = 150.dp), style = MaterialTheme.typography.labelMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
                        Text(
                            if (task.state == "error") task.error.ifBlank { stringResource(R.string.file_state_error) } else formatBytes(task.size),
                            style = MaterialTheme.typography.labelSmall, color = if (task.state == "error") colors.dangerText else colors.muted, maxLines = 1,
                        )
                    }
                    Box(
                        Modifier.size(32.dp).clip(CircleShape).clickable(role = Role.Button) { onRemove(task) },
                        contentAlignment = Alignment.Center,
                    ) { Icon(SxIcons.Close, stringResource(R.string.transfer_cancel), Modifier.size(16.dp), tint = colors.muted) }
                }
            }
            repeat(uploading) {
                Box(
                    Modifier.size(width = 64.dp, height = 46.dp).clip(RoundedCornerShape(12.dp)).background(colors.card),
                    contentAlignment = Alignment.Center,
                ) { CircularProgressIndicator(Modifier.size(18.dp), color = colors.accentBlue, strokeWidth = 2.dp) }
            }
        }
        if (error.isNotEmpty()) {
            Text(error, Modifier.padding(top = 4.dp), style = MaterialTheme.typography.labelSmall, color = colors.dangerText, maxLines = 2)
        }
    }
}

/** The transfer queue: progress, pause, resume, cancel, open. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TransfersSheet(app: SonoryxApp, onDismiss: () -> Unit) {
    val colors = Sonoryx.colors
    val scope = rememberCoroutineScope()
    val tasks by app.files.tasks.collectAsStateWithLifecycle()
    LaunchedEffect(Unit) { bestEffort("Refresh files") { app.files.refresh() } }
    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.card) {
        Text(
            stringResource(R.string.transfers_title), Modifier.padding(horizontal = 20.dp),
            style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold,
        )
        Spacer(Modifier.height(8.dp))
        if (tasks.isEmpty()) {
            EmptyState(SxIcons.Download, stringResource(R.string.transfers_empty), modifier = Modifier.fillMaxWidth().padding(vertical = 32.dp))
        }
        LazyColumn(Modifier.fillMaxWidth().heightIn(max = 520.dp)) {
            items(tasks.asReversed(), key = { it.id }) { task ->
                TransferRow(
                    task,
                    onAction = { action -> scope.launch { bestEffort("Update file transfer") { app.files.control(task.id, action) } } },
                    onOpen = { app.files.open(task) },
                )
            }
        }
        Spacer(Modifier.navigationBarsPadding().height(16.dp))
    }
}

@Composable
private fun TransferRow(task: FileTask, onAction: (String) -> Unit, onOpen: () -> Unit) {
    val colors = Sonoryx.colors
    Row(
        Modifier.fillMaxWidth()
            .clickable(enabled = task.state == "done" && !task.upload, onClick = onOpen)
            .padding(horizontal = 20.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(if (task.upload) SxIcons.Send else SxIcons.Download, null, Modifier.size(20.dp), tint = colors.muted)
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(task.name, style = MaterialTheme.typography.bodyMedium, maxLines = 1, overflow = TextOverflow.MiddleEllipsis)
            Text(
                "${stateLabel(task)} · ${formatBytes(task.size)}",
                style = MaterialTheme.typography.labelSmall,
                color = if (task.state == "error") colors.dangerText else colors.muted, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            if (task.active) {
                LinearProgressIndicator(
                    progress = { task.progress }, Modifier.fillMaxWidth().padding(top = 4.dp).height(3.dp).clip(CircleShape),
                    color = colors.accentBlue, trackColor = colors.line,
                )
            }
        }
        Spacer(Modifier.width(8.dp))
        when (task.state) {
            "running", "queued", "verifying" -> {
                SmallAction(SxIcons.Pause, stringResource(R.string.transfer_pause)) { onAction("pause") }
                SmallAction(SxIcons.Close, stringResource(R.string.transfer_cancel)) { onAction("cancel") }
            }
            "paused", "error" -> {
                SmallAction(SxIcons.Play, stringResource(R.string.transfer_resume)) { onAction("resume") }
                SmallAction(SxIcons.Close, stringResource(R.string.transfer_cancel)) { onAction("cancel") }
            }
            "done", "cancelled" -> SmallAction(SxIcons.Trash, stringResource(R.string.transfer_remove)) { onAction("remove") }
            "ready" -> SmallAction(SxIcons.Close, stringResource(R.string.transfer_cancel)) { onAction("cancel") }
        }
    }
}

@Composable
private fun SmallAction(icon: ImageVector, label: String, onClick: () -> Unit) {
    Box(Modifier.size(40.dp).clip(CircleShape).clickable(role = Role.Button, onClick = onClick), contentAlignment = Alignment.Center) {
        Icon(icon, label, Modifier.size(20.dp), tint = Sonoryx.colors.muted)
    }
}

@Composable
private fun stateLabel(task: FileTask): String = when (task.state) {
    "queued" -> stringResource(R.string.file_state_queued)
    "running" -> stringResource(R.string.file_state_running, (task.progress * 100).toInt())
    "paused" -> stringResource(R.string.file_state_paused)
    "verifying" -> stringResource(R.string.file_state_verifying)
    "ready" -> stringResource(R.string.file_state_ready)
    "done" -> stringResource(R.string.file_state_done)
    "cancelled" -> stringResource(R.string.file_state_cancelled)
    else -> task.error.ifBlank { stringResource(R.string.file_state_error) }
}
