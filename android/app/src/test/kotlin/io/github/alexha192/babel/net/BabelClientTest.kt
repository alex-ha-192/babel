package io.github.alexha192.babel.net

import io.github.alexha192.babel.repositoryRoot
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import okhttp3.OkHttpClient
import okhttp3.tls.HandshakeCertificates
import okhttp3.tls.HeldCertificate
import okio.Buffer
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File
import java.io.IOException
import java.net.InetAddress
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

class BabelClientTest {
    @get:Rule val folder = TemporaryFolder()

    private val host = InetAddress.getByName("localhost").canonicalHostName
    private val authority = HeldCertificate.Builder().certificateAuthority(0).build()
    private val servers = ArrayList<MockWebServer>()

    private fun leaf(name: String = host, expired: Boolean = false, signer: HeldCertificate? = authority) =
        HeldCertificate.Builder().addSubjectAlternativeName(name).apply {
            if (signer != null) signedBy(signer)
            if (expired) validityInterval(0, 1_000)
        }.build()

    private fun server(certificate: HeldCertificate = leaf()) = MockWebServer().also {
        it.useHttps(HandshakeCertificates.Builder().heldCertificate(certificate).build().sslSocketFactory())
        it.start()
        servers.add(it)
    }

    /** Stands in for the system's certificates, which trust [authority] here and nothing else. */
    private fun trusting(): OkHttpClient {
        val trust = HandshakeCertificates.Builder().addTrustedCertificate(authority.certificate).build()
        return OkHttpClient.Builder().sslSocketFactory(trust.sslSocketFactory(), trust.trustManager).build()
    }

    private fun client(server: MockWebServer, base: OkHttpClient = trusting()) =
        BabelClient(server.url("/").newBuilder().host(host).build(), "bbl_secret", base)

    @After
    fun stop() = servers.forEach { it.close() }

    private fun refuses(server: MockWebServer, base: OkHttpClient = trusting()) = runBlocking {
        try {
            client(server, base).sync(null, "2027-01-05T10:00:00.000Z", emptyList())
            fail("the certificate was accepted")
        } catch (e: IOException) {
            assertEquals(0, server.requestCount)
        }
    }

    @Test fun refusesSelfSigned() = refuses(server(leaf(signer = null)), BabelClient.defaultHttpClient())

    @Test fun refusesUnknownAuthority() = refuses(server(), BabelClient.defaultHttpClient())

    @Test fun refusesExpired() = refuses(server(leaf(expired = true)))

    @Test fun refusesWrongName() = refuses(server(leaf(name = "other.example")))

    @Test
    fun redirectsAreNotFollowed() = runBlocking {
        val other = server()
        val server = server()
        server.enqueue(MockResponse.Builder().code(302).addHeader("Location", other.url("/api/v1/sync").toString()).build())
        try {
            client(server).sync(null, "2027-01-05T10:00:00.000Z", emptyList())
            fail()
        } catch (e: ApiException) {
            assertEquals(302, e.status)
        }
        assertEquals(0, other.requestCount)
    }

    private fun golden(name: String) = Json.parseToJsonElement(
        File(repositoryRoot, "testdata/contract/$name.json").readText(),
    ).jsonObject.getValue("response").jsonObject

    private fun answer(name: String) = golden(name).let {
        MockResponse.Builder().code(it.getValue("status").toString().toInt()).body(it.getValue("body").toString()).build()
    }

    @Test
    fun readsTheGoldenSyncResponses() = runBlocking {
        for (name in listOf("sync_first", "sync_ops", "sync_empty", "sync_more", "sync_outcomes", "sync_disabled")) {
            val server = server()
            server.enqueue(answer(name))
            client(server).sync(null, "2027-01-05T10:00:00.000Z", emptyList())
        }
    }

    @Test
    fun sendsNullCursorAndTheTokenAndNoUnknownFields() = runBlocking {
        val server = server()
        server.enqueue(answer("sync_empty"))
        val locator = BookLocator("ab", 0, 0.5, precision = "exact")
        client(server).sync(null, "t", listOf(Op("id", "position", "b", "t", locator = locator.forRequest())))
        val request = server.takeRequest()
        assertEquals("Bearer bbl_secret", request.headers["Authorization"])
        val body = request.body!!.utf8()
        assertTrue(body, body.startsWith("{\"cursor\":null"))
        assertFalse(body, body.contains("precision") || body.contains("status") || body.contains("xpointer"))
    }

    @Test
    fun connectingSendsNoToken() = runBlocking {
        val server = server()
        server.enqueue(answer("device_connect_phone"))
        client(server).connect(DeviceRequest("owner", "pw", "phone", "Pixel", "0.1.0"))
        assertNull(server.takeRequest().headers["Authorization"])
    }

    @Test
    fun signedOutOnlyForTokenErrors() = runBlocking {
        for ((name, signedOut) in listOf("error_invalid_token" to true, "error_device_removed" to true, "error_wrong_credentials" to false)) {
            val server = server()
            server.enqueue(answer(name))
            try {
                client(server).sync(null, "t", emptyList())
                fail()
            } catch (e: ApiException) {
                assertEquals(name, signedOut, e.isSignedOut)
            }
        }
    }

    private val content = ByteArray(100_000) { (it % 251).toByte() }
    private val hash = MessageDigest.getInstance("SHA-256").digest(content).joinToString("") { "%02x".format(it) }

    private fun bytes(from: Int, to: Int) = Buffer().write(content, from, to - from)

    private fun download(server: MockWebServer): File {
        val file = File(folder.root, "book.epub")
        runBlocking { client(server).download("id", content.size.toLong(), hash, file) {} }
        return file
    }

    private fun failsToDownload(response: MockResponse) {
        val server = server()
        server.enqueue(response)
        try {
            download(server)
            fail()
        } catch (e: IOException) {
            assertFalse(File(folder.root, "book.epub").exists())
        }
    }

    @Test
    fun downloadsAndResumes() {
        val server = server()
        server.enqueue(MockResponse.Builder().body(bytes(0, 40_000)).build())
        try {
            download(server)
            fail()
        } catch (e: IOException) {
            assertEquals(40_000, File(folder.root, "book.epub.part").length())
        }
        server.enqueue(
            MockResponse.Builder().code(206).addHeader("Content-Range", "bytes 40000-99999/100000")
                .body(bytes(40_000, content.size)).build(),
        )
        assertArrayEquals(content, download(server).readBytes())
        server.takeRequest(1, TimeUnit.SECONDS)
        assertEquals("bytes=40000-", server.takeRequest().headers["Range"])
    }

    @Test
    fun corruptDownloadIsDeleted() {
        failsToDownload(MockResponse.Builder().body(Buffer().write(ByteArray(content.size))).build())
        assertFalse(File(folder.root, "book.epub.part").exists())
    }

    @Test
    fun endlessDownloadIsStoppedAndDeleted() {
        failsToDownload(MockResponse.Builder().chunkedBody(bytes(0, content.size).write(content), 8_192).build())
        assertFalse(File(folder.root, "book.epub.part").exists())
    }

    @Test
    fun onlyHttpsAddressesAreUsed() {
        assertEquals("https://books.example.org/", ServerAddress.clean(" books.example.org/some/path ").toString())
        assertEquals("https://a.ts.net:8443/", ServerAddress.clean("HTTPS://a.ts.net:8443?x=1").toString())
        for (bad in listOf("http://books.example.org", "ftp://x", "", "https://user:pw@x.org", "https://")) {
            assertNull(bad, ServerAddress.clean(bad))
        }
    }
}
