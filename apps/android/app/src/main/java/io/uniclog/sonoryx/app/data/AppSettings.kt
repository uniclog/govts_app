package io.uniclog.sonoryx.app.data

import android.content.Context
import androidx.core.content.edit
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/** Look of the app: the built-in Sonoryx themes of the web and desktop clients. */
enum class ThemeName { DARK, LIGHT, NAVY, BEIGE, BROWN, PURPLE }

data class UiSettings(
    val theme: ThemeName = ThemeName.DARK,
    /** Base text size in px of the web client, 14…18 (16 is the default). */
    val textSize: Int = 16,
    val mutedChannels: Set<String> = emptySet(),
    val memberNotifications: Boolean = true,
)

/** Interface settings kept on the device (the SDK keeps voice settings itself). */
class AppSettings(context: Context) {
    private val prefs = context.getSharedPreferences("ui", Context.MODE_PRIVATE)
    private val _ui = MutableStateFlow(read())
    val ui: StateFlow<UiSettings> = _ui.asStateFlow()

    private fun read() = UiSettings(
        theme = runCatching { ThemeName.valueOf(prefs.getString("theme", null) ?: "") }.getOrDefault(ThemeName.DARK),
        textSize = prefs.getInt("textSize", 16).coerceIn(14, 18),
        mutedChannels = prefs.getStringSet("mutedChannels", emptySet()).orEmpty().toSet(),
        memberNotifications = prefs.getBoolean("memberNotifications", true),
    )

    fun setTheme(theme: ThemeName) = save { it.copy(theme = theme) }
    fun setTextSize(size: Int) = save { it.copy(textSize = size.coerceIn(14, 18)) }
    fun setMemberNotifications(on: Boolean) = save { it.copy(memberNotifications = on) }
    fun setChannelMuted(channelId: String, muted: Boolean) =
        save { it.copy(mutedChannels = if (muted) it.mutedChannels + channelId else it.mutedChannels - channelId) }

    private fun save(change: (UiSettings) -> UiSettings) {
        val next = change(_ui.value)
        _ui.value = next
        prefs.edit {
            putString("theme", next.theme.name)
            putInt("textSize", next.textSize)
            putStringSet("mutedChannels", next.mutedChannels)
            putBoolean("memberNotifications", next.memberNotifications)
        }
    }
}
