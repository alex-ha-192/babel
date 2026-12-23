package io.github.alexha192.babel.reader

import org.jsoup.nodes.Element
import org.jsoup.nodes.Node
import org.jsoup.nodes.TextNode
import org.jsoup.parser.Parser

/**
 * Rebuilds a chapter of an untrusted book from an allow-list (A-7).
 *
 * Nothing from the source markup is copied through: the output is written by this class from the
 * names it allows, with every value escaped, so it is well-formed by construction and contains no
 * comments, processing instructions, doctype or entity definitions.
 */
object ChapterCleaner {

    private const val MAX_DEPTH = 256
    private const val XHTML_NS = "http://www.w3.org/1999/xhtml"
    private const val SVG_NS = "http://www.w3.org/2000/svg"
    private const val MATHML_NS = "http://www.w3.org/1998/Math/MathML"
    private const val XLINK_NS = "http://www.w3.org/1999/xlink"
    private const val EPUB_NS = "http://www.idpf.org/2007/ops"

    /** Name of the `meta` element that proves a document went through this class. */
    const val MARKER_NAME = "babel-clean"

    private val htmlElements = words(
        "html head body title style link a abbr acronym address article aside b bdi bdo big " +
            "blockquote br caption center cite code col colgroup data dd del details dfn div dl dt " +
            "em figcaption figure font footer h1 h2 h3 h4 h5 h6 header hgroup hr i img ins kbd li " +
            "main mark nav ol p pre q rb rp rt rtc ruby s samp section small span strike strong " +
            "sub summary sup table tbody td tfoot th thead time tr tt u ul var wbr audio video " +
            "source track area map picture"
    )

    private val svgElements = words(
        "svg g defs desc title path rect circle ellipse line polyline polygon text tspan textPath " +
            "image use symbol marker linearGradient radialGradient stop clipPath mask pattern a style"
    )

    private val mathElements = words(
        "math mrow mi mn mo mtext mspace ms mfrac msqrt mroot mstyle merror mpadded mphantom " +
            "mfenced menclose msub msup msubsup munder mover munderover mmultiscripts mprescripts " +
            "none mtable mtr mtd maligngroup malignmark maction semantics"
    )

    /** Removed together with everything inside them. Other unknown elements keep their text. */
    private val droppedWithContent = words(
        "script iframe frame frameset object embed applet base form portal template meta " +
            "foreignobject animate animatemotion animatetransform set input button select textarea " +
            "annotation-xml handler listener"
    )

    private val droppedAttributes = words(
        "srcdoc srcset ping formaction action target download manifest autofocus base background " +
            "http-equiv nonce integrity crossorigin referrerpolicy rel-list is contenteditable autoplay " +
            "formtarget formmethod poster-set imagesrcset sandbox allow"
    )

    private val urlAttributes = words("href src poster data cite longdesc usemap")

    private val attributeName = Regex("[A-Za-z_][A-Za-z0-9_.-]*")
    private val scheme = Regex("^[a-z][a-z0-9+.-]*:")

    fun clean(source: String, marker: String, policy: String): String {
        val document = Parser.xmlParser().setTrackErrors(0).parseInput(source, "")
        val root = document.children().firstOrNull { localName(it.tagName()).equals("html", true) }

        val out = StringBuilder(source.length + 512)
        out.append("<!DOCTYPE html>\n<html xmlns=\"").append(XHTML_NS)
            .append("\" xmlns:epub=\"").append(EPUB_NS).append('"')
        root?.let { writeAttributes(out, it, "html", Space.HTML) }
        out.append("><head>")
        // The policy comes first so that it covers everything after it.
        out.append("<meta http-equiv=\"Content-Security-Policy\" content=\"").append(escape(policy)).append("\"/>")
        out.append("<meta name=\"").append(MARKER_NAME).append("\" content=\"").append(escape(marker)).append("\"/>")

        val top: List<Node> = root?.childNodes() ?: document.childNodes()
        val head = top.filterIsInstance<Element>().firstOrNull { localName(it.tagName()).equals("head", true) }
        head?.let { write(out, it.childNodes(), Space.HTML) }
        out.append("</head>")

        val body = top.filterIsInstance<Element>().firstOrNull { localName(it.tagName()).equals("body", true) }
        out.append("<body")
        body?.let { writeAttributes(out, it, "body", Space.HTML) }
        out.append('>')
        if (body != null) {
            write(out, body.childNodes(), Space.HTML)
        } else {
            write(out, top.filter { it !== head }, Space.HTML)
        }
        out.append("</body></html>")
        return out.toString()
    }

    private enum class Space { HTML, SVG, MATH }

    private class Frame(val nodes: Iterator<Node>, val space: Space, val closing: String?)

    /** Iterative so that a deeply nested chapter cannot exhaust the stack. */
    private fun write(out: StringBuilder, nodes: List<Node>, space: Space) {
        val stack = ArrayDeque<Frame>()
        stack.addLast(Frame(nodes.iterator(), space, null))
        var depth = 0
        while (stack.isNotEmpty()) {
            val frame = stack.last()
            if (!frame.nodes.hasNext()) {
                stack.removeLast()
                if (frame.closing != null) {
                    out.append("</").append(frame.closing).append('>')
                    depth--
                }
                continue
            }
            when (val node = frame.nodes.next()) {
                // CDATA sections are TextNodes and are escaped like any other text.
                is TextNode -> out.append(escape(node.wholeText))
                // jsoup keeps the content of style and script elements as data nodes.
                is org.jsoup.nodes.DataNode -> out.append(escape(node.wholeData))
                is Element -> {
                    val local = localName(node.tagName())
                    if (local.lowercase() in droppedWithContent) continue
                    val childSpace = when {
                        local == "svg" -> Space.SVG
                        local == "math" -> Space.MATH
                        else -> frame.space
                    }
                    val name = allowedName(local, childSpace)
                    val keep = name != null && depth < MAX_DEPTH &&
                        (name != "link" || isLocalStylesheet(node))
                    if (name == "link" && !keep) continue
                    if (!keep) {
                        // Unknown wrapper such as noscript: keep what is inside it.
                        stack.addLast(Frame(node.childNodes().iterator(), childSpace, null))
                        continue
                    }
                    out.append('<').append(name)
                    if (name == "svg" && frame.space != Space.SVG) {
                        out.append(" xmlns=\"").append(SVG_NS).append("\" xmlns:xlink=\"").append(XLINK_NS).append('"')
                    }
                    if (name == "math" && frame.space != Space.MATH) {
                        out.append(" xmlns=\"").append(MATHML_NS).append('"')
                    }
                    writeAttributes(out, node, name!!, childSpace)
                    out.append('>')
                    depth++
                    stack.addLast(Frame(node.childNodes().iterator(), childSpace, name))
                }
                else -> Unit // comments, doctypes, XML declarations, processing instructions
            }
        }
    }

    private fun allowedName(local: String, space: Space): String? {
        val set = when (space) {
            Space.HTML -> htmlElements
            Space.SVG -> svgElements
            Space.MATH -> mathElements
        }
        if (local in set) return local
        return if (space == Space.HTML) local.lowercase().takeIf { it in set } else null
    }

    private fun isLocalStylesheet(link: Element): Boolean {
        val rel = attribute(link, "rel")?.trim()?.lowercase() ?: return false
        val href = attribute(link, "href") ?: return false
        return rel == "stylesheet" && isRelative(href)
    }

    private fun attribute(element: Element, local: String): String? =
        element.attributes().firstOrNull { it.key.equals(local, true) }?.value

    private fun writeAttributes(out: StringBuilder, element: Element, name: String, space: Space) {
        val written = HashSet<String>()
        for (attribute in element.attributes()) {
            val key = attribute.key
            val prefix = key.substringBefore(':', "")
            val local = localName(key)
            val lower = local.lowercase()
            if (!attributeName.matches(local)) continue
            if (prefix == "xmlns" || key == "xmlns") continue
            if (lower.startsWith("on") || lower in droppedAttributes) continue
            // Only the three prefixes declared by this class may be written.
            val outName = when (prefix) {
                "" -> local
                "xml" -> if (local == "lang" || local == "space") "xml:$local" else continue
                "epub" -> "epub:$local"
                "xlink" -> if (space == Space.SVG && local == "href") "xlink:href" else continue
                else -> if (lower == "href") continue else local
            }
            var value = attribute.value
            if (lower in urlAttributes) {
                if (!isAllowedUrl(value, name, lower, space)) continue
                if (lower == "href") value = Fragments.clean(value)
            }
            if (!written.add(outName)) continue
            out.append(' ').append(outName).append("=\"").append(escape(value)).append('"')
        }
    }

    private fun isAllowedUrl(value: String, element: String, attribute: String, space: Space): Boolean {
        val url = normalise(value)
        if (space == Space.SVG && element == "use") return url.startsWith("#")
        if (url.startsWith("data:")) {
            val isImage = (element == "img" && attribute == "src") || (space == Space.SVG && element == "image")
            return isImage && url.startsWith("data:image/")
        }
        if (isRelative(value)) return true
        val isLink = attribute == "href" && (element == "a" || element == "area")
        return isLink && (url.startsWith("http://") || url.startsWith("https://"))
    }

    /** Browsers ignore control characters and spaces inside a scheme, so they are removed first. */
    private fun normalise(value: String): String =
        value.filter { it.code > 0x20 }.lowercase().replace('\\', '/')

    private fun isRelative(value: String): Boolean {
        val url = normalise(value)
        return !url.startsWith("//") && !scheme.containsMatchIn(url)
    }

    private fun localName(name: String) = name.substringAfterLast(':')

    private fun escape(text: String): String {
        val out = StringBuilder(text.length)
        var i = 0
        while (i < text.length) {
            val code = text.codePointAt(i)
            i += Character.charCount(code)
            when {
                code == '<'.code -> out.append("&lt;")
                code == '>'.code -> out.append("&gt;")
                code == '&'.code -> out.append("&amp;")
                code == '"'.code -> out.append("&quot;")
                // Characters that XML 1.0 does not allow are dropped.
                code < 0x20 && code != 0x9 && code != 0xA && code != 0xD -> Unit
                code in 0xD800..0xDFFF || code == 0xFFFE || code == 0xFFFF -> Unit
                else -> out.appendCodePoint(code)
            }
        }
        return out.toString()
    }

    private fun words(list: String): Set<String> = list.split(' ').toSet()
}
