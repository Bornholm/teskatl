package org.teskatl.app.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ColorScheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import org.teskatl.app.R
import org.teskatl.app.model.ThemeChoice

// Jetons de design des maquettes (docs/design/README.md). Le thème sombre est
// la référence et le thème par défaut : fond d'obsidienne, accent jade.
@Immutable
data class TeskatlColors(
    val surface: Color,
    val surfaceContainer: Color,
    val surfaceContainerHigh: Color,
    val inverseSurface: Color,
    val onSurface: Color,
    val onSurfaceVariant: Color,
    val inverseOnSurface: Color,
    val outline: Color,
    val outlineVariant: Color,
    val primary: Color,
    val onPrimary: Color,
    val primaryContainer: Color,
    val onPrimaryContainer: Color,
    val attention: Color,
    val attentionContainer: Color,
    val onAttentionContainer: Color,
    val error: Color,
    val onError: Color,
    val errorContainer: Color,
    val onErrorContainer: Color,
    val addedBg: Color,
    val addedText: Color,
    val removedBg: Color,
    val removedText: Color,
    // Fond du disque de la marque et de l'aperçu de la caméra.
    val deep: Color,
    val isDark: Boolean,
)

val DarkColors = TeskatlColors(
    surface = Color(0xFF0F1513),
    surfaceContainer = Color(0xFF1B2120),
    surfaceContainerHigh = Color(0xFF2A302E),
    inverseSurface = Color(0xFFDEE4E1),
    onSurface = Color(0xFFDEE4E1),
    onSurfaceVariant = Color(0xFFBEC9C5),
    inverseOnSurface = Color(0xFF2B3230),
    outline = Color(0xFF89938F),
    outlineVariant = Color(0xFF3F4946),
    primary = Color(0xFF6FD8C6),
    onPrimary = Color(0xFF003730),
    primaryContainer = Color(0xFF005046),
    onPrimaryContainer = Color(0xFFA8EFE0),
    attention = Color(0xFFF5BE48),
    attentionContainer = Color(0xFF5C4000),
    onAttentionContainer = Color(0xFFFFDEA6),
    error = Color(0xFFFFB4AB),
    onError = Color(0xFF690005),
    errorContainer = Color(0xFF93000A),
    onErrorContainer = Color(0xFFFFDAD6),
    addedBg = Color(0xFF12381F),
    addedText = Color(0xFFB5E8BF),
    removedBg = Color(0xFF5A1512),
    removedText = Color(0xFFFFDAD6),
    deep = Color(0xFF050807),
    isDark = true,
)

val LightColors = TeskatlColors(
    surface = Color(0xFFF6FAF8),
    surfaceContainer = Color(0xFFEAEFEC),
    surfaceContainerHigh = Color(0xFFDFE5E2),
    inverseSurface = Color(0xFF2B3230),
    onSurface = Color(0xFF171D1B),
    onSurfaceVariant = Color(0xFF3F4946),
    inverseOnSurface = Color(0xFFECF2EF),
    outline = Color(0xFF6F7976),
    outlineVariant = Color(0xFFBEC9C5),
    primary = Color(0xFF00695C),
    onPrimary = Color(0xFFFFFFFF),
    primaryContainer = Color(0xFFA8EFE0),
    onPrimaryContainer = Color(0xFF00201B),
    attention = Color(0xFF7A5200),
    attentionContainer = Color(0xFFFFDEA6),
    onAttentionContainer = Color(0xFF261900),
    error = Color(0xFFBA1A1A),
    onError = Color(0xFFFFFFFF),
    errorContainer = Color(0xFFFFDAD6),
    onErrorContainer = Color(0xFF410002),
    addedBg = Color(0xFFD3F0DA),
    addedText = Color(0xFF0B3D1A),
    removedBg = Color(0xFFFFDAD6),
    removedText = Color(0xFF410002),
    deep = Color(0xFF101413),
    isDark = false,
)

// Le code se lit tel quel : pas de ligatures (« != » reste « != »).
const val NO_LIGATURES = "liga 0, calt 0"

val Mono = FontFamily(
    Font(R.font.jetbrains_mono_regular, FontWeight.Normal),
    Font(R.font.jetbrains_mono_medium, FontWeight.Medium),
    Font(R.font.jetbrains_mono_bold, FontWeight.Bold),
)

// Styles typographiques des maquettes, en sp.
@Immutable
data class TeskatlType(
    val screenTitle: TextStyle = TextStyle(fontSize = 22.sp, lineHeight = 28.sp, fontWeight = FontWeight.Normal),
    val conversationTitle: TextStyle = TextStyle(fontSize = 18.sp, lineHeight = 24.sp, fontWeight = FontWeight.Medium),
    val listTitle: TextStyle = TextStyle(fontSize = 16.sp, lineHeight = 24.sp, fontWeight = FontWeight.Medium),
    val listBody: TextStyle = TextStyle(fontSize = 16.sp, lineHeight = 24.sp, fontWeight = FontWeight.Normal),
    val message: TextStyle = TextStyle(fontSize = 15.sp, lineHeight = 22.sp, fontWeight = FontWeight.Normal),
    val body: TextStyle = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Normal),
    val button: TextStyle = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    val label: TextStyle = TextStyle(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Normal),
    val labelStrong: TextStyle = TextStyle(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Medium),
    val code: TextStyle = TextStyle(fontFamily = Mono, fontSize = 13.sp, lineHeight = 20.sp, fontWeight = FontWeight.Normal, fontFeatureSettings = NO_LIGATURES),
    val codeMeta: TextStyle = TextStyle(fontFamily = Mono, fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Normal, fontFeatureSettings = NO_LIGATURES),
)

// Espacements, rayons et tailles, en dp.
object Space {
    val xs = 4.dp
    val s = 8.dp
    val m = 12.dp
    val l = 16.dp
    val xl = 24.dp
    val xxl = 32.dp
}

object Radius {
    val inlineCode = 4.dp
    val chip = 8.dp
    val code = 12.dp
    val card = 16.dp
    val field = 24.dp
    val dialog = 28.dp
}

object Size {
    val touch = 48.dp
    val listRow = 56.dp
    val appBar = 64.dp
    val chip = 24.dp
}

val LocalTeskatlColors = staticCompositionLocalOf { DarkColors }
val LocalTeskatlType = staticCompositionLocalOf { TeskatlType() }

object Teskatl {
    val colors: TeskatlColors
        @Composable @ReadOnlyComposable get() = LocalTeskatlColors.current
    val type: TeskatlType
        @Composable @ReadOnlyComposable get() = LocalTeskatlType.current
}

private fun TeskatlColors.scheme(): ColorScheme {
    val base = if (isDark) darkColorScheme() else lightColorScheme()
    return base.copy(
        primary = primary, onPrimary = onPrimary,
        primaryContainer = primaryContainer, onPrimaryContainer = onPrimaryContainer,
        secondary = primary, onSecondary = onPrimary,
        secondaryContainer = primaryContainer, onSecondaryContainer = onPrimaryContainer,
        background = surface, onBackground = onSurface,
        surface = surface, onSurface = onSurface,
        surfaceVariant = surfaceContainerHigh, onSurfaceVariant = onSurfaceVariant,
        surfaceContainerLowest = surface, surfaceContainerLow = surfaceContainer,
        surfaceContainer = surfaceContainer, surfaceContainerHigh = surfaceContainerHigh,
        surfaceContainerHighest = surfaceContainerHigh,
        inverseSurface = inverseSurface, inverseOnSurface = inverseOnSurface, inversePrimary = primary,
        outline = outline, outlineVariant = outlineVariant,
        error = error, onError = onError, errorContainer = errorContainer, onErrorContainer = onErrorContainer,
        scrim = Color.Black,
    )
}

@Composable
fun isDarkTheme(choice: ThemeChoice): Boolean = when (choice) {
    ThemeChoice.DARK -> true
    ThemeChoice.LIGHT -> false
    ThemeChoice.SYSTEM -> isSystemInDarkTheme()
}

@Composable
fun TeskatlTheme(choice: ThemeChoice = ThemeChoice.DARK, content: @Composable () -> Unit) {
    val colors = if (isDarkTheme(choice)) DarkColors else LightColors
    val type = TeskatlType()
    val typography = Typography(
        titleLarge = type.screenTitle,
        titleMedium = type.listTitle,
        bodyLarge = type.listBody,
        bodyMedium = type.body,
        bodySmall = type.label,
        labelLarge = type.button,
        labelMedium = type.labelStrong,
        labelSmall = type.label,
        headlineSmall = type.screenTitle,
    )
    CompositionLocalProvider(LocalTeskatlColors provides colors, LocalTeskatlType provides type) {
        MaterialTheme(colorScheme = colors.scheme(), typography = typography, content = content)
    }
}
