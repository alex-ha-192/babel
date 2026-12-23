package io.github.alexha192.babel.reader

import io.github.alexha192.babel.net.BookLocator
import io.github.alexha192.babel.net.TextQuote
import org.readium.r2.shared.publication.Locator
import org.readium.r2.shared.util.Url
import org.readium.r2.shared.util.mediatype.MediaType

/** Turns Readium positions into the contract's, and back. */
class Locators(private val spine: List<String>, private val fileSha256: String) {

    /** The place in the spine of the file an href points into, or null. */
    fun indexOf(href: String): Int? =
        spine.indexOf(Spine.resolve("", href.substringBefore('#'))).takeIf { it >= 0 }

    fun toBook(locator: Locator, exactLimit: Int = EXACT_LIMIT): BookLocator? {
        val path = Spine.resolve("", locator.href.toString())
        val index = spine.indexOf(path)
        if (index < 0) return null
        val exact = locator.text.highlight
        return BookLocator(
            fileSha256 = fileSha256,
            spineIndex = index,
            href = path,
            progression = locator.locations.progression?.coerceIn(0.0, 1.0),
            totalProgression = (locator.locations.totalProgression ?: 0.0).coerceIn(0.0, 1.0),
            text = exact?.takeIf { it.isNotBlank() }?.let {
                TextQuote(
                    before = locator.text.before?.takeLastCodePoints(CONTEXT),
                    exact = it.takeCodePoints(exactLimit),
                    after = locator.text.after?.takeCodePoints(CONTEXT),
                )
            },
        )
    }

    fun toReadium(locator: BookLocator): Locator? {
        // The Kobo sends no href, so fall back to the spine number.
        val path = locator.href ?: spine.getOrNull(locator.spineIndex) ?: return null
        val url = Url.fromDecodedPath(path) ?: return null
        return Locator(
            href = url,
            mediaType = MediaType.XHTML,
            locations = Locator.Locations(
                progression = locator.progression,
                totalProgression = locator.totalProgression,
            ),
            text = Locator.Text(
                before = locator.text?.before,
                highlight = locator.text?.exact?.takeIf { it.isNotEmpty() },
                after = locator.text?.after,
            ),
        )
    }

    private fun String.takeCodePoints(count: Int): String =
        if (codePointCount(0, length) <= count) this else substring(0, offsetByCodePoints(0, count))

    private fun String.takeLastCodePoints(count: Int): String =
        if (codePointCount(0, length) <= count) this else substring(offsetByCodePoints(length, -count))

    companion object {
        const val EXACT_LIMIT = 10_000
        private const val CONTEXT = 64
    }
}
