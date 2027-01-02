package io.uniclog.sonoryx.app.ui.settings

import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderDefaults
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.material3.SliderState
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.data.ThemeName
import io.uniclog.sonoryx.app.ui.components.SectionLabel
import io.uniclog.sonoryx.app.ui.components.SxCard
import io.uniclog.sonoryx.app.ui.theme.Palettes
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.State
import kotlinx.coroutines.launch
import kotlin.math.roundToInt

/** Settings page of the phone layout: interface, microphone, sounds, notifications, about. */
@Composable
fun SettingsPage(app: SonoryxApp, state: State, inset: PaddingValues) {
    val scope = rememberCoroutineScope()
    val voice = app.voice
    val ui by app.settings.ui.collectAsStateWithLifecycle()
    val audio = state.audio
    fun act(block: suspend () -> Unit) { scope.launch { bestEffort("Apply settings") { block() } } }

    LazyColumn(
        contentPadding = PaddingValues(start = 14.dp, end = 14.dp, top = 12.dp, bottom = inset.calculateBottomPadding()),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        item {
            Text(stringResource(R.string.settings_title), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold, modifier = Modifier.padding(horizontal = 4.dp, vertical = 4.dp))
        }

        item {
            SectionLabel(stringResource(R.string.settings_interface))
            SxCard(Modifier.fillMaxWidth()) {
                Column(Modifier.padding(vertical = 14.dp)) {
                    Text(stringResource(R.string.settings_theme), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(horizontal = 16.dp))
                    Spacer(Modifier.height(10.dp))
                    LazyRow(contentPadding = PaddingValues(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        items(ThemeName.entries) { theme -> ThemeSwatch(theme, theme == ui.theme) { app.settings.setTheme(theme) } }
                    }
                    Spacer(Modifier.height(16.dp))
                    Text(stringResource(R.string.settings_text_size), style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(horizontal = 16.dp))
                    Spacer(Modifier.height(10.dp))
                    Row(Modifier.padding(horizontal = 16.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        (14..18).forEach { size ->
                            Choice("$size", size == ui.textSize, Modifier.weight(1f), fontSize = (size - 2).sp) { app.settings.setTextSize(size) }
                        }
                    }
                }
            }
        }

        item {
            SectionLabel(stringResource(R.string.settings_microphone))
            SxCard(Modifier.fillMaxWidth()) {
                SliderRow(stringResource(R.string.settings_gain), audio.microphoneGain, 0f..2f, { "${(it * 100).roundToInt()} %" }) { act { voice.setMicrophoneGain(it) } }
                Divider()
                SwitchRow(
                    SxIcons.Sound, stringResource(R.string.settings_noise),
                    if (voice.noiseSuppressionAvailable) stringResource(R.string.settings_noise_hint) else stringResource(R.string.settings_noise_missing),
                    audio.noiseSuppression && voice.noiseSuppressionAvailable, enabled = voice.noiseSuppressionAvailable,
                ) { act { voice.setNoiseSuppression(it) } }
                if (audio.noiseSuppression && voice.noiseSuppressionAvailable) {
                    SliderRow(stringResource(R.string.settings_noise_strength), audio.noiseStrength, 0f..1f, { "${(it * 100).roundToInt()} %" }) { act { voice.setNoiseStrength(it) } }
                }
                Divider()
                SwitchRow(SxIcons.Voice, stringResource(R.string.settings_vad), stringResource(R.string.settings_vad_hint), audio.vadEnabled) { act { voice.setVadEnabled(it) } }
                if (audio.vadEnabled) {
                    Row(Modifier.padding(horizontal = 16.dp, vertical = 6.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        listOf("level" to R.string.settings_vad_level, "vad" to R.string.settings_vad_speech, "hybrid" to R.string.settings_vad_hybrid).forEach { (mode, label) ->
                            Choice(stringResource(label), audio.vadMode == mode, Modifier.weight(1f)) { act { voice.setVadMode(mode) } }
                        }
                    }
                    SliderRow(stringResource(R.string.settings_vad_sensitivity), audio.vadSensitivity, 0f..1f, { "${(it * 100).roundToInt()} %" }) { act { voice.setVadSensitivity(it) } }
                }
            }
        }

        item {
            SectionLabel(stringResource(R.string.settings_away))
            SxCard(Modifier.fillMaxWidth()) {
                SwitchRow(SxIcons.MicOff, stringResource(R.string.settings_mute_on_away), null, audio.muteOnAway) { act { voice.setMuteOnAway(it) } }
                Divider()
                SwitchRow(SxIcons.HeadphonesOff, stringResource(R.string.settings_deafen_on_away), null, audio.deafenOnAway) { act { voice.setDeafenOnAway(it) } }
            }
        }

        item {
            SectionLabel(stringResource(R.string.settings_sounds))
            SxCard(Modifier.fillMaxWidth()) {
                SliderRow(stringResource(R.string.settings_sound_volume), audio.soundVolume, 0f..1f, { "${(it * 100).roundToInt()} %" }) { act { voice.setSoundVolume(it) } }
                Text(stringResource(R.string.settings_sound_pack), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.padding(horizontal = 16.dp))
                LazyRow(contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    items(listOf("short" to R.string.pack_short, "soft" to R.string.pack_soft, "low" to R.string.pack_low, "double" to R.string.pack_double, "signal" to R.string.pack_signal)) { (id, label) ->
                        Choice(stringResource(label), audio.soundPack == id, Modifier) { act { voice.setSoundPack(id) } }
                    }
                }
            }
        }

        item {
            SectionLabel(stringResource(R.string.settings_notifications))
            SxCard(Modifier.fillMaxWidth()) {
                SwitchRow(SxIcons.Bell, stringResource(R.string.settings_member_notifications), stringResource(R.string.settings_member_notifications_hint), ui.memberNotifications) {
                    app.settings.setMemberNotifications(it)
                }
            }
        }

        item {
            Text(
                stringResource(R.string.login_version, voice.version) + " · RNNoise " + stringResource(if (voice.noiseSuppressionAvailable) R.string.stats_rnnoise_on else R.string.stats_rnnoise_off),
                style = MaterialTheme.typography.labelSmall, color = Sonoryx.colors.muted,
                modifier = Modifier.fillMaxWidth().padding(8.dp),
            )
        }
    }
}

@Composable
private fun Divider() = HorizontalDivider(color = Sonoryx.colors.line, modifier = Modifier.padding(horizontal = 16.dp))

@Composable
private fun ThemeSwatch(theme: ThemeName, selected: Boolean, onClick: () -> Unit) {
    val p = Palettes.getValue(theme)
    val colors = Sonoryx.colors
    val border by animateColorAsState(if (selected) colors.accentBlue else colors.line, label = "swatch")
    Column(horizontalAlignment = Alignment.CenterHorizontally) {
        Box(
            Modifier.size(width = 76.dp, height = 58.dp).clip(RoundedCornerShape(14.dp))
                .border(if (selected) 2.dp else 1.dp, border, RoundedCornerShape(14.dp))
                .background(p.window).clickable(role = Role.RadioButton, onClick = onClick).padding(8.dp),
        ) {
            Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(p.card).padding(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Box(Modifier.fillMaxWidth(0.7f).height(4.dp).clip(CircleShape).background(p.text.copy(alpha = 0.8f)))
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Box(Modifier.size(10.dp).clip(CircleShape).background(p.accent))
                    Box(Modifier.size(10.dp).clip(CircleShape).background(p.accentBlue))
                }
            }
            if (selected) {
                Box(Modifier.align(Alignment.BottomEnd).size(16.dp).clip(CircleShape).background(colors.accentBlue), contentAlignment = Alignment.Center) {
                    Icon(SxIcons.Check, null, Modifier.size(11.dp), tint = colors.onAccent)
                }
            }
        }
        Spacer(Modifier.height(4.dp))
        Text(stringResource(themeLabel(theme)), style = MaterialTheme.typography.labelSmall, color = if (selected) colors.text else colors.muted)
    }
}

private fun themeLabel(theme: ThemeName) = when (theme) {
    ThemeName.DARK -> R.string.theme_dark
    ThemeName.LIGHT -> R.string.theme_light
    ThemeName.NAVY -> R.string.theme_navy
    ThemeName.BEIGE -> R.string.theme_beige
    ThemeName.BROWN -> R.string.theme_brown
    ThemeName.PURPLE -> R.string.theme_purple
}

@Composable
private fun Choice(label: String, selected: Boolean, modifier: Modifier, fontSize: androidx.compose.ui.unit.TextUnit = 13.sp, onClick: () -> Unit) {
    val colors = Sonoryx.colors
    val bg by animateColorAsState(if (selected) colors.accentBlueSoft else colors.cardStrong, label = "choice")
    Box(
        modifier.clip(RoundedCornerShape(12.dp)).background(bg)
            .border(1.dp, if (selected) colors.accentBlue else colors.line, RoundedCornerShape(12.dp))
            .clickable(role = Role.RadioButton, onClick = onClick).padding(horizontal = 12.dp, vertical = 9.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, fontSize = fontSize, color = if (selected) colors.accentBlue else colors.text, fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal, maxLines = 1)
    }
}

@Composable
private fun SwitchRow(icon: ImageVector, title: String, hint: String?, checked: Boolean, enabled: Boolean = true, onChange: (Boolean) -> Unit) {
    val colors = Sonoryx.colors
    Row(
        Modifier.fillMaxWidth().clickable(enabled = enabled, role = Role.Switch) { onChange(!checked) }.padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(icon, null, Modifier.size(22.dp), tint = colors.muted)
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge, color = if (enabled) colors.text else colors.muted)
            if (hint != null) Text(hint, style = MaterialTheme.typography.bodySmall, color = colors.muted)
        }
        Spacer(Modifier.width(10.dp))
        Switch(
            checked = checked, onCheckedChange = onChange, enabled = enabled,
            colors = SwitchDefaults.colors(checkedTrackColor = colors.accentBlue, checkedThumbColor = colors.onAccent, uncheckedTrackColor = colors.cardStrong, uncheckedBorderColor = colors.line),
        )
    }
}

@Composable
private fun SliderRow(title: String, value: Float, range: ClosedFloatingPointRange<Float>, format: (Float) -> String, onDone: (Float) -> Unit) {
    val colors = Sonoryx.colors
    val slider = remember(value, range) { SliderState(value, trackRange = range) }
    Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium)
            Text(format(slider.value), style = MaterialTheme.typography.labelLarge, color = colors.accentBlue)
        }
        Slider(
            state = slider,
            onValueChange = { slider.value = it },
            onValueChangeFinished = { onDone(slider.value) },
            colors = SliderDefaults.colors(thumbColor = colors.accentBlue, activeTrackColor = colors.accentBlue, inactiveTrackColor = colors.cardStrong),
        )
    }
}
