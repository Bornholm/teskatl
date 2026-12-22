package org.teskatl.app.background

import android.app.Notification
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Build
import android.os.IBinder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch
import org.teskatl.app.MainActivity
import org.teskatl.app.R
import org.teskatl.app.TeskatlApplication
import org.teskatl.app.notifications.Channels

/**
 * Service au premier plan qui garde le lien avec les machines écran éteint
 * (F16-12). Il ne tient pas de cœur à lui : celui de l'application, que
 * l'interface utilise aussi, vit tant que le processus vit, et le service
 * garde le processus et son réseau en vie.
 *
 * Type remoteMessaging (Android 14 et plus) : le téléphone relaie la
 * conversation avec un agent qui tourne sur une autre machine. Ce type n'a
 * pas de plafond de durée, contrairement à dataSync (6 h par 24 h depuis
 * Android 15), et Android 15 ne l'interdit pas au démarrage du téléphone.
 * Si Android met tout de même fin au service ([onTimeout]), il s'arrête
 * net, le dit par une notification, et reprend à la prochaine ouverture.
 */
class LinkService : Service() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private var updates: Job? = null
    // Dernier état affiché : un nouveau démarrage le reprend.
    private var last: LinkSummary? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        Channels.create(this)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            TeskatlApplication.from(this).background?.stoppedBy(StopReason.USER)
            finish()
            return START_NOT_STICKY
        }
        val app = TeskatlApplication.from(this)
        try {
            if (Build.VERSION.SDK_INT >= 34) {
                startForeground(ID, notification(last), ServiceInfo.FOREGROUND_SERVICE_TYPE_REMOTE_MESSAGING)
            } else {
                startForeground(ID, notification(last))
            }
        } catch (e: Exception) {
            // Démarrage refusé par Android (arrière-plan) : rien ne tourne.
            Background.log("service au premier plan refusé", e)
            finish()
            return START_NOT_STICKY
        }
        runningState.value = true
        if (updates == null) {
            updates = scope.launch {
                combine(app.repository.machines, app.repository.network) { m, n -> linkSummary(m, n) }
                    .distinctUntilChanged()
                    .collect { s ->
                        last = s
                        getSystemService(NotificationManager::class.java)?.notify(ID, notification(s))
                    }
            }
        }
        return START_STICKY
    }

    // Échéance imposée par Android (Android 15 et plus) : quelques secondes
    // pour s'arrêter, sans quoi l'application est fermée.
    override fun onTimeout(startId: Int, fgsType: Int) {
        Background.log("service au premier plan arrivé à échéance")
        TeskatlApplication.from(this).background?.stoppedBy(StopReason.TIMEOUT)
        finish()
        notifyStopped(this)
    }

    override fun onDestroy() {
        runningState.value = false
        scope.cancel()
        super.onDestroy()
    }

    private fun finish() {
        runningState.value = false
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun notification(s: LinkSummary?): Notification {
        val text = when {
            s == null -> getString(R.string.link_starting)
            s.offline -> getString(R.string.link_service_offline)
            s.connected == 0 -> getString(R.string.link_none)
            else -> resources.getQuantityString(R.plurals.link_connected, s.connected, s.connected, s.total)
        }
        val stop = PendingIntent.getService(this, 1, Intent(this, LinkService::class.java).setAction(ACTION_STOP), PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, Channels.LINK)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(getString(R.string.link_title))
            .setContentText(text)
            .setContentIntent(openApp(this))
            .setOngoing(true)
            .setShowWhen(false)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setCategory(Notification.CATEGORY_SERVICE)
            .addAction(Notification.Action.Builder(null, getString(R.string.link_stop), stop).build())
            .build()
    }

    companion object {
        private const val ID = 100
        private const val STOPPED_ID = 101
        const val ACTION_STOP = "org.teskatl.app.STOP_LINK"

        private val runningState = MutableStateFlow(false)
        val running: StateFlow<Boolean> = runningState

        // Démarre le service. Android peut le refuser hors du premier plan :
        // rend false, sans erreur.
        fun start(context: Context): Boolean = try {
            context.startForegroundService(Intent(context, LinkService::class.java))
            true
        } catch (e: Exception) {
            Background.log("démarrage du service refusé", e)
            false
        }

        // Affiche de nouveau la notification permanente : Android ne montre
        // pas celle émise avant l'autorisation de notifier. Un service qui ne
        // tourne pas (démarrage refusé) est retenté s'il doit tourner.
        fun refresh(context: Context) {
            if (running.value) start(context) else TeskatlApplication.from(context).background?.retry()
        }

        fun stop(context: Context) {
            context.stopService(Intent(context, LinkService::class.java))
        }

        private fun openApp(context: Context) = PendingIntent.getActivity(
            context, 0, Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK), PendingIntent.FLAG_IMMUTABLE,
        )

        // Avis d'arrêt imposé : explique, et dit comment reprendre.
        fun notifyStopped(context: Context) {
            val n = Notification.Builder(context, Channels.SERVICE_STOPPED)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(context.getString(R.string.link_stopped_title))
                .setContentText(context.getString(R.string.link_stopped_text))
                .setStyle(Notification.BigTextStyle().bigText(context.getString(R.string.link_stopped_text)))
                .setContentIntent(openApp(context))
                .setAutoCancel(true)
                .build()
            runCatching { context.getSystemService(NotificationManager::class.java)?.notify(STOPPED_ID, n) }
        }

        fun clearStopped(context: Context) {
            runCatching { context.getSystemService(NotificationManager::class.java)?.cancel(STOPPED_ID) }
        }
    }
}
