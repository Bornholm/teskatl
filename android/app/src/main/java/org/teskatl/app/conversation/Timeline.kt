package org.teskatl.app.conversation

import java.time.Instant
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentRef
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionLink
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Task
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TurnEndReason

// Éléments du fil d'une conversation, dans l'ordre logique (F07-01).
sealed interface TimelineItem {
    val key: String

    data class UserMessage(
        override val key: String,
        val text: String,
        val attachments: List<AttachmentRef>,
        val origin: Origin,
        // Null si la date est inconnue (historique importé sans dates).
        val at: Instant?,
        // Commande de ce téléphone qui a produit le message, avec son état.
        val command: OutgoingCommand?,
        // Instruction acceptée qui n'est jamais entrée dans la conversation.
        val unread: Boolean = false,
    ) : TimelineItem

    data class AgentMessage(
        override val key: String,
        val text: String,
        val status: MessageStatus,
        val at: Instant,
        // Extension qui a mis le message dans la conversation ; null pour
        // une réponse du modèle.
        val extension: String? = null,
    ) : TimelineItem

    data class Tool(override val key: String, val call: ToolCall, val approval: ApprovalRequest?) : TimelineItem

    // Demande d'approbation résolue dont l'appel est inconnu, avec sa
    // décision et son origine ; sinon la décision est sur l'appel.
    data class ApprovalDecided(override val key: String, val request: ApprovalRequest) : TimelineItem

    // Questions de l'agent ; ouvertes tant que [questionnaire] n'a pas de
    // résolution. [at] : date de la réponse, sinon de la demande.
    data class Asked(override val key: String, val questionnaire: Questionnaire, val at: Instant) : TimelineItem

    data class File(override val key: String, val transfer: Transfer) : TimelineItem

    data class TurnEnd(
        override val key: String,
        val at: Instant,
        val startedAt: Instant?,
        val reason: TurnEndReason,
        val error: String?,
    ) : TimelineItem

    // Lacune d'historique. [from] et [to] : dates des événements qui
    // l'encadrent, si elles sont connues ; [fromSeq], [toSeq] et [missing] :
    // bornes en numéros et nombre d'événements perdus, si la source les donne.
    data class Gap(
        override val key: String,
        val from: Instant?,
        val to: Instant?,
        val fromSeq: Long? = null,
        val toSeq: Long? = null,
        val missing: Long? = null,
    ) : TimelineItem

    // Changement de modèle ou de raisonnement, avec son origine ; null :
    // inchangé.
    data class ModelChanged(override val key: String, val at: Instant, val model: String?, val level: String?, val origin: Origin) : TimelineItem

    data class AgentDisconnected(override val key: String, val at: Instant) : TimelineItem

    data class SessionEnded(override val key: String, val at: Instant) : TimelineItem

    data class Linked(override val key: String, val link: SessionLink) : TimelineItem
}

// Timeline est l'état replié d'une conversation : le fil et ce qui en
// découle pour la saisie (tour en cours, approbation en attente).
data class Timeline(
    val items: List<TimelineItem>,
    val lastSeq: Long,
    val currentTurn: String?,
    val pendingApproval: ApprovalRequest?,
    val lastEventAt: Instant?,
    // Dernière liste de tâches du journal chargé ; null s'il n'en a pas.
    val tasks: List<Task>? = null,
)

// TimelineBuilder intègre les événements d'une session, dans l'ordre des
// numéros de séquence. Un événement déjà intégré est ignoré (F07-15). Les
// fragments d'un message complètent le même élément (F07-06). Le résultat
// d'un outil rejoint l'appel de même identifiant (F10-05). Un type inconnu
// est ignoré (F20-11).
class TimelineBuilder {
    private sealed interface Entry {
        data class Msg(
            val id: String,
            val role: MessageRole,
            val origin: Origin,
            val at: Instant,
            private val text: StringBuilder,
            var status: MessageStatus,
            val attachments: List<AttachmentRef>,
            val commandId: String?,
            val dated: Boolean,
        ) : Entry {
            // Texte complet, refait seulement quand il a changé : un fil est
            // reconstruit à chaque événement.
            private var full: String? = null

            fun append(s: String) {
                text.append(s)
                full = null
            }

            fun replace(s: String) {
                text.setLength(0)
                append(s)
            }

            fun full() = full ?: text.toString().also { full = it }
        }

        data class ToolRef(val id: String) : Entry
        data class Approval(val id: String) : Entry
        data class QuestionRef(val id: String) : Entry
        data class FileRef(val id: String) : Entry
        data class Plain(val item: TimelineItem) : Entry
    }

    private val entries = mutableListOf<Entry>()

    // Date de chaque élément de [entries], null si elle est inconnue.
    private val times = mutableListOf<Instant?>()
    private val turnEnds = mutableListOf<Pair<Instant, TurnEndReason>>()
    private val messages = mutableMapOf<String, Entry.Msg>()
    private val tools = mutableMapOf<String, ToolCall>()
    private val approvals = mutableMapOf<String, ApprovalRequest>()
    private val approvalByTool = mutableMapOf<String, String>()
    private val files = mutableMapOf<String, Transfer>()
    private val questions = mutableMapOf<String, TimelineItem.Asked>()
    private var tasks: List<Task>? = null
    private var lastModel: String? = null
    private val turnStarts = mutableMapOf<String, Instant>()

    var lastSeq = 0L
        private set
    private var currentTurn: String? = null
    private var lastEventAt: Instant? = null

    // Lacune dont la date de fin attend le prochain événement : son rang
    // dans [entries].
    private var openGap: Int? = null

    fun apply(e: SessionEvent) {
        if (e.seq <= lastSeq) return
        val before = lastEventAt
        lastSeq = e.seq
        if (e.dated) lastEventAt = e.at
        if (e !is SessionEvent.HistoryGap && e.dated) closeGap(e.at)
        if (e is SessionEvent.TurnEnded && e.dated) turnEnds += e.at to e.reason
        fold(e, before)
        while (times.size < entries.size) times += e.at.takeIf { e.dated }
    }

    private fun fold(e: SessionEvent, before: Instant?) {
        when (e) {
            is SessionEvent.TurnStarted -> {
                currentTurn = e.turnId
                turnStarts[e.turnId] = e.at
            }
            is SessionEvent.TurnEnded -> {
                if (currentTurn == e.turnId) currentTurn = null
                entries += Entry.Plain(TimelineItem.TurnEnd("turn-end-${e.turnId}", e.at, turnStarts[e.turnId], e.reason, e.error))
                // Un message encore ouvert à la fin du tour est interrompu.
                messages.values.filter { it.status == MessageStatus.STREAMING }.forEach {
                    it.status = if (e.reason == TurnEndReason.COMPLETED) MessageStatus.COMPLETE else MessageStatus.INTERRUPTED
                }
            }
            is SessionEvent.MessageStarted -> {
                if (messages.containsKey(e.messageId)) return
                val status = if (e.role == MessageRole.USER) MessageStatus.COMPLETE else MessageStatus.STREAMING
                val m = Entry.Msg(e.messageId, e.role, e.origin, e.at, StringBuilder(e.text), status, e.attachments, e.commandId, e.dated)
                messages[e.messageId] = m
                entries += m
            }
            is SessionEvent.MessageDelta -> messages[e.messageId]?.let { if (it.status == MessageStatus.STREAMING) it.append(e.text) }
            is SessionEvent.MessageEnded -> messages[e.messageId]?.let {
                if (e.text != null) it.replace(e.text)
                it.status = e.status
            }
            is SessionEvent.ToolCallStarted -> {
                if (!tools.containsKey(e.call.id)) entries += Entry.ToolRef(e.call.id)
                tools[e.call.id] = e.call
            }
            is SessionEvent.ToolCallUpdated -> tools[e.callId]?.let { c ->
                tools[e.callId] = c.copy(
                    status = e.status ?: c.status,
                    output = e.output ?: c.output,
                    truncated = e.truncated ?: c.truncated,
                    totalLines = e.totalLines ?: c.totalLines,
                    exitCode = e.exitCode ?: c.exitCode,
                )
            }
            is SessionEvent.ToolCallEnded -> tools[e.callId]?.let { c ->
                tools[e.callId] = c.copy(
                    status = e.status,
                    output = e.output ?: c.output,
                    truncated = e.truncated,
                    totalLines = e.totalLines ?: c.totalLines,
                    exitCode = e.exitCode ?: c.exitCode,
                    endedAt = e.at,
                    dated = c.dated && e.dated,
                )
            }
            is SessionEvent.ApprovalRequested -> {
                approvals[e.request.id] = e.request
                approvalByTool[e.request.toolCallId] = e.request.id
                tools[e.request.toolCallId]?.let { tools[it.id] = it.copy(status = ToolStatus.PENDING_APPROVAL) }
            }
            is SessionEvent.ApprovalResolved -> approvals[e.approvalId]?.let { r ->
                if (r.state.isTerminal) return@let
                val resolved = r.copy(state = e.state, decider = e.decider, decidedAt = e.at)
                approvals[r.id] = resolved
                // La décision et son origine se lisent sur l'appel, sauf s'il
                // est inconnu : la demande a alors sa propre carte.
                if (!tools.containsKey(r.toolCallId)) entries += Entry.Approval(r.id)
                tools[r.toolCallId]?.let { c ->
                    if (c.status == ToolStatus.PENDING_APPROVAL) {
                        tools[c.id] = c.copy(status = if (e.state == ApprovalState.ACCEPTED) ToolStatus.IN_PROGRESS else ToolStatus.REFUSED)
                    }
                }
            }
            is SessionEvent.ModelChanged -> {
                // Un adaptateur peut répéter le modèle quand seul le niveau
                // change.
                val model = e.model?.takeIf { it != lastModel }
                e.model?.let { lastModel = it }
                if (model != null || e.level != null) entries += Entry.Plain(TimelineItem.ModelChanged("model-${e.seq}", e.at, model, e.level, e.origin))
            }
            is SessionEvent.QuestionAsked -> ask(e.questionnaire, e.at)
            is SessionEvent.QuestionClosed -> ask(e.questionnaire, e.at)
            is SessionEvent.TasksUpdated -> tasks = e.tasks
            is SessionEvent.FileOffered -> {
                if (!files.containsKey(e.transfer.id)) entries += Entry.FileRef(e.transfer.id)
                files[e.transfer.id] = e.transfer
            }
            is SessionEvent.StateChanged -> if (e.state == SessionState.UNAVAILABLE) {
                // Des coupures qui se suivent sans rien entre elles n'en font
                // qu'une, à l'heure de la dernière.
                val last = (entries.lastOrNull() as? Entry.Plain)?.item as? TimelineItem.AgentDisconnected
                if (last != null) {
                    entries[entries.lastIndex] = Entry.Plain(last.copy(at = e.at))
                } else {
                    entries += Entry.Plain(TimelineItem.AgentDisconnected("unavailable-${e.seq}", e.at))
                }
            }
            is SessionEvent.SessionEnded -> entries += Entry.Plain(TimelineItem.SessionEnded("ended-${e.seq}", e.at))
            is SessionEvent.SessionLinked -> entries += Entry.Plain(TimelineItem.Linked("linked-${e.seq}", e.link))
            is SessionEvent.HistoryGap -> {
                // Le début des tours en cours est perdu : pas de durée.
                turnStarts.clear()
                // Sans dates fournies, la lacune se situe entre l'événement
                // qui la précède et celui qui la suit.
                val from = e.from ?: before
                entries += Entry.Plain(TimelineItem.Gap("gap-${e.seq}", from, e.to, e.fromSeq, e.toSeq, e.missing))
                lastEventAt = before
                if (e.to == null) openGap = entries.lastIndex
            }
            is SessionEvent.FileReceivedByAgent, is SessionEvent.Unknown -> Unit
        }
    }

    // L'événement de clôture porte le questionnaire entier : il suffit, même
    // si la demande est plus ancienne que la page.
    private fun ask(q: Questionnaire, at: Instant) {
        val known = questions[q.id]
        if (known?.questionnaire?.resolution != null) return
        if (known == null) entries += Entry.QuestionRef(q.id)
        questions[q.id] = TimelineItem.Asked("question-${q.id}", q, at)
    }

    private fun closeGap(at: Instant) {
        val i = openGap ?: return
        openGap = null
        val g = (entries[i] as Entry.Plain).item as TimelineItem.Gap
        entries[i] = Entry.Plain(g.copy(to = at))
    }

    // Construit le fil. [commands] sont les commandes de ce téléphone : celles
    // déjà vues dans le journal donnent leur état au message, les autres
    // suivent, dans l'ordre de création. Une instruction acceptée que l'agent
    // n'a pas lue ([missed]) se place à la date de son acceptation, une
    // instruction refusée à celle de son refus. [transfers] donnent l'état
    // courant des fichiers de l'agent. [since] est la date du début du fil
    // quand des événements plus anciens ne sont pas chargés : une instruction
    // acceptée ou refusée avant cette date a sa place parmi eux.
    fun build(commands: List<OutgoingCommand>, transfers: List<Transfer>, since: Instant? = null): Timeline {
        val byCommand = commands.associateBy { it.id }
        val transferById = transfers.associateBy { it.id }
        val transferByFile = transfers.filter { it.fileId != null }.associateBy { it.fileId }
        // Appels montrés par leurs questions. Un échec garde sa ligne.
        val asking = questions.values.mapNotNull { it.questionnaire.toolCallId }.toSet()
        val items = ArrayList<TimelineItem>(entries.size + commands.size)
        val inLog = entries.mapNotNullTo(mutableSetOf()) { (it as? Entry.Msg)?.commandId }
        val left = commands.filter { it.id !in inLog && it.state != CommandState.DRAFT }
            .filterNot { since != null && (it.state == CommandState.ACCEPTED_BY_AGENT || it.refused()) && it.updatedAt.isBefore(since) }
            .sortedBy { it.createdAt }
        val (settled, waiting) = left.partition { c ->
            c.refused() || (c.state == CommandState.ACCEPTED_BY_AGENT && missed(c.updatedAt))
        }
        val lost = ArrayDeque(settled.sortedBy { it.updatedAt })
        entries.forEachIndexed { i, e ->
            times[i]?.let { at -> while (lost.isNotEmpty() && lost.first().updatedAt.isBefore(at)) items += sent(lost.removeFirst(), settled = true) }
            // Un message d'agent fini sans texte (il n'a fait qu'appeler un
            // outil) n'a rien à montrer.
            if (e is Entry.Msg && e.role != MessageRole.USER && e.status == MessageStatus.COMPLETE && e.full().isBlank()) return@forEachIndexed
            if (e is Entry.ToolRef && e.id in asking && tools.getValue(e.id).status.let { it != ToolStatus.FAILED && it != ToolStatus.REFUSED }) return@forEachIndexed
            items += when (e) {
                is Entry.Msg -> if (e.role == MessageRole.USER) {
                    val cmd = e.commandId?.let { byCommand[it] }
                    TimelineItem.UserMessage("msg-${e.id}", e.full(), e.attachments, e.origin, e.at.takeIf { _ -> e.dated }, cmd)
                } else {
                    TimelineItem.AgentMessage("msg-${e.id}", e.full(), e.status, e.at, (e.origin as? Origin.Extension)?.name)
                }
                is Entry.ToolRef -> {
                    val call = tools.getValue(e.id)
                    TimelineItem.Tool("tool-${e.id}", call, approvalByTool[e.id]?.let { approvals[it] })
                }
                is Entry.Approval -> TimelineItem.ApprovalDecided("approval-${e.id}", approvals.getValue(e.id))
                is Entry.QuestionRef -> questions.getValue(e.id)
                is Entry.FileRef -> {
                    val offered = files.getValue(e.id)
                    val current = transferById[e.id] ?: offered.fileId?.let { transferByFile[it] }
                    TimelineItem.File("file-${e.id}", current ?: offered)
                }
                is Entry.Plain -> e.item
            }
        }
        lost.forEach { items += sent(it, settled = true) }
        waiting.forEach { items += sent(it, settled = false) }
        val pending = approvals.values.filter { it.state == ApprovalState.PENDING }.maxByOrNull { it.requestedAt }
        return Timeline(items, lastSeq, currentTurn, pending, lastEventAt, tasks)
    }

    // Une instruction acceptée à [at] et restée sans message n'attend plus
    // rien : un tour en erreur ou interrompu abandonne sa file. Après une fin
    // normale, elle peut encore ouvrir le tour suivant.
    private fun missed(at: Instant): Boolean {
        val ends = turnEnds.filter { it.first.isAfter(at) }
        return ends.size > 1 || ends.any { it.second != TurnEndReason.COMPLETED }
    }

    // Refusée pour de bon ; une instruction dont la session est finie reste
    // en vue à la fin du fil.
    private fun OutgoingCommand.refused() = state == CommandState.FAILED && !undeliverable

    // [settled] : l'instruction n'attend plus rien, elle porte la date de son
    // dernier état.
    private fun sent(c: OutgoingCommand, settled: Boolean) = TimelineItem.UserMessage(
        "cmd-${c.id}", c.text, c.attachments, Origin.Device("", thisDevice = true), if (settled) c.updatedAt else c.createdAt, c,
        unread = settled && c.state == CommandState.ACCEPTED_BY_AGENT,
    )
}
