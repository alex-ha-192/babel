package io.github.alexha192.babel.reader

import io.github.alexha192.babel.net.BookLocator
import kotlin.math.abs
import kotlin.math.max

/** The page on screen: where it starts in its chapter file and how much of the file it shows. */
data class PageSpan(
    val spineIndex: Int,
    val start: Double,
    val span: Double,
    val total: Double,
) {
    /**
     * Whether a place is on this page. Going by the span, not the exact start, keeps a bookmark on its
     * page after the text size changes, and finds one made on another device.
     */
    fun holds(place: BookLocator): Boolean {
        if (place.spineIndex != spineIndex) return false
        val at = place.progression ?: return abs(place.totalProgression - total) < SLACK
        return at >= start - SLACK && at < start + max(span, 2 * SLACK) - SLACK
    }

    private companion object {
        const val SLACK = 0.0005
    }
}
