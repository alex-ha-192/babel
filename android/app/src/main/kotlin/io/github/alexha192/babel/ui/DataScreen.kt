package io.github.alexha192.babel.ui

import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.net.Uri
import android.os.PersistableBundle
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.alexha192.babel.BuildConfig
import io.github.alexha192.babel.R
import io.github.alexha192.babel.babel
import io.github.alexha192.babel.data.SyncStateRow
import io.github.alexha192.babel.net.BabelClient
import io.github.alexha192.babel.net.OpdsLogin
import io.github.alexha192.babel.net.SettingsPatch
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.IOException

private data class Export(val what: String, val title: String, val detail: String, val file: String, val type: String)

private val exports = listOf(
    Export("highlights", "Export highlights", "Markdown, one file per book", "babel-highlights.zip", "application/zip"),
    Export("history", "Export reading history", "JSON, documented format", "babel-history.json", "application/json"),
    Export("catalogue", "Export the catalogue", "JSON, with covers", "babel-catalogue.zip", "application/zip"),
)

@Composable
fun DataScreen(bookCount: Int) {
    val context = LocalContext.current
    val app = context.babel
    val scope = rememberCoroutineScope()
    val state by remember { app.database.library().syncStateFlow() }.collectAsStateWithLifecycle(initialValue = null)
    val stored by app.accounts.account.collectAsStateWithLifecycle(initialValue = null)
    var message by remember { mutableStateOf<String?>(null) }
    var opds by remember { mutableStateOf<OpdsLogin?>(null) }
    var confirmDisconnect by remember { mutableStateOf(false) }
    var pending by remember { mutableStateOf<Export?>(null) }

    fun online(action: suspend (BabelClient) -> Unit) {
        scope.launch {
            try {
                val client = app.library.client()?.first ?: return@launch
                action(client)
            } catch (e: IOException) {
                message = "That needs the server, and it couldn't be reached."
            }
        }
    }

    fun change(patch: SettingsPatch, after: suspend (BabelClient) -> Unit = {}) = online { client ->
        val settings = client.patchSettings(patch)
        val dao = app.database.library()
        val row = dao.syncState() ?: SyncStateRow(cursor = null)
        dao.put(row.copy(opds = settings.opds, koreaderSync = settings.koreaderSync))
        after(client)
    }

    val save = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("*/*")) { uri: Uri? ->
        val export = pending
        if (uri != null && export != null) {
            online { client ->
                withContext(Dispatchers.IO) {
                    context.contentResolver.openOutputStream(uri, "wt")?.use { client.export(export.what, it) }
                        ?: throw IOException("cannot write the file")
                }
                message = "Saved."
            }
        }
    }

    Column(Modifier.verticalScroll(rememberScrollState())) {
        ScreenTitle("Your data")
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(24.dp)) {
            Column {
                SectionLabel("Where it lives")
                SegmentRow(0, 1) {
                    SegmentContent(
                        stored?.account?.origin.orEmpty().removePrefix("https://").trimEnd('/'),
                        "$bookCount books, kept as ordinary files in /books. Move or rename them and Babel keeps up.",
                    )
                }
                TextButton({
                    scope.launch {
                        message = "Syncing"
                        message = if (app.library.refresh()) "Up to date." else null
                    }
                }) { Text("Sync now") }
            }
            Column {
                SectionLabel("Works with other apps")
                SegmentRow(0, 2) {
                    SegmentContent("OPDS catalogue", "Download books in any OPDS app", trailing = {
                        Switch(state?.opds ?: false, { on ->
                            change(SettingsPatch(opds = on)) { client -> if (on) opds = client.opdsPassword() }
                        })
                    })
                }
                SegmentRow(1, 2) {
                    SegmentContent("KOReader sync", "Same page on your phone and Kobo", trailing = {
                        Switch(state?.koreaderSync ?: true, { on -> change(SettingsPatch(koreaderSync = on)) })
                    })
                }
            }
            Column {
                SectionLabel("Take it with you")
                exports.forEachIndexed { index, export ->
                    SegmentRow(index, exports.size) {
                        SegmentContent(export.title, export.detail, trailing = {
                            SymbolButton(R.drawable.ic_upload, export.title) {
                                pending = export
                                save.launch(export.file)
                            }
                        })
                    }
                }
            }
            message?.let { Text(it) }
            Column {
                Text("Babel ${BuildConfig.VERSION_NAME}")
                TextButton({ confirmDisconnect = true }) { Text("Disconnect") }
            }
        }
    }

    opds?.let { login ->
        AlertDialog(
            onDismissRequest = { opds = null },
            title = { Text("OPDS login") },
            text = { Text("${login.url}\n${login.username}\n${login.password}\n\nThe password is shown only now.") },
            confirmButton = {
                TextButton({
                    val clip = ClipData.newPlainText("OPDS password", login.password)
                    clip.description.extras = PersistableBundle().apply {
                        putBoolean(ClipDescription.EXTRA_IS_SENSITIVE, true)
                    }
                    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(clip)
                }) { Text("Copy password") }
            },
            dismissButton = { TextButton({ opds = null }) { Text("Done") } },
        )
    }
    if (confirmDisconnect) {
        AlertDialog(
            onDismissRequest = { confirmDisconnect = false },
            title = { Text("Disconnect?") },
            text = { Text("This removes the books and reading data from this phone, including changes not yet synced.") },
            confirmButton = {
                TextButton({
                    confirmDisconnect = false
                    app.library.scope.launch { app.library.disconnect() }
                }) { Text("Disconnect") }
            },
            dismissButton = { TextButton({ confirmDisconnect = false }) { Text("Cancel") } },
        )
    }
}
