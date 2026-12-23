package io.github.alexha192.babel.reader

import android.content.Context
import org.readium.r2.shared.publication.Href
import org.readium.r2.shared.publication.Layout
import org.readium.r2.shared.publication.Link
import org.readium.r2.shared.publication.Publication
import org.readium.r2.shared.util.asset.AssetRetriever
import org.readium.r2.shared.util.data.ReadError
import org.readium.r2.shared.util.getOrElse
import org.readium.r2.shared.util.http.DefaultHttpClient
import org.readium.r2.shared.util.Try
import org.readium.r2.shared.util.Url
import org.readium.r2.shared.util.resource.TransformingContainer
import org.readium.r2.shared.util.resource.TransformingResource
import org.readium.r2.streamer.PublicationOpener
import org.readium.r2.streamer.parser.epub.EpubParser
import java.io.File

/** A book that may not be shown. [code] is one of the contract's error codes. */
class BookRefused(val code: String) : Exception(code)

/** Opens a downloaded book with every chapter passed through [ChapterCleaner]. */
class BookOpener(private val context: Context) {

    suspend fun open(file: File, policy: ReaderPolicy): Publication {
        BookCheck.problem(file)?.let { throw BookRefused(it) }

        // Required by Readium. A book from a file never makes a request with it.
        val http = DefaultHttpClient()
        val retriever = AssetRetriever(context.contentResolver, http)
        val asset = retriever.retrieve(file).getOrElse { throw BookRefused("not_an_epub") }
        val opener = PublicationOpener(EpubParser(http))
        return opener.open(asset, allowUserInteraction = false, onCreatePublication = { harden(policy) })
            .getOrElse { throw BookRefused("not_an_epub") }
    }

    private fun Publication.Builder.harden(policy: ReaderPolicy) {
        val documents = (manifest.readingOrder + manifest.resources)
            .filter { it.mediaType?.isHtml == true }
            .map { it.url().removeFragment().toString() }
            .toSet()

        container = TransformingContainer(container) { url, resource ->
            val path = url.removeFragment().toString()
            val extension = path.substringAfterLast('.').lowercase()
            if (path !in documents && extension !in setOf("xhtml", "html", "htm")) {
                resource
            } else {
                TransformingResource(resource) { bytes ->
                    if (bytes.size > BookCheck.MAX_TEXT_BYTES) {
                        Try.failure(ReadError.Decoding("chapter is too large"))
                    } else {
                        val clean = ChapterCleaner.clean(decode(bytes), policy.nonce, policy.contentSecurityPolicy)
                        Try.success(clean.toByteArray(Charsets.UTF_8))
                    }
                }
            }
        }

        // Only chapters are shown as pages. Fixed layout is shown as ordinary text, because its
        // Readium page frames are not covered by the reader's content policy.
        // Contents entries and the like never pass the cleaner, so their fragments are checked here.
        manifest = manifest.copy(
            tableOfContents = manifest.tableOfContents.map(::withSafeFragment),
            links = manifest.links.map(::withSafeFragment),
            metadata = manifest.metadata.copy(layout = Layout.REFLOWABLE),
            readingOrder = manifest.readingOrder.filter { it.mediaType?.isHtml == true },
        )
        if (manifest.readingOrder.isEmpty()) throw BookRefused("not_an_epub")
    }

    private fun withSafeFragment(link: Link): Link {
        val url = link.url().toString()
        val safe = if (Fragments.isSafe(url)) link else {
            Url(Fragments.clean(url))?.let { link.copy(href = Href(it)) } ?: link.copy(href = Href(Url("#")!!))
        }
        return safe.copy(children = safe.children.map(::withSafeFragment))
    }

    private fun decode(bytes: ByteArray): String = when {
        bytes.size >= 2 && bytes[0] == 0xFF.toByte() && bytes[1] == 0xFE.toByte() -> bytes.toString(Charsets.UTF_16)
        bytes.size >= 2 && bytes[0] == 0xFE.toByte() && bytes[1] == 0xFF.toByte() -> bytes.toString(Charsets.UTF_16)
        else -> bytes.toString(Charsets.UTF_8).removePrefix("\uFEFF")
    }
}
