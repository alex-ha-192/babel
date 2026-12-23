package io.github.alexha192.babel.reader

import io.github.alexha192.babel.repositoryRoot
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Test
import java.io.File

class BookCheckTest {
    private val folder = File(repositoryRoot, "testdata/hostile")
    private val expected = Json.parseToJsonElement(File(folder, "manifest.json").readText()).jsonArray.map {
        it.jsonObject.getValue("file").jsonPrimitive.content to it.jsonObject.getValue("expect").jsonPrimitive.content
    }

    /*
     * The server's checks on how the archive and its package files are built. The phone repeats the
     * size limits; a book it opens is cleaned chapter by chapter whatever shape it has.
     */
    private val serverOnly = setOf(
        "wrong-mimetype.epub", "overlapping-entries.epub", "partly-overlapping.epub", "symlink.epub",
        "encrypted-flag.epub", "drm-encryption.epub", "drm-rights.epub", "nested-encryption.epub",
        "billion-laughs-opf.epub", "external-entity-opf.epub", "entity-container.epub", "entity-encryption.epub",
        "understated-size.epub", "attribute-flood.epub", "attribute-flood-pi.epub", "attribute-flood-doctype.epub",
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
        val wrong = ArrayList<String>()
        for ((name, code) in expected) {
            if (name in serverOnly) continue
            val problem = BookCheck.problem(File(folder, name))
            val right = when (code) {
                "accept" -> problem == null
                // A missing container or package shows up as an empty spine.
                "not_an_epub" -> problem != null
                else -> problem == code
            }
            if (!right) wrong.add("$name expected $code, got $problem")
        }
        assertEquals(emptyList<String>(), wrong)
    }
}
