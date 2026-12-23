package io.github.alexha192.babel.sync

import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.data.HighlightRow
import io.github.alexha192.babel.data.LibraryDao
import io.github.alexha192.babel.data.OpRow
import io.github.alexha192.babel.data.SyncStateRow
import io.github.alexha192.babel.net.ApiException
import io.github.alexha192.babel.net.ApiJson
import io.github.alexha192.babel.net.BookLocator
import io.github.alexha192.babel.net.HighlightBody
import io.github.alexha192.babel.net.Op
import io.github.alexha192.babel.net.OpResult
import io.github.alexha192.babel.net.Settings
import io.github.alexha192.babel.net.SyncResponse
import io.github.alexha192.babel.repositoryRoot
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import java.io.File

private class FakeDao : LibraryDao {
    val books = LinkedHashMap<String, BookRow>()
    val highlights = LinkedHashMap<String, HighlightRow>()
    val ops = ArrayList<OpRow>()
    var state: SyncStateRow? = null

    override fun books(): Flow<List<BookRow>> = flowOf(books.values.toList())
    override suspend fun book(id: String) = books[id]
    override suspend fun allBooks() = books.values.toList()
    override suspend fun put(book: BookRow) { books[book.id] = book }
    override suspend fun deleteBook(id: String) { books.remove(id) }
    override fun highlights(bookId: String) = flowOf(highlights.values.filter { it.bookId == bookId })
    override suspend fun allHighlights() = highlights.values.toList()
    override suspend fun put(highlight: HighlightRow) { highlights[highlight.id] = highlight }
    override suspend fun deleteHighlight(id: String) { highlights.remove(id) }
    override suspend fun deleteHighlightsOf(bookId: String) { highlights.values.removeAll { it.bookId == bookId } }
    override suspend fun ops(limit: Int) = ops.take(limit)
    override suspend fun opCount() = ops.size
    override suspend fun put(op: OpRow) { ops.add(op) }
    override suspend fun deleteOp(opId: String) { ops.removeAll { it.opId == opId } }
    override suspend fun deleteOps(type: String, bookId: String) { ops.removeAll { it.type == type && it.bookId == bookId } }
    override suspend fun opCount(type: String, bookId: String) = ops.count { it.type == type && it.bookId == bookId }
    override suspend fun opCountFor(targetId: String) = ops.count { it.targetId == targetId }
    override suspend fun syncState() = state
    override fun syncStateFlow() = flowOf(state)
    override suspend fun put(state: SyncStateRow) { this.state = state }
}

class SyncEngineTest {
    private val dao = FakeDao()
    private val engine = SyncEngine(dao, { it() }, { "2027-01-05T10:00:00.000Z" })
    private val book = "00000001-0000-4000-8000-000000000001"
    private val phone = "000000d9-0000-4000-8000-0000000000d9"

    private fun golden(name: String): SyncResponse {
        val body = Json.parseToJsonElement(File(repositoryRoot, "testdata/contract/$name.json").readText())
            .jsonObject.getValue("response").jsonObject.getValue("body")
        return ApiJson.decodeFromString(SyncResponse.serializer(), body.toString())
    }

    private fun empty(cursor: String = "c9", results: List<OpResult> = emptyList()) =
        SyncResponse(cursor, false, "t", results, Settings(), emptyList(), emptyList(), emptyList())

    private fun locator(total: Double) = BookLocator("ab", 1, total)

    private fun applied(ops: List<Op>) = ops.map { OpResult(it.opId, "applied") }

    private fun first() = runBlocking { engine.run({ _, _, _ -> golden("sync_first") }, phone) }

    @Test
    fun firstSyncFillsTheLibrary() {
        first()
        assertEquals(2, dao.books.size)
        assertEquals("c2", dao.state!!.cursor)
        val row = dao.books.getValue(book)
        assertEquals(0.31, row.totalProgression, 0.0001)
        assertEquals(true, row.movedElsewhere)
        assertEquals(2, dao.highlights.size)
    }

    @Test
    fun onlyTheLatestPositionIsQueuedAndItIsNotOverwritten() = runBlocking {
        first()
        engine.turnedPage(book, locator(0.4))
        engine.turnedPage(book, locator(0.5))
        assertEquals(1, dao.ops.size)
        // The server still has the older place while ours is waiting to be sent.
        engine.run({ _, _, _ -> golden("sync_first") }, phone)
        assertEquals(0.5, dao.books.getValue(book).totalProgression, 0.0001)
    }

    @Test
    fun opsLeaveTheQueueOnlyWithAResult() = runBlocking {
        first()
        engine.turnedPage(book, locator(0.4))
        engine.run({ _, _, _ -> empty() }, phone)
        assertEquals(1, dao.ops.size)
        engine.run({ _, _, ops -> empty(results = applied(ops)) }, phone)
        assertEquals(0, dao.ops.size)
    }

    @Test
    fun finishedStaysFinishedOnlyNearTheEnd() = runBlocking {
        first()
        engine.setStatus(book, "finished")
        engine.turnedPage(book, locator(0.99))
        assertEquals("finished", dao.books.getValue(book).status)
        engine.turnedPage(book, locator(0.5))
        assertEquals("reading", dao.books.getValue(book).status)
    }

    @Test
    fun expiredCursorStartsAgainAndKeepsUnsentChanges() = runBlocking {
        first()
        val mine = HighlightBody("000000b1-0000-4000-8000-0000000000b1", "highlight", "t", locator(0.1))
        engine.putHighlight(book, mine)
        val cursors = ArrayList<String?>()
        engine.run({ cursor, _, _ ->
            cursors.add(cursor)
            if (cursor != null) throw ApiException(409, "cursor_expired")
            empty()
        }, phone)
        assertEquals(listOf("c2", null), cursors)
        assertNull(dao.books[book])
        assertEquals(1, dao.ops.size)
        assertNotNull(dao.highlights[mine.id])
    }
}
