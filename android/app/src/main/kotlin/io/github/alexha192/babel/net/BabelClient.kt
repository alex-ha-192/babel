package io.github.alexha192.babel.net

import kotlinx.coroutines.ensureActive
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.Buffer
import java.io.File
import java.io.IOException
import java.io.OutputStream
import java.io.RandomAccessFile
import java.security.MessageDigest
import java.util.concurrent.TimeUnit
import kotlin.coroutines.coroutineContext

class ApiException(val status: Int, val code: String, val retryAfterSeconds: Long? = null) :
    IOException("server answered $status $code") {
    /** The token no longer works (contract.md, "Connecting a device"). */
    val isSignedOut get() = status == 401 && (code == "invalid_token" || code == "device_removed")
}

/**
 * Talks to one server. Every request is built from [origin], so the token cannot be sent anywhere
 * else, and redirects are never followed (A-2). TLS is left to the platform (A-1).
 */
class BabelClient(
    val origin: HttpUrl,
    private val token: String?,
    base: OkHttpClient = defaultHttpClient(),
) {
    private val http = base.newBuilder().followRedirects(false).followSslRedirects(false).build()

    suspend fun connect(request: DeviceRequest): DeviceResponse =
        post("devices", ApiJson.encodeToString(DeviceRequest.serializer(), request), DeviceResponse.serializer(), false)

    suspend fun sync(cursor: String?, clientNow: String, ops: List<Op>): SyncResponse {
        // `cursor` is required even when it is null, unlike every other optional field.
        val body = JsonObject(
            mapOf<String, JsonElement>(
                "cursor" to (cursor?.let { JsonPrimitive(it) } ?: JsonNull),
                "client_now" to JsonPrimitive(clientNow),
                "ops" to kotlinx.serialization.json.JsonArray(ops.map { ApiJson.encodeToJsonElement(Op.serializer(), it) }),
            ),
        )
        return post("sync", body.toString(), SyncResponse.serializer(), true)
    }

    suspend fun patchSettings(patch: SettingsPatch): Settings {
        val body = ApiJson.encodeToString(SettingsPatch.serializer(), patch).toRequestBody(JSON)
        return json(request("settings").patch(body).build(), Settings.serializer())
    }

    suspend fun opdsPassword(): OpdsLogin =
        json(request("opds-password").post(ByteArray(0).toRequestBody()).build(), OpdsLogin.serializer())

    suspend fun disconnect() {
        call(request("devices/self").delete().build()).use { check(it) }
    }

    suspend fun cover(bookId: String, variant: String, version: Int): ByteArray =
        call(request("books/$bookId/cover/$variant", query = "v" to version.toString()).build()).use {
            check(it)
            readLimited(it, MAX_COVER_BYTES)
        }

    suspend fun export(what: String, into: OutputStream) {
        call(request("export/$what").build()).use { response ->
            check(response)
            val input = response.body.byteStream()
            val buffer = ByteArray(64 * 1024)
            var total = 0L
            while (true) {
                coroutineContext.ensureActive()
                val read = input.read(buffer)
                if (read < 0) break
                total += read
                if (total > MAX_EXPORT_BYTES) throw IOException("export is larger than expected")
                into.write(buffer, 0, read)
            }
        }
    }

    /**
     * Downloads a book to [destination] through a `.part` file, resuming one that is already there.
     * The file only appears if it has exactly the announced size and SHA-256 (A-10).
     */
    suspend fun download(bookId: String, size: Long, sha256: String, destination: File, progress: (Long) -> Unit) {
        if (size <= 0 || size > MAX_BOOK_BYTES) throw IOException("announced size is not acceptable")
        val part = File(destination.path + ".part")
        var have = if (part.exists()) part.length() else 0
        if (have >= size) {
            part.delete()
            have = 0
        }
        val request = request("books/$bookId/file")
        if (have > 0) request.header("Range", "bytes=$have-").header("If-Range", "\"$sha256\"")

        call(request.build()).use { response ->
            check(response)
            val resumed = response.code == 206 &&
                response.header("Content-Range")?.startsWith("bytes $have-") == true
            if (response.code == 206 && !resumed) {
                part.delete()
                throw IOException("server sent the wrong part")
            }
            if (!resumed) have = 0
            RandomAccessFile(part, "rw").use { file ->
                file.setLength(have)
                file.seek(have)
                val input = response.body.byteStream()
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    coroutineContext.ensureActive()
                    val read = input.read(buffer)
                    if (read < 0) break
                    if (have + read > size) {
                        part.delete()
                        throw IOException("server sent more than announced")
                    }
                    file.write(buffer, 0, read)
                    have += read
                    progress(have)
                }
                file.fd.sync()
            }
        }
        // A short file is kept so that the next attempt can resume it.
        if (have < size) throw IOException("download stopped early")
        if (sha256Of(part) != sha256) {
            part.delete()
            throw IOException("checksum does not match")
        }
        if (!part.renameTo(destination)) throw IOException("could not save the book")
    }

    private suspend fun <T> post(path: String, body: String, serializer: KSerializer<T>, authorised: Boolean): T =
        json(request(path, authorised).post(body.toRequestBody(JSON)).build(), serializer)

    private fun request(path: String, authorised: Boolean = true, query: Pair<String, String>? = null): Request.Builder {
        val url = origin.newBuilder().addPathSegments("api/v1/$path")
        if (query != null) url.addQueryParameter(query.first, query.second)
        val builder = Request.Builder().url(url.build())
        if (authorised && token != null) builder.header("Authorization", "Bearer $token")
        return builder
    }

    private suspend fun <T> json(request: Request, serializer: KSerializer<T>): T =
        call(request).use { response ->
            check(response)
            val bytes = readLimited(response, MAX_JSON_BYTES)
            try {
                ApiJson.decodeFromString(serializer, bytes.toString(Charsets.UTF_8))
            } catch (e: SerializationException) {
                // The message would quote the response, which may hold titles or highlights.
                throw IOException("server sent something that could not be read")
            }
        }

    private suspend fun call(request: Request): Response = http.newCall(request).await()

    private fun check(response: Response) {
        if (response.isSuccessful) return
        val code = try {
            ApiJson.decodeFromString(ErrorBody.serializer(), readLimited(response, 64 * 1024).toString(Charsets.UTF_8))
                .error.code
        } catch (e: Exception) {
            "unknown"
        }
        throw ApiException(response.code, code, response.header("Retry-After")?.toLongOrNull())
    }

    private fun readLimited(response: Response, limit: Int): ByteArray {
        val source = response.body.source()
        val buffer = Buffer()
        while (source.read(buffer, 64 * 1024) != -1L) {
            if (buffer.size > limit) throw IOException("response is too large")
        }
        return buffer.readByteArray()
    }

    companion object {
        private val JSON = "application/json; charset=utf-8".toMediaType()
        const val MAX_JSON_BYTES = 32 * 1024 * 1024
        const val MAX_COVER_BYTES = 4 * 1024 * 1024
        const val MAX_EXPORT_BYTES = 512L * 1024 * 1024
        const val MAX_BOOK_BYTES = 200L * 1024 * 1024

        fun defaultHttpClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(10, TimeUnit.SECONDS)
            .readTimeout(30, TimeUnit.SECONDS)
            .writeTimeout(30, TimeUnit.SECONDS)
            .build()

        fun sha256Of(file: File): String {
            val digest = MessageDigest.getInstance("SHA-256")
            file.inputStream().use { input ->
                val buffer = ByteArray(64 * 1024)
                while (true) {
                    val read = input.read(buffer)
                    if (read < 0) break
                    digest.update(buffer, 0, read)
                }
            }
            return digest.digest().joinToString("") { "%02x".format(it) }
        }
    }
}
