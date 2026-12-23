package io.github.alexha192.babel.net

import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** Step 1 of "Connecting a device" in contract.md. */
object ServerAddress {
    /** Returns the server's origin, or null if the address may not be used. */
    fun clean(input: String): HttpUrl? {
        val trimmed = input.trim()
        if (trimmed.isEmpty()) return null
        val withScheme = if ("://" in trimmed) trimmed else "https://$trimmed"
        val url = withScheme.toHttpUrlOrNull() ?: return null
        if (!url.isHttps) return null
        // A name or password in the address is a sign of a disguised link.
        if (url.username.isNotEmpty() || url.password.isNotEmpty()) return null
        return HttpUrl.Builder().scheme("https").host(url.host).port(url.port).build()
    }
}
