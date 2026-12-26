package org.teskatl.app.data

import java.io.File
import java.time.Duration
import java.time.Instant
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentRef
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.Machine
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.ModelPage
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.QuestionResolution
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Reasoning
import org.teskatl.app.model.RelayAddress
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Settings
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.TurnEndReason

// FakeTeskatlRepository joue les données de démonstration sans réseau. Il
// simule l'agent (génération progressive, outils, approbations), les états
// des commandes sortantes, les transferts et l'appairage, assez fidèlement
// pour parcourir l'application de bout en bout.
//
// Les délais passent par delay() : en test, un dispatcher virtuel les rend
// instantanés.
class FakeTeskatlRepository(
    private val scope: CoroutineScope,
    private val clock: () -> Instant = Instant::now,
    private val filesDir: File? = null,
    network: Flow<NetworkState>? = null,
    // Vitesse de la génération simulée : délai entre deux fragments.
    private val chunkDelayMs: Long = 140,
) : TeskatlRepository {

    private val world = Demo.world(clock())

    private val machineState = MutableStateFlow(world.machines)
    private val sessionState = MutableStateFlow(world.sessions.associateBy { it.ref })
    // Tables internes : le dépôt est appelé depuis plusieurs fils (écrans,
    // tâches de fond, import) ; elles sont concurrentes, et les écritures de
    // journal passent par write(), synchronisée.
    private val journals: MutableMap<SessionRef, MutableStateFlow<List<SessionEvent>>> =
        ConcurrentHashMap(world.journals.mapValues { MutableStateFlow(it.value) })
    private val commandState = MutableStateFlow(world.commands)
    private val transferState = MutableStateFlow(world.transfers)
    private val draftState = MutableStateFlow(world.drafts)
    private val settingsState = MutableStateFlow(Settings(deviceName = "Pixel 8"))
    private val storageState = MutableStateFlow(StorageUsage(184L * 1024 * 1024, 96L * 1024 * 1024))
    private val networkState = MutableStateFlow(NetworkState.ONLINE)
    private val interruptingState = MutableStateFlow<Map<SessionRef, String>>(emptyMap())

    private val simulations: MutableMap<SessionRef, Job> = ConcurrentHashMap()
    private val idCounters: MutableMap<SessionRef, Int> = ConcurrentHashMap()
    private val copies: MutableMap<String, File> = ConcurrentHashMap()
    private val pairingAttempts: MutableMap<String, Int> = ConcurrentHashMap()
    private var pairingJob: Job? = null

    override val identity = DeviceIdentity("tk-7f3a91d0e4b2c21e", "0.1.0")

    init {
        if (network != null) {
            scope.launch {
                network.collect { n ->
                    networkState.value = n
                    if (n == NetworkState.ONLINE) flushAll()
                }
            }
        }
    }

    // Démarre les simulations en cours dans les données : la génération de
    // la session sans réorientation et l'expiration de l'approbation.
    fun start() {
        val console = SessionRef(Demo.STATION, "s-console-9c41")
        simulations[console] = scope.launch { continueConsole(console) }
        val atlas = SessionRef(Demo.STATION, "s-atlas-a3f2")
        scope.launch { watchExpiry(atlas, "a-release") }
        scope.launch { downloadProgress("f-export") }
    }

    // Change l'état du réseau, pour les tests et la démonstration.
    fun setNetwork(state: NetworkState) {
        networkState.value = state
        if (state == NetworkState.ONLINE) scope.launch { flushAll() }
    }

    // --- Machines ---------------------------------------------------------

    override val machines: Flow<List<Machine>> =
        combine(machineState, sessionState) { machines, sessions ->
            machines.map { m -> withCounts(m, sessions.values) }
        }

    private fun withCounts(m: Machine, sessions: Collection<Session>): Machine {
        val mine = sessions.filter { it.machineId == m.id }
        val active = mine.count { it.isActive }
        val pending = mine.count { it.state == SessionState.AWAITING_APPROVAL }
        return m.copy(
            activeSessions = if (m.connection.isConnected) active else null,
            knownSessions = mine.count { it.isActive },
            pendingApprovals = pending,
        )
    }

    override val network: Flow<NetworkState> = networkState

    override fun machine(machineId: String): Flow<Machine?> = machines.map { l -> l.firstOrNull { it.id == machineId } }.distinctUntilChanged()

    override suspend fun reconnect(machineId: String) {
        val before = machineState.value.firstOrNull { it.id == machineId } ?: return
        if (before.connection.isConnected || before.connection == ConnectionState.ACCESS_DENIED) return
        setConnection(machineId, ConnectionState.RECONNECTING)
        delay(1500)
        // La machine de build reste injoignable ; les autres reviennent.
        if (machineId == Demo.BUILD) {
            setConnection(machineId, ConnectionState.UNREACHABLE)
        } else {
            setConnection(machineId, ConnectionState.CONNECTED_DIRECT)
            machineState.update { l -> l.map { if (it.id == machineId) it.copy(lastSync = clock()) else it } }
            flush(machineId)
        }
    }

    private fun setConnection(machineId: String, c: ConnectionState) {
        machineState.update { l -> l.map { if (it.id == machineId) it.copy(connection = c) else it } }
    }

    override suspend fun renameMachine(machineId: String, name: String) {
        val clean = name.trim()
        if (clean.isEmpty()) return
        machineState.update { l -> l.map { if (it.id == machineId) it.copy(localName = clean) else it } }
    }

    override suspend fun forgetMachine(machineId: String, requestRevocation: Boolean): RevocationResult {
        val result = if (requestRevocation) requestRevocation(machineId) else RevocationResult.NotRequested
        forgetLocally(machineId)
        return result
    }

    // Même moniteur que [write] : une écriture en cours se termine avant
    // l'oubli, et celles qui suivent trouvent la session disparue.
    @Synchronized
    private fun forgetLocally(machineId: String) {
        // Journaux, simulations, interruptions et compteurs d'abord : les
        // flux recalculés à la mise à jour des sessions ne les voient plus.
        simulations.keys.filter { it.machineId == machineId }.forEach { simulations.remove(it)?.cancel() }
        journals.keys.filter { it.machineId == machineId }.forEach { journals.remove(it)?.value = emptyList() }
        idCounters.keys.removeAll { it.machineId == machineId }
        interruptingState.update { m -> m.filterKeys { it.machineId != machineId } }
        machineState.update { l -> l.filterNot { it.id == machineId } }
        sessionState.update { m -> m.filterKeys { it.machineId != machineId } }
        commandState.update { l -> l.filterNot { it.machineId == machineId } }
        transferState.value.filter { it.machineId == machineId }.forEach { dropCopy(it.id) }
        receivedDir(machineId)?.deleteRecursively()
        transferState.update { l -> l.filterNot { it.machineId == machineId } }
        draftState.update { m -> m.filterKeys { it.machineId != machineId } }
    }

    override suspend fun requestRevocation(machineId: String): RevocationResult {
        val m = machineState.value.firstOrNull { it.id == machineId } ?: return RevocationResult.NotRequested
        delay(400)
        return if (m.connection.isConnected && networkState.value == NetworkState.ONLINE) {
            RevocationResult.Confirmed
        } else {
            RevocationResult.NotConfirmed(UNREACHABLE)
        }
    }

    override suspend fun setMachineNotifications(machineId: String, enabled: Boolean) {
        machineState.update { l -> l.map { if (it.id == machineId) it.copy(notificationsEnabled = enabled) else it } }
    }

    // --- Appairage --------------------------------------------------------

    override fun pair(input: PairingInput): Flow<PairingProgress> = flow {
        val code = when (input) {
            is PairingInput.Code -> input.code.trim().lowercase()
            is PairingInput.QrPayload -> PAIRING_CODE
        }
        val steps = PairingStep.entries
        emit(PairingProgress.InProgress(emptySet(), PairingStep.CODE_READ))
        delay(500)
        emit(PairingProgress.InProgress(setOf(PairingStep.CODE_READ), PairingStep.MACHINE_FOUND))
        delay(700)
        if (code.startsWith("000")) {
            emit(PairingProgress.Expired)
            return@flow
        }
        if (code != PAIRING_CODE) {
            val used = pairingAttempts.merge(PAIRING_CODE, 1, Int::plus)!!
            val left = MAX_ATTEMPTS - used
            emit(if (left <= 0) PairingProgress.Exhausted(code) else PairingProgress.AttemptFailed(code, left))
            return@flow
        }
        emit(PairingProgress.InProgress(steps.take(2).toSet(), PairingStep.SECURE_EXCHANGE))
        delay(900)
        emit(PairingProgress.InProgress(steps.take(3).toSet(), PairingStep.REGISTRATION))
        delay(500)
        val id = "mx-" + UUID.nameUUIDFromBytes(code.toByteArray()).toString().replace("-", "").take(20)
        val existing = machineState.value.firstOrNull { it.id == id }
        if (existing != null) {
            emit(PairingProgress.AlreadyPaired(id, existing.localName))
            return@flow
        }
        pairingAttempts.remove(PAIRING_CODE)
        machineState.update {
            it + Machine(id, "atelier-02", "atelier-02", emptyList(), clock(), ConnectionState.CONNECTED_DIRECT, lastSync = clock())
        }
        emit(PairingProgress.Succeeded(id, "atelier-02"))
    }

    override suspend fun cancelPairing() {
        pairingJob?.cancel()
    }

    override suspend fun finishPairing(machineId: String, localName: String) = renameMachine(machineId, localName)

    // --- Sessions ---------------------------------------------------------

    override fun sessions(machineId: String): Flow<List<Session>> =
        sessionState.map { m -> m.values.filter { it.machineId == machineId } }.distinctUntilChanged()

    override fun session(ref: SessionRef): Flow<Session?> = sessionState.map { it[ref] }.distinctUntilChanged()

    override fun events(ref: SessionRef, afterSeq: Long): Flow<SessionEvent> = flow {
        var last = afterSeq
        journal(ref).collect { list ->
            for (e in list) {
                if (e.seq > last) {
                    emit(e)
                    last = e.seq
                }
            }
        }
    }

    override suspend fun eventsBefore(ref: SessionRef, beforeSeq: Long, limit: Int): EventPage {
        val older = journal(ref).value.filter { beforeSeq == 0L || it.seq < beforeSeq }
        return EventPage(older.takeLast(limit), older.size > limit)
    }

    // Les journaux de démonstration sont courts : ce qui précède est rendu
    // tel quel.
    override suspend fun openBefore(ref: SessionRef, beforeSeq: Long): List<SessionEvent> =
        journal(ref).value.filter { it.seq < beforeSeq }

    private fun journal(ref: SessionRef): MutableStateFlow<List<SessionEvent>> =
        journals.computeIfAbsent(ref) { MutableStateFlow(emptyList()) }

    override val pendingApprovals: Flow<List<ApprovalRequest>> = flow {
        // Recalcule à chaque changement d'une session.
        sessionState.collect {
            emit(journals.values.flatMap { j -> pendingIn(j.value) })
        }
    }

    private fun pendingIn(events: List<SessionEvent>): List<ApprovalRequest> {
        val open = linkedMapOf<String, ApprovalRequest>()
        for (e in events) {
            when (e) {
                is SessionEvent.ApprovalRequested -> open[e.request.id] = e.request
                is SessionEvent.ApprovalResolved -> open.remove(e.approvalId)
                else -> Unit
            }
        }
        return open.values.toList()
    }

    // Ajoute des événements au journal d'une session, avec leur numéro. Les
    // identifiants produits ici portent l'étiquette « live » et un compteur
    // propre à la session, conservé d'une écriture à l'autre.
    @Synchronized
    private fun write(ref: SessionRef, block: JournalWriter.() -> Unit) {
        // Session oubliée (machine retirée) : une tâche encore en vol
        // (remise, expiration, interruption) n'écrit plus rien.
        if (sessionState.value[ref] == null) return
        val j = journal(ref)
        val w = JournalWriter(ref.machineId, ref.sessionId, j.value.lastOrNull()?.seq ?: 0, "live-${ref.sessionId}", idCounters[ref] ?: 0)
        w.block()
        idCounters[ref] = w.lastId
        j.update { it + w.events }
        sessionState.update { m ->
            val s = m[ref] ?: return@update m
            var next = s.copy(lastActivity = clock(), lastSeq = w.seq)
            for (e in w.events) {
                next = when (e) {
                    is SessionEvent.StateChanged -> next.copy(state = e.state)
                    is SessionEvent.SessionEnded -> next.copy(state = SessionState.ENDED, endedAt = e.at)
                    else -> next
                }
            }
            m + (ref to next)
        }
    }

    private fun setState(ref: SessionRef, state: SessionState) = write(ref) { state(clock(), state) }

    // --- Commandes --------------------------------------------------------

    override suspend fun sendInstruction(
        ref: SessionRef,
        commandId: String,
        text: String,
        mode: DeliveryMode,
        targetTurn: String?,
        attachments: List<String>,
    ): OutgoingCommand {
        commandState.value.firstOrNull { it.id == commandId }?.let { return it }
        val refs = transferState.value.filter { it.id in attachments }.map { AttachmentRef(it.name, it.size, it.mimeType) }
        val cmd = OutgoingCommand(
            commandId, ref.machineId, ref.sessionId, text, mode, targetTurn, refs,
            state = if (canDeliver(ref)) CommandState.SENDING else CommandState.QUEUED, createdAt = clock(),
        )
        val session = sessionState.value[ref]
        if (session == null || session.state == SessionState.ENDED) {
            commandState.update { it + cmd.copy(state = CommandState.FAILED, failure = Failure.Known(FailureCode.SESSION_ENDED), undeliverable = true) }
            return cmd
        }
        commandState.update { it + cmd }
        if (cmd.state == CommandState.SENDING) scope.launch { deliver(cmd.id, attachments) }
        return cmd
    }

    private fun canDeliver(ref: SessionRef): Boolean {
        val m = machineState.value.firstOrNull { it.id == ref.machineId } ?: return false
        val s = sessionState.value[ref] ?: return false
        return networkState.value == NetworkState.ONLINE && m.connection.isConnected && s.state != SessionState.UNAVAILABLE
    }

    private fun updateCommand(id: String, f: (OutgoingCommand) -> OutgoingCommand) =
        commandState.update { l -> l.map { if (it.id == id) f(it) else it } }

    private suspend fun deliver(id: String, attachments: List<String>) {
        // L'instruction attend la vérification de ses pièces jointes (F14-11).
        while (transferState.value.any { it.id in attachments && it.state == TransferState.IN_PROGRESS }) delay(200)
        delay(600)
        val cmd = commandState.value.firstOrNull { it.id == id } ?: return
        if (!canDeliver(cmd.ref)) {
            updateCommand(id) { it.copy(state = CommandState.UNKNOWN) }
            return
        }
        updateCommand(id) { it.copy(state = CommandState.RECEIVED_BY_MACHINE) }
        delay(700)
        val session = sessionState.value[cmd.ref] ?: return
        val running = session.state == SessionState.RUNNING || session.state == SessionState.AWAITING_APPROVAL
        if (running && cmd.mode == DeliveryMode.FOLLOW_UP) {
            // Mise à la suite : acceptée quand le tour en cours se termine. Une
            // session qui disparaît (machine oubliée) met fin à l'attente.
            val after = sessionState.first { m -> m[cmd.ref].let { it == null || it.state == SessionState.IDLE || it.state == SessionState.ENDED } }[cmd.ref]
            if (after == null) {
                updateCommand(id) { it.copy(state = CommandState.FAILED, failure = Failure.Known(FailureCode.UNKNOWN_SESSION)) }
                return
            }
            if (after.state == SessionState.ENDED) {
                updateCommand(id) { it.copy(state = CommandState.FAILED, failure = Failure.Known(FailureCode.SESSION_ENDED)) }
                return
            }
        }
        val turn = currentTurn(cmd.ref)
        if (running && cmd.mode == DeliveryMode.STEER && turn != null) {
            write(cmd.ref) { user(clock(), cmd.text, Origin.Device("Ce téléphone", true), turn, cmd.id, cmd.attachments) }
            updateCommand(id) { it.copy(state = CommandState.ACCEPTED_BY_AGENT) }
            return
        }
        val newTurn = "t-" + id.take(8)
        write(cmd.ref) {
            user(clock(), cmd.text, Origin.Device("Ce téléphone", true), newTurn, cmd.id, cmd.attachments)
            turnStart(clock(), newTurn)
            state(clock(), SessionState.RUNNING)
        }
        updateCommand(id) { it.copy(state = CommandState.ACCEPTED_BY_AGENT) }
        simulations[cmd.ref]?.cancel()
        simulations[cmd.ref] = scope.launch { reply(cmd.ref, newTurn, cmd.text) }
    }

    private fun currentTurn(ref: SessionRef): String? {
        var turn: String? = null
        for (e in journal(ref).value) {
            when (e) {
                is SessionEvent.TurnStarted -> turn = e.turnId
                is SessionEvent.TurnEnded -> if (turn == e.turnId) turn = null
                else -> Unit
            }
        }
        return turn
    }

    override fun commands(ref: SessionRef): Flow<List<OutgoingCommand>> =
        commandState.map { l -> l.filter { it.ref == ref } }.distinctUntilChanged()

    override val outbox: Flow<List<OutgoingCommand>> =
        commandState.map { l -> l.filter { it.state == CommandState.QUEUED } }.distinctUntilChanged()

    override suspend fun deleteCommand(commandId: String) {
        commandState.update { l -> l.filterNot { it.id == commandId && (it.state == CommandState.QUEUED || it.state == CommandState.FAILED) } }
    }

    override suspend fun retryCommand(commandId: String) {
        val old = commandState.value.firstOrNull { it.id == commandId } ?: return
        commandState.update { l -> l.filterNot { it.id == commandId } }
        sendInstruction(old.ref, UUID.randomUUID().toString(), old.text, old.mode, null, emptyList())
    }

    private suspend fun flushAll() {
        machineState.value.forEach { flush(it.id) }
    }

    // Transmet les instructions en file d'une machine, dans l'ordre (F13-09).
    private suspend fun flush(machineId: String) {
        val queued = commandState.value.filter { it.machineId == machineId && it.state == CommandState.QUEUED && !it.undeliverable }
        for (c in queued.sortedBy { it.createdAt }) {
            val s = sessionState.value[c.ref]
            if (s == null || s.state == SessionState.ENDED) {
                updateCommand(c.id) { it.copy(undeliverable = true, failure = Failure.Known(FailureCode.SESSION_ENDED)) }
                continue
            }
            if (!canDeliver(c.ref)) continue
            updateCommand(c.id) { it.copy(state = CommandState.SENDING) }
            deliver(c.id, emptyList())
        }
    }

    override suspend fun interrupt(ref: SessionRef, turnId: String): InterruptResult {
        if (!canDeliver(ref)) return InterruptResult.Refused(UNREACHABLE)
        if (currentTurn(ref) != turnId) return InterruptResult.Refused(Failure.Known(FailureCode.TURN_ENDED))
        interruptingState.update { it + (ref to turnId) }
        scope.launch {
            delay(800)
            simulations.remove(ref)?.cancel()
            val events = journal(ref).value
            val open = openMessages(events)
            val pending = pendingIn(events)
            write(ref) {
                open.forEach { agentEnd(clock(), it, MessageStatus.INTERRUPTED) }
                pending.forEach { p ->
                    resolve(clock(), p.id, ApprovalState.CANCELLED, Decider.Cancellation)
                    toolEnd(clock(), p.toolCallId, ToolStatus.REFUSED)
                }
                openTools(events).forEach { toolEnd(clock(), it, ToolStatus.FAILED, "interrompu") }
                turnEnd(clock(), turnId, TurnEndReason.INTERRUPTED)
                state(clock(), SessionState.IDLE)
            }
            interruptingState.update { it - ref }
        }
        return InterruptResult.Requested
    }

    override fun interrupting(ref: SessionRef): Flow<String?> = interruptingState.map { it[ref] }.distinctUntilChanged()

    private fun openMessages(events: List<SessionEvent>): List<String> {
        val open = linkedSetOf<String>()
        for (e in events) {
            when (e) {
                is SessionEvent.MessageStarted -> if (e.role == org.teskatl.app.model.MessageRole.AGENT) open += e.messageId
                is SessionEvent.MessageEnded -> open -= e.messageId
                else -> Unit
            }
        }
        return open.toList()
    }

    private fun openTools(events: List<SessionEvent>): List<String> {
        val open = linkedSetOf<String>()
        for (e in events) {
            when (e) {
                is SessionEvent.ToolCallStarted -> open += e.call.id
                is SessionEvent.ToolCallEnded -> open -= e.callId
                is SessionEvent.ApprovalRequested -> open -= e.request.toolCallId
                else -> Unit
            }
        }
        return open.toList()
    }

    override suspend fun replyApproval(machineId: String, approvalId: String, decision: ApprovalDecision): ApprovalReplyResult {
        val entry = journals.entries.firstOrNull { (ref, j) ->
            ref.machineId == machineId && j.value.any { it is SessionEvent.ApprovalRequested && it.request.id == approvalId }
        } ?: return ApprovalReplyResult.Failed(Failure.Known(FailureCode.UNKNOWN_APPROVAL))
        val ref = entry.key
        resolution(entry.value.value, approvalId)?.let { return ApprovalReplyResult.Rejected(it.first, it.second) }
        if (!canDeliver(ref)) return ApprovalReplyResult.Failed(UNREACHABLE)
        delay(400)
        resolution(journal(ref).value, approvalId)?.let { return ApprovalReplyResult.Rejected(it.first, it.second) }
        val request = pendingIn(journal(ref).value).first { it.id == approvalId }
        val state = if (decision == ApprovalDecision.ACCEPT) ApprovalState.ACCEPTED else ApprovalState.REFUSED
        write(ref) {
            resolve(clock(), approvalId, state, Decider.Device("Ce téléphone", thisDevice = true))
            state(clock(), SessionState.RUNNING)
        }
        val turn = currentTurn(ref) ?: "t"
        simulations[ref]?.cancel()
        simulations[ref] = scope.launch { afterDecision(ref, turn, request, state) }
        return ApprovalReplyResult.Applied(state)
    }

    override suspend fun answerQuestions(ref: SessionRef, id: String, answers: List<QuestionAnswer>?, note: String?): QuestionReplyResult {
        if (!canDeliver(ref)) return QuestionReplyResult.Failed(UNREACHABLE)
        val q = sessionState.value[ref]?.questions?.firstOrNull { it.id == id } ?: return QuestionReplyResult.Rejected
        delay(400)
        val outcome = if (answers == null) QuestionOutcome.DECLINED else QuestionOutcome.ANSWERED
        closeQuestion(ref, q.copy(resolution = QuestionResolution(outcome, answers.orEmpty(), note, Decider.Device("Ce téléphone", thisDevice = true))))
        return QuestionReplyResult.Applied
    }

    private fun closeQuestion(ref: SessionRef, q: Questionnaire) {
        write(ref) { questionClosed(clock(), q) }
        sessionState.update { m -> m[ref]?.let { s -> m + (ref to s.copy(questions = s.questions.filterNot { it.id == q.id })) } ?: m }
    }

    override suspend fun refreshSession(ref: SessionRef): Boolean = canDeliver(ref)

    private val recents = MutableStateFlow<List<ModelInfo>>(emptyList())

    override fun recentModels(machineId: String, agent: String): Flow<List<ModelInfo>> = recents

    override suspend fun models(ref: SessionRef, query: String, offset: Int): Result<ModelPage> {
        if (!canDeliver(ref)) return Result.failure(org.teskatl.app.data.core.CoreException(FailureCode.MACHINE_UNREACHABLE.wire, null))
        delay(300)
        val now = sessionState.value[ref]?.model
        val words = query.lowercase().split(' ').filter { it.isNotEmpty() }
        val found = Demo.MODELS.filter { m -> words.all { it in "${m.id} ${m.name} ${m.provider}".lowercase() } }.map { it.copy(current = it.id == now) }
            .sortedBy { if (it.current) 0 else if (it.favorite) 1 else 2 }
        return Result.success(ModelPage(found.drop(offset).take(100), found.size))
    }

    override suspend fun setModel(ref: SessionRef, model: ModelInfo): ChangeResult {
        if (!canDeliver(ref)) return ChangeResult.Refused(UNREACHABLE)
        delay(300)
        val m = Demo.MODELS.firstOrNull { it.id == model.id } ?: return ChangeResult.Refused(Failure.Known(FailureCode.UNKNOWN_MODEL))
        update(ref, m.id, if (m.reasoning) Reasoning("medium", Demo.LEVELS) else null, m.images)
        recents.update { l -> (listOf(m) + l.filterNot { it.id == m.id }).take(5) }
        return ChangeResult.Applied
    }

    override suspend fun setReasoning(ref: SessionRef, level: String): ChangeResult {
        if (!canDeliver(ref)) return ChangeResult.Refused(UNREACHABLE)
        val s = sessionState.value[ref] ?: return ChangeResult.Refused(Failure.Known(FailureCode.UNKNOWN_SESSION))
        val r = s.reasoning?.takeIf { level in it.levels } ?: return ChangeResult.Refused(Failure.Known(FailureCode.UNKNOWN_LEVEL))
        delay(300)
        update(ref, s.model, r.copy(level = level), s.can(Capability.IMAGES))
        return ChangeResult.Applied
    }

    override suspend fun renameSession(ref: SessionRef, title: String): ChangeResult {
        if (!canDeliver(ref)) return ChangeResult.Refused(UNREACHABLE)
        delay(300)
        sessionState.update { all -> all[ref]?.let { all + (ref to it.copy(title = title)) } ?: all }
        return ChangeResult.Applied
    }

    private fun update(ref: SessionRef, model: String?, reasoning: Reasoning?, images: Boolean) {
        write(ref) { modelChanged(clock(), model, reasoning?.level, Origin.Device("Ce téléphone", thisDevice = true)) }
        sessionState.update { all ->
            val s = all[ref] ?: return@update all
            all + (ref to s.copy(model = model, reasoning = reasoning, capabilities = if (images) s.capabilities + Capability.IMAGES else s.capabilities - Capability.IMAGES))
        }
    }

    private fun resolution(events: List<SessionEvent>, approvalId: String): Pair<ApprovalState, Decider?>? =
        events.filterIsInstance<SessionEvent.ApprovalResolved>().firstOrNull { it.approvalId == approvalId }?.let { it.state to it.decider }

    private suspend fun watchExpiry(ref: SessionRef, approvalId: String) {
        val request = pendingIn(journal(ref).value).firstOrNull { it.id == approvalId } ?: return
        val deadline = request.deadline ?: return
        val wait = Duration.between(clock(), deadline).toMillis()
        if (wait > 0) delay(wait)
        if (resolution(journal(ref).value, approvalId) != null) return
        val turn = currentTurn(ref) ?: return
        write(ref) {
            resolve(clock(), approvalId, ApprovalState.EXPIRED, Decider.Expiry)
            toolEnd(clock(), request.toolCallId, ToolStatus.REFUSED)
            agent(clock(), "La demande a expiré : je n'ai rien supprimé. Dites-moi si je dois la relancer.", turn)
            turnEnd(clock(), turn)
            state(clock(), SessionState.IDLE)
        }
    }

    // --- Simulation de l'agent ---------------------------------------------

    private suspend fun stream(ref: SessionRef, turn: String, text: String) {
        val id = writeId(ref) { agentStart(clock(), turn) }
        for (chunk in chunks(text)) {
            delay(chunkDelayMs)
            write(ref) { delta(clock(), id, chunk) }
        }
        write(ref) { agentEnd(clock(), id) }
    }

    private fun writeId(ref: SessionRef, block: JournalWriter.() -> String): String {
        var id = ""
        write(ref) { id = block() }
        return id
    }

    private suspend fun tool(ref: SessionRef, turn: String, name: String, main: String, output: String, ms: Long) {
        val id = writeId(ref) { toolStart(clock(), turn, name, main, listOf("command" to main)) }
        delay(ms)
        write(ref) { toolEnd(clock(), id, ToolStatus.SUCCEEDED, output, totalLines = output.lines().size, exitCode = 0) }
    }

    private fun endTurn(ref: SessionRef, turn: String) = write(ref) {
        turnEnd(clock(), turn)
        state(clock(), SessionState.IDLE)
    }

    private suspend fun continueConsole(ref: SessionRef) {
        delay(3000)
        write(ref) { toolEnd(clock(), "call_edit", ToolStatus.SUCCEEDED, "3 tests ajoutés", totalLines = 1) }
        stream(ref, "t2", CONSOLE_REPLY)
        tool(ref, "t2", "bash", "npm test -- pairing", "PASS src/pairing/parse.test.ts\n  ✓ 6 tests", 2500)
        stream(ref, "t2", "Les six tests passent. La validation refuse désormais les codes mal formés avant tout appel réseau.")
        endTurn(ref, "t2")
    }

    private suspend fun afterDecision(ref: SessionRef, turn: String, request: ApprovalRequest, state: ApprovalState) {
        if (state == ApprovalState.ACCEPTED) {
            delay(1500)
            write(ref) { toolEnd(clock(), request.toolCallId, ToolStatus.SUCCEEDED, "build/atlas-1.8.0.tar.gz", totalLines = 1, exitCode = 0) }
            stream(ref, turn, RELEASE_REPLY)
        } else {
            write(ref) { toolEnd(clock(), request.toolCallId, ToolStatus.REFUSED) }
            stream(ref, turn, "Entendu, je ne touche pas au répertoire de build. Je reconstruis dans un répertoire temporaire à la place ?")
        }
        endTurn(ref, turn)
    }

    private suspend fun reply(ref: SessionRef, turn: String, instruction: String) {
        delay(600)
        val short = instruction.lines().first().take(60)
        stream(ref, turn, "Bien reçu : « $short ». Je commence par regarder le code concerné.")
        tool(ref, turn, "bash", "git status --short", " M README.md\n M src/main.go", 1200)
        stream(ref, turn, GENERIC_REPLY)
        endTurn(ref, turn)
    }

    private fun chunks(text: String): List<String> = Regex("\\S+\\s*|\\s+").findAll(text).map { it.value }.toList()

    // --- Brouillons -------------------------------------------------------

    override fun draft(ref: SessionRef): Flow<String> = draftState.map { it[ref] ?: "" }.distinctUntilChanged()

    private val questionDrafts = MutableStateFlow<Map<Pair<SessionRef, String>, QuestionDraft>>(emptyMap())

    override fun questionDraft(ref: SessionRef, id: String): Flow<QuestionDraft> = questionDrafts.map { it[ref to id] ?: QuestionDraft() }.distinctUntilChanged()

    override suspend fun saveQuestionDraft(ref: SessionRef, id: String, draft: QuestionDraft?) =
        questionDrafts.update { if (draft == null) it - (ref to id) else it + ((ref to id) to draft) }

    override suspend fun saveDraft(ref: SessionRef, text: String) {
        draftState.update { it + (ref to text) }
    }

    // --- Fichiers ---------------------------------------------------------

    override suspend fun attach(ref: SessionRef, source: AttachmentSource): Transfer {
        val t = Transfer(
            "up-" + UUID.randomUUID().toString().take(8), TransferDirection.TO_AGENT, ref.machineId, ref.sessionId,
            source.name, source.size, source.mimeType, state = TransferState.IN_PROGRESS, createdAt = clock(),
        )
        val refused = when {
            source.size > MAX_UPLOAD -> Failure.Known(FailureCode.FILE_TOO_LARGE)
            sessionState.value[ref]?.state == SessionState.ENDED -> Failure.Known(FailureCode.SESSION_ENDED)
            else -> null
        }
        val created = if (refused != null) t.copy(state = TransferState.FAILED, failure = refused) else t
        // La copie privée appartient désormais au dépôt : enregistrée avant
        // la publication du transfert, qu'un retrait concurrent la trouve.
        if (refused == null) copies[created.id] = File(source.path) else deleteSourceCopy(File(source.path))
        transferState.update { it + created }
        if (refused == null) scope.launch { uploadProgress(created.id) }
        return created
    }

    private fun updateTransfer(id: String, f: (Transfer) -> Transfer) =
        transferState.update { l -> l.map { if (it.id == id) f(it) else it } }

    private suspend fun uploadProgress(id: String) {
        var p = 0f
        while (p < 1f) {
            delay(250)
            p = (p + 0.1f).coerceAtMost(1f)
            val now = p
            updateTransfer(id) { if (it.state == TransferState.IN_PROGRESS) it.copy(progress = now) else it }
            if (transferState.value.none { it.id == id && it.state == TransferState.IN_PROGRESS }) {
                // Retiré ou interrompu entre-temps : la copie n'a plus d'usage.
                dropCopy(id)
                return
            }
        }
        updateTransfer(id) { it.copy(state = TransferState.VERIFIED, digest = "b3:" + id.takeLast(4)) }
        dropCopy(id)
    }

    // Supprime la copie privée d'une pièce jointe, et son répertoire.
    private fun dropCopy(id: String) {
        copies.remove(id)?.let(::deleteSourceCopy)
    }

    private fun deleteSourceCopy(f: File) {
        filesDir?.let { deleteCopy(f, outgoingDir(it)) }
    }

    private suspend fun downloadProgress(id: String) {
        while (true) {
            delay(400)
            val t = transferState.value.firstOrNull { it.id == id } ?: return
            if (t.state != TransferState.IN_PROGRESS) return
            val p = (t.progress + 0.04f).coerceAtMost(1f)
            updateTransfer(id) { if (p >= 1f) it.copy(progress = 1f, state = TransferState.VERIFIED, digest = "b3:9f1a") else it.copy(progress = p) }
            if (p >= 1f) return
        }
    }

    override suspend fun removeAttachment(transferId: String) {
        dropCopy(transferId)
        transferState.update { l -> l.filterNot { it.id == transferId && it.direction == TransferDirection.TO_AGENT } }
    }

    override fun releaseAttachments(transferIds: List<String>) {
        if (transferIds.isNotEmpty()) scope.launch { transferIds.forEach { removeAttachment(it) } }
    }

    override suspend fun resumeTransfer(transferId: String) {
        val t = transferState.value.firstOrNull { it.id == transferId } ?: return
        if (t.state != TransferState.FAILED) return
        if (t.direction == TransferDirection.TO_DEVICE) download(transferId)
    }

    override fun transfers(ref: SessionRef): Flow<List<Transfer>> =
        transferState.map { l -> l.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId } }.distinctUntilChanged()

    override suspend fun download(transferId: String) {
        updateTransfer(transferId) { it.copy(state = TransferState.IN_PROGRESS, awaitingUser = false, progress = 0f, removed = false) }
        scope.launch { downloadProgress(transferId) }
    }

    override suspend fun cancelTransfer(transferId: String) {
        updateTransfer(transferId) { it.copy(state = TransferState.PROPOSED, awaitingUser = true, progress = 0f) }
    }

    override suspend fun deleteReceivedFile(transferId: String) {
        val t = transferState.value.firstOrNull { it.id == transferId } ?: return
        receivedPath(t)?.delete()
        // Comme le cœur : un fichier vérifié reste connu, effacé du
        // téléphone et récupérable de nouveau.
        if (t.state == TransferState.VERIFIED) {
            updateTransfer(transferId) { it.copy(state = TransferState.PROPOSED, removed = true, awaitingUser = false, progress = 0f) }
        } else {
            transferState.update { l -> l.filterNot { it.id == transferId } }
        }
    }

    // Répertoire des fichiers reçus d'une machine : un par machine, pour
    // que l'oubli d'une machine retire ses fichiers et eux seuls.
    private fun receivedDir(machineId: String): File? = filesDir?.let { receivedFile(File(it, "received"), machineId) }

    private fun receivedPath(t: Transfer): File? = receivedDir(t.machineId)?.let { receivedFile(it, t.name) }

    override suspend fun localFile(transferId: String): File? {
        val t = transferState.value.firstOrNull { it.id == transferId } ?: return null
        if (t.state != TransferState.VERIFIED) return null
        receivedDir(t.machineId)?.mkdirs() ?: return null
        val f = receivedPath(t) ?: return null
        if (!f.exists()) {
            when {
                t.name.endsWith(".md") -> f.writeText(Demo.REPORT)
                t.name.endsWith(".csv") -> f.writeText("id,client,montant\n1,Atelier Nord,120.00\n2,Café du port,48.50\n")
                t.name.endsWith(".png") -> f.writeBytes(PNG_1PX)
                else -> f.writeText(t.name)
            }
        }
        return f
    }

    // --- Réglages ---------------------------------------------------------

    override val settings: Flow<Settings> = settingsState

    private fun malformedRelay(address: String) = RelayAddress(address, site = false, failure = Failure.Known(FailureCode.RELAY_BAD_ADDRESS))

    // Un site de démonstration répond toujours comme un relais.
    override suspend fun resolveRelay(address: String): RelayAddress {
        val a = address.trim().trimEnd('/')
        if (a.startsWith("/")) return RelayAddress(a, site = false, relays = listOf(a), rendezvous = listOf(a))
        // Comme le cœur : https implicite, port et chemin permis, un mot seul
        // refusé. Le http de la boucle locale n'est pas imité.
        val m = Regex("(https://)?(\\[[0-9a-f:]+]|[^\\s/?#@:]+)(?::(\\d{1,5}))?(/[^\\s?#]*)?", RegexOption.IGNORE_CASE).matchEntire(a)
        val (scheme, name, port, path) = m?.destructured ?: return malformedRelay(address)
        val word = scheme.isEmpty() && port.isEmpty() && '.' !in name && !name.equals("localhost", ignoreCase = true)
        if (word || port.isNotEmpty() && port.toInt() !in 1..65535) return malformedRelay(address)
        val host = name.lowercase()
        val at = if (port.isEmpty() || port == "443") "" else ":$port"
        delay(600)
        val found = listOf("/dns4/$host/udp/4002/quic-v1", "/dns4/$host/tcp/4002")
        return RelayAddress("https://$host$at$path", site = true, relays = found, rendezvous = found, fetchedAt = Instant.now(), checkedAt = Instant.now())
    }

    override suspend fun relays(): List<RelayAddress> = emptyList()

    override suspend fun updateSettings(transform: (Settings) -> Settings) = settingsState.update(transform)

    override val storage: Flow<StorageUsage> = storageState

    override suspend fun purgeLocalData() {
        storageState.value = StorageUsage(0, 0)
        draftState.value = emptyMap()
        // Historique en cache : celui des machines connectées est aussitôt
        // resynchronisé depuis la machine ; les autres le perdent.
        val connected = machineState.value.filter { it.connection.isConnected }.map { it.id }.toSet()
        journals.filterKeys { it.machineId !in connected }.values.forEach { it.value = emptyList() }
        // Copies sortantes : toutes, y compris celles d'un partage pas encore
        // envoyé ; les envois en cours qu'elles portaient sont retirés.
        copies.keys.toList().forEach(::dropCopy)
        transferState.update { l -> l.filterNot { it.direction == TransferDirection.TO_AGENT && it.state == TransferState.IN_PROGRESS } }
        filesDir?.let { outgoingDir(it).deleteRecursively() }
        transferState.update { l -> l.filterNot { it.direction == TransferDirection.TO_DEVICE && it.state == TransferState.VERIFIED } }
        filesDir?.let { File(it, "received").deleteRecursively() }
    }

    private val visible = MutableStateFlow<SessionRef?>(null)
    override val visibleSession: StateFlow<SessionRef?> = visible

    override fun setVisibleSession(ref: SessionRef?) {
        visible.value = ref
    }

    companion object {
        const val PAIRING_CODE = "482-cactus-violon-sable"
        const val MAX_ATTEMPTS = 3
        const val MAX_UPLOAD = 25L * 1000 * 1000
        private val UNREACHABLE = Failure.Known(FailureCode.MACHINE_UNREACHABLE)

        private val CONSOLE_REPLY = """
            La fonction est en place. J'ajoute maintenant les tests du module :

            - un code valide, en minuscules ;
            - un code avec des **majuscules**, ramené en minuscules ;
            - un code avec un mot manquant, refusé ;
            - un code dont le préfixe n'a pas trois chiffres, refusé.

            Je lance la suite du module pour vérifier.
        """.trimIndent()

        private val RELEASE_REPLY = """
            Le répertoire de build est nettoyé et la version **1.8.0** est construite.

            ```text
            build/atlas-1.8.0.tar.gz   12,4 Mo
            ```

            Il reste à pousser l'étiquette `v1.8.0` : voulez-vous que je le fasse ?
        """.trimIndent()

        private val GENERIC_REPLY = """
            J'ai regardé l'état du dépôt. Deux fichiers sont modifiés :

            1. `README.md`, la section d'installation ;
            2. `src/main.go`, la lecture des options.

            Je propose de **regrouper** ces changements dans un seul commit, puis de lancer les tests.
        """.trimIndent()

        private val PNG_1PX = byteArrayOf(
            -119, 80, 78, 71, 13, 10, 26, 10, 0, 0, 0, 13, 73, 72, 68, 82, 0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0, 31, 21, -60,
            -119, 0, 0, 0, 13, 73, 68, 65, 84, 120, -38, 99, -8, -1, -97, -95, 30, 0, 7, -126, 2, 127, 61, -56, 72, -17, 0, 0,
            0, 0, 73, 69, 78, 68, -82, 66, 96, -126,
        )
    }
}
