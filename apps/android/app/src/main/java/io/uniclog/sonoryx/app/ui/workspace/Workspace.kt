package io.uniclog.sonoryx.app.ui.workspace

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.isImeVisible
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.pager.HorizontalPager
import androidx.compose.foundation.pager.rememberPagerState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.ui.graphics.Brush
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.SonoryxApp
import io.uniclog.sonoryx.app.chat.ChatTarget
import io.uniclog.sonoryx.app.chat.idLess
import io.uniclog.sonoryx.app.ui.chat.ChatPage
import io.uniclog.sonoryx.app.ui.components.CountBadge
import io.uniclog.sonoryx.app.ui.components.VoiceControl
import io.uniclog.sonoryx.app.ui.settings.SettingsPage
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.Participant
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import io.uniclog.sonoryx.app.voice.WakeResult
import io.uniclog.sonoryx.app.voice.wakeClock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

enum class Page { CHANNELS, STAGE, CHAT }

/** Workspace-wide actions shared by the pages. */
@Stable
class WorkspaceController(
    val app: SonoryxApp,
    private val scope: CoroutineScope,
    private val snackbar: SnackbarHostState,
    private val goPage: (Page) -> Unit,
) {
    var selected by mutableStateOf<Participant?>(null)
    var direct by mutableStateOf<DirectRequest?>(null)
    var statsOpen by mutableStateOf(false)
    var settingsOpen by mutableStateOf(false)
    var outputOpen by mutableStateOf(false)
    var selfOpen by mutableStateOf(false)

    /** Starts or stops sharing the screen; set by Workspace, which outlives page changes during a reconnect. */
    var shareScreen: () -> Unit = {}
    var wakeUntil by mutableLongStateOf(0L)

    val voice get() = app.voice

    fun go(page: Page) = goPage(page)

    /** Runs a server call; a refusal (no rights, not connected) shows its text. */
    fun run(action: suspend () -> Unit) {
        scope.launch { runCatching { action() }.onFailure { error(it.message ?: it.toString()) } }
    }

    fun error(message: String) {
        scope.launch { snackbar.currentSnackbarData?.dismiss(); snackbar.showSnackbar(message) }
    }

    fun wake(p: Participant) = run {
        when (val r = voice.wake(p.sessionId)) {
            is WakeResult.Paused -> wakeUntil = r.until
            WakeResult.Sent -> Unit
        }
    }

    fun message(p: Participant) {
        direct = DirectRequest(p.userId, p.name, System.nanoTime())
        go(Page.CHAT)
    }
}

data class DirectRequest(val userId: String, val name: String, val at: Long)

@OptIn(ExperimentalLayoutApi::class, androidx.compose.material3.ExperimentalMaterial3Api::class)
@Composable
fun Workspace(app: SonoryxApp, state: State) {
    val scope = rememberCoroutineScope()
    val snackbar = remember { SnackbarHostState() }
    val pager = rememberPagerState(initialPage = Page.STAGE.ordinal) { Page.entries.size }
    val controller = remember {
        WorkspaceController(app, scope, snackbar) { page -> scope.launch { pager.animateScrollToPage(page.ordinal) } }
    }
    // The capture permission activity covers the app; its result must find a
    // launcher that stayed composed, so it lives here and not on the voice page.
    controller.shareScreen = io.uniclog.sonoryx.app.ui.screen.rememberShareScreen(app)
    val colors = Sonoryx.colors
    val density = LocalDensity.current
    var dockHeight by remember { mutableIntStateOf(0) }
    val imeVisible = WindowInsets.isImeVisible
    val page = Page.entries[pager.currentPage]

    val unread = rememberChatUnread(app, state, chatVisible = page == Page.CHAT)

    Box(Modifier.fillMaxSize().background(colors.window)) {
        Column(Modifier.fillMaxSize()) {
            Spacer(Modifier.statusBarsPadding())
            AnimatedVisibility(state.status == Status.RECONNECTING || state.status == Status.CONNECTING, enter = expandVertically(), exit = shrinkVertically()) {
                Text(
                    stringResource(R.string.status_reconnecting),
                    Modifier.fillMaxWidth().background(colors.warning.copy(alpha = 0.16f)).padding(horizontal = 16.dp, vertical = 6.dp),
                    color = colors.warning, style = MaterialTheme.typography.labelMedium,
                )
            }
            val bottom: Dp = if (imeVisible) 0.dp else with(density) { dockHeight.toDp() }
            HorizontalPager(pager, Modifier.weight(1f), beyondViewportPageCount = 1, key = { it }) { index ->
                val inset = PaddingValues(bottom = bottom + 12.dp)
                when (Page.entries[index]) {
                    Page.CHANNELS -> ChannelsPage(controller, state, inset)
                    Page.STAGE -> StagePage(controller, state, inset)
                    Page.CHAT -> ChatPage(controller, state, inset, visible = page == Page.CHAT)
                }
            }
        }

        AnimatedVisibility(
            !imeVisible,
            Modifier.align(Alignment.BottomCenter),
            enter = slideInVertically { it } + fadeIn(),
            exit = slideOutVertically { it } + fadeOut(),
        ) {
            // Measured outside the paddings: the inset must cover the navigation bar too.
            Column(
                Modifier.onSizeChanged { dockHeight = it.height }
                    .background(Brush.verticalGradient(listOf(colors.window.copy(alpha = 0f), colors.window), endY = 60f))
                    .navigationBarsPadding().padding(start = 10.dp, end = 10.dp, top = 14.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (state.room != null) CallBar(controller, state)
                TabBar(page, unread) { controller.go(it) }
            }
        }

        SnackbarHost(snackbar, Modifier.align(Alignment.BottomCenter).padding(bottom = with(density) { dockHeight.toDp() } + 8.dp))
    }

    if (controller.settingsOpen) {
        ModalBottomSheet(
            onDismissRequest = { controller.settingsOpen = false },
            sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
            containerColor = colors.window,
        ) { SettingsPage(app, state, PaddingValues(bottom = 24.dp)) }
    }
    if (controller.outputOpen) OutputSheet(controller) { controller.outputOpen = false }
    if (controller.selfOpen) SelfSheet(controller, state) { controller.selfOpen = false }
    io.uniclog.sonoryx.app.ui.screen.ScreenViewer(controller.app, state)
    io.uniclog.sonoryx.app.ui.screen.MediaTrustDialog(controller.app)

    controller.selected?.let { p ->
        val current = state.participants.firstOrNull { it.sessionId == p.sessionId }
        if (current == null) controller.selected = null
        else ParticipantSheet(controller, state, current) { controller.selected = null }
    }
    if (controller.statsOpen) StatsSheet(controller) { controller.statsOpen = false }
    WakeNotice(controller)
}

/** Chat badge: new channel messages not yet seen on the chat page, plus unread dialogs. */
@Composable
private fun rememberChatUnread(app: SonoryxApp, state: State, chatVisible: Boolean): Int {
    val channelId = state.channelId
    val thread by remember(channelId) { app.chat.threadState(ChatTarget.channel(channelId)) }.collectAsStateWithLifecycle()
    val dialogs by app.chat.dialogs.collectAsStateWithLifecycle()
    var seen by remember(channelId) { mutableStateOf<String?>(null) }
    val newest = thread.messages.lastOrNull()?.id ?: "0"
    LaunchedEffect(thread.loaded, chatVisible, newest) {
        if (thread.loaded && (seen == null || chatVisible)) seen = newest
    }
    val channelUnread = seen?.let { s -> thread.messages.count { idLess(s, it.id) && it.senderId != state.userId } } ?: 0
    return channelUnread + dialogs.sumOf { it.unread }
}

/** "Wake is unavailable" with a countdown (WakeNotice of the web client). */
@Composable
private fun WakeNotice(controller: WorkspaceController) {
    val until = controller.wakeUntil
    if (until == 0L) return
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(until) {
        while (System.currentTimeMillis() < until) { now = System.currentTimeMillis(); delay(500) }
        controller.wakeUntil = 0L
    }
    val left = ((until - now) / 1000).coerceAtLeast(1)
    androidx.compose.material3.AlertDialog(
        onDismissRequest = { controller.wakeUntil = 0L },
        containerColor = Sonoryx.colors.card,
        icon = { Icon(SxIcons.History, null, tint = Sonoryx.colors.warning) },
        title = { Text(stringResource(R.string.wake_blocked_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(R.string.wake_blocked_body))
                Text(stringResource(R.string.wake_blocked_in, wakeClock(left)), fontWeight = FontWeight.SemiBold)
            }
        },
        confirmButton = {
            androidx.compose.material3.TextButton(onClick = { controller.wakeUntil = 0L }) { Text(stringResource(R.string.action_ok)) }
        },
    )
}
