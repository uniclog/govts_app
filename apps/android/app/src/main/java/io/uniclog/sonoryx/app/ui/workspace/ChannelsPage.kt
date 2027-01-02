package io.uniclog.sonoryx.app.ui.workspace

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.uniclog.sonoryx.app.R
import io.uniclog.sonoryx.app.ui.components.ActionRow
import io.uniclog.sonoryx.app.ui.components.Avatar
import io.uniclog.sonoryx.app.ui.components.EmptyState
import io.uniclog.sonoryx.app.ui.components.SxField
import io.uniclog.sonoryx.app.ui.components.Tag
import io.uniclog.sonoryx.app.ui.theme.AvatarInk
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.avatarColour
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.voice.ChannelNode
import io.uniclog.sonoryx.app.voice.Participant
import io.uniclog.sonoryx.app.voice.State
import io.uniclog.sonoryx.app.voice.Status
import io.uniclog.sonoryx.app.voice.tree

/** Channel list: one card per channel with its people's faces; tap joins, long press opens. */
@Composable
fun ChannelsPage(controller: WorkspaceController, state: State, inset: PaddingValues) {
    var query by rememberSaveable { mutableStateOf("") }
    var open by rememberSaveable { mutableStateOf<String?>(null) }
    val ui by controller.app.settings.ui.collectAsStateWithLifecycle()
    val tree = remember(state.channels) { state.channels.tree() }
    val byChannel = remember(state.participants) {
        state.participants.groupBy { it.channelId }.mapValues { (_, list) -> list.sortedBy { it.name.lowercase() } }
    }
    val needle = query.trim().lowercase()
    val visible = if (needle.isEmpty()) tree else tree.filter { node ->
        node.channel.name.lowercase().contains(needle) ||
            byChannel[node.channel.id].orEmpty().any { it.name.lowercase().contains(needle) }
    }
    val serverName = state.server?.name?.ifEmpty { null } ?: stringResource(R.string.connection_server)

    LazyColumn(
        Modifier.fillMaxSize(),
        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = inset.calculateBottomPadding()),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        item(key = "header") {
            PageHeader(
                "$serverName · ${pluralStringResource(R.plurals.people_online, state.participants.size, state.participants.size)}",
                stringResource(R.string.channels_title),
                online = state.status == Status.CONNECTED, horizontal = 0.dp,
            ) {
                HeaderButton(SxIcons.Signal, stringResource(R.string.stats_title)) { controller.statsOpen = true }
                SettingsButton(controller)
            }
        }
        item(key = "search") {
            SxField(query, { query = it }, stringResource(R.string.channels_search), leading = SxIcons.Search)
            Spacer(Modifier.height(8.dp))
        }
        if (visible.isEmpty()) {
            item(key = "empty") { EmptyState(SxIcons.Channels, stringResource(R.string.channels_none)) }
        }
        items(visible, key = { it.channel.id }) { node ->
            val people = byChannel[node.channel.id].orEmpty()
            // A search by name shows who matched without a long press.
            val expanded = open == node.channel.id || (needle.isNotEmpty() && people.any { it.name.lowercase().contains(needle) })
            ChannelCard(
                node = node, state = state, people = people, expanded = expanded,
                muted = node.channel.id in ui.mutedChannels,
                onClick = {
                    if (node.channel.id != state.channelId) controller.run { controller.voice.joinChannel(node.channel.id) }
                    controller.go(Page.STAGE)
                },
                onLongClick = { open = if (open == node.channel.id) null else node.channel.id },
                onMute = { controller.app.settings.setChannelMuted(node.channel.id, it) },
                onPerson = { p -> if (p.sessionId == state.sessionId) controller.selfOpen = true else controller.selected = p },
            )
        }
        item(key = "hint") {
            Text(
                stringResource(R.string.channels_hint), Modifier.fillMaxWidth().padding(top = 8.dp),
                style = MaterialTheme.typography.labelMedium, color = Sonoryx.colors.muted, textAlign = TextAlign.Center,
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun ChannelCard(
    node: ChannelNode,
    state: State,
    people: List<Participant>,
    expanded: Boolean,
    muted: Boolean,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
    onMute: (Boolean) -> Unit,
    onPerson: (Participant) -> Unit,
) {
    val colors = Sonoryx.colors
    val haptics = LocalHapticFeedback.current
    val channel = node.channel
    val current = channel.id == state.channelId
    val locked = channel.minJoinLevel > state.joinLevel
    val count = people.size
    val bg by animateColorAsState(if (current) colors.accentBlueSoft else colors.card, label = "bg")
    val border by animateColorAsState(if (current) colors.accentBlue.copy(alpha = 0.45f) else colors.line, label = "border")
    Column(
        Modifier.fillMaxWidth().padding(start = (24 * node.depth).dp)
            .clip(RoundedCornerShape(16.dp)).background(bg).border(1.dp, border, RoundedCornerShape(16.dp)),
    ) {
        Row(
            Modifier.fillMaxWidth()
                .combinedClickable(
                    role = Role.Button,
                    onClick = { if (!locked) onClick() },
                    onLongClick = { haptics.performHapticFeedback(HapticFeedbackType.LongPress); onLongClick() },
                )
                .padding(horizontal = 14.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(
                SxIcons.Voice, null, Modifier.size(20.dp),
                tint = when { current -> colors.accentBlue; count > 0 -> colors.accent; else -> colors.muted },
            )
            Spacer(Modifier.width(12.dp))
            Column(Modifier.weight(1f)) {
                Text(
                    channel.name, style = MaterialTheme.typography.bodyLarge,
                    fontWeight = if (current) FontWeight.Bold else FontWeight.Medium,
                    color = if (locked) colors.muted else colors.text,
                    maxLines = 1, overflow = TextOverflow.Ellipsis,
                )
                val limit = if (channel.maxUsers > 0) " / ${channel.maxUsers}" else ""
                Text(
                    when {
                        locked -> stringResource(R.string.channels_locked)
                        count == 0 -> stringResource(R.string.channels_empty_room)
                        else -> stringResource(R.string.channels_count, count) + limit
                    },
                    style = MaterialTheme.typography.labelMedium, color = colors.muted,
                )
            }
            if (muted) {
                Icon(SxIcons.BellOff, stringResource(R.string.channel_muted), Modifier.size(16.dp), tint = colors.muted)
                Spacer(Modifier.width(8.dp))
            }
            if (locked) Icon(SxIcons.Lock, null, Modifier.size(18.dp), tint = colors.muted)
            Faces(people.take(3), ring = bg)
        }
        if (current) {
            Text(
                stringResource(R.string.channels_here),
                Modifier.padding(start = 46.dp, bottom = 10.dp),
                style = MaterialTheme.typography.labelMedium, color = colors.accentBlue, fontWeight = FontWeight.SemiBold,
            )
        }
        AnimatedVisibility(expanded) {
            Column(Modifier.padding(bottom = 6.dp)) {
                people.forEach { p ->
                    Row(
                        Modifier.fillMaxWidth().clickable(role = Role.Button) { onPerson(p) }.padding(start = 46.dp, end = 14.dp, top = 6.dp, bottom = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Avatar(p.name, 30.dp, speaking = p.audible, dimmed = p.away)
                        Spacer(Modifier.width(10.dp))
                        Text(
                            p.name, Modifier.weight(1f, fill = false), style = MaterialTheme.typography.bodyMedium,
                            color = if (p.away) colors.muted else colors.text, maxLines = 1, overflow = TextOverflow.Ellipsis,
                        )
                        if (p.sessionId == state.sessionId) { Spacer(Modifier.width(6.dp)); Tag(stringResource(R.string.people_you)) }
                        Spacer(Modifier.weight(1f))
                        PersonStateIcons(p)
                    }
                }
                ActionRow(
                    if (muted) SxIcons.Bell else SxIcons.BellOff,
                    stringResource(if (muted) R.string.channel_unmute else R.string.channel_mute),
                    onClick = { onMute(!muted) },
                    padding = PaddingValues(start = 46.dp, end = 14.dp, top = 10.dp, bottom = 10.dp),
                )
            }
        }
    }
}

/** Up to three overlapping initials, each ringed in the card colour. */
@Composable
private fun Faces(people: List<Participant>, ring: androidx.compose.ui.graphics.Color) {
    if (people.isEmpty()) return
    Spacer(Modifier.width(8.dp))
    Box(Modifier.width((28 + 18 * (people.size - 1)).dp).height(28.dp)) {
        people.forEachIndexed { i, p ->
            Box(
                Modifier.offset(x = (18 * i).dp).size(28.dp).clip(CircleShape).background(ring).padding(2.dp)
                    .clip(CircleShape).background(avatarColour(p.name)),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    p.name.trim().take(1).uppercase().ifEmpty { "?" },
                    color = AvatarInk, fontSize = 11.sp, fontWeight = FontWeight.Bold,
                    style = MaterialTheme.typography.labelSmall.copy(platformStyle = androidx.compose.ui.text.PlatformTextStyle(includeFontPadding = false)),
                )
            }
        }
    }
}

/** Mic off, sound off and away marks after a name. */
@Composable
fun PersonStateIcons(p: Participant) {
    val colors = Sonoryx.colors
    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        if (p.away) Icon(SxIcons.Moon, stringResource(R.string.people_away), Modifier.size(16.dp), tint = colors.warning)
        if (p.muted) Icon(SxIcons.MicOff, stringResource(R.string.people_mic_off), Modifier.size(16.dp), tint = colors.dangerText)
        if (p.deafened) Icon(SxIcons.HeadphonesOff, stringResource(R.string.people_sound_off), Modifier.size(16.dp), tint = colors.dangerText)
    }
}
