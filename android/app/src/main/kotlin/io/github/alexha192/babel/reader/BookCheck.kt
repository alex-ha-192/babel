package io.github.alexha192.babel.reader

import java.io.File
import java.io.IOException
import java.text.Normalizer
import java.util.zip.ZipFile

/**
 * The size and name limits of security.md, applied again on the phone because the file on disk
 * could have been replaced after the server checked it.
 */
object BookCheck {
    const val MAX_ENTRIES = 10_000
    const val MAX_TOTAL_BYTES = 1L shl 30
    const val MAX_TEXT_BYTES = 10L shl 20
    private const val MAX_RATIO = 200
    private val textExtensions = setOf("xhtml", "html", "htm", "css", "xml", "opf", "ncx", "svg")

    /** Returns the error code from the contract, or null if the book may be opened. */
    fun problem(file: File): String? {
        try {
            ZipFile(file).use { zip ->
                if (zip.size() > MAX_ENTRIES) return "book_too_complex"
                val names = HashSet<String>()
                var total = 0L
                val buffer = ByteArray(64 * 1024)
                for (entry in zip.entries()) {
                    val name = entry.name
                    if (name.startsWith("/") || name.contains('\\') || name.contains('\u0000') ||
                        name.split('/').contains("..")
                    ) {
                        return "unsafe_archive"
                    }
                    val folded = Normalizer.normalize(name, Normalizer.Form.NFC).lowercase()
                    if (!names.add(folded)) return "unsafe_archive"
                    if (entry.isDirectory) continue

                    // Count while reading: the sizes in the header are the book's own claim.
                    val isText = name.substringAfterLast('.').lowercase() in textExtensions
                    var size = 0L
                    zip.getInputStream(entry).use { input ->
                        while (true) {
                            val read = input.read(buffer)
                            if (read < 0) break
                            size += read
                            total += read
                            if (total > MAX_TOTAL_BYTES) return "book_too_large"
                            if (isText && size > MAX_TEXT_BYTES) return "book_too_complex"
                        }
                    }
                    if (size > (1 shl 20) && size > entry.compressedSize.coerceAtLeast(1) * MAX_RATIO) {
                        return "book_too_complex"
                    }
                }
            }
        } catch (e: IOException) {
            return "not_an_epub"
        } catch (e: IllegalArgumentException) {
            return "unsafe_archive"
        }
        return null
    }
}
