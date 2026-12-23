package io.github.alexha192.babel.net

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json

/** Field names follow docs/plan/openapi.yaml. */
val ApiJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    encodeDefaults = true
}

@Serializable
data class TextQuote(val before: String? = null, val exact: String = "", val after: String? = null)

@Serializable
data class BookLocator(
    @SerialName("file_sha256") val fileSha256: String,
    @SerialName("spine_index") val spineIndex: Int,
    @SerialName("total_progression") val totalProgression: Double,
    val href: String? = null,
    val progression: Double? = null,
    val text: TextQuote? = null,
    val xpointer: String? = null,
    @SerialName("xpointer_end") val xpointerEnd: String? = null,
    val precision: String? = null,
) {
    /** `precision` is set by the server and refused in requests. */
    fun forRequest() = copy(precision = null)
}

@Serializable
data class BookFile(val sha256: String, val size: Long, val format: String)

@Serializable
data class Book(
    val id: String,
    val deleted: Boolean,
    val state: String? = null,
    val title: String? = null,
    val authors: List<String> = emptyList(),
    @SerialName("sort_title") val sortTitle: String? = null,
    val year: Int? = null,
    val language: String? = null,
    val description: String? = null,
    @SerialName("added_at") val addedAt: String? = null,
    @SerialName("cover_version") val coverVersion: Int = 0,
    val file: BookFile? = null,
)

@Serializable
data class Reading(
    @SerialName("book_id") val bookId: String,
    val status: String,
    @SerialName("status_at") val statusAt: String,
    @SerialName("read_at") val readAt: String? = null,
    @SerialName("device_id") val deviceId: String? = null,
    val locator: BookLocator? = null,
)

@Serializable
data class HighlightBody(
    val id: String,
    val kind: String,
    @SerialName("created_at") val createdAt: String,
    val locator: BookLocator,
    val color: String = "yellow",
    val style: String = "highlight",
    val note: String? = null,
)

@Serializable
data class HighlightChange(
    val id: String,
    @SerialName("book_id") val bookId: String,
    val deleted: Boolean,
    @SerialName("updated_at") val updatedAt: String,
    val highlight: HighlightBody? = null,
)

@Serializable
data class Settings(val opds: Boolean = false, @SerialName("koreader_sync") val koreaderSync: Boolean = true)

/** One queued change. Unused fields stay null and are left out of the request. */
@Serializable
data class Op(
    @SerialName("op_id") val opId: String,
    val type: String,
    @SerialName("book_id") val bookId: String,
    val at: String,
    val locator: BookLocator? = null,
    val status: String? = null,
    val highlight: HighlightBody? = null,
    @SerialName("highlight_id") val highlightId: String? = null,
)

@Serializable
data class OpResult(@SerialName("op_id") val opId: String, val outcome: String, val reason: String? = null)

@Serializable
data class SyncResponse(
    val cursor: String,
    val more: Boolean,
    @SerialName("server_now") val serverNow: String,
    val results: List<OpResult>,
    val settings: Settings,
    val books: List<Book>,
    val reading: List<Reading>,
    val highlights: List<HighlightChange>,
)

@Serializable
data class DeviceRequest(
    val username: String,
    val secret: String,
    val kind: String,
    val name: String,
    @SerialName("client_version") val clientVersion: String,
)

@Serializable
data class Device(val id: String, val kind: String, val name: String)

@Serializable
data class DeviceResponse(val device: Device, val token: String)

@Serializable
data class SettingsPatch(val opds: Boolean? = null, @SerialName("koreader_sync") val koreaderSync: Boolean? = null)

@Serializable
data class OpdsLogin(val url: String, val username: String, val password: String)

@Serializable
data class ErrorBody(val error: Detail) {
    @Serializable
    data class Detail(val code: String, val message: String = "")
}
