package io.github.alexha192.babel

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.Build
import io.github.alexha192.babel.data.Account
import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.data.SyncStateRow
import io.github.alexha192.babel.net.ApiException
import io.github.alexha192.babel.net.BabelClient
import io.github.alexha192.babel.net.DeviceRequest
import io.github.alexha192.babel.net.ServerAddress
import io.github.alexha192.babel.sync.SyncWorker
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException

/** What the screens do: connect, sync, download, disconnect. */
class Library(private val app: BabelApp) {
    private companion object {
        const val MAX_COVER_SIDE = 2_048
    }

    val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val dao get() = app.database.library()
    private val syncing = Mutex()
    private val downloading = Mutex()
    private var delayedSync: Job? = null
    private var lastPageSync = 0L
    private val jobs = HashMap<String, Job>()

    private val _downloads = MutableStateFlow<Map<String, Float>>(emptyMap())

    /** Books being fetched or waiting, with the share already here. */
    val downloads = _downloads.asStateFlow()

    private val _problem = MutableStateFlow<String?>(null)
    val problem = _problem.asStateFlow()

    fun dismissProblem() {
        _problem.value = null
    }

    suspend fun client(): Pair<BabelClient, Account>? {
        val account = app.accounts.current() ?: return null
        val origin = ServerAddress.clean(account.origin) ?: return null
        return BabelClient(origin, account.token) to account
    }

    /** Returns a message for the connect screen, or null on success. */
    suspend fun connect(address: String, username: String, secret: String): String? {
        val origin = ServerAddress.clean(address) ?: return "Enter an https address."
        return try {
            val response = BabelClient(origin, null).connect(
                DeviceRequest(username.trim(), secret, "phone", Build.MODEL.take(64), BuildConfig.VERSION_NAME),
            )
            forgetOtherServer(origin.toString())
            app.accounts.save(Account(origin.toString(), response.token, response.device.id))
            syncNow()
            null
        } catch (e: ApiException) {
            when {
                e.code == "wrong_credentials" -> "That user name or password is wrong."
                e.status == 429 -> "Too many tries. Wait a while, then try again."
                else -> "The server refused (${e.status})."
            }
        } catch (e: IOException) {
            "Couldn't reach that address securely."
        }
    }

    /** Unsent changes and books belong to the server they came from, and go nowhere else. */
    private suspend fun forgetOtherServer(origin: String) = syncing.withLock {
        val previous = dao.syncState()?.origin
        if (previous != null && previous != origin) wipe()
        val state = dao.syncState() ?: SyncStateRow(cursor = null)
        dao.put(state.copy(origin = origin))
    }

    private suspend fun wipe() = withContext(Dispatchers.IO) {
        app.database.clearAllTables()
        File(app.filesDir, "books").deleteRecursively()
        File(app.cacheDir, "covers").deleteRecursively()
    }

    /** True if everything was sent and received. */
    suspend fun sync(): Boolean = syncing.withLock {
        val (client, account) = client() ?: return true
        try {
            app.sync.run({ cursor, at, ops -> client.sync(cursor, at, ops) }, account.deviceId)
            removeStaleFiles()
            true
        } catch (e: ApiException) {
            // Books and unsent changes stay; only the token goes (A-14).
            if (e.isSignedOut) app.accounts.clear()
            false
        } catch (e: IOException) {
            SyncWorker.retryWhenConnected(app)
            false
        }
    }

    fun syncNow() {
        scope.launch { sync() }
    }

    /** A sync the person asked for, which therefore says when it didn't work. */
    suspend fun refresh(): Boolean {
        val done = sync()
        if (!done) _problem.value = "Couldn't reach the server. What is on this phone is unchanged."
        return done
    }

    fun setStatus(bookId: String, status: String) {
        scope.launch {
            app.sync.setStatus(bookId, status)
            sync()
        }
    }

    /** Frees the space. The book, its place and its marks stay in the library. */
    fun removeDownload(bookId: String) {
        stop(bookId)
        scope.launch(Dispatchers.IO) {
            app.bookFile(bookId).delete()
            File(app.bookFile(bookId).path + ".part").delete()
            dao.book(bookId)?.let { dao.put(it.copy(downloadedSha256 = null)) }
        }
    }

    /** 10 s after the last page turn, at most once a minute. */
    fun syncAfterPageTurn() {
        delayedSync?.cancel()
        delayedSync = scope.launch {
            val wait = maxOf(10_000, lastPageSync + 60_000 - System.currentTimeMillis())
            delay(wait)
            lastPageSync = System.currentTimeMillis()
            sync()
        }
        SyncWorker.schedule(app)
    }

    fun download(book: BookRow) {
        synchronized(jobs) {
            if (jobs[book.id]?.isActive == true) return
            _downloads.update { it + (book.id to 0f) }
            jobs[book.id] = scope.launch(Dispatchers.IO) {
                try {
                    // One at a time.
                    downloading.withLock {
                        val (client, _) = client() ?: return@withLock
                        client.download(book.id, book.size, book.sha256, app.bookFile(book.id)) { have ->
                            _downloads.update { it + (book.id to have.toFloat() / book.size) }
                        }
                        dao.book(book.id)?.let { dao.put(it.copy(downloadedSha256 = book.sha256)) }
                    }
                } catch (e: IOException) {
                    if (e is ApiException && e.isSignedOut) app.accounts.clear()
                    _problem.value = "A download didn't finish. Try again to carry on."
                } finally {
                    _downloads.update { it - book.id }
                }
            }
        }
    }

    /** Stops a download. What has arrived is kept so it can resume. */
    fun stop(bookId: String) {
        synchronized(jobs) { jobs.remove(bookId) }?.cancel()
        _downloads.update { it - bookId }
    }

    private suspend fun removeStaleFiles() {
        val ids = dao.allBooks().mapTo(HashSet()) { it.id }
        File(app.filesDir, "books").listFiles()
            ?.filter { it.name.substringBefore('.') !in ids }
            ?.forEach { it.delete() }
    }

    suspend fun cover(book: BookRow, variant: String): Bitmap? = withContext(Dispatchers.IO) {
        if (book.coverVersion == 0) return@withContext null
        val folder = File(app.cacheDir, "covers").apply { mkdirs() }
        val file = File(folder, "${book.id}-$variant-${book.coverVersion}.jpg")
        if (!file.exists()) {
            val (client, _) = client() ?: return@withContext null
            try {
                file.writeBytes(client.cover(book.id, variant, book.coverVersion))
            } catch (e: IOException) {
                return@withContext null
            }
        }
        // Read the size first: decoding an enormous picture would take the app down.
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.path, bounds)
        if (bounds.outWidth !in 1..MAX_COVER_SIDE || bounds.outHeight !in 1..MAX_COVER_SIDE) {
            return@withContext null
        }
        BitmapFactory.decodeFile(file.path)
    }

    /** Deletes the token, the books and the database. */
    suspend fun disconnect() {
        synchronized(jobs) { jobs.values.forEach { it.cancel() }; jobs.clear() }
        delayedSync?.cancel()
        syncing.withLock {
            try {
                client()?.first?.disconnect()
            } catch (e: IOException) {
                // The server can't be told. The token is deleted here all the same.
            }
            app.accounts.clear()
            wipe()
        }
    }
}
