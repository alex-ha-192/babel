package io.github.alexha192.babel.ui

import androidx.annotation.DrawableRes
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.produceState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import io.github.alexha192.babel.babel
import io.github.alexha192.babel.data.BookRow

@Composable
fun SymbolButton(@DrawableRes icon: Int, description: String, modifier: Modifier = Modifier, onClick: () -> Unit) {
    IconButton(onClick, modifier) { Icon(painterResource(icon), description) }
}

@Composable
fun Cover(book: BookRow, width: Dp, corner: Dp = 8.dp) {
    val app = LocalContext.current.babel
    val variant = if (width > 64.dp) "large" else "small"
    val image by produceState<android.graphics.Bitmap?>(null, book.id, book.coverVersion) {
        value = app.library.cover(book, variant)
    }
    val shape = Modifier.width(width).height(width * 1.5f).clip(RoundedCornerShape(corner))
    val bitmap = image
    if (bitmap != null) {
        Image(bitmap.asImageBitmap(), null, shape, contentScale = ContentScale.Crop)
    } else {
        Box(shape.background(MaterialTheme.colorScheme.surfaceVariant), Alignment.Center) {
            Text(
                book.title,
                Modifier.padding(4.dp),
                style = MaterialTheme.typography.labelSmall,
                textAlign = TextAlign.Center,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/** One row of a segmented list: the group's outer corners are large, the inner ones small. */
@Composable
fun SegmentRow(
    index: Int,
    count: Int,
    modifier: Modifier = Modifier,
    onClick: (() -> Unit)? = null,
    content: @Composable () -> Unit,
) {
    val top = if (index == 0) 16.dp else 4.dp
    val bottom = if (index == count - 1) 16.dp else 4.dp
    val shape = RoundedCornerShape(top, top, bottom, bottom)
    val color = MaterialTheme.colorScheme.surfaceContainerLow
    val full = modifier.fillMaxWidth().padding(bottom = 2.dp)
    if (onClick == null) {
        Surface(full, shape, color) { content() }
    } else {
        Surface(onClick, full, shape = shape, color = color) { content() }
    }
}

@Composable
fun SegmentContent(
    headline: String,
    supporting: String?,
    serif: Boolean = false,
    leading: @Composable (() -> Unit)? = null,
    trailing: @Composable (() -> Unit)? = null,
) {
    Row(
        Modifier.padding(start = 16.dp, end = 8.dp, top = 10.dp, bottom = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        leading?.invoke()
        Column(Modifier.weight(1f)) {
            Text(
                headline,
                style = if (serif) {
                    MaterialTheme.typography.titleMedium.copy(fontFamily = YoungSerif)
                } else {
                    MaterialTheme.typography.titleMedium
                },
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (!supporting.isNullOrEmpty()) {
                Text(
                    supporting,
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        trailing?.invoke()
    }
}

@Composable
fun EmptyState(title: String, body: String) {
    Column(
        Modifier.fillMaxSize().padding(32.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text(title, style = MaterialTheme.typography.headlineSmall, textAlign = TextAlign.Center)
        Text(body, textAlign = TextAlign.Center, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
fun ScreenTitle(title: String) {
    Box(Modifier.fillMaxWidth().height(112.dp).padding(start = 16.dp, bottom = 12.dp), Alignment.BottomStart) {
        Text(title, style = MaterialTheme.typography.displaySmall)
    }
}

@Composable
fun SectionLabel(text: String) {
    Text(
        text,
        Modifier.padding(start = 16.dp, bottom = 8.dp),
        style = MaterialTheme.typography.titleSmall,
        color = MaterialTheme.colorScheme.primary,
    )
}

val coverGap = Modifier.size(16.dp)
