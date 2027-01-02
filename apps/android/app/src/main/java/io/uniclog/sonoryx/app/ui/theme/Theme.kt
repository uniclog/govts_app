package io.uniclog.sonoryx.app.ui.theme

import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import io.uniclog.sonoryx.app.data.ThemeName

/**
 * The built-in Sonoryx themes (apps/web/src/appearance.ts, apps/shared-ui/theme-palettes.css).
 *
 * Two accents with the same roles in every theme:
 * - [accent]: voice and connection (speaking, connected, microphone on, success);
 * - [accentBlue]: selection and brand (selected channel, switches, sliders, focus,
 *   the main button). [onAccent] reads on both.
 */
@Immutable
data class Palette(
    val window: Color,
    val card: Color,
    val cardStrong: Color,
    val line: Color,
    val text: Color,
    val muted: Color,
    val accent: Color,
    val accentBlue: Color,
    val danger: Color,
    val warning: Color,
    val onAccent: Color,
    val dark: Boolean,
) {
    val accentSoft: Color get() = lerp(card, accent, 0.14f)
    val accentBlueSoft: Color get() = lerp(card, accentBlue, 0.16f)
    val dangerSoft: Color get() = lerp(card, danger, 0.14f)
    val dangerText: Color get() = lerp(text, danger, 0.58f)
    val field: Color get() = lerp(card, window, 0.62f)
    val speaking: Color get() = lerp(text, accent, 0.76f)
}

private fun c(hex: Long) = Color(0xFF000000 or hex)

val Palettes: Map<ThemeName, Palette> = mapOf(
    ThemeName.LIGHT to Palette(c(0xd1d7dd), c(0xf2f4f7), c(0xe1e6ec), c(0xd4dae2), c(0x1f2630), c(0x586373), c(0x21785e), c(0x3d62a0), c(0xb8394b), c(0x875f0f), c(0xffffff), dark = false),
    ThemeName.DARK to Palette(c(0x0d0f12), c(0x15181e), c(0x1e222a), c(0x292e38), c(0xf1f2f3), c(0x9399a5), c(0x4bc49a), c(0xff7942), c(0xff5672), c(0xf2c35d), c(0x10261f), dark = true),
    ThemeName.NAVY to Palette(c(0x0b1426), c(0x121e36), c(0x1b2a48), c(0x2a3d62), c(0xe8eefb), c(0x94a3c0), c(0x4cc9f0), c(0x5b9bff), c(0xff6b81), c(0xf5d06f), c(0x06202b), dark = true),
    ThemeName.BEIGE to Palette(c(0xd8cfc1), c(0xf5f0e8), c(0xe7dfd2), c(0xd8cdbd), c(0x2d261e), c(0x6a5e4f), c(0x2f7a55), c(0xa1572c), c(0xb4383f), c(0x87590b), c(0xffffff), dark = false),
    ThemeName.BROWN to Palette(c(0x15100c), c(0x1e1712), c(0x2a211a), c(0x3a2e25), c(0xf3eae0), c(0xae9d8c), c(0x8fc48a), c(0xe4a35f), c(0xf07f73), c(0xf2d06b), c(0x1f1409), dark = true),
    ThemeName.PURPLE to Palette(c(0x110e19), c(0x191523), c(0x241e32), c(0x342c46), c(0xf0ecf8), c(0xa69db9), c(0x5fd4a8), c(0xa98bff), c(0xff6f8d), c(0xf3cc6b), c(0x170f2b), dark = true),
)

/** Avatar colours of the web and desktop clients (components/avatar.ts). */
private val AvatarColours = listOf(c(0xf3ce78), c(0xf2a4bd), c(0x94d8f6), c(0xc8aff8), c(0xffb58b), c(0xa5edc5))

fun avatarColour(name: String): Color {
    val initial = name.trim().uppercase().codePointAt(0).takeIf { name.isNotBlank() } ?: 0
    return AvatarColours[initial % AvatarColours.size]
}

/** Text on an avatar colour (they are all light). */
val AvatarInk = c(0x1a1d23)

val LocalPalette = staticCompositionLocalOf { Palettes.getValue(ThemeName.DARK) }

/** Shortcut: `Sonoryx.colors.accent` inside composables. */
object Sonoryx {
    val colors: Palette
        @Composable get() = LocalPalette.current
}

private fun Palette.scheme(): ColorScheme {
    val base = if (dark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = accentBlue, onPrimary = onAccent,
        primaryContainer = accentBlueSoft, onPrimaryContainer = text,
        secondary = accent, onSecondary = onAccent,
        secondaryContainer = accentSoft, onSecondaryContainer = text,
        tertiary = warning,
        background = window, onBackground = text,
        surface = window, onSurface = text,
        surfaceVariant = cardStrong, onSurfaceVariant = muted,
        surfaceContainerLowest = window, surfaceContainerLow = card,
        surfaceContainer = card, surfaceContainerHigh = cardStrong, surfaceContainerHighest = cardStrong,
        surfaceBright = cardStrong, surfaceDim = window,
        inverseSurface = text, inverseOnSurface = window,
        outline = lerp(line, muted, 0.5f), outlineVariant = line,
        error = danger, onError = onAccent, errorContainer = dangerSoft, onErrorContainer = dangerText,
        scrim = Color.Black,
    )
}

private val SonoryxShapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
    small = RoundedCornerShape(10.dp),
    medium = RoundedCornerShape(14.dp),
    large = RoundedCornerShape(18.dp),
    extraLarge = RoundedCornerShape(26.dp),
)

@Composable
fun SonoryxTheme(theme: ThemeName, textSize: Int, content: @Composable () -> Unit) {
    val palette = Palettes.getValue(theme)
    val density = LocalDensity.current
    // The web text size (14…18 px, 16 by default) as a font scale on top of the system one.
    val scaled = Density(density.density, density.fontScale * textSize / 16f)
    CompositionLocalProvider(LocalPalette provides palette, LocalDensity provides scaled) {
        MaterialTheme(colorScheme = palette.scheme(), shapes = SonoryxShapes, content = content)
    }
}
