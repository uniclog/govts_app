package io.uniclog.sonoryx.app.ui.workspace

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.material3.SliderState
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.ActionRow
import io.uniclog.sonoryx.app.ui.components.rememberFullSheetState
import io.uniclog.sonoryx.app.ui.components.Avatar
import io.uniclog.sonoryx.app.ui.components.SectionLabel
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.Participant
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Stats
import io.uniclog.sonoryx.app.voice.tree
import kotlinx.coroutines.delay
import kotlin.math.roundToInt
import kotlin.math.sqrt

/** Participant menu as a bottom sheet: volume, message, wake, moderation. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun ParticipantSheet(controller: WorkspaceController, state: State, p: Participant, onDismiss: () -> Unit) {
    val colors = Sonoryx.colors
    val sheet = rememberFullSheetState()
    var moving by remember { mutableStateOf(false) }
    var confirmBan by remember { mutableStateOf(false) }
    // The slider works in square-root units like the web menu: 0…3 is 0…900 %.
    val slider = remember(p.sessionId) {
        SliderState(sqrt(p.volume.coerceIn(0f, 9f)), trackRange = 0f..3f)
    }
    val canMessage = p.userId != "0" && p.userId != state.userId

    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = sheet, containerColor = colors.card) {
        Column(Modifier.verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Row(Modifier.padding(horizontal = 20.dp), verticalAlignment = Alignment.CenterVertically) {
                Avatar(p.name, 56.dp, speaking = p.audible, dimmed = p.away)
                Spacer(Modifier.width(14.dp))
                Column(Modifier.weight(1f)) {
                    Text(p.name, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                    Text(
                        listOfNotNull(
                            when {
                                p.away -> stringResource(R.string.people_away)
                                p.audible -> stringResource(R.string.people_speaking)
                                else -> stringResource(R.string.people_in_voice)
                            },
                            stringResource(R.string.people_mic_off).takeIf { p.muted },
                            stringResource(R.string.people_sound_off).takeIf { p.deafened },
                            state.channels.firstOrNull { it.id == p.channelId }?.name,
                        ).joinToString(" · "),
                        style = MaterialTheme.typography.bodySmall, color = colors.muted,
                    )
                }
            }

            Spacer(Modifier.height(18.dp))
            Column(Modifier.padding(horizontal = 20.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Icon(if (slider.value == 0f) SxIcons.SoundOff else SxIcons.Sound, null, Modifier.size(20.dp), tint = colors.muted)
                    Spacer(Modifier.width(10.dp))
                    Text(stringResource(R.string.people_volume), Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
                    Text("${(slider.value * 100).roundToInt()} %", style = MaterialTheme.typography.labelLarge, color = colors.accentBlue)
                }
                Slider(
                    state = slider,
                    onValueChange = { slider.value = it },
                    onValueChangeFinished = { controller.run { controller.voice.setParticipantVolume(p.sessionId, slider.value * slider.value) } },
                    colors = SliderDefaults.colors(thumbColor = colors.accentBlue, activeTrackColor = colors.accentBlue, inactiveTrackColor = colors.cardStrong),
                )
            }
            HorizontalDivider(color = colors.line, modifier = Modifier.padding(vertical = 4.dp))

            if (canMessage) ActionRow(SxIcons.Chat, stringResource(R.string.people_message), onClick = { onDismiss(); controller.message(p) })
            ActionRow(SxIcons.Voice, stringResource(R.string.people_wake), onClick = { onDismiss(); controller.wake(p) })
            ActionRow(
                if (slider.value == 0f) SxIcons.Sound else SxIcons.SoundOff,
                stringResource(if (slider.value == 0f) R.string.people_unmute else R.string.people_mute),
                onClick = {
                    slider.value = if (slider.value == 0f) 1f else 0f
                    controller.run { controller.voice.setParticipantVolume(p.sessionId, slider.value * slider.value) }
                },
            )
            if (state.canMove) ActionRow(SxIcons.Channels, stringResource(R.string.people_move), onClick = { moving = !moving }, trailing = {
                Icon(SxIcons.ChevronDown, null, Modifier.size(18.dp), tint = colors.muted)
            })
            if (moving) {
                Column(Modifier.padding(start = 36.dp)) {
                    state.channels.tree().filter { it.channel.id != p.channelId }.forEach { node ->
                        ActionRow(
                            null, node.channel.name,
                            onClick = { controller.run { controller.voice.move(p.sessionId, node.channel.id) }; onDismiss() },
                            padding = androidx.compose.foundation.layout.PaddingValues(start = (16 + 16 * node.depth).dp, end = 16.dp, top = 10.dp, bottom = 10.dp),
                        )
                    }
                }
            }
            if (state.canKick || state.canBan) HorizontalDivider(color = colors.line, modifier = Modifier.padding(vertical = 4.dp))
            if (state.canKick) ActionRow(SxIcons.Disconnect, stringResource(R.string.people_kick), tint = colors.dangerText, onClick = {
                controller.run { controller.voice.kick(p.sessionId) }; onDismiss()
            })
            if (state.canBan) ActionRow(SxIcons.Shield, stringResource(R.string.people_ban), tint = colors.dangerText, onClick = { confirmBan = true })
        }
    }

    if (confirmBan) {
        AlertDialog(
            onDismissRequest = { confirmBan = false },
            containerColor = colors.card,
            title = { Text(stringResource(R.string.people_ban_confirm, p.name)) },
            confirmButton = {
                TextButton(onClick = { confirmBan = false; controller.run { controller.voice.ban(p.sessionId) }; onDismiss() }) {
                    Text(stringResource(R.string.people_ban), color = colors.dangerText)
                }
            },
            dismissButton = { TextButton(onClick = { confirmBan = false }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

/** Connection statistics, refreshed every second (ConnectionStatsPopup). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun StatsSheet(controller: WorkspaceController, onDismiss: () -> Unit) {
    val colors = Sonoryx.colors
    var stats by remember { mutableStateOf(Stats()) }
    LaunchedEffect(Unit) { while (true) { stats = controller.voice.stats(); delay(1000) } }
    val state by controller.voice.state.collectAsStateWithLifecycle()

    ModalBottomSheet(onDismissRequest = onDismiss, containerColor = colors.card) {
        Column(Modifier.padding(horizontal = 20.dp).padding(bottom = 28.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(stringResource(R.string.stats_title), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
            Spacer(Modifier.height(8.dp))
            SectionLabel(stringResource(R.string.stats_network))
            StatRow(stringResource(R.string.stats_ping), if (stats.pingAvailable) "%.0f ms".format(stats.pingMs) else "—")
            StatRow(stringResource(R.string.stats_jitter), if (stats.pingVariationAvailable) "%.1f ms".format(stats.pingVariationMs) else "—")
            StatRow(stringResource(R.string.stats_loss_in), if (stats.incomingKnown) "%.1f %%".format(stats.incomingLoss * 100) else "—")
            StatRow(stringResource(R.string.stats_loss_out), if (stats.outgoingKnown) "%.1f %%".format(stats.outgoingLoss * 100) else "—")
            Spacer(Modifier.height(8.dp))
            SectionLabel(stringResource(R.string.stats_versions))
            StatRow(stringResource(R.string.connection_server), state.server?.version?.ifEmpty { "—" } ?: "—")
            StatRow(stringResource(R.string.stats_client), controller.voice.version)
            StatRow(
                stringResource(R.string.settings_noise),
                stringResource(if (controller.voice.noiseSuppressionAvailable) R.string.stats_rnnoise_on else R.string.stats_rnnoise_off),
            )
        }
    }
}

@Composable
private fun StatRow(label: String, value: String) {
    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp)) {
        Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = Sonoryx.colors.muted)
        Text(value, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
    }
}

/** Own tile: away / back and the connection statistics. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun SelfSheet(controller: WorkspaceController, state: State, onDismiss: () -> Unit) {
    val colors = Sonoryx.colors
    val self = state.self ?: return onDismiss()
    ModalBottomSheet(onDismissRequest = onDismiss, sheetState = rememberFullSheetState(), containerColor = colors.card) {
        Column(Modifier.padding(bottom = 24.dp)) {
            Row(Modifier.padding(horizontal = 20.dp), verticalAlignment = Alignment.CenterVertically) {
                Avatar(self.name, 56.dp, speaking = self.audible, dimmed = self.away)
                Spacer(Modifier.width(14.dp))
                Column(Modifier.weight(1f)) {
                    Text(self.name, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold)
                    Text(stringResource(R.string.people_you_short), style = MaterialTheme.typography.bodySmall, color = colors.muted)
                }
            }
            Spacer(Modifier.height(12.dp))
            ActionRow(
                SxIcons.Moon, stringResource(if (self.away) R.string.voice_here else R.string.voice_away),
                tint = if (self.away) colors.warning else colors.text,
                onClick = { controller.run { controller.voice.setAway(!self.away) }; onDismiss() },
            )
            ActionRow(SxIcons.Signal, stringResource(R.string.stats_title), onClick = { onDismiss(); controller.statsOpen = true })
        }
    }
}
