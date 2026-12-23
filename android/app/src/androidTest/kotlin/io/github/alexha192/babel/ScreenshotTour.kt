package io.github.alexha192.babel

import android.content.Intent
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.alexha192.babel.reader.Panel
import io.github.alexha192.babel.reader.ReaderActivity
import io.github.alexha192.babel.reader.place
import io.github.alexha192.babel.ui.MainActivity
import kotlinx.coroutines.runBlocking
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith

/** TEMPORARY: takes pictures of every screen for review. Not for merging. */
@RunWith(AndroidJUnit4::class)
class ScreenshotTour {
    private val instrumentation = InstrumentationRegistry.getInstrumentation()
    private val app = instrumentation.targetContext.babel

    private fun shot(name: String) {
        SystemClock.sleep(3_000)
        ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand("screencap -p /data/local/tmp/shot-$name.png"),
        ).use { it.readBytes() }
    }

    private fun tapText(text: String) {
        fun find(node: android.view.accessibility.AccessibilityNodeInfo?): android.view.accessibility.AccessibilityNodeInfo? {
            if (node == null) return null
            if (node.text?.startsWith(text) == true || node.contentDescription?.startsWith(text) == true) return node
            for (i in 0 until node.childCount) find(node.getChild(i))?.let { return it }
            return null
        }
        val bounds = android.graphics.Rect()
        (find(instrumentation.uiAutomation.rootInActiveWindow) ?: return).getBoundsInScreen(bounds)
        ParcelFileDescriptor.AutoCloseInputStream(
            instrumentation.uiAutomation.executeShellCommand("input tap ${bounds.centerX()} ${bounds.centerY()}"),
        ).use { it.readBytes() }
        SystemClock.sleep(1_000)
    }

    @Test
    fun tour() {
        val arguments = InstrumentationRegistry.getArguments()
        val address = arguments.getString("babelServer")
        assumeTrue(address != null)
        runBlocking { app.library.disconnect() }
        ActivityScenario.launch(MainActivity::class.java).use { shot("01-connect") }
        runBlocking {
            app.library.connect(address!!, "reader", arguments.getString("babelPassword")!!)
            app.library.sync()
        }
        val books = runBlocking { app.database.library().allBooks() }
        books.take(2).forEach { app.library.download(it) }
        SystemClock.sleep(8_000)
        val book = books.first()
        fun read(test: (ActivityScenario<ReaderActivity>) -> Unit) {
            val intent = Intent(instrumentation.targetContext, ReaderActivity::class.java)
                .putExtra(ReaderActivity.BOOK_ID, book.id)
            ActivityScenario.launch<ReaderActivity>(intent).use {
                SystemClock.sleep(8_000)
                test(it)
            }
        }
        read { s ->
            shot("02-reading-page")
            s.onActivity { it.turnForward() }
            SystemClock.sleep(1_000)
            s.onActivity { it.bookmark() }
            SystemClock.sleep(4_000)
            shot("03-bookmarked-page")
            s.onActivity { a ->
                val marks = a.state.highlights.map { it.place().progression to it.place().totalProgression }
                android.util.Log.i("TOUR", "page=${a.state.page} progress=${a.state.progress} marks=$marks")
            }
            s.onActivity { it.setChrome(true) }
            shot("04-bars")
            s.onActivity { it.show(Panel.Marks) }
            shot("05-bookmarks")
            s.onActivity { it.show(Panel.Contents) }
            shot("06-contents")
            s.onActivity { it.show(Panel.Text) }
            shot("07-text-settings")
            s.onActivity { it.show(Panel.None); it.setChrome(false) }
            shot("12-after")
            s.onActivity { android.util.Log.i("TOUR", "end page=${it.state.page} progress=${it.state.progress}") }
        }
        ActivityScenario.launch(MainActivity::class.java).use {
            shot("08-reading-screen")
            tapText("Library")
            shot("09-library")
            tapText("About ")
            shot("10-details")
            ParcelFileDescriptor.AutoCloseInputStream(
                instrumentation.uiAutomation.executeShellCommand("input keyevent 4"),
            ).use { stream -> stream.readBytes() }
            SystemClock.sleep(1_000)
            tapText("Your data")
            shot("11-data")
        }
        runBlocking { app.library.disconnect() }
    }
}
