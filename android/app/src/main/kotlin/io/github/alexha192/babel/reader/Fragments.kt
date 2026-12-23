package io.github.alexha192.babel.reader

import java.net.URLDecoder

/**
 * Readium 3.4.0 writes a link's decoded fragment, unescaped, into JavaScript that it evaluates
 * (`readium.scrollToId("...")`), where the content policy does not apply. Only fragments that
 * cannot leave that string may reach it.
 */
object Fragments {
    private val safe = Regex("[\\p{L}\\p{M}\\p{N}_.:-]*")

    fun isSafe(url: String): Boolean {
        if ('#' !in url) return true
        val fragment = url.substringAfter('#').replace("+", "%2B")
        val decoded = runCatching { URLDecoder.decode(fragment, "UTF-8") }.getOrNull() ?: return false
        return safe.matches(decoded)
    }

    /** The address unchanged if its fragment is safe, otherwise without it. */
    fun clean(url: String): String = if (isSafe(url)) url else url.substringBefore('#')
}
