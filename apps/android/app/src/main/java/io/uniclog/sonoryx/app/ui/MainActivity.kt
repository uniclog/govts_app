package io.uniclog.sonoryx.app.ui

import android.graphics.Color
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.ui.lobby.ConnectingScreen
import io.uniclog.sonoryx.app.ui.lobby.LoginScreen
import io.uniclog.sonoryx.app.ui.settings.SettingsPage
import io.uniclog.sonoryx.app.ui.theme.Palettes
import io.uniclog.sonoryx.app.ui.components.rememberFullSheetState
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SonoryxTheme
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.ui.workspace.Workspace
import io.uniclog.sonoryx.app.voice.ServerKeyChange
import io.uniclog.sonoryx.app.voice.Status
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val app: SonoryxApp get() = application as SonoryxApp

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            val ui by app.settings.ui.collectAsStateWithLifecycle()
            val dark = Palettes.getValue(ui.theme).dark
            LaunchedEffect(dark) {
                val bars = if (dark) SystemBarStyle.dark(Color.TRANSPARENT) else SystemBarStyle.light(Color.TRANSPARENT, Color.TRANSPARENT)
                enableEdgeToEdge(statusBarStyle = bars, navigationBarStyle = bars)
            }
            SonoryxTheme(ui.theme, ui.textSize) { SonoryxRoot(app) }
        }
    }

    override fun onStop() {
        super.onStop()
        app.voice.flushPreferences()
    }
}

private enum class Screen { LOGIN, CONNECTING, WORKSPACE }

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SonoryxRoot(app: SonoryxApp) {
    val state by app.voice.state.collectAsStateWithLifecycle()
    val keyChange by app.voice.serverKeyChange.collectAsStateWithLifecycle()
    var lobbySettings by remember { mutableStateOf(false) }
    // A restored session passes reconnecting → connecting → connected: keep the
    // workspace (with its banner) until the client really disconnects.
    var hadSession by remember { mutableStateOf(false) }
    LaunchedEffect(state.status) {
        when (state.status) {
            Status.CONNECTED -> hadSession = true
            Status.DISCONNECTED -> hadSession = false
        }
    }
    val screen = when {
        state.isOnline || (hadSession && state.status == Status.CONNECTING) -> Screen.WORKSPACE
        state.status == Status.CONNECTING -> Screen.CONNECTING
        else -> Screen.LOGIN
    }

    androidx.compose.material3.Surface(Modifier.fillMaxSize(), color = Sonoryx.colors.window, contentColor = Sonoryx.colors.text) {
        AnimatedContent(screen, transitionSpec = { fadeIn() togetherWith fadeOut() }, label = "screen") { current ->
            when (current) {
                Screen.LOGIN -> LoginScreen(app.voice) { lobbySettings = true }
                Screen.CONNECTING -> ConnectingScreen(app.voice)
                Screen.WORKSPACE -> Workspace(app, state)
            }
        }
    }

    if (lobbySettings && screen == Screen.LOGIN) {
        ModalBottomSheet(
            onDismissRequest = { lobbySettings = false },
            sheetState = rememberFullSheetState(),
            containerColor = Sonoryx.colors.window,
        ) {
            SettingsPage(app, state, PaddingValues(bottom = 24.dp))
        }
    }

    keyChange?.let { ServerKeyDialog(app, it) }
}

/** The server presented another key: compare fingerprints before trusting it. */
@Composable
private fun ServerKeyDialog(app: SonoryxApp, change: ServerKeyChange) {
    val scope = rememberCoroutineScope()
    val colors = Sonoryx.colors
    AlertDialog(
        onDismissRequest = {},
        containerColor = colors.card,
        icon = { Icon(SxIcons.Shield, null, tint = colors.warning) },
        title = { Text(stringResource(R.string.key_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(stringResource(R.string.key_hint), style = MaterialTheme.typography.bodyMedium, color = colors.muted)
                Fingerprint(stringResource(R.string.key_previous), change.previousFingerprint)
                Fingerprint(stringResource(R.string.key_new), change.newFingerprint)
            }
        },
        confirmButton = {
            TextButton(onClick = { scope.launch { bestEffort("Trust server key") { app.voice.trustServerKey(change) } } }) {
                Text(stringResource(R.string.key_trust), color = colors.warning)
            }
        },
        dismissButton = {
            TextButton(onClick = { scope.launch { bestEffort("Reject server key") { app.voice.rejectServerKey() } } }) {
                Text(stringResource(R.string.key_cancel))
            }
        },
    )
}

@Composable
private fun Fingerprint(label: String, value: String) {
    val colors = Sonoryx.colors
    Column {
        Text(label, style = MaterialTheme.typography.labelSmall, color = colors.muted, fontWeight = FontWeight.SemiBold)
        Text(
            value.ifEmpty { "—" }, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
            modifier = Modifier.fillMaxWidth().padding(top = 4.dp).clip(RoundedCornerShape(8.dp)).background(colors.cardStrong).padding(8.dp),
        )
    }
}
