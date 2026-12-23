package io.github.alexha192.babel.ui

import android.content.Intent
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.ExperimentalMaterial3ExpressiveApi
import androidx.compose.material3.Icon
import androidx.compose.material3.Scaffold
import androidx.compose.material3.ShortNavigationBar
import androidx.compose.material3.ShortNavigationBarItem
import androidx.compose.material3.Snackbar
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import io.github.alexha192.babel.R
import io.github.alexha192.babel.babel
import io.github.alexha192.babel.data.BookRow
import io.github.alexha192.babel.reader.ReaderActivity

private enum class Tab(val label: String, val icon: Int, val selectedIcon: Int) {
    Reading("Reading", R.drawable.ic_menu_book, R.drawable.ic_menu_book_f),
    Library("Library", R.drawable.ic_shelves, R.drawable.ic_shelves_f),
    Data("Your data", R.drawable.ic_database, R.drawable.ic_database_f),
}

class MainActivity : ComponentActivity() {

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent { BabelTheme { Main(::open) } }
    }

    override fun onStart() {
        super.onStart()
        babel.library.syncNow()
    }

    private fun open(book: BookRow) {
        if (book.downloadedSha256 == null) {
            babel.library.download(book)
        } else {
            startActivity(Intent(this, ReaderActivity::class.java).putExtra(ReaderActivity.BOOK_ID, book.id))
        }
    }
}

@OptIn(ExperimentalMaterial3ExpressiveApi::class)
@Composable
private fun Main(open: (BookRow) -> Unit) {
    val app = androidx.compose.ui.platform.LocalContext.current.babel
    val stored by app.accounts.account.collectAsStateWithLifecycle(initialValue = null)
    val books by remember { app.database.library().books() }.collectAsStateWithLifecycle(initialValue = null)
    val problem by app.library.problem.collectAsStateWithLifecycle()
    var tab by rememberSaveable { mutableStateOf(Tab.Reading) }
    val snackbars = remember { SnackbarHostState() }

    LaunchedEffect(problem) {
        problem?.let {
            snackbars.showSnackbar(it, duration = SnackbarDuration.Short)
            app.library.dismissProblem()
        }
    }

    // Nothing is drawn until both are known, so the connect screen never flashes past.
    val account = stored ?: return
    val library = books ?: return
    if (account.account == null) {
        ConnectScreen(kept = library.isNotEmpty())
        return
    }

    Scaffold(
        snackbarHost = { SnackbarHost(snackbars) { Snackbar(it) } },
        bottomBar = {
            ShortNavigationBar {
                Tab.entries.forEach {
                    ShortNavigationBarItem(
                        selected = tab == it,
                        onClick = { tab = it },
                        icon = { Icon(painterResource(if (tab == it) it.selectedIcon else it.icon), null) },
                        label = { Text(it.label) },
                    )
                }
            }
        },
    ) { insets ->
        Box(Modifier.fillMaxSize().padding(insets)) {
            when (tab) {
                Tab.Reading -> ReadingScreen(library, open) { tab = Tab.Library }
                Tab.Library -> LibraryScreen(library, open)
                Tab.Data -> DataScreen(library.size)
            }
        }
    }
}
