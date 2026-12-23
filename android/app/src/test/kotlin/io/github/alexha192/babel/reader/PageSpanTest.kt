package io.github.alexha192.babel.reader

import io.github.alexha192.babel.net.BookLocator
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PageSpanTest {
    private val page = PageSpan(spineIndex = 2, start = 0.2, span = 0.1, total = 0.5)

    private fun place(spine: Int, at: Double?, total: Double = 0.5) =
        BookLocator("0".repeat(64), spine, total, progression = at)

    @Test
    fun holdsWhatStartsOnThePageAndNothingElse() {
        assertTrue(page.holds(place(2, 0.2)))
        assertTrue(page.holds(place(2, 0.25)))
        assertFalse(page.holds(place(2, 0.3)))
        assertFalse(page.holds(place(2, 0.19)))
        assertFalse(page.holds(place(1, 0.2)))
    }

    @Test
    fun aPageOfUnknownSizeStillHoldsItsOwnStart() {
        assertTrue(page.copy(span = 0.0).holds(place(2, 0.2)))
        assertFalse(page.copy(span = 0.0).holds(place(2, 0.22)))
    }

    @Test
    fun aPlaceWithoutProgressionGoesByTheWholeBook() {
        assertTrue(page.holds(place(2, null, total = 0.5)))
        assertFalse(page.holds(place(2, null, total = 0.6)))
    }
}
