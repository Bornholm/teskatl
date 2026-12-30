package org.teskatl.app.background

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.teskatl.app.TeskatlApplication

// Au démarrage du téléphone, ou après une mise à jour de l'application,
// qui arrête le service, relance le suivi si les réglages le demandent
// et qu'une machine est appairée. Android peut le refuser : le refus est
// gardé et dit dans les réglages ; le suivi reprendra à l'ouverture.
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val boot = intent.action == Intent.ACTION_BOOT_COMPLETED
        if (!boot && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        val app = TeskatlApplication.from(context)
        val store = app.store ?: return
        val pending = goAsync()
        CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate).launch {
            try {
                val settings = app.repository.settings.first()
                if (!settings.keepInBackground || boot && !settings.startAtBoot) return@launch
                val machines = withTimeoutOrNull(5_000) { app.repository.machines.first() }
                if (machines.isNullOrEmpty()) return@launch
                val started = LinkService.start(context)
                if (boot) store.update { it.copy(bootStartRefused = !started) }
            } finally {
                pending.finish()
            }
        }
    }
}
