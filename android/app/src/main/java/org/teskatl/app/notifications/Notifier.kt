package org.teskatl.app.notifications

import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.Machine
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.Origin
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Settings
import org.teskatl.app.model.TurnEndReason

// Une notification émise : sa clé (une par demande d'approbation, une par
// type et par session pour les autres), son contenu, et la demande qu'elle
// porte pour une approbation.
// [quiet] : déjà vue par l'utilisateur, la notification n'alerte pas.
data class Posted(val key: String, val content: NotificationContent, val approval: ApprovalRequest? = null, val quiet: Boolean = false, val questionId: String? = null)

// Ce que le système affiche. AndroidNotifications l'implémente ; les tests
// le simulent.
interface NotificationSink {
    fun post(n: Posted)

    fun cancel(key: String)

    // Résultat effectif d'une décision prise depuis la notification.
    fun decided(n: Posted, decision: ApprovalDecision, result: ApprovalReplyResult)
}

private const val APPROVAL_PREFIX = "approval:"

// Attentes d'une session, hors demandes d'approbation.
private const val WAIT_PREFIX = "wait:"

fun questionKey(ref: SessionRef, id: String) = "${WAIT_PREFIX}question:${ref.machineId}:${ref.sessionId}:$id"

// Un dialogue n'a pas d'identifiant : sa date d'ouverture distingue le
// suivant. Sans elle (champ facultatif), son genre et son titre.
fun promptKey(ref: SessionRef, p: LocalPrompt) = "${WAIT_PREFIX}prompt:${ref.machineId}:${ref.sessionId}:${p.openedAt?.toEpochMilli() ?: "${p.kind}:${p.title.orEmpty()}"}"

fun approvalKey(machineId: String, approvalId: String) = "$APPROVAL_PREFIX$machineId:$approvalId"

fun eventKey(kind: NotificationKind, ref: SessionRef) = "${kind.name.lowercase()}:${ref.machineId}:${ref.sessionId}"

// Longueur gardée du dernier message de l'agent dans une notification.
private const val DETAIL_MAX = 300

// Sessions à suivre pour notifier fins de tour, échecs et fichiers reçus :
// sessions vivantes d'une machine relevée depuis l'ouverture du cœur (son
// dernier numéro est alors à jour), dont un de ces types est notifié. Les
// demandes d'approbation, elles, viennent de la liste des sessions et ne
// demandent aucun suivi.
fun watchedSessions(machines: List<Machine>, sessions: Collection<Session>, settings: Settings): Set<SessionRef> {
    val n = settings.notifications
    if (!n.turnEnded && !n.turnFailed && !n.fileReceived) return emptySet()
    val synced = machines.filter { it.notificationsEnabled && it.lastSync != null }.map { it.id }.toSet()
    return sessions.filter { it.machineId in synced && it.state != SessionState.ENDED && it.ref !in settings.mutedSessions }
        .map { it.ref }.toSet()
}

/**
 * Notifications de Teskatl (F-16), décidées par [approvalNotification] et
 * [eventNotification], émises par [sink].
 *
 * - Demandes d'approbation : d'après les demandes en attente ; retirées
 *   quand la demande est tranchée ailleurs (F16-08).
 * - Fin de tour, échec, fichier reçu : d'après les événements des sessions
 *   suivies, au-delà du dernier numéro connu au début du suivi. Un
 *   événement rejoué depuis l'historique n'est jamais notifié (F16-17).
 * - La session affichée n'est pas notifiée, et ses notifications sont
 *   retirées quand elle s'affiche (F16-09).
 */
@OptIn(ExperimentalCoroutinesApi::class)
class Notifier(private val repo: TeskatlRepository, private val scope: CoroutineScope, private val sink: NotificationSink) {
    private class Context(val machines: List<Machine>, val sessions: Map<SessionRef, Session>, val settings: Settings)

    private val sessions: Flow<Map<SessionRef, Session>> = repo.machines
        .map { l -> l.map { it.id } }
        .distinctUntilChanged()
        .flatMapLatest { ids ->
            if (ids.isEmpty()) flowOf(emptyMap())
            else combine(ids.map { repo.sessions(it) }) { all -> all.toList().flatten().associateBy { it.ref } }
        }

    private val context: StateFlow<Context?> = combine(repo.machines, sessions, repo.settings) { m, s, st -> Context(m, s, st) }
        .stateIn(scope, SharingStarted.Eagerly, null)

    private val shown = ConcurrentHashMap<String, Posted>()
    // Demandes d'approbation vues à l'écran sans être notifiées : notifiées
    // ensuite sans alerte. Et celles tranchées depuis la notification, dont
    // le résultat reste affiché.
    private val seen = ConcurrentHashMap.newKeySet<String>()
    private val decided = ConcurrentHashMap.newKeySet<String>()
    // Dernier numéro vu par session : rien en dessous n'est notifié. Lu et
    // écrit sous le verrou de [watchers] : un suivi qui s'achève et celui
    // qui le remplace ne notifient pas deux fois le même événement.
    private val watermarks = HashMap<SessionRef, Long>()
    private val watchers = HashMap<SessionRef, Job>()
    // Dernier message de l'agent par session, pour la fin de tour.
    private val lastText = ConcurrentHashMap<SessionRef, Pair<String, String>>()

    fun start(): Job = scope.launch {
        launch { approvals() }
        launch { waits() }
        launch { events() }
        launch { repo.visibleSession.filterNotNull().collect(::cancelSession) }
    }

    private suspend fun approvals() {
        combine(repo.pendingApprovals, context.filterNotNull(), repo.visibleSession) { p, c, v -> Triple(p, c, v) }
            .collect { (pending, ctx, visible) ->
                val keys = pending.map { approvalKey(it.machineId, it.id) }.toSet()
                // Une demande en attente non notifiée l'est dès que la raison
                // de ne pas la notifier disparaît : conversation quittée,
                // session ou machine de nouveau notifiée, réglage réactivé.
                for (p in pending) {
                    val key = approvalKey(p.machineId, p.id)
                    if (shown.containsKey(key) || key in decided) continue
                    val ref = SessionRef(p.machineId, p.sessionId)
                    val machine = ctx.machines.firstOrNull { it.id == p.machineId } ?: continue
                    val session = ctx.sessions[ref] ?: continue
                    val s = ctx.settings
                    val n = approvalNotification(p, machine, session, s.notifications, s.lockScreen, ref in s.mutedSessions, visible)
                    when {
                        n != null -> post(Posted(key, n, p, quiet = key in seen))
                        ref == visible -> seen += key
                    }
                }
                for (key in (shown.keys + seen + decided).filter { it.startsWith(APPROVAL_PREFIX) }.toSet() - keys) {
                    seen -= key
                    // Tranchée depuis la notification : le résultat reste,
                    // Android l'efface à son échéance, et la clé n'est plus
                    // suivie ; ailleurs : la notification n'a plus d'objet.
                    if (decided.remove(key)) shown.remove(key) else cancel(key)
                }
            }
    }

    // Questions et dialogues en attente, d'après la liste des sessions : même
    // règle que les demandes d'approbation. Retirés quand quelqu'un a répondu.
    private suspend fun waits() {
        combine(context.filterNotNull(), repo.visibleSession) { c, v -> c to v }.collect { (ctx, visible) ->
            val current = mutableSetOf<String>()
            for (session in ctx.sessions.values) {
                val machine = ctx.machines.firstOrNull { it.id == session.machineId } ?: continue
                fun wait(key: String, kind: NotificationKind, detail: String?, questionId: String?) {
                    current += key
                    if (shown.containsKey(key)) return
                    val s = ctx.settings
                    val n = eventNotification(kind, machine, session, detail?.let(::short), s.notifications, s.lockScreen, session.ref in s.mutedSessions, visible)
                    when {
                        n != null -> post(Posted(key, n, quiet = key in seen, questionId = questionId))
                        session.ref == visible -> seen += key
                    }
                }
                if (session.awaitsAnswer) for (q in session.questions) {
                    wait(questionKey(session.ref, q.id), NotificationKind.QUESTION, q.questions.joinToString("\n") { it.text }, q.id)
                }
                session.localPrompt?.takeIf { session.awaitsTerminal }?.let { p ->
                    wait(promptKey(session.ref, p), NotificationKind.LOCAL_PROMPT, p.title, null)
                }
            }
            for (key in (shown.keys + seen).filter { it.startsWith(WAIT_PREFIX) }.toSet() - current) {
                seen -= key
                if (shown.containsKey(key)) cancel(key)
            }
        }
    }

    private suspend fun events() {
        context.filterNotNull().collect { ctx ->
            val wanted = watchedSessions(ctx.machines, ctx.sessions.values, ctx.settings)
            synchronized(watchers) {
                (watchers.keys - wanted).forEach { watchers.remove(it)?.cancel() }
                for (ref in wanted - watchers.keys) {
                    val after = maxOf(watermarks[ref] ?: 0, ctx.sessions[ref]?.lastSeq ?: 0)
                    watermarks[ref] = after
                    watchers[ref] = scope.launch { repo.events(ref, after).collect { onEvent(ref, it) } }
                }
            }
        }
    }

    private fun onEvent(ref: SessionRef, e: SessionEvent) {
        val fresh = synchronized(watchers) {
            (e.seq > (watermarks[ref] ?: 0)).also { if (it) watermarks[ref] = e.seq }
        }
        if (!fresh) return
        when (e) {
            is SessionEvent.MessageStarted -> if (e.role == MessageRole.AGENT && e.origin !is Origin.Extension) lastText[ref] = e.messageId to e.text
            is SessionEvent.MessageDelta -> lastText.computeIfPresent(ref) { _, (id, t) -> if (id == e.messageId) id to (t + e.text).take(DETAIL_MAX * 4) else id to t }
            is SessionEvent.MessageEnded -> if (e.text != null) lastText.computeIfPresent(ref) { _, (id, t) -> if (id == e.messageId) id to e.text else id to t }
            // Le texte d'un tour précédent ne dit rien de celui-ci.
            is SessionEvent.TurnStarted -> lastText.remove(ref)
            is SessionEvent.TurnEnded -> when (e.reason) {
                TurnEndReason.COMPLETED -> notify(NotificationKind.TURN_ENDED, ref, lastText[ref]?.second)
                TurnEndReason.ERROR -> notify(NotificationKind.TURN_FAILED, ref, e.error ?: lastText[ref]?.second)
                // Interrompu : à la demande de l'utilisateur, rien à signaler.
                TurnEndReason.INTERRUPTED -> Unit
            }
            is SessionEvent.FileOffered -> notify(NotificationKind.FILE_RECEIVED, ref, e.transfer.name)
            else -> Unit
        }
    }

    private fun short(s: String): String? = s.trim().ifEmpty { null }?.let { if (it.length > DETAIL_MAX) it.take(DETAIL_MAX - 1) + "…" else it }

    private fun notify(kind: NotificationKind, ref: SessionRef, detail: String?) {
        val ctx = context.value ?: return
        val machine = ctx.machines.firstOrNull { it.id == ref.machineId } ?: return
        val session = ctx.sessions[ref] ?: return
        val s = ctx.settings
        val text = detail?.let(::short)
        eventNotification(kind, machine, session, text, s.notifications, s.lockScreen, ref in s.mutedSessions, repo.visibleSession.value)
            ?.let { post(Posted(eventKey(kind, ref), it)) }
    }

    /**
     * Décision prise depuis la notification : même chemin que l'interface
     * (unicité de la décision, F16-06), puis résultat effectif affiché.
     */
    suspend fun decide(machineId: String, approvalId: String, decision: ApprovalDecision): ApprovalReplyResult {
        val key = approvalKey(machineId, approvalId)
        // Processus relancé par l'action : la notification affichée n'est plus
        // connue, elle est reconstituée pour y montrer le résultat.
        val posted = shown[key] ?: repo.pendingApprovals.first().firstOrNull { it.machineId == machineId && it.id == approvalId }?.let { p ->
            val ref = SessionRef(machineId, p.sessionId)
            val ctx = context.value
            val machine = ctx?.machines?.firstOrNull { it.id == machineId }?.localName.orEmpty()
            val session = ctx?.sessions?.get(ref)?.displayName.orEmpty()
            Posted(key, NotificationContent(NotificationKind.APPROVAL, ref, machine, session, "${p.toolName}  ${p.summary}", null, true, emptyList()), p)
        }
        decided += key
        val result = repo.replyApproval(machineId, approvalId, decision)
        // Non transmise : la demande reste à trancher, la notification aussi.
        if (result is ApprovalReplyResult.Failed) decided -= key
        posted?.let { sink.decided(it, decision, result) }
        return result
    }

    // Notifications d'une session devenue visible : l'utilisateur la voit.
    // Une demande encore en attente sera notifiée de nouveau, sans alerte,
    // quand il la quitte.
    private fun cancelSession(ref: SessionRef) {
        shown.values.filter { it.content.ref == ref }.forEach {
            if (it.approval != null || it.key.startsWith(WAIT_PREFIX)) seen += it.key
            cancel(it.key)
        }
    }

    private fun post(n: Posted) {
        shown[n.key] = n
        sink.post(n)
    }

    private fun cancel(key: String) {
        shown.remove(key)
        sink.cancel(key)
    }
}
