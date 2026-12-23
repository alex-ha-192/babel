package io.github.alexha192.babel.reader

import io.github.alexha192.babel.repositoryRoot
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.xml.sax.InputSource
import java.io.File
import java.io.StringReader
import java.util.zip.ZipFile
import javax.xml.parsers.DocumentBuilderFactory
import org.w3c.dom.Element

class ChapterCleanerTest {
    private val policy = ReaderPolicy("testnonce")

    private fun clean(body: String, head: String = "") = ChapterCleaner.clean(
        "<html xmlns=\"http://www.w3.org/1999/xhtml\" xmlns:xlink=\"http://www.w3.org/1999/xlink\">" +
            "<head>$head</head><body>$body</body></html>",
        policy.nonce,
        policy.contentSecurityPolicy,
    )

    private fun body(source: String) = clean(source).substringAfter("<body>").substringBefore("</body>")

    /** Parses the output as XML and fails on anything that could run or reach out. */
    private fun assertSafe(output: String, name: String) {
        val factory = DocumentBuilderFactory.newInstance().apply { isNamespaceAware = true }
        val document = factory.newDocumentBuilder()
            .parse(InputSource(StringReader(output.substringAfter("<!DOCTYPE html>\n"))))
        val elements = document.getElementsByTagName("*")
        val banned = setOf(
            "script", "iframe", "frame", "object", "embed", "applet", "base", "form", "portal",
            "template", "foreignObject", "animate", "set", "input", "button",
        )
        var metas = 0
        for (i in 0 until elements.length) {
            val element = elements.item(i) as Element
            val tag = element.localName
            assertFalse("$name: <$tag>", tag in banned)
            if (tag == "meta") metas++
            val attributes = element.attributes
            for (k in 0 until attributes.length) {
                val attribute = attributes.item(k)
                val key = attribute.localName ?: attribute.nodeName
                val value = attribute.nodeValue.filter { it.code > 0x20 }.lowercase()
                assertFalse("$name: $key", key.startsWith("on"))
                assertFalse("$name: $key", key in setOf("srcdoc", "ping", "formaction", "srcset"))
                if (key == "href" || key == "src" || key == "poster" || key == "data") {
                    for (scheme in listOf("javascript:", "intent:", "file:", "content:", "vbscript:", "tel:")) {
                        assertFalse("$name: $value", value.startsWith(scheme))
                    }
                    if (!(tag == "a" || tag == "area")) {
                        assertFalse("$name: $tag $value", value.startsWith("http") || value.startsWith("//"))
                    }
                }
            }
        }
        // Only the policy and the marker that this class writes.
        assertEquals(name, 2, metas)
    }

    @Test
    fun everyHostileChapterComesOutInert() {
        val books = File(repositoryRoot, "testdata/hostile").listFiles { f -> f.name.endsWith(".epub") }!!
        var chapters = 0
        for (book in books) {
            if (BookCheck.problem(book) != null) continue
            ZipFile(book).use { zip ->
                for (entry in zip.entries()) {
                    if (!entry.name.endsWith("html")) continue
                    val source = zip.getInputStream(entry).readBytes().toString(Charsets.UTF_8)
                    assertSafe(ChapterCleaner.clean(source, policy.nonce, policy.contentSecurityPolicy), book.name)
                    chapters++
                }
            }
        }
        assertTrue("only $chapters chapters were checked", chapters > 10)
    }

    @Test
    fun policyComesFirstInHead() {
        val out = clean("<p>x</p>", "<title>t</title>")
        assertTrue(out.substringAfter("<head>").startsWith("<meta http-equiv=\"Content-Security-Policy\""))
    }

    @Test
    fun headIsCreatedWhenMissing() {
        val out = ChapterCleaner.clean("<p>just text</p>", policy.nonce, policy.contentSecurityPolicy)
        assertTrue(out.contains("<head><meta http-equiv=\"Content-Security-Policy\""))
        assertTrue(out.contains("<p>just text</p>"))
    }

    @Test
    fun removesActiveContent() {
        assertEquals("<p>ab</p>", body("<p onclick=\"x()\" ping=\"/p\">a<script>bad()</script>b</p>"))
        assertEquals("", body("<iframe src=\"a.html\">inner</iframe><object data=\"x\"/><form action=\"/\"/>"))
        assertEquals("<p>kept</p>", body("<noscript><p>kept</p></noscript>"))
        assertEquals("", body("<h:script xmlns:h=\"http://www.w3.org/1999/xhtml\">bad()</h:script>"))
        assertEquals("", body("<SCRIPT>bad()</SCRIPT>"))
    }

    @Test
    fun removesAddressesThatRunOrFetch() {
        for (url in listOf(
            "javascript:x()", "JavaScript:x()", " java\tscript:x()", "java&#10;script:x()", "intent://x",
            "file:///etc/passwd", "content://media", "tel:123", "data:text/html,x",
        )) {
            assertEquals(url, "<a>t</a>", body("<a href=\"$url\">t</a>"))
        }
        for (url in listOf("http://e.invalid/a.png", "//e.invalid/a.png", "\\\\e.invalid\\a.png", "https://e.invalid")) {
            assertEquals(url, "<img></img>", body("<img src=\"$url\"/>"))
        }
    }

    @Test
    fun keepsWhatABookNeeds() {
        assertEquals("<a href=\"ch2.xhtml#s\">n</a>", body("<a href=\"ch2.xhtml#s\">n</a>"))
        assertEquals("<a href=\"https://example.org/\">n</a>", body("<a href=\"https://example.org/\">n</a>"))
        assertEquals("<img src=\"data:image/png;base64,AA==\"></img>", body("<img src=\"data:image/png;base64,AA==\"/>"))
        assertTrue(clean("", "<link rel=\"stylesheet\" href=\"a.css\"/>").contains("href=\"a.css\""))
        assertFalse(clean("", "<link rel=\"preload\" href=\"a.css\"/>").contains("a.css"))
        assertFalse(clean("", "<link rel=\"stylesheet\" href=\"https://e.invalid/a.css\"/>").contains("e.invalid"))
        assertTrue(clean("", "<style>p > a { color: red }</style>").contains("p &gt; a { color: red }"))
    }

    @Test
    fun linkFragmentsThatCouldLeaveReadiumsStringAreDropped() {
        for (fragment in listOf("%22);window.BABEL_CANARY=1;//", "&quot;);x()//", "a%5C", "a%0Ab", "a b", "%E2%80%A8", "%zz", "x')")) {
            assertEquals(fragment, "<a href=\"ch1.xhtml\">n</a>", body("<a href=\"ch1.xhtml#$fragment\">n</a>"))
        }
        for (fragment in listOf("s1", "note-2.a:b_c", "%C3%A9tude", "")) {
            assertEquals(fragment, "<a href=\"#$fragment\">n</a>", body("<a href=\"#$fragment\">n</a>"))
        }
    }

    @Test
    fun cleansSvg() {
        val out = body(
            "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 1 1\" onload=\"x()\">" +
                "<foreignObject><p>f</p></foreignObject><use xlink:href=\"other.svg#a\"/><use href=\"#a\"/>" +
                "<a href=\"#a\"><animate attributeName=\"href\" values=\"javascript:x()\"/></a></svg>",
        )
        assertTrue(out, out.contains("viewBox=\"0 0 1 1\""))
        assertTrue(out.contains("<use href=\"#a\">"))
        assertFalse(out, Regex("foreignObject|other\\.svg|animate|onload|javascript").containsMatchIn(out))
    }

    @Test
    fun deepNestingDoesNotOverflowAndIsFlattened() {
        val out = body("<div>".repeat(10_000) + "end" + "</div>".repeat(10_000))
        assertTrue(out.contains("end"))
        assertTrue(Regex("<div>").findAll(out).count() <= 256)
    }

    @Test
    fun documentsThatSkippedTheCleanerAreRefused() {
        assertNull(policy.finishDocument("<html><head></head><body><script>x()</script></body></html>"))
        assertNull(policy.finishDocument("<meta name=\"babel-clean\" content=\"guess\"/>"))
        assertNotNull(policy.finishDocument(clean("<p>x</p>")))
    }
}
