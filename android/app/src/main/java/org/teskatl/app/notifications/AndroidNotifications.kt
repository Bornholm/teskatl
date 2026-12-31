package org.teskatl.app.notifications

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import org.teskatl.app.MainActivity
import org.teskatl.app.R
import org.teskatl.app.TeskatlApplication
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.failureText

// Canaux distincts, réglables séparément dans Android (F16-10).
object Channels {
    const val APPROVALS = "approvals"
    const val QUESTIONS = "questions"
    const val TURN_ENDED = "turn_ended"
    const val TURN_FAILED = "turn_failed"
    const val FILES = "files"
    // Notification permanente du service, et avis d'arrêt du suivi.
    const val LINK = "link"
    const val SERVICE_STOPPED = "service_stopped"

    fun of(kind: NotificationKind) = when (kind) {
        NotificationKind.APPROVAL -> APPROVALS
        NotificationKind.QUESTION, NotificationKind.LOCAL_PROMPT -> QUESTIONS
        NotificationKind.TURN_ENDED -> TURN_ENDED
        NotificationKind.TURN_FAILED -> TURN_FAILED
        NotificationKind.FILE_RECEIVED -> FILES
    }

    fun create(context: Context) {
        val nm = context.getSystemService(NotificationManager::class.java) ?: return
        fun channel(id: String, name: Int, importance: Int, block: NotificationChannel.() -> Unit = {}) =
            NotificationChannel(id, context.getString(name), importance).apply(block)
        nm.createNotificationChannels(
            listOf(
                channel(APPROVALS, R.string.channel_approvals, NotificationManager.IMPORTANCE_HIGH),
                channel(QUESTIONS, R.string.channel_questions, NotificationManager.IMPORTANCE_HIGH),
                channel(TURN_ENDED, R.string.channel_turn_ended, NotificationManager.IMPORTANCE_DEFAULT),
                channel(TURN_FAILED, R.string.channel_turn_failed, NotificationManager.IMPORTANCE_DEFAULT),
                channel(FILES, R.string.channel_files, NotificationManager.IMPORTANCE_DEFAULT),
                channel(LINK, R.string.channel_link, NotificationManager.IMPORTANCE_LOW) {
                    setShowBadge(false)
                    setSound(null, null)
                },
                channel(SERVICE_STOPPED, R.string.channel_service_stopped, NotificationManager.IMPORTANCE_DEFAULT),
            ),
        )
    }
}

// Notifications de Teskatl émises par Android. Une notification par clé
// (étiquette), regroupées par session sous un résumé (F16-04).
class AndroidNotifications(private val context: Context) : NotificationSink {
    private val nm = context.getSystemService(NotificationManager::class.java)

    init {
        Channels.create(context)
        // Résumés restés vides d'un processus précédent.
        dropEmptySummaries()
    }

    private fun allowed() = Build.VERSION.SDK_INT < 33 ||
        context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED

    override fun post(n: Posted) {
        if (!allowed()) return
        changing {
            nm.notify(n.key, ID, build(n, n.content.actions, kindText(n.content), timeout = null, silent = n.quiet))
            summary(n)
        }
    }

    override fun cancel(key: String) = changing { nm.cancel(key, ID) }

    override fun decided(n: Posted, decision: ApprovalDecision, result: ApprovalReplyResult) {
        if (!allowed()) return
        val text = when (result) {
            is ApprovalReplyResult.Applied -> context.getString(if (result.state == ApprovalState.ACCEPTED) R.string.notif_decided_accepted else R.string.notif_decided_refused)
            is ApprovalReplyResult.Rejected -> context.getString(R.string.late_decision, lateReason(result.effective, result.decider))
            is ApprovalReplyResult.Failed -> context.getString(R.string.notif_decision_failed, failureText(result.reason) { id, args -> context.getString(id, *args) })
        }
        // Une décision non transmise laisse la demande ouverte : les
        // actions restent. Sinon le résultat s'affiche, puis s'efface.
        val failed = result is ApprovalReplyResult.Failed
        nm.notify(
            n.key, ID,
            build(n, if (failed) n.content.actions else listOf(NotificationAction.OPEN), text, timeout = if (failed) null else RESULT_SHOWN_MS, silent = true, result = !failed),
        )
        // Android retire le résultat à l'échéance mais garde le résumé du
        // groupe, qui resterait seul et vide : il est retiré après.
        if (!failed) main.postDelayed({ changing {} }, RESULT_SHOWN_MS)
    }

    private val main = Handler(Looper.getMainLooper())
    private val sweeper = Runnable { sweep() }
    private var changedAt = 0L

    // Android applique émissions et retraits en différé : relue aussitôt, la
    // liste montre encore une notification retirée, et le résumé de son groupe
    // resterait seul ; ou pas encore une nouvelle, qui partirait avec son
    // résumé. Les résumés vides sont donc cherchés après [SETTLE_MS] sans
    // changement.
    private fun changing(change: () -> Unit): Unit = synchronized(sweeper) {
        changedAt = SystemClock.uptimeMillis()
        main.removeCallbacks(sweeper)
        change()
        main.postDelayed(sweeper, SETTLE_MS)
    }

    private fun sweep(): Unit = synchronized(sweeper) {
        // Changement survenu pendant l'attente du verrou : une autre
        // recherche est prévue.
        if (SystemClock.uptimeMillis() - changedAt >= SETTLE_MS) dropEmptySummaries()
    }

    private fun kindText(c: NotificationContent): String {
        val label = context.getString(
            when (c.kind) {
                NotificationKind.APPROVAL -> R.string.notif_kind_approval
                NotificationKind.QUESTION -> R.string.notif_kind_question
                NotificationKind.LOCAL_PROMPT -> R.string.notif_kind_prompt
                NotificationKind.TURN_ENDED -> R.string.notif_kind_turn_ended
                NotificationKind.TURN_FAILED -> R.string.notif_kind_turn_failed
                NotificationKind.FILE_RECEIVED -> R.string.notif_kind_file
            },
        )
        return if (c.detail == null) label else context.getString(R.string.notif_kind_detail, label, c.detail)
    }

    // [result] : le texte est le résultat d'une décision ; l'écran verrouillé
    // le montre, si la destination y est montrée, au lieu de la demande.
    private fun build(n: Posted, actions: List<NotificationAction>, text: String, timeout: Long?, silent: Boolean = false, result: Boolean = false): Notification {
        val c = n.content
        val title = context.getString(R.string.notif_destination, c.machineName, c.sessionName)
        val open = openIntent(context, c.ref, n.approval?.id, n.key, n.questionId)
        // Écran verrouillé (F16-16) : la version publique ne montre que ce
        // que le réglage permet, et n'a jamais d'action. Les décisions
        // n'apparaissent qu'une fois le téléphone déverrouillé.
        val public = Notification.Builder(context, Channels.of(c.kind))
            .setSmallIcon(R.drawable.ic_notification)
            .apply {
                if (c.publicDestination) {
                    setContentTitle(title)
                    setContentText(
                        when {
                            result -> text
                            c.publicDetail != null -> context.getString(R.string.notif_kind_detail, kindLabel(c.kind), c.publicDetail)
                            else -> kindLabel(c.kind)
                        },
                    )
                } else {
                    setContentTitle(context.getString(R.string.app_name))
                }
            }
            .build()
        val b = Notification.Builder(context, Channels.of(c.kind))
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(text)
            .setStyle(Notification.BigTextStyle().bigText(text))
            .setContentIntent(open)
            .setAutoCancel(true)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .setPublicVersion(public)
            .setGroup(group(c.ref))
            .setOnlyAlertOnce(silent)
            .setCategory(if (c.kind == NotificationKind.APPROVAL || c.kind == NotificationKind.QUESTION || c.kind == NotificationKind.LOCAL_PROMPT) Notification.CATEGORY_REMINDER else Notification.CATEGORY_STATUS)
        timeout?.let { b.setTimeoutAfter(it) }
        // Sans alerte même pour une notification nouvelle (demande déjà vue
        // à l'écran, puis notifiée en quittant la conversation) : seul le
        // résumé alerterait, et il n'alerte jamais.
        if (silent) b.setGroupAlertBehavior(Notification.GROUP_ALERT_SUMMARY)
        val approval = n.approval
        for (a in actions) {
            when (a) {
                NotificationAction.ACCEPT, NotificationAction.REFUSE -> if (approval != null) {
                    val accept = a == NotificationAction.ACCEPT
                    val action = Notification.Action.Builder(
                        null,
                        context.getString(if (accept) R.string.action_accept else R.string.action_refuse),
                        decisionIntent(approval.machineId, approval.id, if (accept) ApprovalDecision.ACCEPT else ApprovalDecision.REFUSE),
                    )
                    // Android 12 et plus : la décision exige le déverrouillage
                    // même si la notification est montrée sur l'écran verrouillé.
                    if (Build.VERSION.SDK_INT >= 31) action.setAuthenticationRequired(true)
                    b.addAction(action.build())
                }
                NotificationAction.OPEN -> if (actions.size > 1) {
                    b.addAction(Notification.Action.Builder(null, context.getString(R.string.action_open_app), open).build())
                }
            }
        }
        return b.build()
    }

    // Résumé du groupe d'une session : nécessaire pour qu'Android regroupe.
    // Son titre ne se voit que s'il reste seul, le temps d'être retiré.
    private fun summary(posted: Posted) {
        val c = posted.content
        val g = group(c.ref)
        val n = Notification.Builder(context, Channels.of(c.kind))
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(context.getString(R.string.notif_destination, c.machineName, c.sessionName))
            .setContentIntent(openIntent(context, c.ref, null, g))
            .setGroup(g)
            .setGroupSummary(true)
            .setGroupAlertBehavior(Notification.GROUP_ALERT_CHILDREN)
            .setAutoCancel(true)
            .setVisibility(Notification.VISIBILITY_PRIVATE)
            .build()
        nm.notify(g, SUMMARY_ID, n)
    }

    // Tous les résumés restés seuls : un retrait différé peut avoir été
    // perdu avec le processus.
    private fun dropEmptySummaries() {
        val all = active()
        val live = all.filter { it.id == ID }.mapNotNull { it.notification.group }.toSet()
        all.filter { it.id == SUMMARY_ID && it.tag !in live }.forEach { nm.cancel(it.tag, SUMMARY_ID) }
    }

    private fun active() = runCatching { nm.activeNotifications.toList() }.getOrDefault(emptyList())

    private fun decisionIntent(machineId: String, approvalId: String, decision: ApprovalDecision): PendingIntent {
        val i = Intent(context, DecisionReceiver::class.java)
            .setAction(ACTION_DECIDE)
            .putExtra(EXTRA_MACHINE, machineId)
            .putExtra(EXTRA_APPROVAL, approvalId)
            .putExtra(EXTRA_DECISION, decision.name)
        return PendingIntent.getBroadcast(context, "$machineId/$approvalId/$decision".hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
    }

    private fun kindLabel(kind: NotificationKind) = context.getString(
        when (kind) {
            NotificationKind.APPROVAL -> R.string.notif_kind_approval
                NotificationKind.QUESTION -> R.string.notif_kind_question
                NotificationKind.LOCAL_PROMPT -> R.string.notif_kind_prompt
            NotificationKind.TURN_ENDED -> R.string.notif_kind_turn_ended
            NotificationKind.TURN_FAILED -> R.string.notif_kind_turn_failed
            NotificationKind.FILE_RECEIVED -> R.string.notif_kind_file
        },
    )

    private fun lateReason(state: ApprovalState, decider: Decider?): String {
        val who = when (decider) {
            Decider.LocalUi -> context.getString(R.string.decider_local_ui)
            is Decider.Device -> if (decider.thisDevice) context.getString(R.string.decider_this_phone) else context.getString(R.string.decider_device, decider.name)
            Decider.Expiry -> context.getString(R.string.decider_expiry)
            Decider.Cancellation -> context.getString(R.string.decider_cancel)
            null -> ""
        }
        return when (state) {
            ApprovalState.ACCEPTED -> context.getString(R.string.late_accepted, who)
            ApprovalState.REFUSED -> context.getString(R.string.late_refused, who)
            ApprovalState.EXPIRED -> context.getString(R.string.late_expired)
            else -> context.getString(R.string.late_cancelled)
        }
    }

    companion object {
        const val ID = 1
        private const val SUMMARY_ID = 2
        // Durée d'affichage du résultat d'une décision.
        private const val RESULT_SHOWN_MS = 15_000L
        // Délai laissé à Android pour appliquer un changement.
        private const val SETTLE_MS = 1_000L
        const val ACTION_DECIDE = "org.teskatl.app.DECIDE"
        const val ACTION_OPEN = "org.teskatl.app.OPEN"
        const val EXTRA_MACHINE = "machine"
        const val EXTRA_SESSION = "session"
        const val EXTRA_APPROVAL = "approval"
        const val EXTRA_DECISION = "decision"
        const val EXTRA_QUESTION = "question"

        fun group(ref: SessionRef) = "session:${ref.machineId}:${ref.sessionId}"

        // Ouvre la conversation, le détail de la demande ou la question (F16-07).
        fun openIntent(context: Context, ref: SessionRef, approvalId: String?, key: String, questionId: String? = null): PendingIntent {
            val i = Intent(context, MainActivity::class.java)
                .setAction(ACTION_OPEN)
                .putExtra(EXTRA_MACHINE, ref.machineId)
                .putExtra(EXTRA_SESSION, ref.sessionId)
                .putExtra(EXTRA_APPROVAL, approvalId)
                .putExtra(EXTRA_QUESTION, questionId)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            return PendingIntent.getActivity(context, key.hashCode(), i, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        }
    }
}

// Accepter ou Refuser depuis la notification : la décision passe par le
// même chemin que l'interface (Notifier.decide, F16-06).
class DecisionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != AndroidNotifications.ACTION_DECIDE) return
        val machine = intent.getStringExtra(AndroidNotifications.EXTRA_MACHINE) ?: return
        val approval = intent.getStringExtra(AndroidNotifications.EXTRA_APPROVAL) ?: return
        val decision = intent.getStringExtra(AndroidNotifications.EXTRA_DECISION)?.let { d -> ApprovalDecision.entries.firstOrNull { it.name == d } } ?: return
        val notifier = TeskatlApplication.from(context).notifier ?: return
        val pending = goAsync()
        CoroutineScope(SupervisorJob() + Dispatchers.Default).launch {
            try {
                notifier.decide(machine, approval, decision)
            } finally {
                pending.finish()
            }
        }
    }
}
