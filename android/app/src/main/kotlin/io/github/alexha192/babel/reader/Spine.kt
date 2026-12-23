package io.github.alexha192.babel.reader

import org.jsoup.nodes.Document
import org.jsoup.nodes.Element
import org.jsoup.parser.Parser
import java.io.File
import java.net.URLDecoder
import java.util.zip.ZipFile

/**
 * The book's spine as paths inside the zip, counting every item. Positions are counted against this
 * list (contract.md), while Readium's reading order leaves out non-linear items.
 */
object Spine {
    fun read(file: File): List<String> = ZipFile(file).use { zip ->
        val (folder, elements) = packageOf(zip) ?: return emptyList()
        val manifest = elements.filter { it.tagName().substringAfterLast(':') == "item" }
            .associate { it.attr("id") to it.attr("href") }
        elements.filter { it.tagName().substringAfterLast(':') == "itemref" }
            .map { resolve(folder, manifest[it.attr("idref")].orEmpty()) }
    }

    private fun packageOf(zip: ZipFile): Pair<String, List<Element>>? {
        fun xml(name: String): Document {
            val entry = zip.getEntry(name) ?: return Document("")
            // Whatever it is called, this is parsed as text, so the text limit applies to it.
            val bytes = zip.getInputStream(entry).use { atMost(it, BookCheck.MAX_TEXT_BYTES.toInt() + 1) }
            if (bytes.size > BookCheck.MAX_TEXT_BYTES) throw TooLarge()
            return Parser.xmlParser().parseInput(bytes.toString(Charsets.UTF_8), "")
        }
        val opfPath = xml("META-INF/container.xml").getAllElements()
            .firstOrNull { it.tagName().substringAfterLast(':') == "rootfile" }
            ?.attr("full-path") ?: return null
        return opfPath.substringBeforeLast('/', "") to xml(opfPath).getAllElements()
    }

    /** `InputStream.readNBytes` needs API 33. */
    private fun atMost(input: java.io.InputStream, limit: Int): ByteArray {
        val out = java.io.ByteArrayOutputStream()
        val buffer = ByteArray(64 * 1024)
        while (out.size() < limit) {
            val read = input.read(buffer, 0, minOf(buffer.size, limit - out.size()))
            if (read < 0) break
            out.write(buffer, 0, read)
        }
        return out.toByteArray()
    }

    class TooLarge : java.io.IOException("a text file in the book is too large")

    /** Paths that the package declares as text, whatever their names are. */
    fun declaredText(file: File): Set<String> = ZipFile(file).use { zip ->
        val (folder, elements) = packageOf(zip) ?: return emptySet()
        elements.filter { it.tagName().substringAfterLast(':') == "item" }
            .filter { item -> item.attr("media-type").lowercase().let { "xml" in it || "html" in it || "css" in it } }
            .mapTo(HashSet()) { resolve(folder, it.attr("href")) }
    }

    /** Joins an OPF-relative address to its folder, giving a decoded path inside the zip. */
    fun resolve(folder: String, href: String): String {
        val path = href.substringBefore('#').replace("+", "%2B")
        val decoded = runCatching { URLDecoder.decode(path, "UTF-8") }.getOrDefault(path)
        val parts = ArrayList<String>()
        for (part in "$folder/$decoded".split('/')) {
            when (part) {
                "", "." -> Unit
                ".." -> parts.removeLastOrNull()
                else -> parts.add(part)
            }
        }
        return parts.joinToString("/")
    }
}
