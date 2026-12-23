@file:OptIn(org.readium.r2.shared.ExperimentalReadiumApi::class)

package io.github.alexha192.babel.reader

import android.content.Context
import org.readium.r2.navigator.epub.EpubNavigatorFragment
import org.readium.r2.navigator.epub.EpubPreferences
import org.readium.r2.navigator.epub.css.FontStyle
import org.readium.r2.navigator.epub.css.FontWeight
import org.readium.r2.navigator.preferences.Color
import org.readium.r2.navigator.preferences.FontFamily
import org.readium.r2.navigator.preferences.Theme

enum class PageColour(val label: String, val background: Long, val text: Long, val theme: Theme) {
    Day("Day", 0xFFFFFFFF, 0xFF0D3329, Theme.LIGHT),
    Dusk("Dusk", 0xFFE4E0CF, 0xFF2B2A20, Theme.LIGHT),
    Night("Night", 0xFF000000, 0xFFDCEBE4, Theme.DARK),
}

/** The reading fonts, all under the Open Font License and shipped in the app. */
enum class ReadingFont(val label: String, val family: String, val file: String) {
    Literata("Literata", "Literata", "literata"),
    SourceSerif("Source Serif", "Source Serif 4", "source_serif_4"),
    Merriweather("Merriweather", "Merriweather", "merriweather"),
    Bitter("Bitter", "Bitter", "bitter"),
    Atkinson("Atkinson", "Atkinson Hyperlegible", "atkinson_hyperlegible"),
    WorkSans("Work Sans", "Work Sans", "work_sans"),
}

data class ReaderStyle(
    val font: ReadingFont = ReadingFont.Literata,
    val size: Int = DEFAULT_SIZE,
    val colour: PageColour = PageColour.Day,
) {
    fun preferences() = EpubPreferences(
        fontFamily = FontFamily(font.family),
        fontSize = size.toDouble() / DEFAULT_SIZE,
        theme = colour.theme,
        backgroundColor = Color(colour.background.toInt()),
        textColor = Color(colour.text.toInt()),
        scroll = false,
    )

    fun save(context: Context) {
        prefs(context).edit()
            .putString("font", font.name)
            .putInt("size", size)
            .putString("colour", colour.name)
            .apply()
    }

    companion object {
        const val DEFAULT_SIZE = 18
        val SIZES = 14..28

        private fun prefs(context: Context) = context.getSharedPreferences("reader", Context.MODE_PRIVATE)

        fun load(context: Context, night: Boolean): ReaderStyle {
            val prefs = prefs(context)
            return ReaderStyle(
                font = ReadingFont.entries.firstOrNull { it.name == prefs.getString("font", null) }
                    ?: ReadingFont.Literata,
                size = prefs.getInt("size", DEFAULT_SIZE).coerceIn(SIZES),
                colour = PageColour.entries.firstOrNull { it.name == prefs.getString("colour", null) }
                    ?: if (night) PageColour.Night else PageColour.Day,
            )
        }

        fun navigatorConfiguration() = EpubNavigatorFragment.Configuration {
            servedAssets = listOf("fonts/.*")
            for (font in ReadingFont.entries) {
                addFontFamilyDeclaration(FontFamily(font.family)) {
                    if (font == ReadingFont.WorkSans) {
                        face(font.file, FontStyle.NORMAL, FontWeight.NORMAL)
                        face(font.file, FontStyle.NORMAL, FontWeight.BOLD)
                    } else {
                        for (style in FontStyle.entries) {
                            face(font.file, style, FontWeight.NORMAL)
                            face(font.file, style, FontWeight.BOLD)
                        }
                    }
                }
            }
        }

        private fun org.readium.r2.navigator.epub.css.MutableFontFamilyDeclaration.face(
            file: String,
            style: FontStyle,
            weight: FontWeight,
        ) {
            val suffix = if (style == FontStyle.ITALIC) "_italic" else ""
            addFontFace {
                addSource("fonts/${file}_${weight.value}$suffix.ttf")
                setFontStyle(style)
                setFontWeight(weight)
            }
        }
    }
}
