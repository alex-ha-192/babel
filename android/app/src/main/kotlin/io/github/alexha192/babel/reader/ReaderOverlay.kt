package io.github.alexha192.babel.reader

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.HorizontalFloatingToolbar
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.alexha192.babel.R
import io.github.alexha192.babel.ui.SymbolButton
import io.github.alexha192.babel.ui.YoungSerif
import kotlin.math.roundToInt

/* Book text shown here goes through Text only, never a markup widget (A-11). */

@OptIn(ExperimentalMaterial3ExpressiveApi::class, ExperimentalMaterial3Api::class)
@Composable
fun ReaderOverlay(reader: ReaderActivity) {
    val state = reader.state
    val page = Color(state.style.colour.background)
    val ink = Color(state.style.colour.text)

    Box(Modifier.fillMaxSize()) {
        Row(
            Modifier.fillMaxWidth().statusBarsPadding().height(64.dp).padding(horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            androidx.compose.runtime.CompositionLocalProvider(androidx.compose.material3.LocalContentColor provides ink) {
                SymbolButton(R.drawable.ic_arrow_back, "Back") { reader.finish() }
                Text(
                    state.title,
                    Modifier.weight(1f).padding(horizontal = 4.dp),
                    fontFamily = YoungSerif,
                    style = MaterialTheme.typography.titleLarge,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (state.ready && state.chrome) {
            HorizontalFloatingToolbar(
                expanded = true,
                modifier = Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 16.dp),
            ) {
                SymbolButton(R.drawable.ic_toc, "Contents") { reader.show(Panel.Contents) }
                SymbolButton(R.drawable.ic_search, "Search in book") { reader.show(Panel.Search) }
                SymbolButton(R.drawable.ic_text_fields, "Text settings") { reader.show(Panel.Text) }
                SymbolButton(R.drawable.ic_bookmark, "Bookmark") { reader.bookmark() }
                SymbolButton(R.drawable.ic_format_ink_highlighter, "Bookmarks and highlights") {
                    reader.show(Panel.Marks)
                }
            }
        }
        if (!state.ready) {
            Surface(Modifier.align(Alignment.Center), color = page, contentColor = ink) { Text("Opening") }
        }
    }

    val close = { reader.show(Panel.None) }
    when (val panel = state.panel) {
        Panel.None -> Unit
        Panel.Contents -> ModalBottomSheet(close) { Contents(reader) }
        Panel.Search -> ModalBottomSheet(close, sheetState = rememberModalBottomSheetState(true)) { Search(reader) }
        Panel.Marks -> ModalBottomSheet(close) { Marks(reader) }
        Panel.Text -> ModalBottomSheet(close) { TextSettings(reader) }
        is Panel.Highlight -> state.highlights.firstOrNull { it.id == panel.id }?.let { row ->
            var note by remember(row.id) { mutableStateOf(row.note.orEmpty()) }
            AlertDialog(
                onDismissRequest = close,
                title = { Text("Highlight") },
                text = {
                    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            HighlightColour.entries.forEach { colour ->
                                Swatch(Color(colour.argb), colour.id, row.color == colour.id) {
                                    reader.update(row, colour = colour.id, note = note)
                                }
                            }
                        }
                        OutlinedTextField(note, { note = it.take(10_000) }, label = { Text("Note") })
                    }
                },
                confirmButton = {
                    TextButton({
                        reader.update(row, note = note)
                        close()
                    }) { Text("Save") }
                },
                dismissButton = {
                    TextButton({
                        reader.delete(row)
                        close()
                    }) { Text("Delete") }
                },
            )
        }
        is Panel.Link -> AlertDialog(
            onDismissRequest = close,
            title = { Text("Open this link?") },
            text = { Text(panel.url) },
            confirmButton = { TextButton({ reader.openOutside(panel.url) }) { Text("Open") } },
            dismissButton = { TextButton(close) { Text("Cancel") } },
        )
    }
}

@Composable
private fun Swatch(colour: Color, name: String, selected: Boolean, pick: () -> Unit) {
    Box(
        Modifier.size(40.dp).background(colour, CircleShape)
            .border(if (selected) 3.dp else 0.dp, MaterialTheme.colorScheme.onSurface, CircleShape)
            .clickable(onClick = pick)
            .semantics { contentDescription = name },
    )
}

@Composable
private fun Contents(reader: ReaderActivity) {
    val entries = remember { reader.contents() }
    if (entries.isEmpty()) Text("This book has no contents list.", Modifier.padding(24.dp))
    LazyColumn {
        itemsIndexed(entries) { _, (depth, link) ->
            ListItem(
                headlineContent = { Text(link.title ?: "Untitled") },
                modifier = Modifier.clickable { reader.go(link) }.padding(start = (depth * 16).dp),
            )
        }
    }
}

@Composable
private fun Search(reader: ReaderActivity) {
    var query by rememberSaveable { mutableStateOf("") }
    Column(Modifier.fillMaxSize()) {
        OutlinedTextField(
            query, { query = it }, Modifier.fillMaxWidth().padding(horizontal = 16.dp),
            label = { Text("Search in book") }, singleLine = true,
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
            keyboardActions = KeyboardActions(onSearch = { reader.search(query) }),
        )
        if (reader.searching) Text("Searching", Modifier.padding(16.dp))
        LazyColumn {
            itemsIndexed(reader.results) { _, found ->
                val text = found.locator.text
                ListItem(
                    headlineContent = {
                        Text("${text.before.orEmpty().takeLast(40)}${text.highlight.orEmpty()}${text.after.orEmpty().take(40)}")
                    },
                    supportingContent = { found.locator.title?.let { Text(it) } },
                    modifier = Modifier.clickable { reader.go(found.locator) },
                )
            }
        }
    }
}

@Composable
private fun Marks(reader: ReaderActivity) {
    val rows = reader.state.highlights
    if (rows.isEmpty()) {
        Text("No bookmarks or highlights yet. Select some text to highlight it.", Modifier.padding(24.dp))
    }
    LazyColumn {
        itemsIndexed(rows, key = { _, row -> row.id }) { _, row ->
            val locator = remember(row.locator) {
                io.github.alexha192.babel.net.ApiJson.decodeFromString(
                    io.github.alexha192.babel.net.BookLocator.serializer(),
                    row.locator,
                )
            }
            val percent = (locator.totalProgression * 100).toInt()
            ListItem(
                headlineContent = {
                    Text(
                        if (row.kind == "bookmark") "Bookmark at $percent%" else locator.text?.exact.orEmpty(),
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                supportingContent = { row.note?.let { Text(it) } },
                trailingContent = {
                    SymbolButton(R.drawable.ic_close, "Remove") { reader.delete(row) }
                },
                modifier = Modifier.clickable { reader.go(row) },
            )
        }
    }
}

@Composable
private fun TextSettings(reader: ReaderActivity) {
    val style = reader.state.style
    Column(
        Modifier.padding(start = 24.dp, end = 24.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text("Font", style = MaterialTheme.typography.titleMedium)
        Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(8.dp)) {
            ReadingFont.entries.forEach { font ->
                androidx.compose.material3.FilterChip(
                    selected = style.font == font,
                    onClick = { reader.setStyle(style.copy(font = font)) },
                    label = { Text(font.label) },
                )
            }
        }
        Text("Text size ${style.size}", style = MaterialTheme.typography.titleMedium)
        var size by remember { mutableStateOf(style.size.toFloat()) }
        Slider(
            value = size,
            onValueChange = { size = it },
            onValueChangeFinished = { reader.setStyle(style.copy(size = size.roundToInt())) },
            valueRange = ReaderStyle.SIZES.first.toFloat()..ReaderStyle.SIZES.last.toFloat(),
            steps = ReaderStyle.SIZES.last - ReaderStyle.SIZES.first - 1,
        )
        Text("Page colour", style = MaterialTheme.typography.titleMedium)
        Row(horizontalArrangement = Arrangement.spacedBy(28.dp)) {
            PageColour.entries.forEach { colour ->
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Swatch(Color(colour.background), colour.label, style.colour == colour) {
                        reader.setStyle(style.copy(colour = colour))
                    }
                    Text(colour.label)
                }
            }
        }
    }
}
