package io.github.alexha192.babel.sync

import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.data.HighlightRow
import io.github.alexha192.babel.data.LibraryDao
import io.github.alexha192.babel.data.OpRow
import io.github.alexha192.babel.data.SyncStateRow
import io.github.alexha192.babel.net.ApiException
import io.github.alexha192.babel.net.ApiJson
import io.github.alexha192.babel.net.Book
import io.github.alexha192.babel.net.BookLocator
import io.github.alexha192.babel.net.HighlightBody
import io.github.alexha192.babel.net.HighlightChange
import io.github.alexha192.babel.net.Op
import io.github.alexha192.babel.net.Reading
import io.github.alexha192.babel.net.SyncResponse
import java.time.Instant
import java.time.temporal.ChronoUnit
import java.util.UUID

private val uuid = Regex("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
private val sha256 = Regex("^[0-9a-f]{64}$")

fun now(): String = Instant.now().truncatedTo(ChronoUnit.MILLIS).toString()

/**
 * The offline queue and the one sync request (contract.md, "Sync").
 *
 * [transaction] must run its block atomically: what a response brings and the new cursor are saved
 * together.
 */
class SyncEngine(
    private val dao: LibraryDao,
    private val transaction: suspend (suspend () -> Unit) -> Unit,
    private val clock: () -> String = ::now,
) {
    fun interface Server {
        suspend fun sync(cursor: String?, clientNow: String, ops: List<Op>): SyncResponse
    }

    /** Sends queued changes and collects everything new. [deviceId] is this phone's. */
    suspend fun run(server: Server, deviceId: String) {
        var cursor = dao.syncState()?.cursor
        var full = cursor == null
        var restarted = false
        val seenBooks = HashSet<String>()
        val seenHighlights = HashSet<String>()
        while (true) {
            val ops = dao.ops(MAX_OPS).map { ApiJson.decodeFromString(Op.serializer(), it.json) }
            val response = try {
                server.sync(cursor, clock(), ops)
            } catch (e: ApiException) {
                if (e.code != "cursor_expired" || restarted) throw e
                restarted = true
                full = true
                cursor = null
                seenBooks.clear()
                seenHighlights.clear()
                continue
            }
            val sent = ops.mapTo(HashSet()) { it.opId }
            val last = !response.more
            transaction {
                response.results.filter { it.opId in sent }.forEach { dao.deleteOp(it.opId) }
                response.books.forEach { apply(it) }
                response.reading.forEach { apply(it, deviceId) }
                response.highlights.forEach { apply(it) }
                response.books.forEach { seenBooks.add(it.id) }
                response.highlights.forEach { seenHighlights.add(it.id) }
                // After starting again from nothing, whatever the server did not mention is gone.
                if (full && last) prune(seenBooks, seenHighlights)
                dao.put(
                    SyncStateRow(
                        origin = dao.syncState()?.origin,
                        cursor = if (full && !last) null else response.cursor,
                        opds = response.settings.opds,
                        koreaderSync = response.settings.koreaderSync,
                    ),
                )
            }
            // Stop if the server neither moves on nor takes anything, rather than looping.
            val progressed = response.cursor != cursor || response.results.isNotEmpty()
            cursor = response.cursor
            if (!progressed || (last && (ops.size < MAX_OPS))) return
        }
    }

    private suspend fun prune(books: Set<String>, highlights: Set<String>) {
        dao.allBooks().filter { it.id !in books }.forEach { dao.deleteBook(it.id) }
        dao.allHighlights()
            .filter { it.id !in highlights && dao.opCountFor(it.id) == 0 }
            .forEach { dao.deleteHighlight(it.id) }
    }

    private suspend fun apply(book: Book) {
        // IDs become file names, so anything that isn't a UUID is ignored.
        if (!uuid.matches(book.id)) return
        if (book.deleted) {
            dao.deleteBook(book.id)
            dao.deleteHighlightsOf(book.id)
            return
        }
        val file = book.file ?: return
        if (!sha256.matches(file.sha256)) return
        val old = dao.book(book.id)
        val row = old ?: BookRow(
            id = book.id, title = "", authors = "", sortTitle = "", description = null, year = null,
            addedAt = "", coverVersion = 0, sha256 = file.sha256, size = file.size,
        )
        dao.put(
            row.copy(
                title = book.title.orEmpty(),
                authors = book.authors.joinToString("\n"),
                sortTitle = book.sortTitle ?: book.title.orEmpty().lowercase(),
                description = book.description,
                year = book.year,
                addedAt = book.addedAt.orEmpty(),
                coverVersion = book.coverVersion,
                sha256 = file.sha256,
                size = file.size,
            ),
        )
    }

    private suspend fun apply(reading: Reading, deviceId: String) {
        val row = dao.book(reading.bookId) ?: return
        var next = row
        if (dao.opCount("status", row.id) == 0) {
            next = next.copy(status = reading.status, statusAt = reading.statusAt)
        }
        val locator = reading.locator
        // A position still waiting to be sent is newer than what the server had.
        if (locator != null && dao.opCount("position", row.id) == 0) {
            val json = ApiJson.encodeToString(BookLocator.serializer(), locator)
            next = next.copy(
                locator = json,
                totalProgression = locator.totalProgression.coerceIn(0.0, 1.0),
                readAt = reading.readAt,
                movedElsewhere = row.movedElsewhere || (reading.deviceId != deviceId && json != row.locator),
            )
        }
        dao.put(next)
    }

    private suspend fun apply(change: HighlightChange) {
        if (!uuid.matches(change.id) || dao.opCountFor(change.id) > 0) return
        val body = change.highlight
        if (change.deleted || body == null) {
            dao.deleteHighlight(change.id)
        } else {
            dao.put(row(change.bookId, body.copy(id = change.id), change.updatedAt))
        }
    }

    private fun row(bookId: String, body: HighlightBody, updatedAt: String) = HighlightRow(
        id = body.id,
        bookId = bookId,
        kind = body.kind,
        color = body.color,
        style = body.style,
        note = body.note,
        createdAt = body.createdAt,
        updatedAt = updatedAt,
        locator = ApiJson.encodeToString(BookLocator.serializer(), body.locator),
    )

    /** Call only after the reader turned the page: opening or being moved creates nothing. */
    suspend fun turnedPage(bookId: String, locator: BookLocator) = transaction {
        val book = dao.book(bookId) ?: return@transaction
        val at = clock()
        val status = when {
            book.status == "finished" && locator.totalProgression > 0.98 -> "finished"
            else -> "reading"
        }
        dao.put(
            book.copy(
                locator = ApiJson.encodeToString(BookLocator.serializer(), locator),
                totalProgression = locator.totalProgression,
                readAt = at,
                status = status,
                movedElsewhere = false,
            ),
        )
        // Only the latest position of a book is worth sending.
        dao.deleteOps("position", bookId)
        enqueue(Op(newId(), "position", bookId, at, locator = locator.forRequest()), null)
    }

    suspend fun setStatus(bookId: String, status: String) = transaction {
        val book = dao.book(bookId) ?: return@transaction
        val at = clock()
        dao.put(book.copy(status = status, statusAt = at))
        dao.deleteOps("status", bookId)
        enqueue(Op(newId(), "status", bookId, at, status = status), null)
    }

    suspend fun putHighlight(bookId: String, body: HighlightBody) = transaction {
        val at = clock()
        val clean = body.copy(
            note = body.note?.take(MAX_TEXT),
            locator = body.locator.forRequest(),
        )
        dao.put(row(bookId, clean, at))
        enqueue(Op(newId(), "highlight_put", bookId, at, highlight = clean), body.id)
    }

    suspend fun deleteHighlight(bookId: String, highlightId: String) = transaction {
        dao.deleteHighlight(highlightId)
        enqueue(Op(newId(), "highlight_delete", bookId, clock(), highlightId = highlightId), highlightId)
    }

    private suspend fun enqueue(op: Op, targetId: String?) {
        dao.put(
            OpRow(
                opId = op.opId,
                type = op.type,
                bookId = op.bookId,
                targetId = targetId,
                json = ApiJson.encodeToString(Op.serializer(), op),
            ),
        )
    }

    private fun newId() = UUID.randomUUID().toString()

    companion object {
        const val MAX_OPS = 200
        private const val MAX_TEXT = 10_000
    }
}
