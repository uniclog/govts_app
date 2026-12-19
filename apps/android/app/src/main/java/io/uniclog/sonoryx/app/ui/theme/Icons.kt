package io.uniclog.sonoryx.app.ui.theme

import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.unit.dp

/**
 * The Sonoryx icon set: the 24×24 outline icons of the web and desktop clients
 * (apps/web/src/components/Icon.tsx), stroke 1.6 with round caps. Circles and
 * rectangles of the SVG are written as paths.
 */
object SxIcons {
    val Voice = icon("voice", fill = listOf(circle(5f, 12f, 1f)), "M10 8a6 6 0 0 1 0 8M15 4a11 11 0 0 1 0 16")
    val Search = icon("search", circle(10.5f, 10.5f, 6.5f), "m16 16 5 5")
    val Headphones = icon("headphones", "M4 14v-3a8 8 0 0 1 16 0v3", rect(3f, 12f, 5f, 9f, 2f), rect(16f, 12f, 5f, 9f, 2f))
    val Moon = icon("moon", "M20.5 13.2A8.5 8.5 0 0 1 10.8 3.5a8.5 8.5 0 1 0 9.7 9.7Z")
    val Send = icon("send", "M19.83 4.17l-7 18-4-7-7-4Z", "M8.83 15.17l5-5")
    val Users = icon("users", circle(9f, 8f, 3f), "M3 21v-3a6 6 0 0 1 12 0v3M16 5a3 3 0 0 1 0 6M21 21v-3a6 6 0 0 0-3-5")
    val Lock = icon("lock", rect(5f, 10f, 14f, 11f, 2f), "M8 10V7a4 4 0 0 1 8 0v3")
    val ArrowLeft = icon("arrowLeft", "M20 12H4m6-6-6 6 6 6")
    val Mail = icon("mail", rect(3f, 5f, 18f, 14f, 2f), "m3.5 7 8.5 6 8.5-6")
    val History = icon("history", "M3.5 12a8.5 8.5 0 1 0 2.5-6L3.5 8.5", "M3.5 4v4.5H8M12 7.5V12l3 2")
    val Check = icon("check", "m5 12 4 4L19 6")
    val Server = icon("server", rect(4f, 3f, 16f, 8f, 2f), rect(4f, 13f, 16f, 8f, 2f), "M8 7h.01M8 17h.01M12 7h4M12 17h4")
    val Channels = icon("channels", rect(4f, 4f, 16f, 16f, 3f), "M9 4v16M13 9h3M13 13h3")
    val Settings = icon(
        "settings",
        "M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2z",
        circle(12f, 12f, 3f),
    )
    val Mic = icon("mic", rect(9f, 3f, 6f, 12f, 3f), "M6 11v1a6 6 0 0 0 12 0v-1M12 18v3M9 21h6")
    val MicOff = icon("micOff", rect(9f, 3f, 6f, 12f, 3f), "M6 11v1a6 6 0 0 0 12 0v-1M12 18v3M9 21h6", "m3.5 3.5 17 17")
    val HeadphonesOff = icon("headphonesOff", "M4 14v-3a8 8 0 0 1 16 0v3", rect(3f, 12f, 5f, 9f, 2f), rect(16f, 12f, 5f, 9f, 2f), "m3.5 3.5 17 17")
    val Sound = icon("sound", "m11 5-5 4H3v6h3l5 4ZM16 8a6 6 0 0 1 0 8M19 5a10 10 0 0 1 0 14")
    val SoundOff = icon("soundOff", "m11 5-5 4H3v6h3l5 4Z", "m16 9 5 6M21 9l-5 6")
    val Screen = icon("screen", rect(3f, 4f, 18f, 13f, 2f), "M12 17v4M8 21h8")
    val Hangup = icon("hangup", "M3 15v-3c5-5 13-5 18 0v3h-5v-4a13 13 0 0 0-8 0v4Z")
    val Chat = icon("chat", "M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H9l-6 3V6a2 2 0 0 1 2-2Z")
    val Info = icon("info", circle(12f, 12f, 9f), "M12 11v6M12 7h.01")
    val Disconnect = icon("disconnect", "M9 4H4v16h5M9 12h12m-4-4 4 4-4 4")
    val Close = icon("close", "M6 6l12 12M18 6 6 18")
    val Refresh = icon("refresh", "M20 7v5h-5M4 17v-5h5", "M6.1 7a7 7 0 0 1 11.5-1L20 9M4 15l2.4 3A7 7 0 0 0 17.9 17")
    val Shield = icon("shield", "M12 3 5 6v5c0 4.5 3 8.3 7 10 4-1.7 7-5.5 7-10V6Z", "m9 12 2 2 4-4")
    val Attachment = icon("attachment", "M9.35 13.25l6.5-6.5a3 3 0 0 1 4.2 4.2L11.35 19.65a5 5 0 0 1-7-7L13.35 3.75a2 2 0 0 1 2.8 2.8L7.35 15.35a1 1 0 0 0 1.4 1.4L17.35 8.25")
    val Smile = icon("smile", circle(12f, 12f, 9f), "M8 14a4.5 4.5 0 0 0 8 0M9 9.5h.01M15 9.5h.01")
    val Copy = icon("copy", rect(9f, 9f, 11f, 11f, 2f), "M5 15H4a1 1 0 0 1-1-1V5a2 2 0 0 1 2-2h9a1 1 0 0 1 1 1v1")
    val Pin = icon("pin", "M9 3.5h6l-1 5.5 3 3V14H7v-2l3-3-1-5.5Z", "M12 14v6.5")
    val Bell = icon("bell", "M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15Z", "M10 20.5a2.2 2.2 0 0 0 4 0")
    val BellOff = icon("bellOff", "M8.4 5.9A6 6 0 0 1 18 11v4.2M16 18H4.5L6 16v-5c0-.9.2-1.8.6-2.6", "M10 20.5a2.2 2.2 0 0 0 4 0", "m3.5 3.5 17 17")
    val Trash = icon("trash", "M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3")
    val ChevronDown = icon("chevronDown", "m6 9 6 6 6-6")
    val ChevronRight = icon("chevronRight", "m9 6 6 6-6 6")
    val Star = icon("star", "m12 3.5 2.6 5.3 5.9.9-4.3 4.1 1 5.8L12 16.9l-5.2 2.7 1-5.8-4.3-4.1 5.9-.9Z")
    val Signal = icon("signal", "M4 20v-3M9 20v-7M14 20V9M19 20V4")
    val Edit = icon("edit", "M4 20h4L19 9l-4-4L4 16Z", "m13 7 4 4")
    val Logo = icon("logo", "M5 10v4M9.5 6v12M14 8.5v7M18.5 11v2")
    val Earpiece = icon("earpiece", "M6 3h3l2 5-2.5 1.5a11 11 0 0 0 6 6L16 13l5 2v3a2 2 0 0 1-2 2A16 16 0 0 1 4 5a2 2 0 0 1 2-2Z")
    val Bluetooth = icon("bluetooth", "m7 7 10 10-5 4V3l5 4L7 17")
    val File = icon("file", "M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9Z", "M14 3v6h6M8 13h8M8 17h5")
    val Download = icon("download", "M12 3v12m-5-5 5 5 5-5M4 16v4h16v-4")
    val Pause = icon("pause", "M8 5v14M16 5v14")
    val Play = icon("play", "m8 4 12 8-12 8Z")
    val Image = icon("image", rect(3f, 4f, 18f, 16f, 2f), "m3 17 5-5 4 4 3-3 6 6", circle(15.5f, 8.5f, 1.5f))
    val Fullscreen = icon("fullscreen", "M9 3H3v6m12-6h6v6M3 15v6h6m12-6v6h-6")

    private class Part(val d: String, val filled: Boolean = false)

    private fun circle(cx: Float, cy: Float, r: Float) =
        "M${cx - r} ${cy}a$r $r 0 1 0 ${2 * r} 0a$r $r 0 1 0 ${-2 * r} 0Z"

    private fun rect(x: Float, y: Float, w: Float, h: Float, r: Float) =
        "M${x + r} ${y}h${w - 2 * r}a$r $r 0 0 1 $r ${r}v${h - 2 * r}a$r $r 0 0 1 ${-r} ${r}h${-(w - 2 * r)}a$r $r 0 0 1 ${-r} ${-r}v${-(h - 2 * r)}a$r $r 0 0 1 $r ${-r}Z"

    private fun icon(name: String, vararg strokes: String) = icon(name, emptyList(), *strokes)

    private fun icon(name: String, fill: List<String>, vararg strokes: String): ImageVector {
        val builder = ImageVector.Builder(name, 24.dp, 24.dp, 24f, 24f)
        for (d in strokes) {
            builder.addPath(
                pathData = addPathNodes(d),
                stroke = SolidColor(Color.Black),
                strokeLineWidth = 1.6f,
                strokeLineCap = StrokeCap.Round,
                strokeLineJoin = StrokeJoin.Round,
            )
        }
        for (d in fill) builder.addPath(pathData = addPathNodes(d), fill = SolidColor(Color.Black))
        return builder.build()
    }
}
