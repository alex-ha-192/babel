package io.github.alexha192.babel

import android.app.Application
import android.content.Context
import android.webkit.WebView
import androidx.room.withTransaction
import androidx.webkit.ProxyConfig
import androidx.webkit.ProxyController
import androidx.webkit.WebViewFeature
import io.github.alexha192.babel.data.AccountStore
import io.github.alexha192.babel.data.LibraryDatabase
import io.github.alexha192.babel.sync.SyncEngine
import java.io.File

class BabelApp : Application() {
    val database by lazy { LibraryDatabase.open(this) }
    val accounts by lazy { AccountStore(this) }
    val sync by lazy { SyncEngine(database.library(), { block -> database.withTransaction { block() } }) }
    val library by lazy { Library(this) }

    override fun onCreate() {
        super.onCreate()
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        cutWebViewNetwork()
    }

    /**
     * The only WebViews in this app show books. Sending their traffic to a port nothing listens on
     * also stops what request interception never sees, such as WebSockets (A-8). The app's own
     * requests go through OkHttp and are not affected.
     */
    private fun cutWebViewNetwork() {
        if (!WebViewFeature.isFeatureSupported(WebViewFeature.PROXY_OVERRIDE)) return
        val nowhere = ProxyConfig.Builder()
            .addProxyRule("http://127.0.0.1:9")
            .removeImplicitRules()
            .build()
        ProxyController.getInstance().setProxyOverride(nowhere, { it.run() }, {})
    }

    fun bookFile(id: String): File = File(File(filesDir, "books").apply { mkdirs() }, "$id.epub")
}

val Context.babel: BabelApp get() = applicationContext as BabelApp
