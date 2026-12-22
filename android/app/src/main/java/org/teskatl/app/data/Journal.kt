package org.teskatl.app.data

import java.time.Instant
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentRef
import org.teskatl.app.model.Decider
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TurnEndReason

// JournalWriter numérote les événements d'une session et les produit avec
// des noms courts. Il sert à écrire les données de démonstration et à
// simuler l'agent dans le dépôt factice.
//
// Les identifiants de message et d'appel sont « préfixe-étiquette-n ». Un
// rédacteur qui complète un journal existant reçoit une étiquette distincte
// de celle des données et le dernier numéro déjà attribué, pour ne jamais
// réutiliser un identifiant : le fil ignore un message déjà vu.
class JournalWriter(
    val machineId: String,
    val sessionId: String,
    startSeq: Long = 0,
    private val idTag: String = sessionId,
    idStart: Int = 0,
) {
    val events = mutableListOf<SessionEvent>()
    var seq = startSeq
        private set
    var lastId = idStart
        private set

    private fun next() = ++seq

    fun id(prefix: String) = "$prefix-$idTag-${++lastId}"

    fun turnStart(at: Instant, turn: String) = add(SessionEvent.TurnStarted(next(), at, turn))

    fun turnEnd(at: Instant, turn: String, reason: TurnEndReason = TurnEndReason.COMPLETED, error: String? = null) =
        add(SessionEvent.TurnEnded(next(), at, turn, reason, error))

    fun user(
        at: Instant,
        text: String,
        origin: Origin,
        turn: String? = null,
        commandId: String? = null,
        attachments: List<AttachmentRef> = emptyList(),
    ) = add(SessionEvent.MessageStarted(next(), at, id("m"), turn, MessageRole.USER, origin, text, attachments, commandId))

    // Message complet de l'agent : début, puis fin avec le texte entier.
    fun agent(at: Instant, text: String, turn: String?) {
        val id = id("m")
        add(SessionEvent.MessageStarted(next(), at, id, turn, MessageRole.AGENT, Origin.Agent))
        add(SessionEvent.MessageEnded(next(), at, id, MessageStatus.COMPLETE, text))
    }

    fun agentStart(at: Instant, turn: String?): String {
        val id = id("m")
        add(SessionEvent.MessageStarted(next(), at, id, turn, MessageRole.AGENT, Origin.Agent))
        return id
    }

    fun delta(at: Instant, messageId: String, text: String) = add(SessionEvent.MessageDelta(next(), at, messageId, text))

    fun agentEnd(at: Instant, messageId: String, status: MessageStatus = MessageStatus.COMPLETE) =
        add(SessionEvent.MessageEnded(next(), at, messageId, status))

    fun toolStart(
        at: Instant,
        turn: String?,
        name: String,
        main: String?,
        arguments: List<Pair<String, String>> = emptyList(),
        id: String = id("call"),
    ): String {
        add(SessionEvent.ToolCallStarted(next(), at, ToolCall(id, turn, name, main, arguments, ToolStatus.IN_PROGRESS, startedAt = at)))
        return id
    }

    fun toolEnd(
        at: Instant,
        callId: String,
        status: ToolStatus,
        output: String? = null,
        totalLines: Int? = null,
        exitCode: Int? = null,
        truncated: Boolean = false,
    ) = add(SessionEvent.ToolCallEnded(next(), at, callId, status, output, truncated, totalLines, exitCode))

    fun approval(at: Instant, request: ApprovalRequest) = add(SessionEvent.ApprovalRequested(next(), at, request))

    fun resolve(at: Instant, approvalId: String, state: ApprovalState, decider: Decider) =
        add(SessionEvent.ApprovalResolved(next(), at, approvalId, state, decider))

    fun modelChanged(at: Instant, model: String?, level: String?, origin: Origin) = add(SessionEvent.ModelChanged(next(), at, model, level, origin))

    fun asked(at: Instant, q: Questionnaire) = add(SessionEvent.QuestionAsked(next(), at, q))

    fun questionClosed(at: Instant, q: Questionnaire) = add(SessionEvent.QuestionClosed(next(), at, q))

    fun file(at: Instant, transfer: Transfer) = add(SessionEvent.FileOffered(next(), at, transfer))

    fun state(at: Instant, state: SessionState) = add(SessionEvent.StateChanged(next(), at, state))

    fun ended(at: Instant, reason: String = "closed") = add(SessionEvent.SessionEnded(next(), at, reason))

    fun gap(at: Instant, from: Instant?, to: Instant?) = add(SessionEvent.HistoryGap(next(), at, from, to))

    fun unknown(at: Instant, kind: String) = add(SessionEvent.Unknown(next(), at, kind))

    private fun add(e: SessionEvent) {
        events += e
    }
}
