package io.github.alexha192.babel.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularWavyProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.alexha192.babel.R
import io.github.alexha192.babel.babel
import io.github.alexha192.babel.data.BookRow
import kotlinx.coroutines.launch

/** Search and the two chips work on what is already on the phone, so they work offline. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LibraryScreen(books: List<BookRow>, open: (BookRow) -> Unit) {
    val app = LocalContext.current.babel
    val downloads by app.library.downloads.collectAsStateWithLifecycle()
    var query by rememberSaveable { mutableStateOf("") }
    var onPhone by rememberSaveable { mutableStateOf(false) }
    var unread by rememberSaveable { mutableStateOf(false) }
    var details by rememberSaveable { mutableStateOf<String?>(null) }
    var refreshing by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val refresh: () -> Unit = {
        scope.launch {
            refreshing = true
            app.library.refresh()
            refreshing = false
        }
    }

    val shown = remember(books, query, onPhone, unread) {
        val words = query.trim().lowercase().split(' ').filter { it.isNotEmpty() }
        books.filter { book ->
            (!onPhone || book.downloadedSha256 != null) &&
                (!unread || book.status == "not_started") &&
                (words.isEmpty() || "${book.title} ${book.authors}".lowercase().let { text -> words.all { it in text } })
        }
    }

    Column {
        Column(Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) {
            TextField(
                query, { query = it }, Modifier.fillMaxWidth(),
                placeholder = { Text("Search ${books.size} books") },
                leadingIcon = { Icon(painterResource(R.drawable.ic_search), null) },
                singleLine = true,
                shape = RoundedCornerShape(28.dp),
                colors = TextFieldDefaults.colors(
                    focusedIndicatorColor = Color.Transparent,
                    unfocusedIndicatorColor = Color.Transparent,
                ),
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Chip("On this phone", onPhone) { onPhone = !onPhone }
                Chip("Unread", unread) { unread = !unread }
            }
        }
        PullToRefreshBox(refreshing, refresh, Modifier.fillMaxSize()) {
        if (books.isEmpty()) {
            // Scrolls, so that an empty library can be pulled too.
            Column(Modifier.verticalScroll(rememberScrollState())) {
                EmptyState("No books yet", "Add books on the Babel web page, then pull down here.")
            }
        } else if (shown.isEmpty()) {
            EmptyState("Nothing matches", "Try other words, or turn a filter off.")
        } else {
            LazyColumn(contentPadding = PaddingValues(start = 16.dp, end = 16.dp, bottom = 16.dp)) {
                itemsIndexed(shown, key = { _, book -> book.id }) { index, book ->
                    SegmentRow(index, shown.size, onClick = { open(book) }) {
                        SegmentContent(
                            book.title,
                            book.authors.replace("\n", ", "),
                            serif = true,
                            leading = { Cover(book, 40.dp) },
                            trailing = {
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    DownloadState(book, downloads[book.id])
                                    SymbolButton(R.drawable.ic_more_vert, "About ${book.title}") { details = book.id }
                                }
                            },
                        )
                    }
                }
            }
        }
        }
    }

    // Looked up each time, so that the sheet follows what changes while it is open.
    books.firstOrNull { it.id == details }?.let { book ->
        BookDetails(book, downloads[book.id], open) { details = null }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun DownloadState(book: BookRow, progress: Float?) {
    val app = LocalContext.current.babel
    Box(Modifier.size(48.dp), Alignment.Center) {
        when {
            progress != null -> IconButton({ app.library.stop(book.id) }) {
                CircularWavyProgressIndicator(progress = { progress })
                Icon(painterResource(R.drawable.ic_close), "Stop downloading ${book.title}", Modifier.size(18.dp))
            }
            book.downloadedSha256 == book.sha256 -> Icon(
                painterResource(R.drawable.ic_check),
                "On this phone",
                tint = MaterialTheme.colorScheme.primary,
            )
            else -> SymbolButton(R.drawable.ic_download, "Download ${book.title}") { app.library.download(book) }
        }
    }
}

/* Server text goes through Text only, never a markup widget (A-11). */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun BookDetails(book: BookRow, progress: Float?, open: (BookRow) -> Unit, close: () -> Unit) {
    val app = LocalContext.current.babel
    ModalBottomSheet(close) {
        Column(
            Modifier.verticalScroll(rememberScrollState()).padding(start = 24.dp, end = 24.dp, bottom = 32.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Row(horizontalArrangement = Arrangement.spacedBy(16.dp), verticalAlignment = Alignment.Bottom) {
                Cover(book, 96.dp, 12.dp)
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(book.title, style = MaterialTheme.typography.headlineSmall, fontFamily = YoungSerif)
                    Text(book.authors.replace("\n", ", "))
                    val read = when (book.status) {
                        "finished" -> "Finished"
                        "reading" -> "${(book.totalProgression * 100).toInt()}% read"
                        else -> "Not started"
                    }
                    Text(
                        listOfNotNull(book.year?.toString(), read).joinToString("  ·  "),
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            val here = book.downloadedSha256 != null
            Button(
                onClick = {
                    open(book)
                    if (here) close()
                },
                enabled = progress == null,
                modifier = Modifier.fillMaxWidth().height(56.dp),
            ) { Text(if (here) "Read" else if (progress != null) "Downloading" else "Download") }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                val finished = book.status == "finished"
                OutlinedButton({ app.library.setStatus(book.id, if (finished) "not_started" else "finished") }) {
                    Text(if (finished) "Mark as unread" else "Mark as finished")
                }
                if (here) {
                    OutlinedButton({ app.library.removeDownload(book.id) }) { Text("Remove from phone") }
                }
            }
            book.description?.takeIf { it.isNotBlank() }?.let { Text(it) }
        }
    }
}

@Composable
private fun Chip(label: String, selected: Boolean, toggle: () -> Unit) {
    FilterChip(
        selected, toggle, { Text(label) },
        leadingIcon = if (selected) {
            { Icon(painterResource(R.drawable.ic_check), null, Modifier.size(18.dp)) }
        } else {
            null
        },
    )
}
