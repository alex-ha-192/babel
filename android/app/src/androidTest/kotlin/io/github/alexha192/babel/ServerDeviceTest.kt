package io.github.alexha192.babel

import android.content.Intent
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.view.WindowManager
import android.view.accessibility.AccessibilityNodeInfo
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.net.ApiJson
import io.github.alexha192.babel.net.BabelClient
import io.github.alexha192.babel.net.BookLocator
import io.github.alexha192.babel.net.DeviceRequest
import io.github.alexha192.babel.net.DeviceResponse
import io.github.alexha192.babel.net.HighlightBody
import io.github.alexha192.babel.net.Op
import io.github.alexha192.babel.net.ServerAddress
import io.github.alexha192.babel.net.TextQuote
import io.github.alexha192.babel.reader.ReaderActivity
import io.github.alexha192.babel.sync.now
import io.github.alexha192.babel.ui.MainActivity
import java.util.UUID
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith

/**
 * The app against a real `babel serve --dev` on the machine that runs the emulator: connect,
 * download, position and highlight sync both ways, A-3 and A-14.
 *
 * Needs the server's address and password as instrumentation arguments, and its development
 * authority installed on the emulator. CI does both and fails if this did not run.
 */
@RunWith(AndroidJUnit4::class)
class ServerDeviceTest {

    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val context = instrumentation.targetContext
    private val app = context.babel
    private val dao get() = app.database.library()

    @Test
    fun theWholeWayRoundWithARealServer() {
        val arguments = InstrumentationRegistry.getArguments()
        val address = arguments.getString("babelServer")
        val password = arguments.getString("babelPassword")
        assumeTrue("no server was given", address != null && password != null)
        address!!
        password!!
        val origin = ServerAddress.clean(address)!!

        runBlocking { app.library.disconnect() }
        assertNull(runBlocking { app.library.connect(address, USER, password) })
        assertTrue(runBlocking { app.library.sync() })
        val account = runBlocking { app.accounts.current() }!!

        // A-3: the password was used once. It is in no file of the app and not in the log.
        assertNotStored(password)

        val book = runBlocking { dao.allBooks() }.single { it.title == "Moby-Dick" }
        app.library.download(book)
        waitFor("the download") { current(book).downloadedSha256 == book.sha256 }
        assertEquals(book.sha256, BabelClient.sha256Of(app.bookFile(book.id)))

        // A second device, speaking to the same server.
        val other: DeviceResponse = runBlocking {
            BabelClient(origin, null).connect(DeviceRequest(USER, password, "phone", "second", "test"))
        }
        val second = BabelClient(origin, other.token)

        // Turn a page in the reader, and the second device hears where the phone is.
        val intent = Intent(context, ReaderActivity::class.java).putExtra(ReaderActivity.BOOK_ID, book.id)
        ActivityScenario.launch<ReaderActivity>(intent).use { scenario ->
            SystemClock.sleep(5_000)
            var turns = 0
            waitFor("a position to send") {
                if (turns++ % 15 == 0) scenario.onActivity { it.turnForward() }
                current(book).totalProgression > 0.0
            }
        }
        waitFor("the position to reach the server") {
            runBlocking { app.library.sync() }
            runBlocking { second.sync(null, now(), emptyList()) }.reading
                .any { it.bookId == book.id && it.deviceId == account.deviceId && (it.locator?.totalProgression ?: 0.0) > 0.0 }
        }

        // The other way: the second device reads on and marks a line.
        val there = BookLocator(book.sha256, 1, 0.6, progression = 0.2)
        val mark = HighlightBody(
            id = uuid(), kind = "highlight", createdAt = now(), note = "from the other one",
            locator = BookLocator(book.sha256, 0, 0.1, text = TextQuote(exact = "Call me Ishmael.")),
        )
        SystemClock.sleep(1_100) // The newer position must be newer by the server's clock too.
        val sent = runBlocking {
            second.sync(
                null,
                now(),
                listOf(
                    Op(uuid(), "position", book.id, now(), locator = there),
                    Op(uuid(), "highlight_put", book.id, now(), highlight = mark),
                ),
            )
        }
        assertEquals(listOf("applied", "applied"), sent.results.map { it.outcome })
        assertTrue(runBlocking { app.library.sync() })
        val moved = current(book)
        assertEquals(1, ApiJson.decodeFromString(BookLocator.serializer(), moved.locator!!).spineIndex)
        assertTrue(moved.movedElsewhere)
        assertEquals(mark.note, runBlocking { dao.allHighlights() }.single { it.id == mark.id }.note)

        // And a mark made here arrives there.
        val own = mark.copy(id = uuid(), createdAt = now(), note = "from the phone")
        runBlocking { app.sync.putHighlight(book.id, own) }
        assertTrue(runBlocking { app.library.sync() })
        assertTrue(
            runBlocking { second.sync(null, now(), emptyList()) }.highlights
                .any { it.id == own.id && it.highlight?.note == own.note },
        )

        // A-14: the server drops this phone. Sync stops and the token goes; the rest stays.
        runBlocking {
            BabelClient(origin, account.token).disconnect()
            app.sync.setStatus(book.id, "finished")
        }
        assertFalse(runBlocking { app.library.sync() })
        assertNull(runBlocking { app.accounts.current() })
        assertTrue(app.bookFile(book.id).exists())
        assertNotNull(runBlocking { dao.book(book.id) })
        assertTrue(runBlocking { dao.opCount() } > 0)
        ActivityScenario.launch(MainActivity::class.java).use { scenario ->
            waitFor("the connect screen") { onScreen("Connect to your library") && onScreen("Your books are still here") }
            // A-3: no screenshots or recent-apps picture of the password box.
            scenario.onActivity {
                assertTrue(it.window.attributes.flags and WindowManager.LayoutParams.FLAG_SECURE != 0)
            }
        }

        // Connecting again sends what was waiting.
        assertNull(runBlocking { app.library.connect(address, USER, password) })
        waitFor("the queued change to be sent") {
            runBlocking { app.library.sync() }
            runBlocking { dao.opCount() } == 0
        }
        assertNotStored(password)

        // "Disconnect" removes the token, the books and the database.
        runBlocking { app.library.disconnect() }
        assertNull(runBlocking { app.accounts.current() })
        assertFalse(app.bookFile(book.id).exists())
        assertTrue(runBlocking { dao.allBooks() }.isEmpty())
        assertTrue(runBlocking { dao.allHighlights() }.isEmpty())
        assertEquals(0, runBlocking { dao.opCount() })
        runBlocking { second.disconnect() }
    }

    private fun current(book: BookRow) = runBlocking { dao.book(book.id) }!!

    private fun uuid() = UUID.randomUUID().toString()

    private fun assertNotStored(secret: String) {
        val forms = listOf(Charsets.UTF_8, Charsets.UTF_16LE, Charsets.UTF_16BE)
            .map { secret.toByteArray(it).toString(Charsets.ISO_8859_1) }
        val files = context.dataDir.walk().filter { it.isFile }.toList()
        assertTrue("the search found no account file", files.any { it.name == "account.bin" })
        for (file in files) {
            val text = file.readBytes().toString(Charsets.ISO_8859_1)
            assertTrue("the password is in ${file.name}", forms.none { it in text })
        }
        val log = ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand("logcat -d"),
        ).bufferedReader().use { it.readText() }
        assertFalse("the password is in the log", secret in log)
    }

    /** Walks the tree itself: Compose does not answer findAccessibilityNodeInfosByText. */
    private fun onScreen(text: String): Boolean {
        fun search(node: AccessibilityNodeInfo?): Boolean = node != null &&
            (
                node.text?.contains(text) == true || node.contentDescription?.contains(text) == true ||
                    (0 until node.childCount).any { search(node.getChild(it)) }
                )
        return search(instrumentation.uiAutomation.rootInActiveWindow)
    }

    private fun waitFor(what: String, condition: () -> Boolean) {
        val end = SystemClock.elapsedRealtime() + 60_000
        while (SystemClock.elapsedRealtime() < end) {
            if (condition()) return
            SystemClock.sleep(200)
        }
        throw AssertionError("timed out waiting for $what")
    }

    private companion object {
        const val USER = "reader"
    }
}
