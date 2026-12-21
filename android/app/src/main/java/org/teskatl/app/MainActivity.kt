package org.teskatl.app

import android.content.Intent
import android.net.Uri
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.viewModels
import androidx.activity.enableEdgeToEdge
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.model.Settings
import org.teskatl.app.ui.NavViewModel
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.TeskatlApp
import org.teskatl.app.ui.importAttachments
import org.teskatl.app.ui.theme.TeskatlTheme
import org.teskatl.app.ui.theme.isDarkTheme

class MainActivity : ComponentActivity() {
    private val navModel: NavViewModel by viewModels()

    // Pile de navigation, conservée par l'activité.
    val navigator: Navigator get() = navModel.nav
    private val nav get() = navigator

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val repo = TeskatlApplication.from(this).repository
        if (savedInstanceState == null) handle(intent)
        setContent {
            val settings by repo.settings.collectAsStateWithLifecycle(Settings())
            val dark = isDarkTheme(settings.theme)
            remember(dark) {
                val style = if (dark) SystemBarStyle.dark(android.graphics.Color.TRANSPARENT)
                else SystemBarStyle.light(android.graphics.Color.TRANSPARENT, android.graphics.Color.TRANSPARENT)
                enableEdgeToEdge(statusBarStyle = style, navigationBarStyle = style)
            }
            TeskatlTheme(settings.theme) {
                TeskatlApp(repo, nav)
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handle(intent)
    }

    // Partage depuis une autre application : choix de la destination.
    private fun handle(intent: Intent?) {
        val uris = when (intent?.action) {
            Intent.ACTION_SEND -> listOfNotNull(intent.parcelable(Intent.EXTRA_STREAM))
            Intent.ACTION_SEND_MULTIPLE -> intent.parcelableList(Intent.EXTRA_STREAM)
            else -> emptyList()
        }
        if (uris.isEmpty()) return
        // Copie immédiate, pendant que l'autorisation de l'expéditeur vaut.
        lifecycleScope.launch {
            val outcome = withContext(Dispatchers.IO) { importAttachments(this@MainActivity, uris) }
            // Même sans aucun fichier copié, l'écran de partage dit ce qui a échoué.
            nav.push(Screen.Share(outcome.sources, outcome.tooLarge, outcome.unreadable))
        }
    }
}

@Suppress("DEPRECATION")
private fun Intent.parcelable(key: String): Uri? =
    if (Build.VERSION.SDK_INT >= 33) getParcelableExtra(key, Uri::class.java) else getParcelableExtra(key)

@Suppress("DEPRECATION")
private fun Intent.parcelableList(key: String): List<Uri> =
    (if (Build.VERSION.SDK_INT >= 33) getParcelableArrayListExtra(key, Uri::class.java) else getParcelableArrayListExtra(key)) ?: emptyList()
