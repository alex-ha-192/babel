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
    const val MAX_PIXELS = 50_000_000L
    const val MAX_IMAGE_BYTES = 20L shl 20
    const val MAX_SPINE = 5_000
    private val textExtensions = setOf("xhtml", "html", "htm", "css", "xml", "opf", "ncx", "svg")

    /** Returns the error code from the contract, or null if the book may be opened. */
    fun problem(file: File): String? {
        try {
            ZipFile(file).use { zip ->
                if (zip.size() > MAX_ENTRIES) return "book_too_complex"
                val names = HashSet<String>()
                val sizes = HashMap<String, Long>()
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
                    var picture = false
                    zip.getInputStream(entry).use { raw ->
                        val input = java.io.BufferedInputStream(raw, IMAGE_HEADER)
                        val pixels = if (isText) 0 else pixels(input)
                        if (pixels > MAX_PIXELS) return "book_too_complex"
                        picture = pixels > 0
                        while (true) {
                            val read = input.read(buffer)
                            if (read < 0) break
                            size += read
                            total += read
                            if (total > MAX_TOTAL_BYTES) return "book_too_large"
                            if (isText && size > MAX_TEXT_BYTES) return "book_too_complex"
                        }
                    }
                    sizes[name] = size
                    if (picture && size > MAX_IMAGE_BYTES) return "book_too_complex"
                    if (size > (1 shl 20) && size > entry.compressedSize.coerceAtLeast(1) * MAX_RATIO) {
                        return "book_too_complex"
                    }
                }
                if (Spine.declaredText(file).any { (sizes[it] ?: 0) > MAX_TEXT_BYTES }) return "book_too_complex"
            }
            val spine = Spine.read(file).size
            if (spine !in 1..MAX_SPINE) return "book_too_complex"
        } catch (e: Spine.TooLarge) {
            return "book_too_complex"
        } catch (e: IOException) {
            return "not_an_epub"
        } catch (e: IllegalArgumentException) {
            return "unsafe_archive"
        }
        return null
    }

    private const val IMAGE_HEADER = 256 * 1024

    /** Width times height as claimed by a PNG, GIF, JPEG, WebP or BMP header; 0 for anything else. */
    private fun pixels(input: java.io.BufferedInputStream): Long {
        input.mark(IMAGE_HEADER)
        val head = ByteArray(IMAGE_HEADER)
        var length = 0
        while (length < head.size) {
            val read = input.read(head, length, head.size - length)
            if (read < 0) break
            length += read
        }
        input.reset()
        fun byte(i: Int) = head[i].toLong() and 0xFF
        fun big(i: Int, n: Int) = (0 until n).fold(0L) { acc, k -> acc shl 8 or byte(i + k) }
        fun little(i: Int, n: Int) = (n - 1 downTo 0).fold(0L) { acc, k -> acc shl 8 or byte(i + k) }
        fun starts(vararg bytes: Int, at: Int = 0) =
            length >= at + bytes.size && bytes.indices.all { byte(at + it) == bytes[it].toLong() }

        if (starts(0x89, 0x50, 0x4E, 0x47) && length >= 24) return big(16, 4) * big(20, 4)
        if (starts(0x47, 0x49, 0x46, 0x38) && length >= 10) return little(6, 2) * little(8, 2)
        if (starts(0x52, 0x49, 0x46, 0x46) && starts(0x57, 0x45, 0x42, 0x50, at = 8) && length >= 30) {
            return when (String(head, 12, 4, Charsets.US_ASCII)) {
                "VP8X" -> (little(24, 3) + 1) * (little(27, 3) + 1)
                "VP8 " -> (little(26, 2) and 0x3FFF) * (little(28, 2) and 0x3FFF)
                "VP8L" -> little(21, 4).let { ((it and 0x3FFF) + 1) * ((it shr 14 and 0x3FFF) + 1) }
                else -> 0
            }
        }
        if (starts(0x42, 0x4D) && length >= 26) {
            // The height is negative for a picture stored from the top down.
            return kotlin.math.abs(little(18, 4).toInt().toLong()) * kotlin.math.abs(little(22, 4).toInt().toLong())
        }
        if (starts(0xFF, 0xD8)) {
            var i = 2
            while (i + 9 < length) {
                if (byte(i) != 0xFFL) return 0
                val marker = byte(i + 1).toInt()
                if (marker == 0xFF) {
                    i++
                    continue
                }
                if (marker in 0xC0..0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC) {
                    return big(i + 5, 2) * big(i + 7, 2)
                }
                i += 2 + big(i + 2, 2).toInt()
            }
        }
        return 0
    }
}
