package io.github.alexha192.babel.reader

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBarsIgnoringVisibility
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsIgnoringVisibility
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalFloatingToolbar
import androidx.compose.material3.Icon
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
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import io.github.alexha192.babel.R
import io.github.alexha192.babel.ui.SymbolButton
import io.github.alexha192.babel.ui.YoungSerif
import kotlin.math.roundToInt

/* Book text shown here goes through Text only, never a markup widget (A-11). */

@OptIn(ExperimentalMaterial3ExpressiveApi::class, ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun ReaderOverlay(reader: ReaderActivity) {
    val state = reader.state
    val page = Color(state.style.colour.background)
    val ink = Color(state.style.colour.text)

    val bookmarked = state.bookmarksHere.isNotEmpty()

    Box(Modifier.fillMaxSize()) {
        if (state.ready && state.chrome) {
            Surface(Modifier.fillMaxWidth(), color = page, contentColor = ink, shadowElevation = 3.dp) {
                Row(
                    Modifier.statusBarsPadding().height(64.dp).padding(start = 4.dp, end = 48.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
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
            HorizontalFloatingToolbar(
                expanded = true,
                modifier = Modifier.align(Alignment.BottomCenter).navigationBarsPadding().padding(bottom = 16.dp),
            ) {
                SymbolButton(R.drawable.ic_toc, "Contents") { reader.show(Panel.Contents) }
                SymbolButton(R.drawable.ic_search, "Search in book") { reader.show(Panel.Search) }
                SymbolButton(R.drawable.ic_text_fields, "Text settings") { reader.show(Panel.Text) }
                SymbolButton(
                    if (bookmarked) R.drawable.ic_bookmark_f else R.drawable.ic_bookmark,
                    if (bookmarked) "Remove bookmark" else "Bookmark this page",
                ) { reader.bookmark() }
                SymbolButton(R.drawable.ic_bookmarks, "Bookmarks and highlights") { reader.show(Panel.Marks) }
            }
        }
        if (state.ready && !state.chrome) {
            val percent = "${(state.progress * 100).toInt()}%"
            Text(
                listOfNotNull(state.chapter, percent).joinToString("  ·  "),
                Modifier.align(Alignment.BottomCenter).windowInsetsPadding(WindowInsets.navigationBarsIgnoringVisibility)
                    .padding(horizontal = 24.dp, vertical = 6.dp),
                color = ink.copy(alpha = 0.7f),
                style = MaterialTheme.typography.labelMedium,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        // With the bars up, the filled toolbar button says it; the ribbon would sit on the title.
        if (bookmarked && !state.chrome) {
            Icon(
                painterResource(R.drawable.ic_bookmark_f),
                "This page is bookmarked",
                Modifier.align(Alignment.TopEnd).windowInsetsPadding(WindowInsets.statusBarsIgnoringVisibility)
                    .padding(end = 12.dp).size(32.dp),
                tint = Color(0xFFC0392B),
            )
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
    val here = reader.state.chapter
    val current = entries.indexOfFirst { it.second.title == here }
    // Opens at the chapter being read, not at the start of a long list.
    val list = rememberLazyListState(maxOf(0, current - 2))
    LazyColumn(state = list) {
        itemsIndexed(entries) { index, (depth, link) ->
            ListItem(
                headlineContent = {
                    Text(link.title ?: "Untitled", fontWeight = if (index == current) FontWeight.Bold else null)
                },
                supportingContent = if (index == current) {
                    { Text("You are here") }
                } else {
                    null
                },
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

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Marks(reader: ReaderActivity) {
    var bookmarks by rememberSaveable { mutableStateOf(true) }
    val all = reader.state.highlights
    val rows = remember(all, bookmarks) {
        all.filter { (it.kind == "bookmark") == bookmarks }.sortedBy { it.place().totalProgression }
    }
    Row(Modifier.padding(horizontal = 16.dp), Arrangement.spacedBy(8.dp)) {
        FilterChip(bookmarks, { bookmarks = true }, { Text("Bookmarks (${all.count { it.kind == "bookmark" }})") })
        FilterChip(!bookmarks, { bookmarks = false }, { Text("Highlights (${all.count { it.kind != "bookmark" }})") })
    }
    if (rows.isEmpty()) {
        Text(
            if (bookmarks) {
                "No bookmarks yet. Tap the middle of a page, then the bookmark button."
            } else {
                "No highlights yet. Hold on a word to select text, then choose Highlight."
            },
            Modifier.padding(24.dp),
        )
    }
    LazyColumn {
        itemsIndexed(rows, key = { _, row -> row.id }) { _, row ->
            val place = remember(row.locator) { row.place() }
            val percent = "${(place.totalProgression * 100).toInt()}%"
            val words = place.text?.exact.orEmpty()
            val chapter = reader.chapterAt(place.spineIndex)
            ListItem(
                headlineContent = {
                    Text(
                        if (bookmarks) chapter ?: "Bookmark" else words,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                },
                overlineContent = { Text(if (bookmarks) percent else listOfNotNull(chapter, percent).joinToString(", ")) },
                supportingContent = (if (bookmarks) words else row.note)?.takeIf { it.isNotBlank() }?.let {
                    { Text(it, maxLines = 2, overflow = TextOverflow.Ellipsis) }
                },
                trailingContent = {
                    SymbolButton(R.drawable.ic_close, "Remove") { reader.delete(row) }
                },
                modifier = Modifier.clickable { reader.go(row) },
            )
        }
    }
}

/** The font and colour tiles of the mockup, each drawn in what it stands for. */
@Composable
private fun TextSettings(reader: ReaderActivity) {
    val style = reader.state.style
    val assets = LocalContext.current.assets
    val faces = remember { ReadingFont.entries.associateWith { FontFamily(Font("fonts/${it.file}_400.ttf", assets)) } }
    Column(
        Modifier.verticalScroll(rememberScrollState()).padding(start = 24.dp, end = 24.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text("Font", style = MaterialTheme.typography.titleMedium)
        Row(Modifier.horizontalScroll(rememberScrollState()), Arrangement.spacedBy(10.dp)) {
            ReadingFont.entries.forEach { font ->
                Choice(
                    font.label,
                    style.font == font,
                    Color(style.colour.background),
                    Color(style.colour.text),
                    RoundedCornerShape(16.dp),
                    faces.getValue(font),
                ) { reader.setStyle(style.copy(font = font)) }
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
        Row(horizontalArrangement = Arrangement.spacedBy(20.dp)) {
            PageColour.entries.forEach { colour ->
                Choice(
                    colour.label,
                    style.colour == colour,
                    Color(colour.background),
                    Color(colour.text),
                    CircleShape,
                    faces.getValue(style.font),
                ) { reader.setStyle(style.copy(colour = colour)) }
            }
        }
    }
}

@Composable
private fun Choice(
    label: String,
    selected: Boolean,
    background: Color,
    ink: Color,
    shape: Shape,
    face: FontFamily,
    pick: () -> Unit,
) {
    Column(
        Modifier.width(88.dp).selectable(selected, role = Role.RadioButton, onClick = pick),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(
            Modifier.size(width = if (shape == CircleShape) 56.dp else 76.dp, height = 56.dp)
                .background(background, shape)
                .border(
                    if (selected) 3.dp else 1.dp,
                    if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outline,
                    shape,
                ),
            Alignment.Center,
        ) { Text("Aa", color = ink, fontFamily = face, fontSize = 24.sp) }
        Text(
            label,
            style = MaterialTheme.typography.labelMedium,
            fontWeight = if (selected) FontWeight.Bold else null,
            textAlign = TextAlign.Center,
            maxLines = 2,
        )
    }
}
