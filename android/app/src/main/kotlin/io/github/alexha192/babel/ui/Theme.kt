package io.github.alexha192.babel.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.MaterialExpressiveTheme
import androidx.compose.material3.MotionScheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import io.github.alexha192.babel.R

val YoungSerif = FontFamily(Font(R.font.young_serif_400))
val WorkSans = FontFamily(
    Font(R.font.work_sans_400, FontWeight.Normal),
    Font(R.font.work_sans_500, FontWeight.Medium),
    Font(R.font.work_sans_600, FontWeight.SemiBold),
    Font(R.font.work_sans_700, FontWeight.Bold),
)

/* The mint scheme of the approved mockups. */
private val light = lightColorScheme(
    primary = Color(0xFF12402F),
    onPrimary = Color(0xFFFFFFFF),
    primaryContainer = Color(0xFFBDE8D6),
    onPrimaryContainer = Color(0xFF0D3329),
    secondary = Color(0xFF2F5849),
    onSecondary = Color(0xFFFFFFFF),
    secondaryContainer = Color(0xFFCDEBDD),
    onSecondaryContainer = Color(0xFF0D3329),
    background = Color(0xFFEAF6F0),
    onBackground = Color(0xFF0D3329),
    surface = Color(0xFFEAF6F0),
    onSurface = Color(0xFF0D3329),
    surfaceVariant = Color(0xFFCDEBDD),
    onSurfaceVariant = Color(0xFF476459),
    surfaceContainerLowest = Color(0xFFFFFFFF),
    surfaceContainerLow = Color(0xFFFFFFFF),
    surfaceContainer = Color(0xFFFFFFFF),
    surfaceContainerHigh = Color(0xFFE3F5EC),
    surfaceContainerHighest = Color(0xFFCDEBDD),
    outline = Color(0xFFA9C4B8),
    outlineVariant = Color(0xFFBDE0D0),
)

private val dark = darkColorScheme(
    primary = Color(0xFFBDE8D6),
    onPrimary = Color(0xFF0D3329),
    primaryContainer = Color(0xFF12402F),
    onPrimaryContainer = Color(0xFFBDE8D6),
    secondary = Color(0xFFBDE8D6),
    onSecondary = Color(0xFF0D3329),
    secondaryContainer = Color(0xFF1E4A39),
    onSecondaryContainer = Color(0xFFCDEBDD),
    background = Color(0xFF000000),
    onBackground = Color(0xFFE4F3EC),
    surface = Color(0xFF000000),
    onSurface = Color(0xFFE4F3EC),
    surfaceVariant = Color(0xFF1E4A39),
    onSurfaceVariant = Color(0xFF9DB8AC),
    surfaceContainerLowest = Color(0xFF0F1915),
    surfaceContainerLow = Color(0xFF14211B),
    surfaceContainer = Color(0xFF14211B),
    surfaceContainerHigh = Color(0xFF1B2B24),
    surfaceContainerHighest = Color(0xFF1E4A39),
    outline = Color(0xFF3F5A4E),
    outlineVariant = Color(0xFF2A4F40),
)

private fun typography(): Typography {
    val base = Typography()
    fun TextStyle.work() = copy(fontFamily = WorkSans)
    fun TextStyle.serif() = copy(fontFamily = YoungSerif, fontWeight = FontWeight.Normal)
    return Typography(
        displayLarge = base.displayLarge.serif(),
        displayMedium = base.displayMedium.serif(),
        displaySmall = base.displaySmall.serif(),
        headlineLarge = base.headlineLarge.serif(),
        headlineMedium = base.headlineMedium.serif(),
        headlineSmall = base.headlineSmall.serif(),
        titleLarge = base.titleLarge.serif(),
        titleMedium = base.titleMedium.work(),
        titleSmall = base.titleSmall.work(),
        bodyLarge = base.bodyLarge.work(),
        bodyMedium = base.bodyMedium.work(),
        bodySmall = base.bodySmall.work(),
        labelLarge = base.labelLarge.work(),
        labelMedium = base.labelMedium.work(),
        labelSmall = base.labelSmall.work(),
    )
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun BabelTheme(content: @Composable () -> Unit) {
    // Compose follows the system's "remove animations" setting for these springs.
    MaterialExpressiveTheme(
        colorScheme = if (isSystemInDarkTheme()) dark else light,
        motionScheme = MotionScheme.expressive(),
        typography = typography(),
        content = content,
    )
}
