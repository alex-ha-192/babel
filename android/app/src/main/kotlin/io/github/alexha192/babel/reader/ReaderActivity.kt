@file:OptIn(org.readium.r2.shared.ExperimentalReadiumApi::class)

package io.github.alexha192.babel.reader

import android.annotation.SuppressLint
import android.content.ActivityNotFoundException
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.content.res.Configuration
import android.os.Bundle
import android.os.SystemClock
import android.view.ActionMode
import android.view.KeyEvent
import android.view.Menu
import android.view.MenuItem
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.widget.FrameLayout
import android.widget.Toast
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.ComposeView
import androidx.core.net.toUri
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.fragment.app.FragmentActivity
import androidx.fragment.app.FragmentContainerView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.repeatOnLifecycle
import io.github.alexha192.babel.babel
import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.data.HighlightRow
import io.github.alexha192.babel.net.ApiJson
import io.github.alexha192.babel.net.BookLocator
import io.github.alexha192.babel.net.HighlightBody
import io.github.alexha192.babel.sync.now
import io.github.alexha192.babel.ui.BabelTheme
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.readium.r2.navigator.DecorableNavigator
import org.readium.r2.navigator.HyperlinkNavigator
import org.readium.r2.navigator.Decoration
import org.readium.r2.navigator.epub.EpubNavigatorFactory
import org.readium.r2.navigator.epub.EpubNavigatorFragment
import org.readium.r2.navigator.input.InputListener
import org.readium.r2.navigator.input.TapEvent
import org.readium.r2.shared.publication.Link
import org.readium.r2.shared.publication.Locator
import org.readium.r2.shared.publication.Publication
import org.readium.r2.shared.publication.services.search.search
import org.readium.r2.shared.util.AbsoluteUrl
import org.readium.r2.shared.util.getOrElse
import java.util.UUID
import kotlin.math.abs

/** What is open on top of the page. While anything is, the volume keys change the volume. */
sealed interface Panel {
    data object None : Panel
    data object Contents : Panel
    data object Search : Panel
    data object Text : Panel
    data object Marks : Panel
    data class Highlight(val id: String) : Panel
    data class Link(val url: String) : Panel
}

data class ReaderState(
    val title: String = "",
    val ready: Boolean = false,
    val chrome: Boolean = true,
    val panel: Panel = Panel.None,
    val style: ReaderStyle = ReaderStyle(),
    val highlights: List<HighlightRow> = emptyList(),
)

data class Found(val locator: Locator)

class ReaderActivity : FragmentActivity() {

    var state by mutableStateOf(ReaderState())
        private set

    private lateinit var bookId: String
    private var publication: Publication? = null
    private var navigator: EpubNavigatorFragment? = null
    private var locators: Locators? = null

    /* Only a move made by the reader creates a position (contract.md). */
    private var movedAt = 0L
    private var turnedSinceOpen = false
    private var downX = 0f
    private var downY = 0f
    private var searchJob: Job? = null

    var results by mutableStateOf<List<Found>>(emptyList())
        private set
    var searching by mutableStateOf(false)
        private set

    private val dao get() = babel.database.library()

    override fun onCreate(savedInstanceState: Bundle?) {
        // Nothing is restored: Readium's fragments need a factory that only exists once the book is
        // open, and the place in the book is in the database.
        super.onCreate(null)
        enableEdgeToEdge()
        bookId = intent.getStringExtra(BOOK_ID) ?: return finish()

        val night = resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK ==
            Configuration.UI_MODE_NIGHT_YES
        state = state.copy(style = ReaderStyle.load(this, night))

        val root = FrameLayout(this)
        val page = FragmentContainerView(this).apply { id = PAGE }
        root.addView(page, FrameLayout.LayoutParams(-1, -1))
        root.addView(ComposeView(this).apply { setContent { BabelTheme { ReaderOverlay(this@ReaderActivity) } } })
        setContentView(root)

        val density = resources.displayMetrics.density
        ViewCompat.setOnApplyWindowInsetsListener(root) { _, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout())
            page.setPadding(bars.left, bars.top + (64 * density).toInt(), bars.right, bars.bottom + (24 * density).toInt())
            insets
        }
        root.setBackgroundColor(state.style.colour.background.toInt())

        lifecycleScope.launch { open() }
    }

    private suspend fun open() {
        val book = dao.book(bookId) ?: return finish()
        val policy = ReaderPolicy()
        val file = babel.bookFile(bookId)
        val opened = try {
            withContext(Dispatchers.IO) {
                BookOpener(this@ReaderActivity).open(file, policy) to Spine.read(file)
            }
        } catch (e: BookRefused) {
            return leave("This book can't be opened safely (${e.code}).")
        } catch (e: java.io.IOException) {
            return leave("This book couldn't be read.")
        }
        val (publication, spine) = opened
        this.publication = publication
        val locators = Locators(spine, book.downloadedSha256 ?: book.sha256)
        this.locators = locators

        val initial = book.locator
            ?.let { ApiJson.decodeFromString(BookLocator.serializer(), it) }
            ?.let { locators.toReadium(it) }

        val factory = EpubNavigatorFactory(publication).createFragmentFactory(
            initialLocator = initial,
            initialPreferences = state.style.preferences(),
            listener = listener,
            configuration = ReaderStyle.navigatorConfiguration().apply {
                selectionActionModeCallback = selectionMenu
            },
        )
        supportFragmentManager.fragmentFactory = factory
        // Registered before the fragment exists, so every WebView is locked down as it appears.
        supportFragmentManager.registerFragmentLifecycleCallbacks(
            WebViewGuard(policy) { runOnUiThread { leave("The page stopped working.") } },
            true,
        )
        supportFragmentManager.beginTransaction()
            .add(PAGE, EpubNavigatorFragment::class.java, Bundle(), NAVIGATOR)
            .commitNow()
        val navigator = supportFragmentManager.findFragmentByTag(NAVIGATOR) as EpubNavigatorFragment
        this.navigator = navigator
        navigator.addInputListener(object : InputListener {
            override fun onTap(event: TapEvent): Boolean {
                state = state.copy(chrome = !state.chrome)
                return true
            }
        })
        navigator.addDecorationListener(
            HIGHLIGHTS,
            object : DecorableNavigator.Listener {
                override fun onDecorationActivated(event: DecorableNavigator.OnActivatedEvent): Boolean {
                    state = state.copy(panel = Panel.Highlight(event.decoration.id))
                    return true
                }
            },
        )
        state = state.copy(title = book.title, ready = true)
        dao.put(book.copy(lastOpenedAt = System.currentTimeMillis(), movedElsewhere = false))
        observe(navigator)
    }

    private fun observe(navigator: EpubNavigatorFragment) {
        lifecycleScope.launch {
            repeatOnLifecycle(Lifecycle.State.STARTED) {
                launch { navigator.currentLocator.collectLatest { moved(navigator, it) } }
                launch {
                    dao.highlights(bookId).collectLatest { rows ->
                        state = state.copy(highlights = rows)
                        navigator.applyDecorations(rows.mapNotNull(::decoration), HIGHLIGHTS)
                    }
                }
                launch {
                    dao.books().collectLatest { books ->
                        books.firstOrNull { it.id == bookId }?.let { follow(navigator, it) }
                    }
                }
                launch { babel.library.sync() }
            }
        }
    }

    private suspend fun moved(navigator: EpubNavigatorFragment, locator: Locator) {
        // A new layout also reports a locator. Only a recent touch or key counts.
        if (SystemClock.elapsedRealtime() - movedAt > MOVE_WINDOW_MS) return
        val locators = locators ?: return
        val visible = navigator.firstVisibleElementLocator()
        val withText = locator.copy(text = visible?.text ?: locator.text)
        val position = locators.toBook(withText, exactLimit = POSITION_EXACT) ?: return
        turnedSinceOpen = true
        babel.sync.turnedPage(bookId, position)
        babel.library.syncAfterPageTurn()
    }

    /** Moves to where another device got to, unless the reader has already turned a page here. */
    private suspend fun follow(navigator: EpubNavigatorFragment, book: BookRow) {
        if (!book.movedElsewhere) return
        dao.put(book.copy(movedElsewhere = false))
        if (turnedSinceOpen) return
        val locator = book.locator?.let { ApiJson.decodeFromString(BookLocator.serializer(), it) } ?: return
        locators?.toReadium(locator)?.let {
            movedAt = 0
            navigator.go(it)
        }
    }

    private fun decoration(row: HighlightRow): Decoration? {
        if (row.kind != "highlight") return null
        val locator = locators?.toReadium(ApiJson.decodeFromString(BookLocator.serializer(), row.locator))
            ?: return null
        val tint = HighlightColour.of(row.color).argb.toInt()
        val style = if (row.style == "underline") {
            Decoration.Style.Underline(tint = tint)
        } else {
            Decoration.Style.Highlight(tint = tint)
        }
        return Decoration(row.id, locator, style)
    }

    override fun onResume() {
        super.onResume()
        // Waking inside a book counts as opening it: pull, and follow if nothing was turned since.
        turnedSinceOpen = false
        movedAt = 0
        if (navigator != null) babel.library.syncNow()
    }

    override fun onStop() {
        super.onStop()
        babel.library.syncNow()
    }

    override fun onDestroy() {
        super.onDestroy()
        publication?.close()
    }

    private fun leave(message: String) {
        Toast.makeText(this, message, Toast.LENGTH_LONG).show()
        finish()
    }

    /* Moving about */

    private fun readerMoved() {
        movedAt = SystemClock.elapsedRealtime()
    }

    @SuppressLint("RestrictedApi") // A false positive: overriding the Activity method is fine.
    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val volume = event.keyCode == KeyEvent.KEYCODE_VOLUME_DOWN || event.keyCode == KeyEvent.KEYCODE_VOLUME_UP
        val navigator = navigator
        if (!volume || navigator == null || state.panel != Panel.None) return super.dispatchKeyEvent(event)
        // Both key-down and key-up are consumed, so the volume panel never appears.
        if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
            readerMoved()
            if (event.keyCode == KeyEvent.KEYCODE_VOLUME_DOWN) navigator.goForward() else navigator.goBackward()
        }
        return true
    }

    override fun dispatchTouchEvent(event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = event.x
                downY = event.y
            }
            MotionEvent.ACTION_UP -> {
                val dx = abs(event.x - downX)
                if (dx > ViewConfiguration.get(this).scaledTouchSlop * 2 && dx > abs(event.y - downY)) readerMoved()
            }
        }
        return super.dispatchTouchEvent(event)
    }

    fun show(panel: Panel) {
        movedAt = 0
        state = state.copy(panel = panel)
    }

    fun go(link: Link) {
        show(Panel.None)
        readerMoved()
        if (Fragments.isSafe(link.url().toString())) navigator?.go(link)
    }

    fun go(locator: Locator) {
        show(Panel.None)
        readerMoved()
        navigator?.go(locator)
    }

    fun go(row: HighlightRow) {
        locators?.toReadium(ApiJson.decodeFromString(BookLocator.serializer(), row.locator))?.let { go(it) }
    }

    fun contents(): List<Pair<Int, Link>> {
        val out = ArrayList<Pair<Int, Link>>()
        fun add(links: List<Link>, depth: Int) {
            if (depth > 6) return
            for (link in links) {
                if (out.size >= 5_000) return
                out.add(depth to link)
                add(link.children, depth + 1)
            }
        }
        add(publication?.tableOfContents.orEmpty(), 0)
        return out
    }

    fun setStyle(style: ReaderStyle) {
        movedAt = 0
        style.save(this)
        state = state.copy(style = style)
        findViewById<View>(PAGE).rootView.setBackgroundColor(style.colour.background.toInt())
        (findViewById<View>(PAGE).parent as View).setBackgroundColor(style.colour.background.toInt())
        navigator?.submitPreferences(style.preferences())
    }

    fun search(query: String) {
        searchJob?.cancel()
        results = emptyList()
        if (query.isBlank()) return
        searchJob = lifecycleScope.launch {
            searching = true
            val iterator = publication?.search(query.take(100))
            while (iterator != null && results.size < MAX_RESULTS) {
                val page = iterator.next().getOrElse { null } ?: break
                results = results + page.locators.map(::Found)
            }
            iterator?.close()
            searching = false
        }
    }

    /* Bookmarks and highlights */

    fun bookmark() {
        val navigator = navigator ?: return
        lifecycleScope.launch {
            val here = navigator.currentLocator.value
            val locator = locators?.toBook(here.copy(text = Locator.Text())) ?: return@launch
            babel.sync.putHighlight(
                bookId,
                HighlightBody(UUID.randomUUID().toString(), "bookmark", now(), locator),
            )
            babel.library.syncNow()
            Toast.makeText(this@ReaderActivity, "Bookmarked", Toast.LENGTH_SHORT).show()
        }
    }

    fun update(row: HighlightRow, colour: String = row.color, note: String? = row.note) {
        lifecycleScope.launch {
            val locator = ApiJson.decodeFromString(BookLocator.serializer(), row.locator)
            babel.sync.putHighlight(
                bookId,
                HighlightBody(row.id, row.kind, row.createdAt, locator, colour, row.style, note?.ifBlank { null }),
            )
            babel.library.syncNow()
        }
    }

    fun delete(row: HighlightRow) {
        lifecycleScope.launch {
            babel.sync.deleteHighlight(bookId, row.id)
            babel.library.syncNow()
        }
    }

    private fun highlightSelection(edit: Boolean, copy: Boolean) {
        val navigator = navigator ?: return
        lifecycleScope.launch {
            val selection = navigator.currentSelection() ?: return@launch
            navigator.clearSelection()
            if (copy) {
                val text = selection.locator.text.highlight.orEmpty()
                getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("Quote", text))
                return@launch
            }
            val locator = locators?.toBook(selection.locator) ?: return@launch
            if (locator.text == null) return@launch
            val id = UUID.randomUUID().toString()
            babel.sync.putHighlight(bookId, HighlightBody(id, "highlight", now(), locator))
            dao.highlights(bookId).first()
            if (edit) state = state.copy(panel = Panel.Highlight(id))
            babel.library.syncNow()
        }
    }

    private val selectionMenu = object : ActionMode.Callback {
        override fun onCreateActionMode(mode: ActionMode, menu: Menu): Boolean {
            menu.add(Menu.NONE, 1, 1, "Highlight")
            menu.add(Menu.NONE, 2, 2, "Note")
            menu.add(Menu.NONE, 3, 3, "Copy")
            return true
        }

        override fun onPrepareActionMode(mode: ActionMode, menu: Menu) = false

        override fun onActionItemClicked(mode: ActionMode, item: MenuItem): Boolean {
            highlightSelection(edit = item.itemId == 2, copy = item.itemId == 3)
            mode.finish()
            return true
        }

        override fun onDestroyActionMode(mode: ActionMode) = Unit
    }

    /* Links out of the book (A-9) */

    private val listener = object : EpubNavigatorFragment.Listener {
        // The last check before a tapped link's fragment reaches Readium's JavaScript.
        override fun shouldFollowInternalLink(link: Link, context: HyperlinkNavigator.LinkContext?): Boolean {
            if (!Fragments.isSafe(link.url().toString())) return false
            readerMoved()
            return true
        }

        override fun onExternalLinkActivated(url: AbsoluteUrl) = askToOpen(url.toString())
    }

    /** A link out of the book is shown in full and asked about first; only web links get that far (A-9). */
    fun askToOpen(url: String) {
        if (isWebLink(url)) show(Panel.Link(url))
    }

    private fun isWebLink(url: String) = url.substringBefore(':').lowercase().let { it == "http" || it == "https" }

    fun openOutside(url: String) {
        show(Panel.None)
        if (!isWebLink(url)) return
        try {
            startActivity(Intent(Intent.ACTION_VIEW, url.toUri()).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (e: ActivityNotFoundException) {
            Toast.makeText(this, "No app can open that link.", Toast.LENGTH_SHORT).show()
        }
    }

    /** For device tests: runs a script in the visible chapter. */
    suspend fun evaluate(script: String): String? = navigator?.evaluateJavascript(script)

    fun turnForward() {
        readerMoved()
        navigator?.goForward()
    }

    companion object {
        const val BOOK_ID = "book"
        private const val NAVIGATOR = "navigator"
        private const val HIGHLIGHTS = "highlights"
        private const val MOVE_WINDOW_MS = 2_000L
        private const val POSITION_EXACT = 64
        private const val MAX_RESULTS = 200
        private val PAGE = View.generateViewId()

    }
}

enum class HighlightColour(val id: String, val argb: Long) {
    Yellow("yellow", 0xFFF2D45C),
    Green("green", 0xFF7FD1A6),
    Blue("blue", 0xFF86BCEB),
    Pink("pink", 0xFFF2A3BE),
    Grey("grey", 0xFFB7C0BC);

    companion object {
        fun of(id: String) = entries.firstOrNull { it.id == id } ?: Yellow
    }
}
