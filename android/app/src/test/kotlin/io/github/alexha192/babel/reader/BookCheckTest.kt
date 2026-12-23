package io.github.alexha192.babel.reader

import io.github.alexha192.babel.repositoryRoot
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import java.io.File

class BookCheckTest {
    private val folder = File(repositoryRoot, "testdata/hostile")
    private val expected = Json.parseToJsonElement(File(folder, "manifest.json").readText()).jsonArray.map {
        it.jsonObject.getValue("file").jsonPrimitive.content to it.jsonObject.getValue("expect").jsonPrimitive.content
    }

    /* Links, shared bytes, zip encryption and DRM are the server's checks; these are the phone's. */
    private val serverOnly = setOf(
        "wrong-mimetype.epub", "overlapping-entries.epub", "symlink.epub", "encrypted-flag.epub",
        "drm-encryption.epub", "drm-rights.epub", "billion-laughs-opf.epub", "external-entity-opf.epub",
    )

    @Test
    fun theTextLimitFollowsTheRoleNotTheName() {
        val big = "<x>" + " a".repeat(6_000_000) + "</x>"
        for (opf in listOf("content.bin", "content.opf")) {
            val file = File.createTempFile("big", ".epub").apply { deleteOnExit() }
            java.util.zip.ZipOutputStream(file.outputStream()).use { zip ->
                for ((name, text) in listOf(
                    "META-INF/container.xml" to "<container><rootfiles><rootfile full-path=\"$opf\"/></rootfiles></container>",
                    opf to big,
                )) {
                    zip.putNextEntry(java.util.zip.ZipEntry(name))
                    zip.write(text.toByteArray())
                }
            }
            assertEquals("book_too_complex", BookCheck.problem(file))
        }
    }

    @Test
    fun hostileBooksAreRefusedOrAccepted() {
        for ((name, code) in expected) {
            if (name in serverOnly) continue
            val problem = BookCheck.problem(File(folder, name))
            when (code) {
                "accept" -> assertNull(name, problem)
                // A missing container or package shows up as an empty spine.
                "not_an_epub" -> assertNotNull(name, problem)
                else -> assertEquals(name, code, problem)
            }
        }
    }
}
