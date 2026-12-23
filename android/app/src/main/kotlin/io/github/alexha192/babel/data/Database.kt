package io.github.alexha192.babel.data

import android.content.Context
import androidx.room.Dao
import androidx.room.Database
import androidx.room.Entity
import androidx.room.PrimaryKey
import androidx.room.Query
import androidx.room.Room
import androidx.room.RoomDatabase
import androidx.room.Upsert
import kotlinx.coroutines.flow.Flow

@Entity(tableName = "books")
data class BookRow(
    @PrimaryKey val id: String,
    val title: String,
    /** One author per line. */
    val authors: String,
    val sortTitle: String,
    val description: String?,
    val year: Int?,
    val addedAt: String,
    val coverVersion: Int,
    val sha256: String,
    val size: Long,
    /** SHA-256 of the file on this phone, or null if it isn't downloaded. */
    val downloadedSha256: String? = null,
    val status: String = "not_started",
    val statusAt: String? = null,
    val readAt: String? = null,
    /** JSON [io.github.alexha192.babel.net.BookLocator]. */
    val locator: String? = null,
    val totalProgression: Double = 0.0,
    /** Set when another device moved the position, until the reader has seen it. */
    val movedElsewhere: Boolean = false,
    val lastOpenedAt: Long = 0,
)

@Entity(tableName = "highlights")
data class HighlightRow(
    @PrimaryKey val id: String,
    val bookId: String,
    val kind: String,
    val color: String,
    val style: String,
    val note: String?,
    val createdAt: String,
    val updatedAt: String,
    val locator: String,
)

@Entity(tableName = "ops")
data class OpRow(
    @PrimaryKey(autoGenerate = true) val seq: Long = 0,
    val opId: String,
    val type: String,
    val bookId: String,
    /** The highlight the op is about, if any. */
    val targetId: String?,
    val json: String,
)

@Entity(tableName = "sync_state")
data class SyncStateRow(
    @PrimaryKey val id: Int = 0,
    val cursor: String?,
    val opds: Boolean = false,
    val koreaderSync: Boolean = true,
    /** The server that the books and any unsent changes belong to. */
    val origin: String? = null,
)

@Dao
interface LibraryDao {
    @Query("SELECT * FROM books ORDER BY sortTitle, title")
    fun books(): Flow<List<BookRow>>

    @Query("SELECT * FROM books WHERE id = :id")
    suspend fun book(id: String): BookRow?

    @Query("SELECT * FROM books")
    suspend fun allBooks(): List<BookRow>

    @Upsert
    suspend fun put(book: BookRow)

    @Query("DELETE FROM books WHERE id = :id")
    suspend fun deleteBook(id: String)

    @Query("SELECT * FROM highlights WHERE bookId = :bookId ORDER BY createdAt")
    fun highlights(bookId: String): Flow<List<HighlightRow>>

    @Query("SELECT * FROM highlights")
    suspend fun allHighlights(): List<HighlightRow>

    @Upsert
    suspend fun put(highlight: HighlightRow)

    @Query("DELETE FROM highlights WHERE id = :id")
    suspend fun deleteHighlight(id: String)

    @Query("DELETE FROM highlights WHERE bookId = :bookId")
    suspend fun deleteHighlightsOf(bookId: String)

    @Query("SELECT * FROM ops ORDER BY seq LIMIT :limit")
    suspend fun ops(limit: Int): List<OpRow>

    @Query("SELECT COUNT(*) FROM ops")
    suspend fun opCount(): Int

    @Upsert
    suspend fun put(op: OpRow)

    @Query("DELETE FROM ops WHERE opId = :opId")
    suspend fun deleteOp(opId: String)

    @Query("DELETE FROM ops WHERE type = :type AND bookId = :bookId")
    suspend fun deleteOps(type: String, bookId: String)

    @Query("SELECT COUNT(*) FROM ops WHERE type = :type AND bookId = :bookId")
    suspend fun opCount(type: String, bookId: String): Int

    @Query("SELECT COUNT(*) FROM ops WHERE targetId = :targetId")
    suspend fun opCountFor(targetId: String): Int

    @Query("SELECT * FROM sync_state WHERE id = 0")
    suspend fun syncState(): SyncStateRow?

    @Query("SELECT * FROM sync_state WHERE id = 0")
    fun syncStateFlow(): Flow<SyncStateRow?>

    @Upsert
    suspend fun put(state: SyncStateRow)
}

@Database(
    entities = [BookRow::class, HighlightRow::class, OpRow::class, SyncStateRow::class],
    version = 1,
    exportSchema = false,
)
abstract class LibraryDatabase : RoomDatabase() {
    abstract fun library(): LibraryDao

    companion object {
        fun open(context: Context): LibraryDatabase =
            Room.databaseBuilder(context, LibraryDatabase::class.java, "library.db").build()
    }
}
