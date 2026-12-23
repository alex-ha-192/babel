package io.github.alexha192.babel

import android.app.Activity
import android.app.Instrumentation
import android.content.Context
import android.content.Intent
import android.media.AudioManager
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.view.accessibility.AccessibilityNodeInfo
import android.webkit.WebView
import androidx.lifecycle.lifecycleScope
import androidx.test.core.app.ActivityScenario
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.alexha192.babel.data.Account
import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.data.HighlightRow
import io.github.alexha192.babel.reader.Panel
import io.github.alexha192.babel.reader.ReaderActivity
import io.github.alexha192.babel.ui.MainActivity
import java.io.File
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.ServerSocket
import java.util.UUID
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.atomic.AtomicInteger
import java.util.zip.ZipEntry
import java.util.zip.ZipOutputStream
import kotlin.concurrent.thread
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith

/** A-7, A-8 and A-2's volume keys, in the device's own WebView. */
@RunWith(AndroidJUnit4::class)
class ReaderDeviceTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val instrumentation = InstrumentationRegistry.getInstrumentation()

    /* Anything the page manages to send arrives here. */
    private val connections = AtomicInteger()
    private val listener = ServerSocket(0).also { socket ->
        thread(isDaemon = true) {
            while (!socket.isClosed) {
                runCatching { socket.accept().also { connections.incrementAndGet() }.close() }
            }
        }
    }
    private val canary = "https://127.0.0.1:${listener.localPort}"
    private val plain = "http://127.0.0.1:${listener.localPort}"

    @After
    fun close() = listener.close()

    private fun install(write: (File) -> Unit): String {
        val id = UUID.randomUUID().toString()
        val file = context.babel.bookFile(id)
        write(file)
        runBlocking {
            context.babel.database.library().put(
                BookRow(
                    id = id, title = "Test", authors = "", sortTitle = "test", description = null, year = null,
                    addedAt = "", coverVersion = 0, sha256 = "0".repeat(64), size = file.length(),
                    downloadedSha256 = "0".repeat(64),
                ),
            )
        }
        return id
    }

    private fun fromAssets(name: String) = install { file ->
        instrumentation.context.assets.open(name).use { input -> file.outputStream().use { input.copyTo(it) } }
    }

    private fun epub(
        vararg chapters: String,
        extra: Map<String, String> = emptyMap(),
        nav: String? = null,
    ) = install { file ->
        ZipOutputStream(file.outputStream()).use { zip ->
            fun add(name: String, text: String) {
                zip.putNextEntry(ZipEntry(name))
                zip.write(text.toByteArray())
                zip.closeEntry()
            }
            add("mimetype", "application/epub+zip")
            add(
                "META-INF/container.xml",
                "<container version=\"1.0\" xmlns=\"urn:oasis:names:tc:opendocument:xmlns:container\"><rootfiles>" +
                    "<rootfile full-path=\"OEBPS/content.opf\" media-type=\"application/oebps-package+xml\"/>" +
                    "</rootfiles></container>",
            )
            val items = chapters.indices.joinToString("") {
                "<item id=\"c$it\" href=\"ch$it.xhtml\" media-type=\"application/xhtml+xml\"/>"
            }
            val refs = chapters.indices.joinToString("") { "<itemref idref=\"c$it\"/>" }
            add(
                "OEBPS/content.opf",
                "<package xmlns=\"http://www.idpf.org/2007/opf\" version=\"3.0\" unique-identifier=\"i\">" +
                    "<metadata xmlns:dc=\"http://purl.org/dc/elements/1.1/\"><dc:identifier id=\"i\">t</dc:identifier>" +
                    "<dc:title>Test</dc:title><dc:language>en</dc:language></metadata>" +
                    "<manifest>$items" +
                    (if (nav != null) "<item id=\"nav\" href=\"nav.xhtml\" properties=\"nav\" media-type=\"application/xhtml+xml\"/>" else "") +
                    "</manifest><spine>$refs</spine></package>",
            )
            nav?.let { add("OEBPS/nav.xhtml", it) }
            chapters.forEachIndexed { index, chapter -> add("OEBPS/ch$index.xhtml", chapter) }
            extra.forEach { (name, text) -> add("OEBPS/$name", text) }
        }
    }

    private fun chapter(body: String, head: String = "") =
        "<?xml version=\"1.0\" encoding=\"utf-8\"?><html xmlns=\"http://www.w3.org/1999/xhtml\">" +
            "<head><title>c</title>$head</head><body>$body</body></html>"

    private fun open(id: String, test: (ActivityScenario<ReaderActivity>) -> Unit) {
        val intent = Intent(context, ReaderActivity::class.java).putExtra(ReaderActivity.BOOK_ID, id)
        ActivityScenario.launch<ReaderActivity>(intent).use { scenario ->
            // The first load is replaced once the guard is in place, and only Readium's script in the guarded
            // one runs. It has to stay that way for two seconds, so that a test never starts mid-load.
            var steady = 0
            waitFor("the guarded page to load") {
                val loaded =
                    evaluate(scenario, "typeof readium === 'object' && document.readyState === 'complete' ? 'yes' : 'no'")
                steady = if (loaded == "\"yes\"") steady + 1 else 0
                steady >= 10
            }
            test(scenario)
        }
    }

    private fun evaluate(scenario: ActivityScenario<ReaderActivity>, script: String): String? {
        var result: String? = null
        var done = false
        scenario.onActivity { activity ->
            activity.lifecycleScope.launch {
                result = activity.evaluate(script)
                done = true
            }
        }
        val end = SystemClock.elapsedRealtime() + 5_000
        while (!done && SystemClock.elapsedRealtime() < end) SystemClock.sleep(50)
        return result
    }

    private fun waitFor(what: String, condition: () -> Boolean) {
        val end = SystemClock.elapsedRealtime() + 30_000
        while (SystemClock.elapsedRealtime() < end) {
            if (condition()) return
            SystemClock.sleep(200)
        }
        throw AssertionError("timed out waiting for $what")
    }

    /** Where the key went: which window has focus, and whether the page turns when asked directly. */
    private fun pagingState(scenario: ActivityScenario<ReaderActivity>, before: String?): String {
        val size = "window.scrollX + '/' + document.scrollingElement.scrollWidth + ' by ' + window.innerWidth"
        val atFailure = evaluate(scenario, size)
        val focused = ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand("dumpsys window"),
        ).bufferedReader().useLines { lines -> lines.filter { "mCurrentFocus" in it }.joinToString { it.trim() } }
        var activityState = ""
        scenario.onActivity {
            val views = webViews(it.window.decorView).joinToString { view ->
                "[x=${view.scrollX} left=${view.canScrollHorizontally(-1)} right=${view.canScrollHorizontally(1)} " +
                    "shown=${view.isShown}]"
            }
            activityState = "panel=${it.state.panel} focus=${it.hasWindowFocus()} views=$views"
        }
        val direct = evaluate(scenario, "readium.scrollRight(false)")
        SystemClock.sleep(1_000)
        return "before=$before at=$atFailure script=$direct then=${evaluate(scenario, size)} $activityState $focused"
    }

    private fun webViews(view: View): List<WebView> = when (view) {
        is WebView -> listOf(view)
        is ViewGroup -> (0 until view.childCount).flatMap { webViews(view.getChildAt(it)) }
        else -> emptyList()
    }

    private fun assertInert(scenario: ActivityScenario<ReaderActivity>) {
        // Readium's own script must run, or the policy is too strict to read with.
        assertEquals("\"object\"", evaluate(scenario, "typeof readium"))
        SystemClock.sleep(2_000)
        assertEquals("\"undefined\"", evaluate(scenario, "typeof window.BABEL_CANARY"))
    }

    @Test
    fun hostileBooksStayInert() {
        for (name in listOf(
            "script-everywhere", "svg-chapter-script", "iframe", "form", "meta-refresh", "base", "bad-links",
            "remote-image", "remote-css", "billion-laughs-chapter", "external-entity-chapter", "deep-nesting",
        )) {
            open(fromAssets("$name.epub")) { assertInert(it) }
        }
    }

    @Test
    fun aBookCannotReachTheNetwork() {
        val head = "<link rel=\"stylesheet\" href=\"a.css\"/><link rel=\"stylesheet\" href=\"$canary/link.css\"/>" +
            "<link rel=\"prefetch\" href=\"$canary/prefetch\"/><link rel=\"dns-prefetch\" href=\"$canary\"/>" +
            "<meta http-equiv=\"refresh\" content=\"0;url=$canary/refresh\"/>" +
            "<style>@import url('$canary/import.css'); body { background: url('$canary/bg.png') } " +
            "@font-face { font-family: x; src: url('$canary/font.ttf') } p { font-family: x }</style>"
        val body = "<p style=\"background-image: url('$plain/inline.png')\">text</p><img src=\"$canary/img.png\"/>" +
            "<iframe src=\"$canary/frame\"></iframe><script src=\"$canary/s.js\"></script>" +
            "<audio src=\"$canary/a.mp3\" preload=\"auto\"></audio>"
        val css = "@import '$canary/css-import.css'; div, p { list-style-image: url('$plain/li.png') }"
        open(epub(chapter(body, head), extra = mapOf("a.css" to css))) { scenario ->
            assertInert(scenario)
            // Even a script run by the app itself cannot get out of the page.
            evaluate(
                scenario,
                "fetch('$canary/fetch').catch(function(){}); try { new WebSocket('wss://127.0.0.1:${listener.localPort}') } " +
                    "catch (e) {} var i = new Image(); i.src = '$canary/script-img'; " +
                    "var s = document.createElement('script'); s.src = '$canary/script'; document.head.appendChild(s);" +
                    "var t = document.createElement('script'); t.textContent = 'window.BABEL_CANARY = 1'; " +
                    "document.head.appendChild(t); location.href = '$canary/navigate'; 1",
            )
            SystemClock.sleep(3_000)
            assertEquals(0, connections.get())
        }
    }

    private val attack = "%22);window.BABEL_CANARY=1;//"

    @Test
    fun aLinkFragmentNeverRuns() {
        val link = "<p><a id=\"go\" href=\"ch0.xhtml#$attack\">next</a></p>"
        val nav = "<?xml version=\"1.0\" encoding=\"utf-8\"?><html xmlns=\"http://www.w3.org/1999/xhtml\" " +
            "xmlns:epub=\"http://www.idpf.org/2007/ops\"><body><nav epub:type=\"toc\"><ol><li>" +
            "<a href=\"ch0.xhtml#$attack\">one</a></li></ol></nav></body></html>"
        open(epub(chapter(link), nav = nav)) { scenario ->
            evaluate(scenario, "document.getElementById('go').click(); 1")
            assertInert(scenario)
            scenario.onActivity { activity -> activity.contents().forEach { activity.go(it.second) } }
            assertInert(scenario)
        }
    }

    @Test
    fun webRtcIsGone() {
        DatagramSocket(0).use { socket ->
            socket.soTimeout = 4_000
            open(epub(chapter("<p>x</p>"))) { scenario ->
                assertEquals("\"undefined\"", evaluate(scenario, "typeof RTCPeerConnection"))
                evaluate(
                    scenario,
                    "try { var c = new RTCPeerConnection({iceServers:[{urls:'stun:127.0.0.1:${socket.localPort}'}]}); " +
                        "c.createDataChannel('a'); c.createOffer().then(function(o){c.setLocalDescription(o)}) } catch (e) {} 1",
                )
                val received = runCatching { socket.receive(DatagramPacket(ByteArray(512), 512)) }.isSuccess
                assertFalse("a packet left the page", received)
            }
        }
    }

    /** A-4: the token is not readable in anything the app stores. */
    @Test
    fun theStoredTokenIsEncrypted() {
        val token = "bbl_" + "Q".repeat(43)
        runBlocking { context.babel.accounts.save(Account("https://books.example/", token, "d")) }
        val files = context.filesDir.parentFile!!.walk().filter { it.isFile }.toList()
        assertTrue(files.any { it.name == "account.bin" })
        for (file in files) {
            assertFalse(file.name, file.readBytes().toString(Charsets.ISO_8859_1).contains(token))
        }
        assertEquals(token, runBlocking { context.babel.accounts.current()?.token })
        runBlocking { context.babel.accounts.clear() }
    }

    @Test
    fun aLinkOutOfABookAsksFirstAndOnlyWebLinksOpen() {
        // Records every attempt to start something, and stops it.
        val started = CopyOnWriteArrayList<Intent>()
        val monitor = object : Instrumentation.ActivityMonitor() {
            override fun onStartActivity(intent: Intent): Instrumentation.ActivityResult? {
                if (intent.action != Intent.ACTION_VIEW) return null
                started.add(intent)
                return Instrumentation.ActivityResult(Activity.RESULT_CANCELED, null)
            }
        }
        val refused = listOf(
            "intent://x#Intent;scheme=babel;end",
            "file:///sdcard/secret",
            "content://settings/secure",
            "javascript:window.BABEL_CANARY=1",
            "tel:123456",
        )
        val web = "https://example.org/page?q=1"
        val links = (refused + web).mapIndexed { i, url -> "<p><a id=\"l$i\" href=\"$url\">link $i</a></p>" }
        instrumentation.addMonitor(monitor)
        try {
            open(epub(chapter(links.joinToString("")))) { scenario ->
                refused.indices.forEach { evaluate(scenario, "document.getElementById('l$it').click()") }
                SystemClock.sleep(2_000)
                // The app's own gate, in case a link ever gets past the cleaner.
                scenario.onActivity { activity ->
                    refused.forEach { activity.askToOpen(it) }
                    refused.forEach { activity.openOutside(it) }
                    assertEquals(Panel.None, activity.state.panel)
                }
                assertEquals("\"undefined\"", evaluate(scenario, "typeof window.BABEL_CANARY"))
                assertTrue("something was started", started.isEmpty())

                evaluate(scenario, "document.getElementById('l${refused.size}').click()")
                waitFor("the question") {
                    var panel: Panel = Panel.None
                    scenario.onActivity { panel = it.state.panel }
                    panel == Panel.Link(web)
                }
                assertTrue("opened without asking", started.isEmpty())
                scenario.onActivity { it.openOutside(web) }
                waitFor("the browser") { started.size == 1 }
                assertEquals(web, started.single().dataString)
            }
        } finally {
            instrumentation.removeMonitor(monitor)
        }
    }

    @Test
    fun serverTextIsShownAsText() {
        val title = "<b>Bold</b> &amp; <img src=x onerror=alert(1)>"
        val note = "<script>alert(2)</script> <a href=\"https://example.org\">here</a>"
        val id = epub(chapter("<p>Call me Ishmael.</p>"))
        val dao = context.babel.database.library()
        val at = "2026-01-01T00:00:00.000Z"
        val mark = HighlightRow(
            id = "11111111-1111-1111-1111-111111111111", bookId = id, kind = "highlight", color = "yellow",
            style = "highlight", note = note, createdAt = at, updatedAt = at,
            locator = "{\"file_sha256\":\"${"0".repeat(64)}\",\"spine_index\":0,\"total_progression\":0.0}",
        )
        runBlocking {
            dao.put(
                BookRow(
                    id = id, title = title, authors = "A", sortTitle = "a", description = null, year = null,
                    addedAt = at, coverVersion = 0, sha256 = "0".repeat(64), size = 1, downloadedSha256 = "0".repeat(64),
                    // Newest first, so that it is on screen rather than further down the list.
                    lastOpenedAt = System.currentTimeMillis(),
                ),
            )
            dao.put(mark)
            context.babel.accounts.save(Account("https://books.invalid/", "bbl_" + "T".repeat(43), "d"))
        }
        try {
            ActivityScenario.launch(MainActivity::class.java).use {
                waitFor("the title, as written") { onScreen(title) }
            }
            open(id) { scenario ->
                scenario.onActivity { it.show(Panel.Highlight(mark.id)) }
                waitFor("the note, as written") { onScreen(note) }
            }
        } finally {
            runBlocking {
                dao.deleteHighlight(mark.id)
                dao.deleteBook(id)
                context.babel.accounts.clear()
            }
        }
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

    @Test
    fun aBookmarkShowsOnItsPageAndCanBeTakenOff() {
        val text = "<p>" + "All work and no play makes a long chapter. ".repeat(2_000) + "</p>"
        open(epub(chapter(text))) { scenario ->
            fun <T> reader(read: (ReaderActivity) -> T): T {
                var value: T? = null
                scenario.onActivity { value = read(it) }
                @Suppress("UNCHECKED_CAST")
                return value as T
            }
            val mark = "This page is bookmarked"
            // Nothing sits over the page while reading.
            assertFalse(reader { it.state.chrome })
            assertFalse(onScreen("Text settings"))
            waitFor("the page to be known") { reader { it.state.page != null } }

            scenario.onActivity { it.bookmark() }
            waitFor("the ribbon") { onScreen(mark) }
            scenario.onActivity { it.turnForward() }
            waitFor("the next page, unmarked") { !onScreen(mark) }
            scenario.onActivity { it.turnBack() }
            waitFor("the ribbon again") { onScreen(mark) }

            scenario.onActivity { it.show(Panel.Marks) }
            waitFor("the list of bookmarks") { onScreen("Bookmarks (1)") }
            scenario.onActivity { it.show(Panel.None) }

            scenario.onActivity { it.bookmark() }
            waitFor("the ribbon to go") { !onScreen(mark) && reader { it.state.bookmarksHere.isEmpty() } }
        }
    }

    @Test
    fun volumeKeysTurnThePageAndLeaveTheVolumeAlone() {
        val audio = context.getSystemService(AudioManager::class.java)
        val text = "<p>" + "All work and no play makes a long chapter. ".repeat(2_000) + "</p>"
        open(epub(chapter(text))) { scenario ->
            assertEquals("\"object\"", evaluate(scenario, "typeof readium"))
            SystemClock.sleep(2_000)
            // A key goes to whichever window has focus, so make sure that is the reader before blaming it.
            waitFor("the reader to have focus") {
                var focused = false
                scenario.onActivity { focused = it.hasWindowFocus() }
                focused
            }
            val volume = audio.getStreamVolume(AudioManager.STREAM_MUSIC)
            val before = evaluate(scenario, "window.scrollX")
            instrumentation.sendKeyDownUpSync(KeyEvent.KEYCODE_VOLUME_DOWN)
            runCatching { waitFor("the next page") { evaluate(scenario, "window.scrollX") != before } }
                .onFailure { throw AssertionError("no next page. ${pagingState(scenario, before)}", it) }
            SystemClock.sleep(1_000)
            val next = evaluate(scenario, "window.scrollX")
            instrumentation.sendKeyDownUpSync(KeyEvent.KEYCODE_VOLUME_UP)
            runCatching { waitFor("the previous page") { evaluate(scenario, "window.scrollX") == before } }
                .onFailure { throw AssertionError("no previous page (next=$next). ${pagingState(scenario, before)}", it) }
            assertEquals(volume, audio.getStreamVolume(AudioManager.STREAM_MUSIC))
            assertTrue(connections.get() == 0)
        }
    }
}
