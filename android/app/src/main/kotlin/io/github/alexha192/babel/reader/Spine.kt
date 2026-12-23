package io.github.alexha192.babel.reader

import org.jsoup.nodes.Document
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
        fun xml(name: String): Document {
            val entry = zip.getEntry(name) ?: return Document("")
            val text = zip.getInputStream(entry).use { it.readBytes() }.toString(Charsets.UTF_8)
            return Parser.xmlParser().parseInput(text, "")
        }
        val opfPath = xml("META-INF/container.xml").getAllElements()
            .firstOrNull { it.tagName().substringAfterLast(':') == "rootfile" }
            ?.attr("full-path") ?: return emptyList()
        val elements = xml(opfPath).getAllElements()
        val manifest = elements.filter { it.tagName().substringAfterLast(':') == "item" }
            .associate { it.attr("id") to it.attr("href") }
        val folder = opfPath.substringBeforeLast('/', "")
        elements.filter { it.tagName().substringAfterLast(':') == "itemref" }
            .map { resolve(folder, manifest[it.attr("idref")].orEmpty()) }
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
