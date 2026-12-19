package io.uniclog.sonoryx.app.ui.workspace

import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.CountBadge
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.AudioOutput
import io.uniclog.sonoryx.app.voice.OutputKind
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import kotlinx.coroutines.delay

/** Page title block: a small line with a status dot, the title, an optional line under it, round actions. */
@Composable
fun PageHeader(
    eyebrow: String,
    title: String,
    subtitle: String? = null,
    online: Boolean = true,
    horizontal: androidx.compose.ui.unit.Dp = 16.dp,
    actions: @Composable RowScope.() -> Unit = {},
) {
    val colors = Sonoryx.colors
    Row(Modifier.fillMaxWidth().padding(start = horizontal, end = horizontal, top = 12.dp, bottom = 10.dp), verticalAlignment = Alignment.Top) {
        Column(Modifier.weight(1f)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Box(Modifier.size(7.dp).clip(CircleShape).background(if (online) colors.accent else colors.warning))
                Spacer(Modifier.width(6.dp))
                Text(eyebrow, style = MaterialTheme.typography.labelMedium, color = colors.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Text(title, style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (subtitle != null) Text(subtitle, style = MaterialTheme.typography.bodySmall, color = colors.muted, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), content = actions)
    }
}

/** 44 dp square icon button of the page headers. */
@Composable
fun HeaderButton(icon: ImageVector, label: String, tint: Color = Sonoryx.colors.muted, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    Box(
        Modifier.size(44.dp).clip(RoundedCornerShape(14.dp)).background(colors.card)
            .border(1.dp, colors.line, RoundedCornerShape(14.dp))
            .clickable(role = Role.Button, onClick = onClick)
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) { Icon(icon, null, Modifier.size(20.dp), tint = tint) }
}

/** Settings button for page headers. */
@Composable
fun SettingsButton(controller: WorkspaceController) =
    HeaderButton(SxIcons.Settings, stringResource(R.string.header_settings)) { controller.settingsOpen = true }

/** The call strip: channel and ping, microphone, sound, output, leave. */
@Composable
fun CallBar(controller: WorkspaceController, state: State) {
    val colors = Sonoryx.colors
    val room = state.room ?: return
    val output by controller.voice.output.selected.collectAsStateWithLifecycle()
    var ping by remember { mutableStateOf<Int?>(null) }
    LaunchedEffect(Unit) {
        while (true) {
            val s = controller.voice.stats()
            ping = if (s.pingAvailable) s.pingMs.toInt() else null
            delay(2000)
        }
    }
    val micOff = state.audio.muted || !state.audio.captureAvailable
    Surface(
        Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(20.dp),
        color = colors.cardStrong,
        border = BorderStroke(1.dp, colors.line),
    ) {
        Row(Modifier.padding(start = 14.dp, end = 8.dp, top = 8.dp, bottom = 8.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).clickable(onClickLabel = stringResource(R.string.stats_title)) { controller.statsOpen = true }) {
                Text(room.name, style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    val ok = state.status == Status.CONNECTED
                    Box(Modifier.size(7.dp).clip(CircleShape).background(if (ok) colors.accent else colors.warning))
                    Spacer(Modifier.width(6.dp))
                    Text(
                        if (!ok) stringResource(R.string.status_connecting) else ping?.let { stringResource(R.string.unit_ms, it) } ?: "—",
                        style = MaterialTheme.typography.labelMedium, color = colors.muted, maxLines = 1,
                    )
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                CallButton(
                    if (micOff) SxIcons.MicOff else SxIcons.Mic, stringResource(R.string.voice_mic), on = micOff,
                    enabled = state.audio.captureAvailable,
                ) { controller.run { controller.voice.setMuted(!state.audio.muted) } }
                CallButton(
                    if (state.audio.deafened) SxIcons.HeadphonesOff else SxIcons.Headphones, stringResource(R.string.voice_sound),
                    on = state.audio.deafened,
                ) { controller.run { controller.voice.setDeafened(!state.audio.deafened) } }
                CallButton(outputIcon(output), stringResource(R.string.output_change, stringResource(outputTitle(output))), on = false) {
                    controller.outputOpen = true
                }
                CallButton(SxIcons.Hangup, stringResource(R.string.voice_leave), on = true, wide = true) {
                    controller.run { controller.voice.disconnect() }
                }
            }
        }
    }
}

@Composable
private fun CallButton(icon: ImageVector, label: String, on: Boolean, enabled: Boolean = true, wide: Boolean = false, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val bg by animateColorAsState(if (on) colors.danger else colors.line, label = "call")
    val tint by animateColorAsState(if (on) colors.onAccent else colors.text, label = "callTint")
    Box(
        Modifier.size(width = if (wide) 54.dp else 46.dp, height = 46.dp).clip(RoundedCornerShape(14.dp)).background(bg)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) { Icon(icon, null, Modifier.size(22.dp), tint = if (enabled) tint else tint.copy(alpha = 0.4f)) }
}

/** Three tabs: channels, voice, chat. */
@Composable
fun TabBar(page: Page, unread: Int, onPick: (Page) -> Unit) {
    val colors = Sonoryx.colors
    Surface(
        Modifier.fillMaxWidth(),
        shape = RoundedCornerShape(20.dp),
        color = colors.card,
        border = BorderStroke(1.dp, colors.line),
    ) {
        Row(Modifier.padding(4.dp), horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            TabItem(SxIcons.Channels, stringResource(R.string.tab_channels), page == Page.CHANNELS, 0) { onPick(Page.CHANNELS) }
            TabItem(SxIcons.Voice, stringResource(R.string.tab_voice), page == Page.STAGE, 0) { onPick(Page.STAGE) }
            TabItem(SxIcons.Chat, stringResource(R.string.tab_chat), page == Page.CHAT, unread) { onPick(Page.CHAT) }
        }
    }
}

@Composable
private fun RowScope.TabItem(icon: ImageVector, label: String, selected: Boolean, badge: Int, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val bg by animateColorAsState(if (selected) colors.accentBlueSoft else colors.card.copy(alpha = 0f), label = "tab")
    val tint by animateColorAsState(if (selected) colors.accentBlue else colors.muted, label = "tabTint")
    Column(
        Modifier.weight(1f).height(50.dp).clip(RoundedCornerShape(16.dp)).background(bg)
            .clickable(role = Role.Tab, onClick = onClick),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Box {
            Icon(icon, null, Modifier.size(20.dp), tint = tint)
            if (badge > 0) CountBadge(badge, Modifier.align(Alignment.TopEnd).offset(x = 12.dp, y = (-6).dp))
        }
        Spacer(Modifier.height(2.dp))
        Text(label, style = MaterialTheme.typography.labelSmall, color = tint, fontWeight = FontWeight.SemiBold, maxLines = 1)
    }
}

fun outputIcon(kind: OutputKind): ImageVector = when (kind) {
    OutputKind.SPEAKER -> SxIcons.Sound
    OutputKind.EARPIECE -> SxIcons.Earpiece
    OutputKind.BLUETOOTH -> SxIcons.Bluetooth
    OutputKind.WIRED -> SxIcons.Headphones
}

fun outputTitle(kind: OutputKind): Int = when (kind) {
    OutputKind.SPEAKER -> R.string.output_speaker
    OutputKind.EARPIECE -> R.string.output_earpiece
    OutputKind.BLUETOOTH -> R.string.output_bluetooth
    OutputKind.WIRED -> R.string.output_wired
}

/** "Sound output": loudspeaker, earpiece, Bluetooth, wired. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun OutputSheet(controller: WorkspaceController, onDismiss: () -> Unit) {
    val colors = Sonoryx.colors
    val router = controller.voice.output
    val outputs by router.outputs.collectAsStateWithLifecycle()
    val selected by router.selected.collectAsStateWithLifecycle()
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true), containerColor = colors.card) {
        Column(Modifier.padding(start = 16.dp, end = 16.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(stringResource(R.string.output_title), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold, modifier = Modifier.padding(horizontal = 4.dp))
            Text(stringResource(R.string.output_hint), style = MaterialTheme.typography.bodySmall, color = colors.muted, modifier = Modifier.padding(start = 4.dp, end = 4.dp, bottom = 8.dp))
            outputs.forEach { o -> OutputRow(o, o.kind == selected) { router.select(o.kind) } }
            Box(
                Modifier.padding(top = 10.dp).fillMaxWidth().height(52.dp).clip(RoundedCornerShape(16.dp)).background(colors.accentBlue)
                    .clickable(role = Role.Button, onClick = onDismiss),
                contentAlignment = Alignment.Center,
            ) { Text(stringResource(R.string.output_done), color = colors.onAccent, fontWeight = FontWeight.Bold) }
        }
    }
}

@Composable
private fun OutputRow(o: AudioOutput, selected: Boolean, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val hint = when {
        !o.available -> stringResource(R.string.output_absent)
        o.kind == OutputKind.SPEAKER -> stringResource(R.string.output_speaker_hint)
        o.kind == OutputKind.EARPIECE -> stringResource(R.string.output_earpiece_hint)
        o.name.isNotBlank() -> "${o.name} · ${stringResource(R.string.output_connected)}"
        else -> stringResource(R.string.output_connected)
    }
    Row(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp))
            .background(if (selected) colors.accentBlueSoft else colors.window.copy(alpha = 0.4f))
            .border(1.dp, if (selected) colors.accentBlue else colors.line, RoundedCornerShape(16.dp))
            .clickable(enabled = o.available, role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val alpha = if (o.available) 1f else 0.45f
        Box(Modifier.size(42.dp).clip(RoundedCornerShape(13.dp)).background(colors.line), contentAlignment = Alignment.Center) {
            Icon(outputIcon(o.kind), null, Modifier.size(22.dp), tint = (if (selected) colors.accentBlue else colors.text).copy(alpha = alpha))
        }
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(stringResource(outputTitle(o.kind)), style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.SemiBold, color = colors.text.copy(alpha = alpha))
            Text(hint, style = MaterialTheme.typography.bodySmall, color = colors.muted.copy(alpha = alpha), maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        Box(
            Modifier.size(24.dp).border(2.dp, if (selected) colors.accentBlue else colors.muted.copy(alpha = 0.6f), CircleShape),
            contentAlignment = Alignment.Center,
        ) { if (selected) Box(Modifier.size(12.dp).clip(CircleShape).background(colors.accentBlue)) }
    }
}
