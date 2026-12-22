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
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionLink
import org.teskatl.app.model.SessionState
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
        val at: Instant,
        // Commande de ce téléphone qui a produit le message, avec son état.
        val command: OutgoingCommand?,
    ) : TimelineItem

    data class AgentMessage(
        override val key: String,
        val text: String,
        val status: MessageStatus,
        val at: Instant,
    ) : TimelineItem

    data class Tool(override val key: String, val call: ToolCall, val approval: ApprovalRequest?) : TimelineItem

    // Demande d'approbation résolue, avec sa décision et son origine.
    data class ApprovalDecided(override val key: String, val request: ApprovalRequest) : TimelineItem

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
            val text: StringBuilder,
            var status: MessageStatus,
            val attachments: List<AttachmentRef>,
            val commandId: String?,
        ) : Entry

        data class ToolRef(val id: String) : Entry
        data class Approval(val id: String) : Entry
        data class FileRef(val id: String) : Entry
        data class Plain(val item: TimelineItem) : Entry
    }

    private val entries = mutableListOf<Entry>()
    private val messages = mutableMapOf<String, Entry.Msg>()
    private val tools = mutableMapOf<String, ToolCall>()
    private val approvals = mutableMapOf<String, ApprovalRequest>()
    private val approvalByTool = mutableMapOf<String, String>()
    private val files = mutableMapOf<String, Transfer>()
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
        lastEventAt = e.at
        if (e !is SessionEvent.HistoryGap) closeGap(e.at)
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
                val m = Entry.Msg(e.messageId, e.role, e.origin, e.at, StringBuilder(e.text), status, e.attachments, e.commandId)
                messages[e.messageId] = m
                entries += m
            }
            is SessionEvent.MessageDelta -> messages[e.messageId]?.let { if (it.status == MessageStatus.STREAMING) it.text.append(e.text) }
            is SessionEvent.MessageEnded -> messages[e.messageId]?.let {
                if (e.text != null) {
                    it.text.setLength(0)
                    it.text.append(e.text)
                }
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
                // Un refus se lit déjà sur la carte de l'appel ; sinon la
                // décision et son origine ont leur propre carte (F11-10).
                if (e.state != ApprovalState.REFUSED || !tools.containsKey(r.toolCallId)) entries += Entry.Approval(r.id)
                tools[r.toolCallId]?.let { c ->
                    if (c.status == ToolStatus.PENDING_APPROVAL) {
                        tools[c.id] = c.copy(status = if (e.state == ApprovalState.ACCEPTED) ToolStatus.IN_PROGRESS else ToolStatus.REFUSED)
                    }
                }
            }
            is SessionEvent.FileOffered -> {
                if (!files.containsKey(e.transfer.id)) entries += Entry.FileRef(e.transfer.id)
                files[e.transfer.id] = e.transfer
            }
            is SessionEvent.StateChanged -> if (e.state == SessionState.UNAVAILABLE) {
                entries += Entry.Plain(TimelineItem.AgentDisconnected("unavailable-${e.seq}", e.at))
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

    private fun closeGap(at: Instant) {
        val i = openGap ?: return
        openGap = null
        val g = (entries[i] as Entry.Plain).item as TimelineItem.Gap
        entries[i] = Entry.Plain(g.copy(to = at))
    }

    // Construit le fil. [commands] sont les commandes de ce téléphone : celles
    // déjà vues dans le journal donnent leur état au message, les autres
    // suivent, dans l'ordre de création. [transfers] donnent l'état courant
    // des fichiers de l'agent.
    fun build(commands: List<OutgoingCommand>, transfers: List<Transfer>): Timeline {
        val byCommand = commands.associateBy { it.id }
        val transferById = transfers.associateBy { it.id }
        val transferByFile = transfers.filter { it.fileId != null }.associateBy { it.fileId }
        val seenCommands = mutableSetOf<String>()
        val items = ArrayList<TimelineItem>(entries.size + commands.size)
        for (e in entries) {
            items += when (e) {
                is Entry.Msg -> if (e.role == MessageRole.USER) {
                    val cmd = e.commandId?.let { byCommand[it] }
                    if (cmd != null) seenCommands += cmd.id
                    TimelineItem.UserMessage("msg-${e.id}", e.text.toString(), e.attachments, e.origin, e.at, cmd)
                } else {
                    TimelineItem.AgentMessage("msg-${e.id}", e.text.toString(), e.status, e.at)
                }
                is Entry.ToolRef -> {
                    val call = tools.getValue(e.id)
                    TimelineItem.Tool("tool-${e.id}", call, approvalByTool[e.id]?.let { approvals[it] })
                }
                is Entry.Approval -> TimelineItem.ApprovalDecided("approval-${e.id}", approvals.getValue(e.id))
                is Entry.FileRef -> {
                    val offered = files.getValue(e.id)
                    val current = transferById[e.id] ?: offered.fileId?.let { transferByFile[it] }
                    // Supprimé du téléphone : le fichier du journal, marqué.
                    TimelineItem.File("file-${e.id}", if (current?.removed == true) offered.copy(removed = true) else current ?: offered)
                }
                is Entry.Plain -> e.item
            }
        }
        commands.filter { it.id !in seenCommands && it.state != CommandState.DRAFT }
            .sortedBy { it.createdAt }
            .forEach { c ->
                items += TimelineItem.UserMessage(
                    "cmd-${c.id}", c.text, c.attachments, Origin.Device("", thisDevice = true), c.createdAt, c,
                )
            }
        val pending = approvals.values.filter { it.state == ApprovalState.PENDING }.maxByOrNull { it.requestedAt }
        return Timeline(items, lastSeq, currentTurn, pending, lastEventAt)
    }
}
