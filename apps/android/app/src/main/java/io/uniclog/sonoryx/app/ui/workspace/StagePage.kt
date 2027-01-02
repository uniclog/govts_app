package io.uniclog.sonoryx.app.ui.workspace

import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.grid.GridCells
import androidx.compose.foundation.lazy.grid.GridItemSpan
import androidx.compose.foundation.lazy.grid.LazyVerticalGrid
import androidx.compose.foundation.lazy.grid.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.Avatar
import io.uniclog.sonoryx.app.ui.components.EmptyState
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.Participant
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status

/** The voice page of the current channel: header, who speaks, a dense grid of people. */
@Composable
fun StagePage(controller: WorkspaceController, state: State, inset: PaddingValues) {
    val room = state.room
    val colors = Sonoryx.colors
    val serverName = state.server?.name?.ifEmpty { null } ?: stringResource(R.string.connection_server)
    if (room == null) {
        Column(Modifier.fillMaxSize()) {
            PageHeader(serverName, stringResource(R.string.tab_voice), online = state.status == Status.CONNECTED) { SettingsButton(controller) }
            Column(Modifier.fillMaxSize().padding(24.dp), verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
                EmptyState(SxIcons.Channels, stringResource(R.string.stage_pick), hint = stringResource(R.string.stage_pick_hint))
                Button(
                    onClick = { controller.go(Page.CHANNELS) },
                    colors = ButtonDefaults.buttonColors(containerColor = colors.accentBlue, contentColor = colors.onAccent),
                    shape = RoundedCornerShape(14.dp),
                ) { Text(stringResource(R.string.tab_channels)) }
            }
        }
        return
    }
    val ui by controller.app.settings.ui.collectAsStateWithLifecycle()
    val screenUi by controller.app.screen.ui.collectAsStateWithLifecycle()
    val members = state.members.sortedWith(compareBy<Participant> { it.sessionId != state.sessionId }.thenBy { it.name.lowercase() })
    val speaking = members.filter { it.audible }
    val muted = room.id in ui.mutedChannels
    val kbps = if (room.audio.bitrate > 0) " · Opus ${room.audio.bitrate / 1000} ${stringResource(R.string.unit_kbps)}" else ""

    LazyVerticalGrid(
        columns = GridCells.Adaptive(minSize = 100.dp),
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = inset.calculateBottomPadding()),
        horizontalArrangement = Arrangement.spacedBy(10.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        item(span = { GridItemSpan(maxLineSpan) }, key = "header") {
            Column {
                PageHeader(
                    serverName, room.name,
                    subtitle = stringResource(R.string.stage_people, members.size) + kbps,
                    online = state.status == Status.CONNECTED, horizontal = 0.dp,
                ) {
                    HeaderButton(
                        if (muted) SxIcons.BellOff else SxIcons.Bell,
                        stringResource(if (muted) R.string.channel_unmute else R.string.channel_mute),
                        tint = if (muted) colors.warning else colors.muted,
                    ) { controller.app.settings.setChannelMuted(room.id, !muted) }
                    val sharing = screenUi.sharing != null || screenUi.starting
                    HeaderButton(
                        SxIcons.Screen, stringResource(if (sharing) R.string.screen_stop else R.string.screen_share),
                        tint = if (sharing) colors.accentBlue else colors.muted,
                    ) { controller.shareScreen() }
                    SettingsButton(controller)
                }
            }
        }
        item(span = { GridItemSpan(maxLineSpan) }, key = "screens") { io.uniclog.sonoryx.app.ui.screen.ScreenCards(controller.app, state) }
        item(span = { GridItemSpan(maxLineSpan) }, key = "speaking") {
            val bg by animateColorAsState(if (speaking.isNotEmpty()) colors.accentSoft else colors.card, label = "speaking")
            Row(
                Modifier.fillMaxWidth().clip(RoundedCornerShape(14.dp)).background(bg).padding(horizontal = 14.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(SxIcons.Voice, null, Modifier.size(18.dp), tint = if (speaking.isNotEmpty()) colors.accent else colors.muted)
                Spacer(Modifier.width(10.dp))
                // Plain text: the speaker set changes many times a second, and an
                // animated swap kept restarting and showed a stale line.
                val names = speaking.map { it.name }
                Text(
                    if (names.isEmpty()) stringResource(R.string.stage_quiet) else stringResource(R.string.stage_speaking, names.joinToString(", ")),
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (names.isEmpty()) colors.muted else colors.text,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (members.isEmpty()) {
            item(span = { GridItemSpan(maxLineSpan) }, key = "empty") { EmptyState(SxIcons.Users, stringResource(R.string.stage_empty)) }
        }
        items(members, key = { it.sessionId }) { p ->
            val self = p.sessionId == state.sessionId
            PersonTile(p, self) { if (self) controller.selfOpen = true else controller.selected = p }
        }
        if (members.size > 1) {
            item(span = { GridItemSpan(maxLineSpan) }, key = "hint") {
                Text(
                    stringResource(R.string.stage_hint), Modifier.fillMaxWidth().padding(top = 2.dp),
                    style = MaterialTheme.typography.labelMedium, color = colors.muted, textAlign = TextAlign.Center,
                )
            }
        }
    }
}

@Composable
private fun PersonTile(p: Participant, self: Boolean, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val border by animateColorAsState(if (p.audible) colors.accent.copy(alpha = 0.55f) else colors.line, label = "border")
    val bg by animateColorAsState(if (p.audible) colors.accentSoft else colors.card, label = "bg")
    val (status, statusColor) = when {
        self -> stringResource(R.string.status_you) to colors.accentBlue
        p.audible -> stringResource(R.string.status_speaking) to colors.accent
        p.away -> stringResource(R.string.status_away) to colors.warning
        p.deafened -> stringResource(R.string.status_sound_off) to colors.dangerText
        p.muted -> stringResource(R.string.status_mic_off) to colors.dangerText
        else -> stringResource(R.string.status_idle) to colors.muted
    }
    Column(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(18.dp)).background(bg)
            .border(1.dp, border, RoundedCornerShape(18.dp))
            .clickable(role = Role.Button, onClickLabel = p.name, onClick = onClick)
            .padding(start = 6.dp, end = 6.dp, top = 12.dp, bottom = 10.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Avatar(
            p.name, 62.dp, speaking = p.audible, dimmed = p.away,
            badge = when {
                p.deafened -> SxIcons.HeadphonesOff
                p.muted -> SxIcons.MicOff
                else -> null
            },
        )
        Spacer(Modifier.height(6.dp))
        Text(
            p.name, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.SemiBold,
            maxLines = 1, overflow = TextOverflow.Ellipsis, textAlign = TextAlign.Center,
            color = if (p.away) colors.muted else colors.text,
        )
        Text(status, style = MaterialTheme.typography.labelSmall, fontWeight = FontWeight.SemiBold, color = statusColor, maxLines = 1)
    }
}
