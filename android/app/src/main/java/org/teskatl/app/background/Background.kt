package org.teskatl.app.background

import android.content.Context
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState

enum class ServiceCommand { START, STOP, NONE }

// Pourquoi le service s'est arrêté sans que le réglage le demande. Le suivi
// reprend à la prochaine ouverture de l'application.
enum class StopReason { USER, TIMEOUT }

/**
 * Le service au premier plan doit-il tourner ? Il tourne s'il y a de quoi
 * suivre (une machine appairée) et si le réglage le demande, sauf arrêt
 * depuis sa notification ou par Android, jusqu'à la prochaine ouverture.
 *
 * Android refuse de démarrer un tel service depuis l'arrière-plan : il
 * n'est démarré que l'application au premier plan (ou au démarrage du
 * téléphone, par [BootReceiver]). Arrêté, il ne repart pas seul.
 */
fun serviceCommand(keepInBackground: Boolean, hasMachines: Boolean, stopped: StopReason?, foreground: Boolean, running: Boolean): ServiceCommand =
    when {
        !keepInBackground || !hasMachines || stopped != null -> if (running) ServiceCommand.STOP else ServiceCommand.NONE
        !running && foreground -> ServiceCommand.START
        else -> ServiceCommand.NONE
    }

// État du lien résumé dans la notification permanente.
data class LinkSummary(val connected: Int, val total: Int, val offline: Boolean)

fun linkSummary(machines: List<Machine>, network: NetworkState) =
    LinkSummary(machines.count { it.connection.isConnected }, machines.count { it.connection != ConnectionState.ACCESS_DENIED }, network == NetworkState.OFFLINE)

/**
 * Démarre et arrête [LinkService] d'après [serviceCommand]. Un seul cœur :
 * celui de l'application, que l'interface et le service partagent ; le
 * service ne fait que garder le processus et son réseau en vie.
 */
class Background(
    private val context: Context,
    private val repo: TeskatlRepository,
    private val scope: CoroutineScope,
    private val foreground: Flow<Boolean>,
    private val running: StateFlow<Boolean> = LinkService.running,
    private val control: (ServiceCommand) -> Unit = { c -> defaultControl(context, c) },
) {
    private val stoppedState = MutableStateFlow<StopReason?>(null)
    val stopped: StateFlow<StopReason?> = stoppedState

    // Relance de la décision : un démarrage refusé par Android ne change
    // aucune entrée, rien ne le retenterait sinon.
    private val kick = MutableStateFlow(0)

    fun start() {
        scope.launch {
            var wasForeground = false
            combine(
                repo.settings.map { it.keepInBackground }.distinctUntilChanged(),
                repo.machines.map { it.isNotEmpty() }.distinctUntilChanged(),
                combine(stoppedState, kick) { s, _ -> s },
                foreground,
                running,
            ) { keep, machines, stopped, fg, run ->
                // Une ouverture de l'application lève un arrêt passé.
                if (fg && !wasForeground && stopped != null) stoppedState.value = null
                wasForeground = fg
                serviceCommand(keep, machines, stoppedState.value, fg, run)
            }.collect { if (it != ServiceCommand.NONE) control(it) }
        }
    }

    // Retente un démarrage qui n'a pas abouti (autorisation de notifier
    // accordée, par exemple), si les conditions le demandent toujours.
    fun retry() {
        kick.value++
    }

    fun stoppedBy(reason: StopReason) {
        stoppedState.value = reason
    }

    companion object {
        private fun defaultControl(context: Context, c: ServiceCommand) {
            when (c) {
                ServiceCommand.START -> LinkService.start(context)
                ServiceCommand.STOP -> LinkService.stop(context)
                ServiceCommand.NONE -> Unit
            }
        }

        const val TAG = "teskatl"

        fun log(message: String, e: Throwable? = null) {
            runCatching { Log.w(TAG, message, e) }
        }
    }
}
