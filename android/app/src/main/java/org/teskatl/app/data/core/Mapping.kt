package org.teskatl.app.data.core

import java.time.Instant
import java.time.OffsetDateTime
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.teskatl.app.model.Agent
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalSource
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentRef
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.Machine
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionOption
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.QuestionResolution
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Reasoning
import org.teskatl.app.model.RelayAddress
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionLink
import org.teskatl.app.model.SessionRelation
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.Task
import org.teskatl.app.model.TaskStatus
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.TurnEndReason

// Traduction des objets de la façade vers le modèle de l'application. Les
// valeurs inconnues ont toujours une issue sûre : un événement inconnu
// devient [SessionEvent.Unknown], une capacité inconnue est ignorée, un
// code d'échec inconnu devient [Failure.Other].

private val EPOCH: Instant = Instant.EPOCH

// Date RFC 3339 ; null si absente, illisible ou nulle au sens de Go
// (0001-01-01).
fun instantOf(s: String?): Instant? {
    if (s.isNullOrBlank()) return null
    val t = runCatching { OffsetDateTime.parse(s).toInstant() }.getOrNull() ?: return null
    return if (t.epochSecond < -62_000_000_000L) null else t
}

fun WireFailure.toFailure(): Failure = Failure.of(code.ifBlank { "internal" }, message?.takeIf { it.isNotBlank() })

fun WireRelay.toRelay() = RelayAddress(
    address = address,
    site = kind == "url",
    relays = relays,
    rendezvous = rendezvous,
    fetchedAt = instantOf(fetchedAt),
    checkedAt = instantOf(checkedAt),
    failure = failure?.toFailure(),
)

fun CoreException.toFailure(): Failure = Failure.of(code, message?.takeIf { it.isNotBlank() })

fun connectionOf(state: String): ConnectionState = when (state) {
    "direct" -> ConnectionState.CONNECTED_DIRECT
    "relayed" -> ConnectionState.CONNECTED_RELAYED
    "connecting" -> ConnectionState.RECONNECTING
    "refused" -> ConnectionState.ACCESS_DENIED
    else -> ConnectionState.UNREACHABLE
}

fun WireMachine.toMachine(notificationsEnabled: Boolean = true): Machine = Machine(
    id = id,
    localName = name.ifBlank { proposedName.ifBlank { id.takeLast(8) } },
    proposedName = proposedName.ifBlank { name },
    addresses = relays + rendezvous + addrs,
    pairedAt = instantOf(pairedAt) ?: EPOCH,
    connection = connectionOf(link.state),
    lastSync = instantOf(lastSync),
    activeSessions = if (instantOf(lastSync) != null) activeSessions else null,
    knownSessions = knownSessions,
    pendingApprovals = pendingApprovals,
    notificationsEnabled = notificationsEnabled,
)

fun sessionStateOf(s: String): SessionState = when (s) {
    "idle" -> SessionState.IDLE
    "running" -> SessionState.RUNNING
    "awaiting_approval" -> SessionState.AWAITING_APPROVAL
    "ended" -> SessionState.ENDED
    else -> SessionState.UNAVAILABLE
}

private fun WireSessionLink.toLink(): SessionLink? {
    val relation = when (relation) {
        "follows" -> SessionRelation.FOLLOWS
        "resumes" -> SessionRelation.RESUMES
        "forks" -> SessionRelation.FORKS
        else -> return null
    }
    return SessionLink(relation, sessionId?.takeIf { it.isNotBlank() })
}

// Données propres à l'agent : une entrée par clé, valeur en JSON brut.
private fun extraOf(e: JsonElement?): Map<String, String> =
    (e as? JsonObject)?.mapValues { (_, v) -> if (v is JsonPrimitive && v.isString) v.content else v.toString() }.orEmpty()

// Une session que la machine ne liste plus n'a plus que son historique
// local : elle se lit comme terminée.
fun WireSession.toSession(machine: String = machineId): Session = Session(
    machineId = machine,
    id = id,
    agent = Agent(agent.name.ifBlank { "?" }, agent.version?.takeIf { it.isNotBlank() }),
    capabilities = Capability.parse(capabilities),
    workingDirectory = cwd,
    model = model?.takeIf { it.isNotBlank() },
    title = title?.takeIf { it.isNotBlank() },
    state = if (gone) SessionState.ENDED else sessionStateOf(state),
    origin = link?.toLink(),
    endReason = endReason?.takeIf { it.isNotBlank() },
    lastActivity = instantOf(lastActivity) ?: instantOf(startedAt) ?: EPOCH,
    firstSeq = firstSeq,
    lastSeq = lastSeq,
    extra = extraOf(extra),
    outdated = outdated,
    questions = questions.filter { it.id.isNotBlank() && it.questions.isNotEmpty() }.map { it.toQuestionnaire() },
    tasks = tasks?.toTasks(),
    reasoning = reasoning?.takeIf { it.levels.isNotEmpty() }?.let { Reasoning(it.level, it.levels) },
    localPrompt = localPrompt?.let { p ->
        val kind = when (p.kind) {
            "confirm" -> PromptKind.CONFIRM
            "select" -> PromptKind.SELECT
            "input" -> PromptKind.INPUT
            else -> PromptKind.OTHER
        }
        LocalPrompt(kind, p.title?.takeIf { it.isNotBlank() }, instantOf(p.openedAt))
    },
)

fun WireQuestionnaire.toQuestionnaire(mine: (String) -> Boolean = { false }): Questionnaire = Questionnaire(
    id = id,
    questions = questions.map { q ->
        Question(
            q.text, q.header?.takeIf { it.isNotBlank() }, q.multiple,
            q.options.map { QuestionOption(it.label, it.description?.takeIf { d -> d.isNotBlank() }, it.preview) }, q.freeText,
        )
    },
    turnId = turnId,
    toolCallId = toolCallId?.takeIf { it.isNotBlank() },
    askedAt = instantOf(askedAt),
    resolution = resolution?.let { r ->
        QuestionResolution(
            when (r.outcome) {
                "answered" -> QuestionOutcome.ANSWERED
                "declined" -> QuestionOutcome.DECLINED
                else -> QuestionOutcome.CLOSED
            },
            r.answers.map { QuestionAnswer(it.question, it.options, it.text?.takeIf { t -> t.isNotBlank() }, it.note?.takeIf { t -> t.isNotBlank() }) },
            r.note?.takeIf { it.isNotBlank() },
            r.decidedBy.takeIf { it.kind.isNotBlank() }?.toDecider(mine),
        )
    },
)

fun WireTaskList.toTasks(): List<Task> = items.map { t ->
    val status = when (t.status) {
        "completed" -> TaskStatus.COMPLETED
        "in_progress" -> TaskStatus.IN_PROGRESS
        else -> TaskStatus.PENDING
    }
    Task(t.id, t.title, status, t.activity?.takeIf { it.isNotBlank() }, t.dependsOn)
}

fun WireModelInfo.toModel() = ModelInfo(
    id, name?.takeIf { it.isNotBlank() } ?: id, provider.orEmpty(), images, reasoning, context?.takeIf { it > 0 }, current, favorite,
)

fun WireChangeResult.toResult(): ChangeResult =
    if (outcome == "applied") ChangeResult.Applied else ChangeResult.Refused(failure?.toFailure() ?: Failure.of("internal"))

fun WireQuestionResult.toResult(): QuestionReplyResult = when (outcome) {
    "applied" -> QuestionReplyResult.Applied
    "rejected" -> QuestionReplyResult.Rejected
    else -> QuestionReplyResult.Failed(failure?.toFailure() ?: Failure.of("internal"))
}

private fun textOf(content: List<WireContent>): String =
    content.filter { it.type == "text" }.joinToString("") { it.text.orEmpty() }

private fun attachmentsOf(content: List<WireContent>): List<AttachmentRef> =
    content.mapNotNull { c -> c.file?.takeIf { c.type == "file" }?.let { AttachmentRef(it.name, it.size, it.mimeType) } }

private fun JsonElement.plain(): String = when (this) {
    is JsonPrimitive -> if (isString) content else toString()
    JsonNull -> ""
    else -> toString()
}

// Arguments d'un appel d'outil, par paires nom et valeur, dans l'ordre reçu.
fun argumentsOf(e: JsonElement?): List<Pair<String, String>> = when (e) {
    is JsonObject -> e.map { (k, v) -> k to v.plain() }
    is JsonArray -> e.mapIndexed { i, v -> "$i" to v.plain() }
    null, JsonNull -> emptyList()
    is JsonPrimitive -> listOf("" to e.plain())
}

// Argument principal d'un appel : celui que la plupart des outils nomment
// ainsi (commande, chemin, adresse, motif), sinon le premier texte court.
// Aucun nom d'agent n'intervient.
private val MAIN_KEYS = listOf("command", "cmd", "path", "file_path", "file", "url", "query", "pattern")

fun mainArgumentOf(args: List<Pair<String, String>>): String? =
    MAIN_KEYS.firstNotNullOfOrNull { k -> args.firstOrNull { it.first == k }?.second?.takeIf { it.isNotBlank() } }
        ?: args.firstOrNull { it.second.isNotBlank() && it.second.length <= 200 && '\n' !in it.second }?.second

fun toolStatusOf(s: String?): ToolStatus? = when (s) {
    "pending", "in_progress" -> ToolStatus.IN_PROGRESS
    "completed" -> ToolStatus.SUCCEEDED
    "failed" -> ToolStatus.FAILED
    "refused" -> ToolStatus.REFUSED
    else -> null
}

private fun WireToolCall.toToolCall(turn: String?, at: Instant, dated: Boolean): ToolCall {
    val args = argumentsOf(arguments)
    return ToolCall(
        id = id,
        turnId = turn,
        name = name?.takeIf { it.isNotBlank() } ?: title?.takeIf { it.isNotBlank() } ?: "?",
        mainArgument = mainArgumentOf(args) ?: title?.takeIf { it.isNotBlank() && it != name },
        arguments = args,
        status = toolStatusOf(status) ?: ToolStatus.IN_PROGRESS,
        output = output?.takeIf { it.isNotEmpty() },
        truncated = truncated,
        startedAt = at,
        dated = dated,
    )
}

// Une entrée d'historique porte une clé et n'appartient à aucun tour : sans
// date d'origine, celle de son enregistrement est la date de l'import.
private fun WireEvent.importedUndated() =
    at == null && key != null && turnId == null && (kind.startsWith("message_") || kind.startsWith("tool_call_"))

fun approvalStateOf(outcome: String): ApprovalState = when (outcome) {
    "accepted" -> ApprovalState.ACCEPTED
    "denied" -> ApprovalState.REFUSED
    "expired" -> ApprovalState.EXPIRED
    "cancelled" -> ApprovalState.CANCELLED
    else -> ApprovalState.CANCELLED
}

// [mine] dit si une commande vient de ce téléphone : seul l'identifiant de
// commande fait foi, pas le nom du client.
fun WireDecider.toDecider(mine: (String) -> Boolean): Decider = when (kind) {
    "local_ui" -> Decider.LocalUi
    "client" -> Decider.Device(client.orEmpty(), commandId?.let(mine) == true)
    "expiry" -> Decider.Expiry
    else -> Decider.Cancellation
}

fun WireApproval.toRequest(machineId: String, sessionId: String, at: Instant, cwd: String? = null, mine: (String) -> Boolean = { false }): ApprovalRequest {
    val args = argumentsOf(toolCall?.arguments)
    val tool = toolCall?.name?.takeIf { it.isNotBlank() } ?: toolCall?.title?.takeIf { it.isNotBlank() } ?: "?"
    return ApprovalRequest(
        id = id,
        machineId = machineId,
        sessionId = sessionId,
        toolCallId = toolCall?.id.orEmpty(),
        toolName = tool,
        summary = mainArgumentOf(args) ?: toolCall?.title?.takeIf { it.isNotBlank() } ?: tool,
        arguments = args,
        workingDirectory = cwd?.takeIf { it.isNotBlank() },
        source = if (source == "agent") ApprovalSource.AGENT else ApprovalSource.ADAPTER_POLICY,
        requestedAt = at,
        deadline = instantOf(deadline),
        state = resolution?.let { approvalStateOf(it.outcome) } ?: ApprovalState.PENDING,
        decider = resolution?.decidedBy?.toDecider(mine),
    )
}

private fun WireOrigin?.toOrigin(role: MessageRole, mine: (String) -> Boolean): Origin = when (this?.kind) {
    "client" -> Origin.Device(client.orEmpty(), commandId?.let(mine) == true)
    "local_ui" -> Origin.LocalUi
    "daemon" -> Origin.Daemon
    "agent" -> Origin.Agent
    "extension" -> Origin.Extension(name.orEmpty())
    else -> if (role == MessageRole.USER) Origin.LocalUi else Origin.Agent
}

private fun turnEndOf(stop: String?): TurnEndReason = when (stop) {
    "cancelled" -> TurnEndReason.INTERRUPTED
    "error", "refusal", "max_tokens" -> TurnEndReason.ERROR
    else -> TurnEndReason.COMPLETED
}

private fun messageStatusOf(s: String?): MessageStatus = when (s) {
    "cancelled" -> MessageStatus.INTERRUPTED
    "error" -> MessageStatus.ERROR
    else -> MessageStatus.COMPLETE
}

// Traduit un événement gardé. [mine] reconnaît les commandes de ce
// téléphone ; [cwd] complète les demandes d'approbation.
fun WireRecord.toEvent(mine: (String) -> Boolean = { false }, cwd: String? = null): SessionEvent {
    val e = event
    val recorded = instantOf(time) ?: EPOCH
    // La date d'origine précède l'enregistrement ; une horloge fausse ne
    // place pas un événement dans le futur.
    val at = instantOf(e.at)?.coerceAtMost(recorded) ?: recorded
    val dated = !e.importedUndated()
    val unknown = SessionEvent.Unknown(seq, at, e.kind)
    return when (e.kind) {
        "state_changed" -> SessionEvent.StateChanged(seq, at, sessionStateOf(e.state.orEmpty()))
        "session_ended" -> SessionEvent.SessionEnded(seq, at, e.reason?.takeIf { it.isNotBlank() })
        "session_linked" -> e.link?.toLink()?.let { SessionEvent.SessionLinked(seq, at, it) } ?: unknown
        "turn_started" -> e.turnId?.let { SessionEvent.TurnStarted(seq, at, it) } ?: unknown
        "turn_ended" -> e.turnId?.let {
            val reason = turnEndOf(e.stopReason)
            val error = e.error?.takeIf { s -> s.isNotBlank() } ?: e.stopReason?.takeIf { reason == TurnEndReason.ERROR && it != "error" }
            SessionEvent.TurnEnded(seq, at, it, reason, error)
        } ?: unknown
        "message_started" -> {
            val id = e.messageId ?: return unknown
            val role = if (e.role == "user") MessageRole.USER else MessageRole.AGENT
            SessionEvent.MessageStarted(
                seq, at, id, e.turnId, role, e.origin.toOrigin(role, mine),
                text = textOf(e.content), attachments = attachmentsOf(e.content),
                commandId = e.origin?.commandId?.takeIf { it.isNotBlank() },
                dated = dated,
            )
        }
        "message_delta" -> {
            val id = e.messageId ?: return unknown
            // Les fragments de réflexion ne s'affichent pas.
            if (e.part == "thought") unknown else SessionEvent.MessageDelta(seq, at, id, e.text.orEmpty())
        }
        "message_ended" -> {
            val id = e.messageId ?: return unknown
            val text = if (e.content.any { it.type == "text" }) textOf(e.content) else null
            SessionEvent.MessageEnded(seq, at, id, messageStatusOf(e.status), text, dated)
        }
        "tool_call_started" -> e.toolCall?.let { SessionEvent.ToolCallStarted(seq, at, it.toToolCall(e.turnId, at, dated)) } ?: unknown
        "tool_call_updated" -> e.toolCall?.let {
            SessionEvent.ToolCallUpdated(seq, at, it.id, toolStatusOf(it.status), it.output?.takeIf { o -> o.isNotEmpty() }, if (it.truncated) true else null)
        } ?: unknown
        "tool_call_ended" -> e.toolCall?.let {
            SessionEvent.ToolCallEnded(seq, at, it.id, toolStatusOf(it.status) ?: ToolStatus.SUCCEEDED, it.output?.takeIf { o -> o.isNotEmpty() }, it.truncated, dated = dated)
        } ?: unknown
        "approval_requested" -> e.approval?.let {
            SessionEvent.ApprovalRequested(seq, at, it.copy(resolution = null).toRequest(machineId, sessionId, at, cwd, mine))
        } ?: unknown
        "approval_resolved" -> {
            val a = e.approval ?: return unknown
            val r = a.resolution ?: return unknown
            SessionEvent.ApprovalResolved(seq, at, a.id, approvalStateOf(r.outcome), r.decidedBy.toDecider(mine))
        }
        // Lacune journalisée par la machine, ou constatée par le téléphone
        // (gap) : les bornes sont des numéros, pas des dates ; la date de
        // l'enregistrement est celle du constat, pas de la lacune.
        "history_gap" -> SessionEvent.HistoryGap(
            seq, at, null, null,
            fromSeq = gap?.fromSeq?.takeIf { it > 0 }, toSeq = gap?.toSeq?.takeIf { it > 0 }, missing = e.missing.takeIf { it > 0 },
        )
        // Fichier offert par l'agent : le transfert du téléphone le rejoint
        // par l'identifiant du fichier.
        "file_offered" -> e.file?.takeIf { it.id.isNotBlank() }?.let { f ->
            SessionEvent.FileOffered(
                seq, at,
                Transfer(
                    "offer-${f.id}", TransferDirection.TO_DEVICE, machineId, sessionId, f.name, f.size, f.mimeType,
                    digest = f.sha256, caption = f.caption?.takeIf { it.isNotBlank() }, state = TransferState.PROPOSED,
                    createdAt = at, fileId = f.id,
                ),
            )
        } ?: unknown
        // Le titre et les capacités se lisent dans la session.
        "session_updated" -> {
            val level = e.reasoning?.level?.takeIf { it.isNotBlank() }
            if (e.origin == null || (e.model.isNullOrBlank() && level == null)) unknown
            else SessionEvent.ModelChanged(seq, at, e.model?.takeIf { it.isNotBlank() }, level, e.origin.toOrigin(MessageRole.USER, mine))
        }
        "question_asked" -> e.questionnaire?.takeIf { it.id.isNotBlank() }?.let {
            SessionEvent.QuestionAsked(seq, at, it.copy(resolution = null).toQuestionnaire())
        } ?: unknown
        "question_closed" -> e.questionnaire?.takeIf { it.id.isNotBlank() }?.let {
            SessionEvent.QuestionClosed(seq, at, it.toQuestionnaire(mine))
        } ?: unknown
        "tasks_updated" -> SessionEvent.TasksUpdated(seq, at, e.tasks?.toTasks().orEmpty())
        "file_received" -> e.file?.let { SessionEvent.FileReceivedByAgent(seq, at, it.id, it.name) } ?: unknown
        else -> unknown
    }
}

fun commandStateOf(s: String): CommandState = when (s) {
    "queued" -> CommandState.QUEUED
    "sending" -> CommandState.SENDING
    "received" -> CommandState.RECEIVED_BY_MACHINE
    "accepted" -> CommandState.ACCEPTED_BY_AGENT
    "unknown" -> CommandState.UNKNOWN
    else -> CommandState.FAILED
}

fun deliveryOf(s: String): DeliveryMode = when (s) {
    "steer" -> DeliveryMode.STEER
    "follow_up" -> DeliveryMode.FOLLOW_UP
    else -> DeliveryMode.STANDARD
}

fun DeliveryMode.wire(): String = when (this) {
    DeliveryMode.STANDARD -> "standard"
    DeliveryMode.STEER -> "steer"
    DeliveryMode.FOLLOW_UP -> "follow_up"
}

// Une commande en état « unknown » garde le motif de l'incertitude.
// [attachment] décrit une pièce jointe d'après son transfert.
fun WireCommand.toCommand(attachment: (String) -> AttachmentRef? = { null }): OutgoingCommand = OutgoingCommand(
    id = id,
    machineId = machineId,
    sessionId = sessionId,
    text = text,
    mode = deliveryOf(delivery),
    targetTurn = targetTurn?.takeIf { it.isNotBlank() },
    attachments = attachments.mapNotNull(attachment),
    state = commandStateOf(state),
    createdAt = instantOf(createdAt) ?: EPOCH,
    failure = failure?.toFailure(),
    undeliverable = undeliverable,
    updatedAt = instantOf(updatedAt) ?: instantOf(createdAt) ?: EPOCH,
)

// États d'une commande pas encore arrivée à son issue.
fun WireCommand.pending() = state == "queued" || state == "sending" || state == "received"

fun pairingStepOf(s: String): PairingStep? = when (s) {
    "code_read" -> PairingStep.CODE_READ
    "machine_found" -> PairingStep.MACHINE_FOUND
    "secure_exchange" -> PairingStep.SECURE_EXCHANGE
    "registration" -> PairingStep.REGISTRATION
    else -> null
}

fun WirePairResult.toProgress(): PairingProgress = when (outcome) {
    "succeeded" -> machine?.let { PairingProgress.Succeeded(it.id, it.proposedName.ifBlank { it.name }) }
        ?: PairingProgress.Failed(Failure.of("pairing_failed"))
    "already_paired" -> machine?.let { PairingProgress.AlreadyPaired(it.id, it.name.ifBlank { it.proposedName }) }
        ?: PairingProgress.Failed(Failure.of("pairing_failed"))
    "attempt_failed" -> PairingProgress.AttemptFailed(code.orEmpty(), remaining ?: 0)
    "exhausted" -> PairingProgress.Exhausted(code.orEmpty())
    "expired" -> PairingProgress.Expired
    "cancelled" -> PairingProgress.Cancelled
    else -> PairingProgress.Failed(failure?.toFailure() ?: Failure.of("pairing_failed"))
}

fun WireApprovalResult.toReply(decided: ApprovalState, mine: (String) -> Boolean): ApprovalReplyResult = when (outcome) {
    "applied" -> ApprovalReplyResult.Applied(resolution?.let { approvalStateOf(it.outcome) } ?: decided)
    "rejected" -> ApprovalReplyResult.Rejected(
        resolution?.let { approvalStateOf(it.outcome) } ?: ApprovalState.CANCELLED,
        resolution?.decidedBy?.toDecider(mine),
    )
    else -> ApprovalReplyResult.Failed(failure?.toFailure() ?: Failure.of("internal"))
}

fun WireInterruptResult.toResult(): InterruptResult = when (outcome) {
    "requested" -> InterruptResult.Requested
    else -> InterruptResult.Refused(failure?.toFailure() ?: Failure.of("internal"))
}

fun WireStorage.toUsage(): StorageUsage = StorageUsage(historyBytes = databaseBytes.coerceAtLeast(historyBytes), filesBytes = filesBytes)

// États d'un transfert (SCHEMA.md, `transfer`). Une récupération annulée
// redevient un fichier proposé, qu'on peut demander de nouveau.
fun transferStateOf(direction: String, state: String, failure: WireFailure?): TransferState = when (state) {
    // Reçu puis effacé du téléphone : de nouveau à récupérer.
    "offered", "deleted_locally" -> TransferState.PROPOSED
    "queued", "in_progress" -> TransferState.IN_PROGRESS
    "suspended" -> TransferState.SUSPENDED
    "verified" -> TransferState.VERIFIED
    "cancelled" -> if (direction == "to_client") TransferState.PROPOSED else TransferState.FAILED
    else -> if (failure?.code == "unknown_file") TransferState.EXPIRED else TransferState.FAILED
}

// [autoLimit] : seuil de téléchargement automatique ; un fichier proposé
// plus grand attend l'utilisateur.
fun WireTransfer.toTransfer(autoLimit: Long = Long.MAX_VALUE): Transfer {
    val st = transferStateOf(direction, state, failure)
    val toDevice = direction == "to_client"
    return Transfer(
        id = id,
        direction = if (toDevice) TransferDirection.TO_DEVICE else TransferDirection.TO_AGENT,
        machineId = machineId,
        sessionId = sessionId,
        name = name,
        size = size,
        mimeType = mimeType?.takeIf { it.isNotBlank() },
        digest = sha256?.takeIf { it.isNotBlank() },
        caption = caption?.takeIf { it.isNotBlank() },
        state = st,
        progress = if (size > 0) (transferred.toFloat() / size).coerceIn(0f, 1f) else 0f,
        failure = failure?.toFailure()?.takeIf { st == TransferState.FAILED || st == TransferState.EXPIRED },
        createdAt = instantOf(createdAt) ?: EPOCH,
        awaitingUser = toDevice && st == TransferState.PROPOSED && state != "deleted_locally" && size > autoLimit,
        fileId = fileId?.takeIf { it.isNotBlank() },
        resumable = !toDevice && st == TransferState.FAILED && failure?.code !in FINAL_TRANSFER,
        removed = toDevice && state == "deleted_locally",
    )
}

// Refus d'un envoi qu'une reprise ne lèverait pas.
private val FINAL_TRANSFER = setOf(
    "file_too_large", "quota_exceeded", "capability_missing", "session_ended", "unknown_session", "source_unavailable", "unauthorized",
)

fun WireTransfer.attachmentRef() = AttachmentRef(name, size, mimeType?.takeIf { it.isNotBlank() })
