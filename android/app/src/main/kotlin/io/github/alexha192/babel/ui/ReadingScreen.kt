package io.github.alexha192.babel.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.CircularWavyProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearWavyProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.unit.dp
import io.github.alexha192.babel.R
import io.github.alexha192.babel.data.BookRow

fun percent(book: BookRow) = (book.totalProgression * 100).toInt().coerceIn(0, 100)

private fun authors(book: BookRow) = book.authors.replace("\n", ", ")

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
fun ReadingScreen(books: List<BookRow>, open: (BookRow) -> Unit, toLibrary: () -> Unit) {
    val started = books.filter { it.status == "reading" || it.lastOpenedAt > 0 && it.status != "finished" }
        .sortedByDescending { maxOf(it.lastOpenedAt, readAt(it)) }
    val current = started.firstOrNull()
    val others = books.filter { it.downloadedSha256 != null && it.id != current?.id }
        .sortedByDescending { it.lastOpenedAt }.take(20)

    Column(Modifier.verticalScroll(rememberScrollState())) {
        ScreenTitle("Reading")
        if (current == null) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Nothing on the go. Pick a book from your library.")
                TextButton(toLibrary) { Text("Open the library") }
            }
        } else {
            Surface(
                Modifier.padding(horizontal = 16.dp).fillMaxWidth(),
                shape = RoundedCornerShape(32.dp),
                color = MaterialTheme.colorScheme.primaryContainer,
            ) {
                Column(Modifier.padding(24.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                    Row(horizontalArrangement = Arrangement.spacedBy(20.dp), verticalAlignment = Alignment.Bottom) {
                        Cover(current, 140.dp, 16.dp)
                        Column {
                            Text(current.title, style = MaterialTheme.typography.headlineMedium, maxLines = 4)
                            Text(authors(current), Modifier.padding(top = 8.dp), maxLines = 2)
                            Text("${percent(current)}%", Modifier.padding(top = 16.dp))
                        }
                    }
                    LinearWavyProgressIndicator(
                        progress = { current.totalProgression.toFloat() },
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Button({ open(current) }, Modifier.fillMaxWidth().height(56.dp)) {
                        Icon(painterResource(R.drawable.ic_play_arrow_f), null)
                        Text(
                            if (current.downloadedSha256 == null) "Download" else "Resume",
                            Modifier.padding(start = 8.dp),
                        )
                    }
                }
            }
        }
        if (others.isNotEmpty()) {
            Column(Modifier.padding(16.dp)) {
                SectionLabel("Also on this phone")
                others.forEachIndexed { index, book ->
                    SegmentRow(index, others.size, onClick = { open(book) }) {
                        SegmentContent(
                            book.title,
                            listOf(authors(book), "${percent(book)}%").filter { it.isNotBlank() }.joinToString(", "),
                            serif = true,
                            leading = { Cover(book, 40.dp) },
                            // An empty ring says nothing; show it once there is something to show.
                            trailing = {
                                if (percent(book) > 0) {
                                    CircularWavyProgressIndicator(
                                        progress = { book.totalProgression.toFloat() },
                                        modifier = Modifier.size(40.dp),
                                    )
                                }
                            },
                        )
                    }
                }
            }
        }
    }
}

private fun readAt(book: BookRow): Long =
    book.readAt?.let { runCatching { java.time.Instant.parse(it).toEpochMilli() }.getOrNull() } ?: 0
