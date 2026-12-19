package io.uniclog.sonoryx.app.ui.lobby

import android.Manifest
import android.os.Build
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.BrandMark
import io.uniclog.sonoryx.app.ui.components.SectionLabel
import io.uniclog.sonoryx.app.ui.components.StatusDot
import io.uniclog.sonoryx.app.ui.components.SxCard
import io.uniclog.sonoryx.app.ui.components.SxField
import io.uniclog.sonoryx.app.ui.components.ActionRow
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.ServerEntry
import io.uniclog.sonoryx.app.voice.ServerStatus
import io.uniclog.sonoryx.app.voice.VoiceRepository
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LoginScreen(voice: VoiceRepository, onSettings: () -> Unit) {
    val scope = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    val saved = remember { voice.preferences() }
    var servers by remember { mutableStateOf(voice.servers()) }
    var name by rememberSaveable { mutableStateOf(saved.displayName) }
    var address by rememberSaveable { mutableStateOf(servers.firstOrNull()?.address.orEmpty()) }
    var password by rememberSaveable { mutableStateOf("") }
    var localError by rememberSaveable { mutableStateOf("") }
    var micDenied by rememberSaveable { mutableStateOf(false) }
    var starting by remember { mutableStateOf(false) }
    val lastError by voice.lastError.collectAsStateWithLifecycle()
    val statuses = remember { mutableStateMapOf<String, ServerStatus?>() }
    var refreshTick by remember { mutableIntStateOf(0) }
    var menuFor by remember { mutableStateOf<ServerEntry?>(null) }
    var renaming by remember { mutableStateOf<ServerEntry?>(null) }

    LaunchedEffect(servers.map { it.address }, refreshTick) {
        coroutineScope {
            servers.map { s -> async { statuses[s.address] = voice.queryServer(s.address) } }.awaitAll()
        }
    }

    fun connectNow() {
        localError = ""
        starting = true
        scope.launch {
            runCatching { voice.connect(name.trim(), address.trim(), password) }
                .onFailure { localError = it.message.orEmpty() }
            starting = false
        }
    }

    // Microphone, notifications for the voice service and local network access,
    // then connect either way: without the microphone the user can still listen.
    val permissions = rememberLauncherForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { result ->
        micDenied = result[Manifest.permission.RECORD_AUDIO] == false
        connectNow()
    }

    fun connect() {
        if (address.isBlank() || starting) return
        focus.clearFocus()
        val wanted = buildList {
            add(Manifest.permission.RECORD_AUDIO)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) add(Manifest.permission.POST_NOTIFICATIONS)
            // Android 17 blocks traffic to LAN addresses (10.x, 192.168.x…) without it:
            // sends fail with EPERM and the server looks unreachable.
            if (Build.VERSION.SDK_INT >= 37) add(LOCAL_NETWORK)
        }
        permissions.launch(wanted.toTypedArray())
    }

    val colors = Sonoryx.colors
    Box(Modifier.fillMaxSize().background(colors.window)) {
        Column(
            Modifier
                .fillMaxSize()
                .safeDrawingPadding()
                .imePadding()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 20.dp, vertical = 12.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.widthIn(max = 520.dp).fillMaxWidth()) {
                // Lobby bar: brand and settings.
                Row(verticalAlignment = Alignment.CenterVertically) {
                    BrandMark(34.dp)
                    Spacer(Modifier.size(10.dp))
                    Text("Sonoryx", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold, modifier = Modifier.weight(1f))
                    IconButton(onClick = onSettings) { Icon(SxIcons.Settings, stringResource(R.string.settings_title), tint = colors.muted) }
                }

                Spacer(Modifier.height(28.dp))
                Text(
                    buildAnnotatedString {
                        append(stringResource(R.string.login_hero_one))
                        append("\n")
                        withStyle(SpanStyle(color = colors.accent)) { append(stringResource(R.string.login_hero_two)) }
                    },
                    style = MaterialTheme.typography.headlineMedium,
                    fontWeight = FontWeight.Bold,
                )
                Spacer(Modifier.height(10.dp))
                Text(stringResource(R.string.login_lead), style = MaterialTheme.typography.bodyMedium, color = colors.muted)

                Spacer(Modifier.height(22.dp))
                SxCard(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        SxField(
                            value = address, onValueChange = { address = it }, label = stringResource(R.string.login_address),
                            placeholder = "192.0.2.1:9000", leading = SxIcons.Server,
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Next),
                        )
                        SxField(
                            value = name, onValueChange = { name = it }, label = stringResource(R.string.login_name),
                            placeholder = stringResource(R.string.login_name_placeholder), leading = SxIcons.Users,
                            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Next),
                        )
                        SxField(
                            value = password, onValueChange = { password = it }, label = stringResource(R.string.login_password),
                            leading = SxIcons.Lock, visualTransformation = PasswordVisualTransformation(),
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Go),
                            keyboardActions = KeyboardActions(onGo = { connect() }),
                        )

                        val error = localError.ifEmpty { lastError }
                        AnimatedVisibility(error.isNotEmpty()) {
                            Text(
                                describeConnectError(error),
                                color = colors.dangerText,
                                style = MaterialTheme.typography.bodySmall,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clip(RoundedCornerShape(10.dp))
                                    .background(colors.dangerSoft)
                                    .padding(10.dp),
                            )
                        }
                        if (micDenied) {
                            Text(stringResource(R.string.login_no_microphone), style = MaterialTheme.typography.bodySmall, color = colors.warning)
                        }

                        Button(
                            onClick = ::connect,
                            enabled = address.isNotBlank() && !starting,
                            modifier = Modifier.fillMaxWidth().height(52.dp),
                            shape = RoundedCornerShape(14.dp),
                            colors = ButtonDefaults.buttonColors(containerColor = colors.accentBlue, contentColor = colors.onAccent),
                        ) {
                            if (starting) CircularProgressIndicator(Modifier.size(20.dp), color = colors.onAccent, strokeWidth = 2.dp)
                            else Text(stringResource(R.string.login_connect), fontWeight = FontWeight.SemiBold)
                        }
                    }
                }

                if (servers.isNotEmpty()) {
                    Spacer(Modifier.height(22.dp))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        SectionLabel(stringResource(R.string.login_recent), Modifier.weight(1f))
                        IconButton(onClick = { statuses.clear(); refreshTick++ }) {
                            Icon(SxIcons.Refresh, stringResource(R.string.login_refresh), Modifier.size(18.dp), tint = colors.muted)
                        }
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        servers.forEach { server ->
                            RecentServerCard(
                                server = server,
                                status = statuses[server.address],
                                checked = statuses.containsKey(server.address),
                                selected = server.address == address.trim(),
                                onPick = { address = server.address },
                                onConnect = { address = server.address; connect() },
                                onMenu = { menuFor = server },
                            )
                        }
                    }
                }
                Spacer(Modifier.height(24.dp))
                Text(
                    stringResource(R.string.login_version, voice.version),
                    style = MaterialTheme.typography.labelSmall, color = colors.muted,
                    modifier = Modifier.align(Alignment.CenterHorizontally),
                )
            }
        }
    }

    menuFor?.let { server ->
        ModalBottomSheet(onDismissRequest = { menuFor = null }, containerColor = colors.card) {
            Text(server.title, style = MaterialTheme.typography.titleMedium, modifier = Modifier.padding(horizontal = 20.dp))
            if (server.alias.isNotEmpty()) {
                Text(server.address, style = MaterialTheme.typography.bodySmall, color = colors.muted, modifier = Modifier.padding(horizontal = 20.dp))
            }
            Spacer(Modifier.height(8.dp))
            HorizontalDivider(color = colors.line)
            ActionRow(SxIcons.Star, stringResource(if (server.favorite) R.string.server_unfavorite else R.string.server_favorite), onClick = {
                scope.launch { runCatching { voice.setServerFavorite(server.address, !server.favorite) }; servers = voice.servers() }
                menuFor = null
            })
            ActionRow(SxIcons.Edit, stringResource(R.string.server_rename), onClick = { renaming = server; menuFor = null })
            ActionRow(SxIcons.Trash, stringResource(R.string.server_delete), tint = colors.dangerText, onClick = {
                scope.launch { runCatching { voice.deleteServer(server.address) }; servers = voice.servers() }
                menuFor = null
            })
            Spacer(Modifier.height(24.dp))
        }
    }

    renaming?.let { server ->
        var alias by remember(server) { mutableStateOf(server.alias) }
        AlertDialog(
            onDismissRequest = { renaming = null },
            containerColor = colors.card,
            title = { Text(stringResource(R.string.server_rename)) },
            text = { SxField(alias, { alias = it }, stringResource(R.string.server_alias), placeholder = server.address) },
            confirmButton = {
                TextButton(onClick = {
                    scope.launch { runCatching { voice.setServerAlias(server.address, alias.trim()) }; servers = voice.servers() }
                    renaming = null
                }) { Text(stringResource(R.string.action_save)) }
            },
            dismissButton = { TextButton(onClick = { renaming = null }) { Text(stringResource(R.string.action_cancel)) } },
        )
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun RecentServerCard(
    server: ServerEntry,
    status: ServerStatus?,
    checked: Boolean,
    selected: Boolean,
    onPick: () -> Unit,
    onConnect: () -> Unit,
    onMenu: () -> Unit,
) {
    val colors = Sonoryx.colors
    val shape = RoundedCornerShape(16.dp)
    SxCard(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .combinedClickable(onClick = onPick, onLongClick = onMenu),
        border = if (selected) colors.accentBlue else colors.line,
        shape = shape,
    ) {
        Row(Modifier.padding(12.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(
                Modifier.size(42.dp).clip(RoundedCornerShape(12.dp)).background(colors.cardStrong),
                contentAlignment = Alignment.Center,
            ) { Icon(SxIcons.Server, null, Modifier.size(22.dp), tint = colors.muted) }
            Spacer(Modifier.size(12.dp))
            Column(Modifier.weight(1f)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(server.title, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
                    if (server.favorite) {
                        Spacer(Modifier.size(6.dp))
                        Icon(SxIcons.Star, null, Modifier.size(14.dp), tint = colors.warning)
                    }
                }
                if (server.alias.isNotEmpty()) {
                    Text(server.address, style = MaterialTheme.typography.bodySmall, color = colors.muted, maxLines = 1)
                }
                Spacer(Modifier.height(3.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    val (dot, text) = when {
                        !checked -> colors.muted to stringResource(R.string.server_checking)
                        status?.online == true -> colors.accent to buildString {
                            append(stringResource(R.string.server_online))
                            append(" · ")
                            append(stringResource(R.string.server_people, status.participants))
                            if (status.pingMs > 0) append(" · ${status.pingMs.toInt()} ms")
                        }
                        else -> colors.danger to stringResource(R.string.server_offline)
                    }
                    StatusDot(dot)
                    Spacer(Modifier.size(6.dp))
                    Text(text, style = MaterialTheme.typography.labelSmall, color = colors.muted, maxLines = 1)
                }
            }
            IconButton(onClick = onConnect) {
                Box(
                    Modifier.size(36.dp).clip(RoundedCornerShape(12.dp)).background(colors.accentBlueSoft),
                    contentAlignment = Alignment.Center,
                ) { Icon(SxIcons.ChevronRight, stringResource(R.string.login_connect), Modifier.size(20.dp), tint = colors.accentBlue) }
            }
        }
    }
}

/** lastError / exception text to a message (README: "Ошибки и коды событий"). */
@Composable
fun describeConnectError(error: String): String = when {
    "server-password-required" in error -> stringResource(R.string.error_password_required)
    "server-password-incorrect" in error -> stringResource(R.string.error_password_incorrect)
    "server is full" in error || "too many sessions" in error -> stringResource(R.string.error_server_full)
    "too many new accounts" in error || "too many authentication" in error || "too many pending" in error ->
        stringResource(R.string.error_rate_limited)
    else -> stringResource(R.string.error_generic, error)
}

/** Manifest.permission.ACCESS_LOCAL_NETWORK (API 37). */
private const val LOCAL_NETWORK = "android.permission.ACCESS_LOCAL_NETWORK"
