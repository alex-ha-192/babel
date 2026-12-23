package io.github.alexha192.babel

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.w3c.dom.Element
import java.io.File
import javax.xml.parsers.DocumentBuilderFactory

class ManifestTest {
    private fun parse(path: String) =
        DocumentBuilderFactory.newInstance().newDocumentBuilder().parse(File(moduleRoot, path))

    private val manifest = parse("src/main/AndroidManifest.xml")

    private fun elements(tag: String) =
        manifest.getElementsByTagName(tag).let { list -> (0 until list.length).map { list.item(it) as Element } }

    @Test
    fun onlyTheLauncherIsExportedAndThereAreNoDeepLinks() {
        val exported = listOf("activity", "service", "receiver", "provider")
            .flatMap { elements(it) }
            .filter { it.getAttribute("tools:node") != "remove" && it.getAttribute("android:exported") != "false" }
        assertEquals(listOf(".ui.MainActivity"), exported.map { it.getAttribute("android:name") })
        assertEquals(0, elements("data").size)
    }

    @Test
    fun nothingIsBackedUp() {
        val application = elements("application").single()
        assertEquals("false", application.getAttribute("android:allowBackup"))
        val rules = File(moduleRoot, "src/main/res/xml/data_extraction_rules.xml").readText()
        for (domain in listOf("root", "file", "database", "sharedpref", "external")) {
            assertEquals(domain, 2, Regex("<exclude domain=\"$domain\"").findAll(rules).count())
        }
    }

    @Test
    fun onlyNetworkPermissions() {
        assertEquals(
            listOf("android.permission.INTERNET", "android.permission.ACCESS_NETWORK_STATE"),
            elements("uses-permission").map { it.getAttribute("android:name") },
        )
    }

    @Test
    fun noCleartextAndNoCustomTrust() {
        val config = File(moduleRoot, "src/main/res/xml/network_security_config.xml").readText()
        assertTrue(config.contains("cleartextTrafficPermitted=\"false\""))
        val banned = Regex("X509TrustManager|HostnameVerifier|hostnameVerifier|sslSocketFactory|onReceivedSslError")
        val offenders = File(moduleRoot, "src/main").walk()
            .filter { it.extension == "kt" || it.extension == "java" }
            .filter { banned.containsMatchIn(it.readText()) }
            .toList()
        assertEquals(emptyList<File>(), offenders)
    }
}
