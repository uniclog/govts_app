package io.uniclog.sonoryx.app.ui.lobby

import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.scale
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.BrandMark
import io.uniclog.sonoryx.app.ui.components.SectionLabel
import io.uniclog.sonoryx.app.ui.components.SxCard
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.voice.LogEvent
import io.uniclog.sonoryx.app.voice.VoiceRepository
import io.uniclog.sonoryx.app.voice.wakeClock
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import java.text.DateFormat
import java.util.Date

/** "Connecting…" with the phase, elapsed time, recent events and cancel (ConnectionProgress). */
@Composable
fun ConnectingScreen(voice: VoiceRepository) {
    val scope = rememberCoroutineScope()
    val events by voice.events.collectAsStateWithLifecycle()
    val started = remember { System.currentTimeMillis() }
    var now by remember { mutableLongStateOf(started) }
    LaunchedEffect(Unit) { while (true) { delay(1000); now = System.currentTimeMillis() } }

    val last = events.lastOrNull { it.kind == "connection" || it.kind == "reconnect" }
    val (title, hint) = when (last?.code) {
        "connection.server_unreachable" -> R.string.connecting_waiting to R.string.connecting_waiting_hint
        "connection.lost" -> R.string.connecting_lost to R.string.connecting_lost_hint
        "connection.connected", "connection.restored" -> R.string.connecting_receiving to R.string.connecting_receiving_hint
        else -> R.string.connecting_title to null
    }

    val colors = Sonoryx.colors
    val pulse = rememberInfiniteTransition(label = "pulse")
    val scale by pulse.animateFloat(0.94f, 1.04f, infiniteRepeatable(tween(900), RepeatMode.Reverse), label = "scale")
    val glow by pulse.animateFloat(0.25f, 0.6f, infiniteRepeatable(tween(900), RepeatMode.Reverse), label = "glow")

    Box(Modifier.fillMaxSize().background(colors.window).safeDrawingPadding().padding(20.dp), contentAlignment = Alignment.Center) {
        Column(
            Modifier.widthIn(max = 480.dp).fillMaxWidth(),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Box(contentAlignment = Alignment.Center) {
                Box(Modifier.size(116.dp).scale(scale).alpha(glow).background(colors.accentSoft, RoundedCornerShape(40.dp)))
                BrandMark(72.dp, Modifier.scale(scale))
            }
            Spacer(Modifier.height(28.dp))
            Text(stringResource(title), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center)
            if (hint != null) {
                Spacer(Modifier.height(8.dp))
                Text(stringResource(hint), style = MaterialTheme.typography.bodyMedium, color = colors.muted, textAlign = TextAlign.Center)
            }
            Spacer(Modifier.height(8.dp))
            Text(
                stringResource(R.string.connecting_elapsed, wakeClock((now - started) / 1000)),
                style = MaterialTheme.typography.labelMedium, color = colors.muted,
            )

            val recent = events.takeLast(5)
            if (recent.isNotEmpty()) {
                Spacer(Modifier.height(24.dp))
                SxCard(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        SectionLabel(stringResource(R.string.events_title))
                        recent.forEach { EventLine(it) }
                    }
                }
            }

            Spacer(Modifier.height(24.dp))
            OutlinedButton(
                onClick = { scope.launch { bestEffort("Disconnect") { voice.disconnect() } } },
                shape = RoundedCornerShape(14.dp),
                colors = ButtonDefaults.outlinedButtonColors(contentColor = colors.text),
            ) { Text(stringResource(R.string.connecting_cancel)) }
        }
    }
}

@Composable
fun EventLine(event: LogEvent) {
    val colors = Sonoryx.colors
    val tint = when {
        event.kind == "error" || event.code.endsWith("failed") || event.code.endsWith("lost") -> colors.dangerText
        event.code == "connection.connected" || event.code == "connection.restored" -> colors.accent
        else -> colors.text
    }
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(
            DateFormat.getTimeInstance(DateFormat.MEDIUM).format(Date(event.timeMs)),
            style = MaterialTheme.typography.labelSmall, color = colors.muted,
        )
        Text(event.message, style = MaterialTheme.typography.bodySmall, color = tint, maxLines = 3, overflow = TextOverflow.Ellipsis)
    }
}
