package io.github.alexha192.babel.reader

import java.security.SecureRandom
import java.util.Base64

/**
 * What the reader WebView may load (A-7, A-8), kept free of Android types so it can be unit tested.
 *
 * Readium serves the book from `https://readium_package` and its own files from
 * `https://readium_assets`. Chromium ignores a policy source containing an underscore, so the
 * assets are moved under a reserved path of the book's origin and scripts are allowed by a nonce
 * that no book can know, not by where they come from.
 */
class ReaderPolicy(val nonce: String = randomToken()) {

    val contentSecurityPolicy: String =
        "default-src 'none'; script-src 'nonce-$nonce'; style-src 'self' 'unsafe-inline'; " +
            "img-src 'self' data:; font-src 'self' data:; media-src 'self'; connect-src 'none'; " +
            "frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"

    sealed interface Request {
        /** A file of the book. */
        data object Book : Request

        /** One of Readium's own files, to be fetched from [url]. */
        data class Asset(val url: String) : Request
        data object Refused : Request
    }

    fun classify(scheme: String?, host: String?, port: Int, path: String?): Request {
        if (scheme != "https" || host != PACKAGE_HOST || port != -1 || path == null) return Request.Refused
        if (!path.startsWith(ASSET_PATH)) return Request.Book
        val asset = path.removePrefix(ASSET_PATH)
        if (asset.split('/').any { it == ".." || it == "." }) return Request.Refused
        return Request.Asset("https://$ASSETS_HOST/$asset")
    }

    fun isDocument(mimeType: String?): Boolean {
        val mime = mimeType?.substringBefore(';')?.trim()?.lowercase() ?: return false
        return mime == "application/xhtml+xml" || mime == "text/html"
    }

    /**
     * Prepares a chapter after Readium has added its files to it. Returns null if the chapter did
     * not go through [ChapterCleaner], in which case it must not be shown.
     */
    fun finishDocument(html: String): String? {
        val marker = "<meta name=\"${ChapterCleaner.MARKER_NAME}\" content=\"$nonce\"/>"
        if (!html.contains(marker)) return null
        return html
            .replaceFirst("<head>", "<head><script nonce=\"$nonce\">$NO_WEBRTC</script>")
            .replace(
                "<script type=\"text/javascript\" src=\"https://$ASSETS_HOST/readium/scripts/",
                "<script type=\"text/javascript\" nonce=\"$nonce\" src=\"https://$ASSETS_HOST/readium/scripts/",
            )
            .replace("https://$ASSETS_HOST/", "https://$PACKAGE_HOST$ASSET_PATH")
    }

    companion object {
        const val PACKAGE_HOST = "readium_package"
        const val ASSETS_HOST = "readium_assets"
        const val ASSET_PATH = "/__babel_assets__/"

        /**
         * WebRTC ignores both the content policy and the proxy, so it is taken away before anything
         * else runs. A second barrier only: the first is that no book script runs at all.
         * Written without characters that XML would need escaped.
         */
        const val NO_WEBRTC =
            "['RTCPeerConnection','webkitRTCPeerConnection','RTCDataChannel'].forEach(function(n){" +
                "try{Object.defineProperty(window,n,{value:undefined,writable:false,configurable:false})}" +
                "catch(e){}});"

        fun randomToken(): String {
            val bytes = ByteArray(24).also { SecureRandom().nextBytes(it) }
            return Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)
        }
    }
}
