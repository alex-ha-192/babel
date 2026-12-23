package io.github.alexha192.babel.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularWavyProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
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

/** Search and the two chips work on what is already on the phone, so they work offline. */
@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun LibraryScreen(books: List<BookRow>, open: (BookRow) -> Unit) {
    val app = LocalContext.current.babel
    val downloads by app.library.downloads.collectAsStateWithLifecycle()
    var query by rememberSaveable { mutableStateOf("") }
    var onPhone by rememberSaveable { mutableStateOf(false) }
    var unread by rememberSaveable { mutableStateOf(false) }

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
        if (books.isEmpty()) {
            EmptyState("No books yet", "Add books on the Babel web page and they will appear here.")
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
                                Box(Modifier.size(48.dp), Alignment.Center) {
                                    val progress = downloads[book.id]
                                    when {
                                        progress != null -> IconButton({ app.library.stop(book.id) }) {
                                            CircularWavyProgressIndicator(progress = { progress })
                                            Icon(
                                                painterResource(R.drawable.ic_close),
                                                "Stop downloading ${book.title}",
                                                Modifier.size(18.dp),
                                            )
                                        }
                                        book.downloadedSha256 == book.sha256 -> Icon(
                                            painterResource(R.drawable.ic_check),
                                            "On this phone",
                                            tint = MaterialTheme.colorScheme.primary,
                                        )
                                        else -> SymbolButton(R.drawable.ic_download, "Download ${book.title}") {
                                            app.library.download(book)
                                        }
                                    }
                                }
                            },
                        )
                    }
                }
            }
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
