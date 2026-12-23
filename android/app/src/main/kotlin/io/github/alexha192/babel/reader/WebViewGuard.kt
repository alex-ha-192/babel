package io.github.alexha192.babel.reader

import android.annotation.SuppressLint
import android.net.Uri
import android.view.KeyEvent
import android.view.View
import android.view.ViewGroup
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.fragment.app.Fragment
import androidx.fragment.app.FragmentManager
import androidx.webkit.WebViewCompat
import androidx.webkit.WebViewFeature
import java.io.ByteArrayInputStream
import java.io.InputStream

/**
 * Locks down every WebView that Readium creates, the moment its view exists (A-8).
 *
 * Readium's own client stays in charge of the book. This one stands in front of it and decides what
 * reaches the page.
 */
class WebViewGuard(
    private val policy: ReaderPolicy,
    private val onRendererGone: () -> Unit,
) : FragmentManager.FragmentLifecycleCallbacks() {

    override fun onFragmentViewCreated(manager: FragmentManager, fragment: Fragment, view: View, state: android.os.Bundle?) {
        guard(view)
    }

    private fun guard(view: View) {
        if (view is WebView) {
            lockDown(view)
            return
        }
        if (view is ViewGroup) {
            for (i in 0 until view.childCount) guard(view.getChildAt(i))
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun lockDown(webView: WebView) {
        val readium = webView.webViewClient
        if (readium is Client) return
        webView.settings.apply {
            allowFileAccess = false
            allowContentAccess = false
            @Suppress("DEPRECATION")
            allowFileAccessFromFileURLs = false
            @Suppress("DEPRECATION")
            allowUniversalAccessFromFileURLs = false
            domStorageEnabled = false
            setGeolocationEnabled(false)
            mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
            blockNetworkLoads = true
            javaScriptCanOpenWindowsAutomatically = false
            setSupportMultipleWindows(false)
            mediaPlaybackRequiresUserGesture = true
        }
        webView.webViewClient = Client(readium)
        // Also covers frames that have no document of their own to carry the script.
        if (WebViewFeature.isFeatureSupported(WebViewFeature.DOCUMENT_START_SCRIPT)) {
            WebViewCompat.addDocumentStartJavaScript(webView, ReaderPolicy.NO_WEBRTC, setOf("*"))
        }
        // Readium asks for the chapter before this view can be reached, so that request may have
        // gone to its own client. Asking again, in this same turn of the main thread, cancels it
        // before anything of it is shown.
        webView.url?.let { webView.loadUrl(it) }
    }

    private inner class Client(private val readium: WebViewClient) : WebViewClient() {

        override fun shouldInterceptRequest(view: WebView, request: WebResourceRequest): WebResourceResponse {
            val url = request.url
            return when (val kind = policy.classify(url.scheme, url.host, url.port, url.path)) {
                ReaderPolicy.Request.Refused -> refused()
                is ReaderPolicy.Request.Asset -> pass(view, Redirected(request, Uri.parse(kind.url)))
                ReaderPolicy.Request.Book -> pass(view, request)
            }
        }

        private fun pass(view: WebView, request: WebResourceRequest): WebResourceResponse {
            val response = readium.shouldInterceptRequest(view, request) ?: return refused()
            response.responseHeaders = response.responseHeaders.orEmpty() + mapOf(
                "Content-Security-Policy" to policy.contentSecurityPolicy,
                "X-Content-Type-Options" to "nosniff",
                "X-DNS-Prefetch-Control" to "off",
                "Referrer-Policy" to "no-referrer",
            )
            if (policy.isDocument(response.mimeType)) {
                val source: InputStream = response.data ?: return refused()
                val html = source.use { it.readBytes() }.toString(Charsets.UTF_8)
                val finished = policy.finishDocument(html) ?: return refused()
                response.data = ByteArrayInputStream(finished.toByteArray(Charsets.UTF_8))
                response.encoding = "utf-8"
            }
            return response
        }

        private fun refused() = WebResourceResponse(
            "text/plain",
            "utf-8",
            403,
            "Forbidden",
            emptyMap(),
            ByteArrayInputStream(ByteArray(0)),
        )

        override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean =
            readium.shouldOverrideUrlLoading(view, request)

        override fun shouldOverrideKeyEvent(view: WebView, event: KeyEvent): Boolean =
            readium.shouldOverrideKeyEvent(view, event)

        override fun onPageFinished(view: WebView, url: String) = readium.onPageFinished(view, url)

        override fun onRenderProcessGone(view: WebView, detail: RenderProcessGoneDetail): Boolean {
            onRendererGone()
            return true
        }
    }

    private class Redirected(private val original: WebResourceRequest, private val target: Uri) : WebResourceRequest {
        override fun getUrl() = target
        override fun isForMainFrame() = original.isForMainFrame
        override fun isRedirect() = original.isRedirect
        override fun hasGesture() = original.hasGesture()
        override fun getMethod(): String = original.method
        override fun getRequestHeaders(): Map<String, String> = original.requestHeaders
    }
}
