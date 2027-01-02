package io.uniclog.sonoryx.app.ui.components

import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.animateColorAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.input.TextObfuscationMode
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedSecureTextField
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.TextFieldColors
import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.OutlinedTextFieldDefaults
import androidx.compose.material3.SheetValue
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.rememberBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.uniclog.sonoryx.app.ui.theme.AvatarInk
import io.uniclog.sonoryx.app.ui.theme.Sonoryx
import io.uniclog.sonoryx.app.ui.theme.SxIcons
import io.uniclog.sonoryx.app.ui.theme.avatarColour

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun rememberFullSheetState() = rememberBottomSheetState(
    initialValue = SheetValue.Hidden,
    enabledValues = setOf(SheetValue.Hidden, SheetValue.Expanded),
)

/** Round avatar with the first letter; a pulsing accent ring while speaking. */
@Composable
fun Avatar(
    name: String,
    size: Dp,
    modifier: Modifier = Modifier,
    speaking: Boolean = false,
    dimmed: Boolean = false,
    badge: ImageVector? = null,
    badgeTint: Color = Sonoryx.colors.dangerText,
) {
    val colors = Sonoryx.colors
    val ring by animateColorAsState(if (speaking) colors.accent else Color.Transparent, label = "ring")
    val pulse = if (speaking) {
        val t = rememberInfiniteTransition(label = "pulse")
        t.animateFloat(1f, 1.06f, infiniteRepeatable(tween(520), RepeatMode.Reverse), label = "scale").value
    } else 1f
    Box(modifier.size(size), contentAlignment = Alignment.Center) {
        Box(
            Modifier
                .size(size)
                .scale(pulse)
                .border(BorderStroke(if (size > 40.dp) 3.dp else 2.dp, ring), CircleShape)
                .padding(if (size > 40.dp) 5.dp else 3.dp)
                .clip(CircleShape)
                .background(if (dimmed) avatarColour(name).copy(alpha = 0.45f) else avatarColour(name)),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                name.trim().take(1).uppercase().ifEmpty { "?" },
                color = AvatarInk,
                fontWeight = FontWeight.SemiBold,
                fontSize = (size.value * 0.38f).sp,
            )
        }
        if (badge != null) {
            val badgeSize = (size * 0.34f).coerceAtLeast(16.dp)
            Box(
                Modifier
                    .align(Alignment.BottomEnd)
                    .size(badgeSize)
                    .clip(CircleShape)
                    .background(colors.cardStrong)
                    .border(2.dp, colors.card, CircleShape)
                    .padding(badgeSize * 0.18f),
            ) {
                Icon(badge, null, tint = badgeTint)
            }
        }
    }
}

/** Card surface of the clients: rounded, card colour, thin line. */
@Composable
fun SxCard(
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    color: Color = Sonoryx.colors.card,
    border: Color = Sonoryx.colors.line,
    shape: RoundedCornerShape = RoundedCornerShape(18.dp),
    content: @Composable ColumnScope.() -> Unit,
) {
    val m = if (onClick != null) modifier.clip(shape).clickable(onClick = onClick) else modifier
    Surface(m, shape = shape, color = color, border = BorderStroke(1.dp, border)) {
        Column(content = content)
    }
}

@Composable
fun SectionLabel(text: String, modifier: Modifier = Modifier) {
    Text(
        text.uppercase(),
        modifier = modifier.padding(horizontal = 4.dp, vertical = 6.dp),
        style = MaterialTheme.typography.labelSmall,
        color = Sonoryx.colors.muted,
        letterSpacing = 0.8.sp,
        fontWeight = FontWeight.SemiBold,
    )
}

@Composable
fun CountBadge(count: Int, modifier: Modifier = Modifier) {
    if (count <= 0) return
    Box(
        modifier
            .defaultMinSize(minWidth = 18.dp, minHeight = 18.dp)
            .clip(CircleShape)
            .background(Sonoryx.colors.danger)
            .padding(horizontal = 5.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(
            if (count > 99) "99+" else count.toString(),
            color = Color.White, fontSize = 10.sp, fontWeight = FontWeight.Bold, maxLines = 1,
        )
    }
}

@Composable
fun StatusDot(color: Color, modifier: Modifier = Modifier, size: Dp = 8.dp) {
    Box(modifier.size(size).clip(CircleShape).background(color))
}

@Composable
fun PasswordField(state: TextFieldState, label: String, onGo: () -> Unit) {
    OutlinedSecureTextField(
        state = state,
        modifier = Modifier.fillMaxWidth(),
        label = { Text(label) },
        leadingIcon = { Icon(SxIcons.Lock, null, Modifier.size(20.dp), tint = Sonoryx.colors.muted) },
        shape = RoundedCornerShape(14.dp),
        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Go),
        onKeyboardAction = { onGo() },
        textObfuscationMode = TextObfuscationMode.Hidden,
        colors = fieldColors(),
    )
}

/** Rounded field of the connection form. */
@Composable
fun SxField(
    value: String,
    onValueChange: (String) -> Unit,
    label: String,
    modifier: Modifier = Modifier,
    leading: ImageVector? = null,
    placeholder: String? = null,
    enabled: Boolean = true,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    trailing: (@Composable () -> Unit)? = null,
) {
    val colors = Sonoryx.colors
    OutlinedTextField(
        value = value,
        onValueChange = onValueChange,
        modifier = modifier.fillMaxWidth(),
        label = { Text(label) },
        placeholder = placeholder?.let { { Text(it, color = colors.muted) } },
        leadingIcon = leading?.let { { Icon(it, null, Modifier.size(20.dp), tint = colors.muted) } },
        trailingIcon = trailing,
        singleLine = true,
        enabled = enabled,
        shape = RoundedCornerShape(14.dp),
        keyboardOptions = keyboardOptions,
        colors = fieldColors(),
    )
}

@Composable
private fun fieldColors(): TextFieldColors {
    val colors = Sonoryx.colors
    return OutlinedTextFieldDefaults.colors(
        focusedContainerColor = colors.field,
        unfocusedContainerColor = colors.field,
        disabledContainerColor = colors.field,
        focusedBorderColor = colors.accentBlue,
        unfocusedBorderColor = colors.line,
        focusedLabelColor = colors.accentBlue,
        unfocusedLabelColor = colors.muted,
        cursorColor = colors.accentBlue,
    )
}

/**
 * Round voice control of the dock (audio-control-island): icon in a circle,
 * caption below. [active] marks the "off" state (mic off, sound off, away).
 */
@Composable
fun VoiceControl(
    icon: ImageVector,
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    active: Boolean = false,
    danger: Boolean = false,
    enabled: Boolean = true,
    activeColor: Color = Sonoryx.colors.danger,
) {
    val colors = Sonoryx.colors
    val background by animateColorAsState(
        when {
            danger -> colors.danger
            active -> activeColor.copy(alpha = 0.18f)
            else -> colors.cardStrong
        }, label = "bg",
    )
    val tint by animateColorAsState(
        when {
            danger -> Color.White
            active -> activeColor
            else -> colors.text
        }, label = "tint",
    )
    Column(
        modifier
            .clip(RoundedCornerShape(16.dp))
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 4.dp, vertical = 2.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(3.dp),
    ) {
        Box(
            Modifier
                .size(46.dp)
                .clip(CircleShape)
                .background(background)
                .then(if (active && !danger) Modifier.border(1.dp, activeColor.copy(alpha = 0.5f), CircleShape) else Modifier),
            contentAlignment = Alignment.Center,
        ) {
            Icon(icon, label, Modifier.size(22.dp), tint = if (enabled) tint else tint.copy(alpha = 0.4f))
        }
        Text(
            label, style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis,
            color = if (active || danger) tint.takeIf { !danger } ?: colors.dangerText else colors.muted,
            textAlign = TextAlign.Center,
        )
    }
}

/** Centered placeholder: icon, title and a hint. */
@Composable
fun EmptyState(icon: ImageVector, title: String, modifier: Modifier = Modifier, hint: String? = null) {
    Column(
        modifier.fillMaxWidth().padding(32.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            Modifier.size(56.dp).clip(CircleShape).background(Sonoryx.colors.cardStrong),
            contentAlignment = Alignment.Center,
        ) { Icon(icon, null, Modifier.size(26.dp), tint = Sonoryx.colors.muted) }
        Text(title, style = MaterialTheme.typography.titleSmall, textAlign = TextAlign.Center)
        if (hint != null) {
            Text(hint, style = MaterialTheme.typography.bodySmall, color = Sonoryx.colors.muted, textAlign = TextAlign.Center)
        }
    }
}

/** Small rounded tag (e.g. "you", "away"). */
@Composable
fun Tag(text: String, modifier: Modifier = Modifier, color: Color = Sonoryx.colors.muted) {
    Text(
        text,
        modifier = modifier
            .clip(RoundedCornerShape(6.dp))
            .background(color.copy(alpha = 0.14f))
            .padding(horizontal = 6.dp, vertical = 1.dp),
        color = color,
        style = MaterialTheme.typography.labelSmall,
        maxLines = 1,
    )
}

/** A row of a settings or action list: icon, text, optional trailing content. */
@Composable
fun ActionRow(
    icon: ImageVector?,
    title: String,
    onClick: (() -> Unit)?,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    tint: Color = Sonoryx.colors.text,
    padding: PaddingValues = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
    trailing: (@Composable () -> Unit)? = null,
) {
    Row(
        modifier
            .fillMaxWidth()
            .then(if (onClick != null) Modifier.clickable(onClick = onClick) else Modifier)
            .padding(padding),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        if (icon != null) Icon(icon, null, Modifier.size(22.dp), tint = tint)
        Column(Modifier.weight(1f)) {
            Text(title, color = tint, style = MaterialTheme.typography.bodyLarge)
            if (subtitle != null) {
                Spacer(Modifier.height(2.dp))
                Text(subtitle, color = Sonoryx.colors.muted, style = MaterialTheme.typography.bodySmall)
            }
        }
        trailing?.invoke()
    }
}

/** The Sonoryx mark: sound bars on an accent tile. */
@Composable
fun BrandMark(size: Dp, modifier: Modifier = Modifier) {
    val colors = Sonoryx.colors
    Box(
        modifier.size(size).clip(RoundedCornerShape(size * 0.3f)).background(colors.accent),
        contentAlignment = Alignment.Center,
    ) {
        Icon(SxIcons.Logo, null, Modifier.size(size * 0.7f), tint = colors.onAccent)
    }
}
