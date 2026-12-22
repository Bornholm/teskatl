package org.teskatl.app

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.viewModels
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.lifecycle.lifecycleScope
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import org.teskatl.app.background.LinkService
import org.teskatl.app.model.SessionRef
import org.teskatl.app.notifications.AndroidNotifications
import org.teskatl.app.ui.Screen
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.teskatl.app.model.Settings
import org.teskatl.app.ui.NavViewModel
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.TeskatlApp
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
        // Toujours transmis : une activité recréée qui reçoit de nouveau son
        // intent d'origine n'importe pas deux fois le même partage
        // (NavViewModel).
        handle(intent, redelivered = savedInstanceState != null)
        askNotificationsOnce()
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
        handle(intent, redelivered = false)
    }

    private val notificationPermission = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) LinkService.refresh(this)
    }

    // Android 13 et plus : l'autorisation de notifier est demandée une fois,
    // dès qu'une machine est appairée. Refusée, elle reste réglable depuis
    // les réglages de Teskatl.
    private fun askNotificationsOnce() {
        if (Build.VERSION.SDK_INT < 33) return
        val app = TeskatlApplication.from(this)
        val store = app.store ?: return
        lifecycleScope.launch {
            app.repository.machines.first { it.isNotEmpty() }
            if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED) return@launch
            if (store.data.first().notificationPermissionAsked) return@launch
            store.update { it.copy(notificationPermissionAsked = true) }
            notificationPermission.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
    }

    // Partage depuis une autre application : choix de la destination ;
    // notification touchée : sa conversation, ou le détail de la demande.
    private fun handle(intent: Intent?, redelivered: Boolean) {
        if (intent?.action == AndroidNotifications.ACTION_OPEN) {
            // Activité recréée : la pile gardée montre déjà la destination.
            if (redelivered) return
            val machine = intent.getStringExtra(AndroidNotifications.EXTRA_MACHINE) ?: return
            val session = intent.getStringExtra(AndroidNotifications.EXTRA_SESSION) ?: return
            val ref = SessionRef(machine, session)
            nav.openConversation(ref)
            intent.getStringExtra(AndroidNotifications.EXTRA_APPROVAL)?.let { nav.push(Screen.Approval(ref, it)) }
            intent.getStringExtra(AndroidNotifications.EXTRA_QUESTION)?.let { nav.push(Screen.Questions(ref, it)) }
            return
        }
        val uris = when (intent?.action) {
            Intent.ACTION_SEND -> listOfNotNull(intent.parcelable(Intent.EXTRA_STREAM))
            Intent.ACTION_SEND_MULTIPLE -> intent.parcelableList(Intent.EXTRA_STREAM)
            else -> emptyList()
        }
        // Copie immédiate, pendant que l'autorisation de l'expéditeur vaut ;
        // portée par NavViewModel pour survivre à une rotation.
        navModel.importShared(uris, redelivered)
    }
}

@Suppress("DEPRECATION")
private fun Intent.parcelable(key: String): Uri? =
    if (Build.VERSION.SDK_INT >= 33) getParcelableExtra(key, Uri::class.java) else getParcelableExtra(key)

@Suppress("DEPRECATION")
private fun Intent.parcelableList(key: String): List<Uri> =
    (if (Build.VERSION.SDK_INT >= 33) getParcelableArrayListExtra(key, Uri::class.java) else getParcelableArrayListExtra(key)) ?: emptyList()
