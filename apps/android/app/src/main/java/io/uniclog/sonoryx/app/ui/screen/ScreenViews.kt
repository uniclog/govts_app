package io.uniclog.sonoryx.app.ui.screen

import android.app.Activity
import android.media.projection.MediaProjectionManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.bestEffort
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.State
import org.webrtc.RendererCommon
import org.webrtc.SurfaceViewRenderer
import org.webrtc.VideoTrack

/** Asks for screen capture and starts sharing; a second call stops it. */
@Composable
fun rememberShareScreen(app: SonoryxApp): () -> Unit {
    val context = LocalContext.current
    val resources = LocalResources.current
    val ui by app.screen.ui.collectAsStateWithLifecycle()
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val data = result.data
        if (result.resultCode == Activity.RESULT_OK && data != null) {
            val metrics = resources.displayMetrics
            app.screen.share(data, metrics.widthPixels, metrics.heightPixels)
        }
    }
    return {
        if (ui.sharing != null || ui.starting) app.screen.stopSharing()
        else launcher.launch(context.getSystemService(MediaProjectionManager::class.java).createScreenCaptureIntent())
    }
}

/** Cards above the people grid: screens of the channel and our own. */
@Composable
fun ScreenCards(app: SonoryxApp, state: State) {
    val ui by app.screen.ui.collectAsStateWithLifecycle()
    val colors = Sonoryx.colors
    Column {
        if (ui.sharing != null || ui.starting) {
            ScreenCard(
                SxIcons.Screen, stringResource(if (ui.starting) R.string.screen_starting else R.string.screen_you_share),
                stringResource(R.string.screen_stop), colors.dangerText,
            ) { app.screen.stopSharing() }
        }
        state.roomScreens.filter { it.id != ui.sharing }.forEach { stream ->
            val owner = state.participants.firstOrNull { it.sessionId == stream.ownerSessionId }?.name ?: "?"
            ScreenCard(SxIcons.Screen, stringResource(R.string.screen_shares, owner), stringResource(R.string.screen_watch), colors.accentBlue) {
                app.screen.watch(stream.id)
            }
        }
        if (ui.error.isNotEmpty()) {
            ScreenCard(SxIcons.Info, stringResource(R.string.screen_error, ui.error), stringResource(R.string.action_close), colors.muted) {
                app.screen.clearError()
            }
        }
    }
}

@Composable
private fun ScreenCard(icon: ImageVector, title: String, action: String, actionColor: Color, onAction: () -> Unit) {
    val colors = Sonoryx.colors
    Row(
        Modifier.fillMaxWidth().padding(bottom = 10.dp).clip(RoundedCornerShape(14.dp)).background(colors.card)
            .border(1.dp, colors.line, RoundedCornerShape(14.dp)).padding(start = 14.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(icon, null, Modifier.size(18.dp), tint = colors.accentBlue)
        Spacer(Modifier.width(10.dp))
        Text(title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, maxLines = 2, overflow = TextOverflow.Ellipsis)
        TextButton(onClick = onAction) { Text(action, color = actionColor, fontWeight = FontWeight.SemiBold) }
    }
}

/** The watched screen, full screen. */
@Composable
fun ScreenViewer(app: SonoryxApp, state: State) {
    val ui by app.screen.ui.collectAsStateWithLifecycle()
    val streamId = ui.watching ?: return
    val owner = state.screenStreams.firstOrNull { it.id == streamId }
        ?.let { s -> state.participants.firstOrNull { it.sessionId == s.ownerSessionId }?.name }.orEmpty()
    Dialog(onDismissRequest = { app.screen.stopWatching() }, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        Box(Modifier.fillMaxSize().background(Color.Black)) {
            ui.video?.let { VideoView(app, it, Modifier.fillMaxSize()) }
            if (!ui.live) CircularProgressIndicator(Modifier.align(Alignment.Center).size(32.dp), color = Color.White, strokeWidth = 2.dp)
            Row(Modifier.fillMaxWidth().statusBarsPadding().padding(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Box(
                    Modifier.size(44.dp).clip(CircleShape).background(Color.Black.copy(alpha = 0.5f))
                        .clickable(role = Role.Button) { app.screen.stopWatching() },
                    contentAlignment = Alignment.Center,
                ) { Icon(SxIcons.Close, stringResource(R.string.action_close), Modifier.size(22.dp), tint = Color.White) }
                Text(
                    stringResource(R.string.screen_shares, owner), Modifier.padding(horizontal = 10.dp), color = Color.White,
                    style = MaterialTheme.typography.titleSmall, maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
private fun VideoView(app: SonoryxApp, track: VideoTrack, modifier: Modifier) {
    val context = LocalContext.current
    val renderer = remember {
        SurfaceViewRenderer(context).apply {
            init(app.screen.egl.eglBaseContext, null)
            setScalingType(RendererCommon.ScalingType.SCALE_ASPECT_FIT)
            setEnableHardwareScaler(true)
        }
    }
    DisposableEffect(renderer) { onDispose { renderer.release() } }
    DisposableEffect(track, renderer) {
        track.addSink(renderer)
        onDispose { bestEffort("Remove video sink") { track.removeSink(renderer) } }
    }
    AndroidView(factory = { renderer }, modifier = modifier)
}

/** First screen on a server, or its key changed: show the key before trusting it. */
@Composable
fun MediaTrustDialog(app: SonoryxApp) {
    val identity by app.screen.trustRequest.collectAsStateWithLifecycle()
    val request = identity ?: return
    val colors = Sonoryx.colors
    AlertDialog(
        onDismissRequest = { app.screen.answerTrust(false) },
        containerColor = colors.card,
        title = { Text(stringResource(if (request.known) R.string.screen_trust_changed else R.string.screen_trust_title)) },
        text = {
            Column {
                Text(stringResource(R.string.screen_trust_hint, request.server), color = colors.muted)
                Spacer(Modifier.size(10.dp))
                if (request.known) {
                    Text(stringResource(R.string.key_previous), style = MaterialTheme.typography.labelMedium, color = colors.muted)
                    Text(request.previousFingerprint, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
                    Spacer(Modifier.size(8.dp))
                }
                Text(stringResource(R.string.key_new), style = MaterialTheme.typography.labelMedium, color = colors.muted)
                Text(request.fingerprint, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall)
            }
        },
        confirmButton = { TextButton(onClick = { app.screen.answerTrust(true) }) { Text(stringResource(R.string.key_trust)) } },
        dismissButton = { TextButton(onClick = { app.screen.answerTrust(false) }) { Text(stringResource(R.string.action_cancel)) } },
    )
}
