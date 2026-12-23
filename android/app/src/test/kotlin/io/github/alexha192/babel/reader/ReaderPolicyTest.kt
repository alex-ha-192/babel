package io.github.alexha192.babel.reader

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ReaderPolicyTest {
    private val policy = ReaderPolicy("n0nce")

    @Test
    fun onlyTheBookAndReadiumsFilesAreServed() {
        assertEquals(ReaderPolicy.Request.Book, policy.classify("https", "readium_package", -1, "/OEBPS/a.xhtml"))
        assertEquals(
            ReaderPolicy.Request.Asset("https://readium_assets/fonts/a.ttf"),
            policy.classify("https", "readium_package", -1, "/__babel_assets__/fonts/a.ttf"),
        )
        for ((scheme, host) in listOf("https" to "example.org", "http" to "readium_package", "file" to "", "https" to "readium_assets")) {
            assertEquals(ReaderPolicy.Request.Refused, policy.classify(scheme, host, -1, "/a"))
        }
        assertEquals(ReaderPolicy.Request.Refused, policy.classify("https", "readium_package", 444, "/a"))
        assertEquals(ReaderPolicy.Request.Refused, policy.classify("https", "readium_package", -1, "/__babel_assets__/../a"))
    }

    @Test
    fun onlyReadiumsOwnTagsGetTheNonce() {
        val marker = "<meta name=\"babel-clean\" content=\"n0nce\"/>"
        val out = policy.finishDocument(
            "$marker<script type=\"text/javascript\" src=\"https://readium_assets/readium/scripts/a.js\"></script>" +
                "<script src=\"b.js\"></script>",
        )!!
        assertTrue(out.contains("nonce=\"n0nce\" src=\"https://readium_package/__babel_assets__/readium/scripts/a.js\""))
        assertTrue(out.contains("<script src=\"b.js\"></script>"))
    }

    @Test
    fun webRtcIsRemovedBeforeAnythingElse() {
        val out = policy.finishDocument("<head><meta name=\"babel-clean\" content=\"n0nce\"/></head>")!!
        assertTrue(out.startsWith("<head><script nonce=\"n0nce\">['RTCPeerConnection'"))
        assertFalse(ReaderPolicy.NO_WEBRTC.any { it in "<&" })
    }

    @Test
    fun policyAllowsNoNetworkAndNoScriptByAddress() {
        val csp = policy.contentSecurityPolicy
        for (rule in listOf("default-src 'none'", "connect-src 'none'", "frame-src 'none'", "form-action 'none'", "base-uri 'none'")) {
            assertTrue(rule, csp.contains(rule))
        }
        assertTrue(csp.contains("script-src 'nonce-n0nce';"))
        assertFalse(csp.contains("https:"))
        assertNotEquals(ReaderPolicy().nonce, ReaderPolicy().nonce)
    }
}
