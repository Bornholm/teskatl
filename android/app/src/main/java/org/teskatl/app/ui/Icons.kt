package org.teskatl.app.ui

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.graphics.vector.addPathNodes
import androidx.compose.ui.unit.dp

// Icônes des maquettes, tracées au trait (24 × 24, trait de 2, extrémités
// rondes). La teinte vient de Icon(tint) ou de LocalContentColor.
object TkIcons {
    private fun stroke(name: String, d: String): ImageVector = ImageVector.Builder(
        name = name, defaultWidth = 24.dp, defaultHeight = 24.dp, viewportWidth = 24f, viewportHeight = 24f,
    ).addPath(
        pathData = addPathNodes(d),
        fill = null,
        stroke = SolidColor(Color.Black),
        strokeLineWidth = 2f,
        strokeLineCap = StrokeCap.Round,
        strokeLineJoin = StrokeJoin.Round,
    ).build()

    val Check = stroke("check", "M20 6L9 17l-5-5")
    val DoubleCheck = stroke("double-check", "M1.5 12.5l4.5 4.5L16.5 6.5M11 16l1.5 1.5L22.5 7")
    val ChevronRight = stroke("chevron-right", "M9 6l6 6-6 6")
    val ChevronDown = stroke("chevron-down", "M6 9l6 6 6-6")
    val ChevronUp = stroke("chevron-up", "M6 15l6-6 6 6")
    val Agent = stroke("agent", "M7 7h10v10H7zM10 3v4M14 3v4M10 17v4M14 17v4M3 10h4M3 14h4M17 10h4M17 14h4")
    val File = stroke("file", "M14 3H7a2 2 0 0 0 -2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2 -2V8zM14 3v5h5")
    val Back = stroke("back", "M19 12H5M12 19l-7-7 7-7")
    val ArrowRight = stroke("arrow-right", "M5 12h14M13 6l6 6-6 6")
    val Close = stroke("close", "M18 6L6 18M6 6l12 12")
    val Spinner = stroke("spinner", "M21 12a9 9 0 1 1 -6.2 -8.6")
    val Warning = stroke("warning", "M12 9v4M12 17h.01M10.3 3.9L1.8 18a2 2 0 0 0 1.7 3h17a2 2 0 0 0 1.7 -3L13.7 3.9a2 2 0 0 0 -3.4 0z")
    val More = stroke("more", "M12 5h.01M12 12h.01M12 19h.01")
    val Attach = stroke("attach", "M21 11.5l-8.6 8.6a5.5 5.5 0 0 1 -7.8 -7.8l8.6-8.6a3.7 3.7 0 0 1 5.2 5.2l-8.6 8.6a1.8 1.8 0 0 1 -2.6 -2.6l7.9-7.9")
    val Direct = stroke("direct", "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0 -5.7 -5.7l-1 1M14 10a4 4 0 0 0 -5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1")
    val Stop = stroke("stop", "M7 7h10v10H7z")
    val Trash = stroke("trash", "M4 7h16M10 11v6M14 11v6M6 7l1 13h10l1-13M9 7V4h6v3")
    // Lignes coupées à la largeur, lignes entières qui défilent.
    val WrapLines = stroke("wrap-lines", "M3 6h18M3 12h15a3 3 0 1 1 0 6h-5M15 15l-3 3 3 3M3 18h5")
    val WholeLines = stroke("whole-lines", "M3 5h18M3 19h18M3 12h18M7 9l-4 3 4 3M17 9l4 3-4 3")
    val Search = stroke("search", "M18 11a7 7 0 0 1 -14 0a7 7 0 0 1 14 0zM16 16l5 5")
    val Code = stroke("code", "M8 7l-5 5 5 5M16 7l5 5-5 5M14 4l-4 16")
    val Copy = stroke("copy", "M9 9h11v11H9zM5 15H4V4h11v1")
    val Dots = stroke("dots", "M6 12h.01M12 12h.01M18 12h.01")
    val Hourglass = stroke("hourglass", "M6 3h12M6 21h12M7 3v4l5 5-5 5v4M17 3v4l-5 5 5 5v4")
    val Lock = stroke("lock", "M6 11h12v9H6zM8 11V8a4 4 0 0 1 4 -4a4 4 0 0 1 4 4v3")
    val Server = stroke("server", "M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01")
    val Queue = stroke("queue", "M4 6h16M4 12h10M4 18h10M18 14v6M15 17h6")
    val Desktop = stroke("desktop", "M3 5h18v11H3zM8 20h8M12 16v4")
    val Phone = stroke("phone", "M7 2h10v20H7zM11 18h2")
    val Retry = stroke("retry", "M21 12a9 9 0 1 1 -3 -6.7M21 4v5h-5")
    val Qr = stroke("qr", "M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h2v2h-2zM18 18h2v2h-2zM14 19h.01M19 14h.01")
    val Unplugged = stroke("unplugged", "M3 3l18 18M9 4v3M15 4v3M12 8h5v4a5 5 0 0 1 -.6 2.4M13.5 16.8A5 5 0 017 12V8M12 17v4")
    val Offline = stroke("offline", "M3 3l18 18M8.5 8.6A5 5 0 004 13a4 4 0 0 0 4 4h9M10.7 6.2A6 6 0 0118 10a4 4 0 0 1 2.8 6.6")
    val Clock = stroke("clock", "M12 7v5l3 2M21 12a9 9 0 0 1 -9 9a9 9 0 0 1 -9 -9a9 9 0 0 1 9 -9a9 9 0 0 1 9 9z")
    val Send = stroke("send", "M12 19V5M5 12l7-7 7 7")
    val Share = stroke("share", "M8.6 13.5l6.8 4M15.4 6.5l-6.8 4M18 8a3 3 0 0 0 3 -3a3 3 0 0 0 -3 -3a3 3 0 0 0 -3 3a3 3 0 0 0 3 3zM6 15a3 3 0 0 0 3 -3a3 3 0 0 0 -3 -3a3 3 0 0 0 -3 3a3 3 0 0 0 3 3zM18 22a3 3 0 0 0 3 -3a3 3 0 0 0 -3 -3a3 3 0 0 0 -3 3a3 3 0 0 0 3 3z")
    val Refused = stroke("refused", "M21 12a9 9 0 0 1 -9 9a9 9 0 0 1 -9 -9a9 9 0 0 1 9 -9a9 9 0 0 1 9 9zM5.6 5.6l12.8 12.8")
    val Settings = stroke("settings", "M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M16 4v4M10 10v4M18 16v4")
    val Edit = stroke("edit", "M4 20h4L19 9l-4-4L4 16zM13 7l4 4")
    val Relay = stroke("relay", "M4 12h4M16 12h4M16 12a4 4 0 0 1 -4 4a4 4 0 0 1 -4 -4a4 4 0 0 1 4 -4a4 4 0 0 1 4 4z")
    val Keyboard = stroke("keyboard", "M3 6h18v12H3zM7 10h.01M11 10h.01M15 10h.01M7 14h10")
    val Help = stroke("help", "M21 12a9 9 0 0 1 -9 9a9 9 0 0 1 -9 -9a9 9 0 0 1 9 -9a9 9 0 0 1 9 9zM9.5 9a2.5 2.5 0 1 1 4 2c-.9.6-1.5 1.2-1.5 2.5M12 17h.01")
    val Plus = stroke("plus", "M12 5v14M5 12h14")
    val ArrowDown = stroke("arrow-down", "M12 5v14M19 12l-7 7-7-7")
    val Download = stroke("download", "M12 4v11M7 11l5 5 5-5M5 20h14")
    val Image = stroke("image", "M4 5h16v14H4zM4 15l4-4 4 4 3-3 5 5M9 9h.01")
    val Folder = stroke("folder", "M3 7a2 2 0 0 1 2 -2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1 -2 2H5a2 2 0 0 1 -2 -2z")
    val Circle = stroke("circle", "M21 12a9 9 0 0 1 -9 9a9 9 0 0 1 -9 -9a9 9 0 0 1 9 -9a9 9 0 0 1 9 9z")
    val Steer = stroke("steer", "M15 14l5-5-5-5M20 9H9a5 5 0 0 0 -5 5v6")
    val Camera = stroke("camera", "M4 8h3l2-3h6l2 3h3v11H4zM12 17a3.5 3.5 0 0 0 3.5 -3.5a3.5 3.5 0 0 0 -3.5 -3.5a3.5 3.5 0 0 0 -3.5 3.5a3.5 3.5 0 0 0 3.5 3.5z")
}
