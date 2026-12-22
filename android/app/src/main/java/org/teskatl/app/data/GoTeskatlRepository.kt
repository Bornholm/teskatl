package org.teskatl.app.data

import android.util.Log
import java.io.File
import java.time.Instant
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CopyOnWriteArraySet
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.SendChannel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer
import org.teskatl.app.data.core.CoreApi
import org.teskatl.app.data.core.CoreException
import org.teskatl.app.data.core.CoreListener
import org.teskatl.app.data.core.WireCommand
import org.teskatl.app.data.core.WireApprovalResult
import org.teskatl.app.data.core.WireHistoryPage
import org.teskatl.app.data.core.WireInterruptResult
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.data.core.WireMachine
import org.teskatl.app.data.core.WirePairResult
import org.teskatl.app.data.core.WirePendingApproval
import org.teskatl.app.data.core.WireRecord
import org.teskatl.app.data.core.WireSession
import org.teskatl.app.data.core.WireStatus
import org.teskatl.app.data.core.WireStorage
import org.teskatl.app.data.core.coreError
import org.teskatl.app.data.core.pairingStepOf
import org.teskatl.app.data.core.pending
import org.teskatl.app.data.core.toCommand
import org.teskatl.app.data.core.toEvent
import org.teskatl.app.data.core.toFailure
import org.teskatl.app.data.core.toMachine
import org.teskatl.app.data.core.toProgress
import org.teskatl.app.data.core.toReply
import org.teskatl.app.data.core.toRequest
import org.teskatl.app.data.core.toResult
import org.teskatl.app.data.core.toSession
import org.teskatl.app.data.core.toUsage
import org.teskatl.app.data.core.wire
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.Features
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Settings
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState

private const val TAG = "Teskatl"
private const val PAGE = 500L

/**
 * Dépôt branché sur le cœur Go (façade gomobile, mobile/SCHEMA.md).
 *
 * Le cœur est ouvert par [start], hors du fil principal, avec ce dépôt pour
 * récepteur des rappels. Les rappels arrivent sur un fil Go : ils ne font
 * que décoder le JSON et mettre à jour des états ([MutableStateFlow]) ou
 * déposer dans des canaux sans limite, sans jamais bloquer ni lever.
 *
 * Ce que la façade ne prend pas encore en charge (fichiers, révocation
 * demandée par le téléphone) rend un échec [FailureCode.NOT_SUPPORTED], et
 * [features] le signale à l'interface.
 *
 * Les données propres à l'application (réglages, brouillons, notifications
 * par machine) sont dans [store].
 */
@OptIn(ExperimentalCoroutinesApi::class)
class GoTeskatlRepository(
    private val scope: CoroutineScope,
    private val store: AppStore,
    private val appVersion: String,
    private val defaultDeviceName: String,
    private val networkSource: Flow<NetworkState>,
    private val foreground: Flow<Boolean>,
    private val filesDir: File? = null,
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val clock: () -> Instant = Instant::now,
    private val open: (deviceName: String, listener: CoreListener) -> CoreApi,
) : TeskatlRepository, CoreListener {

    private val core = CompletableDeferred<CoreApi?>()
    @Volatile private var deviceId = ""

    // État tenu à jour par les rappels.
    private val machineWire = MutableStateFlow<List<WireMachine>?>(null)
    private val sessionWire = MutableStateFlow<Map<String, List<WireSession>>>(emptyMap())
    private val commandWire = MutableStateFlow<Map<String, WireCommand>>(emptyMap())
    private val interruptingState = MutableStateFlow<Map<SessionRef, String>>(emptyMap())
    private val pendingWire = MutableStateFlow<List<WirePendingApproval>>(emptyList())
    private val networkState = MutableStateFlow(NetworkState.ONLINE)
    private val storageTick = MutableStateFlow(0)

    // Instructions refusées par le téléphone avant d'entrer dans la file du
    // cœur (erreur de la façade) : gardées pour que leur texte reste
    // récupérable.
    private val localFailed = MutableStateFlow<List<OutgoingCommand>>(emptyList())

    // Pièces jointes refusées : la façade ne prend pas les fichiers en charge.
    private val refusedTransfers = MutableStateFlow<List<Transfer>>(emptyList())

    // Première fois qu'une demande d'approbation a été vue, faute de date
    // dans la liste des sessions.
    private val approvalSeen: MutableMap<String, Instant> = ConcurrentHashMap()

    // Collecteurs d'événements en direct, par session.
    private val subscribers: MutableMap<SessionRef, MutableSet<SendChannel<WireRecord>>> = ConcurrentHashMap()

    // Suivis ouverts auprès du cœur, comptés par collecteur.
    private val follows = HashMap<SessionRef, Int>()
    private val followLock = Mutex()

    // Sessions et commandes déjà relues auprès du cœur.
    private val sessionsLoaded: MutableSet<String> = ConcurrentHashMap.newKeySet()
    private val commandsLoaded: MutableSet<SessionRef> = ConcurrentHashMap.newKeySet()

    @Volatile private var pairingSteps: ((PairingStep) -> Unit)? = null

    override val features = Features(files = false, revocation = false)

    // Ouvre le cœur, relit son état, puis lui transmet le réseau et le
    // premier plan.
    fun start() {
        scope.launch(io) {
            val name = runCatching { store.settings.first().deviceName }.getOrDefault("").ifBlank { defaultDeviceName }
            val c = try {
                open(name, this@GoTeskatlRepository)
            } catch (e: Throwable) {
                warn("ouverture du cœur impossible", e)
                null
            }
            core.complete(c)
            if (c == null) {
                machineWire.value = emptyList()
                return@launch
            }
            deviceId = runCatching { c.deviceID() }.getOrDefault("")
            reload(c)
        }
        scope.launch {
            networkSource.collect { n ->
                networkState.value = n
                call { it.setNetworkAvailable(n == NetworkState.ONLINE) }
            }
        }
        scope.launch { foreground.collect { fg -> call { it.setForeground(fg) } } }
    }

    private fun reload(c: CoreApi) {
        runCatching { machineWire.value = decode(c.machines(), ListSerializer(WireMachine.serializer())) }
            .onFailure { warn("machines", it); machineWire.value = emptyList() }
        runCatching { decode(c.outbox(), ListSerializer(WireCommand.serializer())).forEach(::putCommand) }
            .onFailure { warn("file d'envoi", it) }
        refreshApprovals(c)
    }

    private fun refreshApprovals(c: CoreApi) {
        runCatching { pendingWire.value = decode(c.pendingApprovals(), ListSerializer(WirePendingApproval.serializer())) }
            .onFailure { warn("approbations", it) }
    }

    // Appelle le cœur hors du fil principal. Une erreur de la façade est
    // rendue en échec, jamais levée.
    private suspend fun <T> call(block: (CoreApi) -> T): Result<T> = withContext(io) {
        val c = core.await() ?: return@withContext Result.failure(CoreException(FailureCode.CLOSED.wire, "cœur indisponible"))
        try {
            Result.success(block(c))
        } catch (e: Exception) {
            Result.failure(coreError(e))
        }
    }

    private fun <T> decode(json: String, s: KSerializer<T>): T = WireJson.decodeFromString(s, json)

    private fun failureOf(e: Throwable): Failure = (e as? CoreException ?: coreError(e)).toFailure()

    private fun warn(what: String, e: Throwable?) {
        runCatching { Log.w(TAG, what, e) }
    }

    // --- Rappels du cœur (fil Go) ----------------------------------------------

    private inline fun safely(what: String, block: () -> Unit) {
        try {
            block()
        } catch (e: Throwable) {
            warn("rappel $what", e)
        }
    }

    override fun onMachines(machinesJson: String) = safely("machines") {
        machineWire.value = decode(machinesJson, ListSerializer(WireMachine.serializer()))
    }

    override fun onLinkState(machineId: String, state: String, detail: String) = safely("lien") {
        machineWire.update { l -> l?.map { if (it.id == machineId) it.copy(link = it.link.copy(state = state, detail = detail)) else it } }
    }

    override fun onSessions(machineId: String, sessionsJson: String) = safely("sessions") {
        val list = decode(sessionsJson, ListSerializer(WireSession.serializer()))
        sessionWire.update { it + (machineId to list) }
        // La liste des demandes en attente se lit dans les sessions.
        scope.launch(io) { core.await()?.let(::refreshApprovals) }
    }

    override fun onEvent(machineId: String, sessionId: String, eventJson: String) = safely("événement") {
        val rec = decode(eventJson, WireRecord.serializer())
        subscribers[SessionRef(machineId, sessionId)]?.forEach { it.trySend(rec) }
    }

    override fun onFollowEnded(machineId: String, sessionId: String, failureJson: String) = safely("fin de suivi") {
        warn("suivi arrêté $machineId/$sessionId : $failureJson", null)
    }

    override fun onCommand(commandJson: String) = safely("commande") {
        val c = decode(commandJson, WireCommand.serializer())
        if (c.deleted) commandWire.update { it - c.id } else putCommand(c)
    }

    override fun onInterrupting(machineId: String, sessionId: String, turnId: String) = safely("interruption") {
        val ref = SessionRef(machineId, sessionId)
        interruptingState.update { if (turnId.isEmpty()) it - ref else it + (ref to turnId) }
    }

    override fun onPairingStep(step: String) = safely("appairage") {
        pairingStepOf(step)?.let { pairingSteps?.invoke(it) }
    }

    private fun putCommand(c: WireCommand) = commandWire.update { it + (c.id to c) }

    // Identifiants des réponses d'approbation et des interruptions de ce
    // téléphone : la machine les rend dans le décideur d'une demande.
    private val ownDecisions: MutableSet<String> = ConcurrentHashMap.newKeySet()

    private fun mine(commandId: String) =
        commandId in ownDecisions || commandWire.value.containsKey(commandId) || localFailed.value.any { it.id == commandId }

    // --- Machines ----------------------------------------------------------------

    override val machines: Flow<List<Machine>> =
        combine(machineWire.filterNotNull(), store.mutedMachines) { list, muted -> list.map { it.toMachine(it.id !in muted) } }
            .distinctUntilChanged()

    override val network: Flow<NetworkState> = networkState

    override fun machine(machineId: String): Flow<Machine?> = machines.map { l -> l.firstOrNull { it.id == machineId } }.distinctUntilChanged()

    override suspend fun reconnect(machineId: String) {
        call { it.reconnect(machineId) }.onFailure { warn("reconnexion", it) }
    }

    override suspend fun renameMachine(machineId: String, name: String) {
        val clean = name.trim()
        if (clean.isEmpty()) return
        call { it.renameMachine(machineId, clean) }.onFailure { warn("renommage", it) }
    }

    override suspend fun forgetMachine(machineId: String, requestRevocation: Boolean): RevocationResult {
        val result = if (requestRevocation) requestRevocation(machineId) else RevocationResult.NotRequested
        call { it.forgetMachine(machineId) }.onFailure { warn("oubli", it) }
        sessionWire.update { it - machineId }
        sessionsLoaded.remove(machineId)
        commandWire.update { m -> m.filterValues { it.machineId != machineId } }
        commandsLoaded.removeAll { it.machineId == machineId }
        localFailed.update { l -> l.filterNot { it.machineId == machineId } }
        interruptingState.update { m -> m.filterKeys { it.machineId != machineId } }
        pendingWire.update { l -> l.filterNot { it.machineId == machineId } }
        refusedTransfers.update { l -> l.filterNot { it.machineId == machineId } }
        machineWire.update { l -> l?.filterNot { it.id == machineId } }
        store.forgetMachine(machineId)
        withContext(io) { filesDir?.let { receivedFile(File(it, "received"), machineId)?.deleteRecursively() } }
        return result
    }

    override suspend fun requestRevocation(machineId: String): RevocationResult =
        call { it.requestRevocation(machineId) }.fold({ RevocationResult.Confirmed }, { RevocationResult.NotConfirmed(failureOf(it)) })

    override suspend fun setMachineNotifications(machineId: String, enabled: Boolean) = store.setMachineNotifications(machineId, enabled)

    // --- Appairage -----------------------------------------------------------------

    override fun pair(input: PairingInput): Flow<PairingProgress> = channelFlow {
        val text = when (input) {
            is PairingInput.Code -> input.code.trim()
            is PairingInput.QrPayload -> input.payload.trim()
        }
        val done = LinkedHashSet<PairingStep>()
        var current = PairingStep.CODE_READ
        send(PairingProgress.InProgress(emptySet(), current))
        pairingSteps = { step ->
            synchronized(done) {
                if (step != current) {
                    PairingStep.entries.filter { it.ordinal < step.ordinal }.forEach { done += it }
                    current = step
                }
                trySend(PairingProgress.InProgress(done.toSet(), current))
            }
        }
        val result = try {
            call { it.pair(text) }
        } finally {
            pairingSteps = null
        }
        send(result.fold({ decode(it, WirePairResult.serializer()).toProgress() }, { PairingProgress.Failed(failureOf(it)) }))
    }

    override suspend fun cancelPairing() {
        call { it.cancelPairing() }
    }

    override suspend fun finishPairing(machineId: String, localName: String) = renameMachine(machineId, localName)

    // --- Sessions ----------------------------------------------------------------------

    // Relit une fois la liste gardée d'une machine, puis demande une relève.
    private fun ensureSessions(machineId: String) {
        if (!sessionsLoaded.add(machineId)) return
        scope.launch {
            call { decode(it.sessions(machineId), ListSerializer(WireSession.serializer())) }
                .onSuccess { list -> sessionWire.update { m -> if (m.containsKey(machineId)) m else m + (machineId to list) } }
                .onFailure { warn("sessions", it) }
            call { it.refreshSessions(machineId) }
        }
    }

    override fun sessions(machineId: String): Flow<List<Session>> =
        sessionWire.map { m -> m[machineId].orEmpty().map { it.toSession(machineId) } }
            .distinctUntilChanged()
            .onStart { ensureSessions(machineId) }

    override fun session(ref: SessionRef): Flow<Session?> =
        sessionWire.map { m -> m[ref.machineId]?.firstOrNull { it.id == ref.sessionId }?.toSession(ref.machineId) }
            .distinctUntilChanged()
            .onStart { ensureSessions(ref.machineId) }

    private fun cwdOf(ref: SessionRef) = sessionWire.value[ref.machineId]?.firstOrNull { it.id == ref.sessionId }?.cwd

    // Historique local par pages, puis suivi en direct : un événement n'est
    // émis qu'une fois, dans l'ordre (règle de SCHEMA.md : ne garder du
    // direct que les numéros supérieurs au dernier émis).
    override fun events(ref: SessionRef, afterSeq: Long): Flow<SessionEvent> = channelFlow {
        val live = Channel<WireRecord>(Channel.UNLIMITED)
        subscribers.computeIfAbsent(ref) { CopyOnWriteArraySet() }.add(live)
        try {
            loadCommands(ref)
            val emitted = ArrayList<WireRecord>()
            var last = readHistory(ref, afterSeq) { emitted += it }
            emitted.forEach { send(it.toEvent(::mine, cwdOf(ref))) }
            follow(ref)
            emitted.clear()
            last = readHistory(ref, last) { emitted += it }
            emitted.forEach { send(it.toEvent(::mine, cwdOf(ref))) }
            for (rec in live) {
                if (rec.seq <= last) continue
                last = rec.seq
                send(rec.toEvent(::mine, cwdOf(ref)))
            }
        } finally {
            subscribers[ref]?.remove(live)
            live.close()
            withContext(NonCancellable) { unfollow(ref) }
        }
    }

    // Lit l'historique local après [after] ; rend le dernier numéro lu.
    private suspend fun readHistory(ref: SessionRef, after: Long, sink: (WireRecord) -> Unit): Long {
        var last = after
        while (true) {
            val page = call { decode(it.history(ref.machineId, ref.sessionId, last, PAGE), WireHistoryPage.serializer()) }
                .getOrElse { warn("historique", it); return last }
            page.events.forEach { if (it.seq > last) { sink(it); last = it.seq } }
            if (!page.more || page.events.isEmpty()) return last
        }
    }

    private suspend fun follow(ref: SessionRef) {
        val first = followLock.withLock { (follows[ref] ?: 0).also { follows[ref] = it + 1 } == 0 }
        if (first) call { it.follow(ref.machineId, ref.sessionId) }.onFailure { warn("suivi", it) }
    }

    private suspend fun unfollow(ref: SessionRef) {
        val last = followLock.withLock {
            val n = (follows[ref] ?: return).minus(1)
            if (n <= 0) follows.remove(ref) else follows[ref] = n
            n <= 0
        }
        if (last) call { it.unfollow(ref.machineId, ref.sessionId) }
    }

    override val pendingApprovals: Flow<List<ApprovalRequest>> = pendingWire.map { list ->
        list.map { p ->
            val at = approvalSeen.computeIfAbsent(p.approval.id) { clock() }
            p.approval.toRequest(p.machineId, p.sessionId, at, p.cwd, ::mine)
        }
    }.distinctUntilChanged()

    // --- Commandes -------------------------------------------------------------------------

    private suspend fun loadCommands(ref: SessionRef) {
        if (!commandsLoaded.add(ref)) return
        call { decode(it.commands(ref.machineId, ref.sessionId), ListSerializer(WireCommand.serializer())) }
            .onSuccess { l -> l.forEach(::putCommand) }
            .onFailure { commandsLoaded.remove(ref); warn("commandes", it) }
    }

    override suspend fun sendInstruction(
        ref: SessionRef,
        commandId: String,
        text: String,
        mode: DeliveryMode,
        targetTurn: String?,
        attachments: List<String>,
    ): OutgoingCommand {
        localFailed.value.firstOrNull { it.id == commandId }?.let { return it }
        return call { decode(it.sendInstruction(ref.machineId, ref.sessionId, commandId, text, mode.wire(), targetTurn.orEmpty()), WireCommand.serializer()) }
            .fold(
                { w -> putCommand(w); w.toCommand() },
                { e ->
                    val failed = OutgoingCommand(
                        commandId, ref.machineId, ref.sessionId, text, mode, targetTurn,
                        state = CommandState.FAILED, createdAt = clock(), failure = failureOf(e),
                    )
                    localFailed.update { it + failed }
                    failed
                },
            )
    }

    override fun commands(ref: SessionRef): Flow<List<OutgoingCommand>> =
        combine(commandWire, localFailed) { wire, local ->
            wire.values.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId }.sortedBy { it.order }.map { it.toCommand() } +
                local.filter { it.ref == ref }
        }.distinctUntilChanged().onStart { scope.launch { loadCommands(ref) } }

    override val outbox: Flow<List<OutgoingCommand>> =
        commandWire.map { m -> m.values.filter { it.pending() }.sortedBy { it.order }.map { it.toCommand() } }.distinctUntilChanged()

    override suspend fun deleteCommand(commandId: String) {
        if (localFailed.value.any { it.id == commandId }) {
            localFailed.update { l -> l.filterNot { it.id == commandId } }
            return
        }
        call { it.deleteCommand(commandId) }.onFailure { warn("suppression de commande", it) }
    }

    override suspend fun retryCommand(commandId: String) {
        localFailed.value.firstOrNull { it.id == commandId }?.let { c ->
            localFailed.update { l -> l.filterNot { it.id == commandId } }
            sendInstruction(c.ref, UUID.randomUUID().toString(), c.text, c.mode, c.targetTurn, emptyList())
            return
        }
        call { decode(it.retryCommand(commandId, ""), WireCommand.serializer()) }
            .onSuccess(::putCommand)
            .onFailure { warn("nouvel essai", it) }
    }

    override suspend fun interrupt(ref: SessionRef, turnId: String): InterruptResult =
        call { decode(it.interrupt(ref.machineId, ref.sessionId, turnId, newDecision()), WireInterruptResult.serializer()) }
            .fold({ it.toResult() }, { InterruptResult.Refused(failureOf(it)) })

    override fun interrupting(ref: SessionRef): Flow<String?> =
        interruptingState.map { it[ref] }.distinctUntilChanged().onStart {
            scope.launch {
                call { it.interrupting(ref.machineId, ref.sessionId) }.onSuccess { turn ->
                    if (turn.isNotEmpty()) interruptingState.update { m -> if (m.containsKey(ref)) m else m + (ref to turn) }
                }
            }
        }

    override suspend fun replyApproval(machineId: String, approvalId: String, decision: ApprovalDecision): ApprovalReplyResult {
        val session = pendingWire.value.firstOrNull { it.machineId == machineId && it.approval.id == approvalId }?.sessionId.orEmpty()
        val wire = if (decision == ApprovalDecision.ACCEPT) "accept" else "deny"
        val decided = if (decision == ApprovalDecision.ACCEPT) ApprovalState.ACCEPTED else ApprovalState.REFUSED
        val id = newDecision()
        val r = call { decode(it.replyApproval(machineId, session, approvalId, wire, id), WireApprovalResult.serializer()) }
            .fold({ it.toReply(decided, ::mine) }, { ApprovalReplyResult.Failed(failureOf(it)) })
        // La demande quitte la liste dès la relève suivante.
        if (r !is ApprovalReplyResult.Failed) scope.launch { call { it.refreshSessions(machineId) } }
        return r
    }

    private fun newDecision() = UUID.randomUUID().toString().also { ownDecisions += it }

    // --- Brouillons ------------------------------------------------------------------------

    override fun draft(ref: SessionRef): Flow<String> = store.draft(ref)

    override suspend fun saveDraft(ref: SessionRef, text: String) = store.saveDraft(ref, text)

    // --- Fichiers : pas encore pris en charge par la façade -----------------------

    private val notSupported = Failure.Known(FailureCode.NOT_SUPPORTED)

    override suspend fun attach(ref: SessionRef, source: AttachmentSource): Transfer {
        // Le dépôt devient responsable de la copie : elle ne servira pas.
        withContext(io) { filesDir?.let { deleteCopy(File(source.path), outgoingDir(it)) } }
        val t = Transfer(
            "up-" + UUID.randomUUID().toString().take(8), TransferDirection.TO_AGENT, ref.machineId, ref.sessionId,
            source.name, source.size, source.mimeType, state = TransferState.FAILED, failure = notSupported, createdAt = clock(),
        )
        refusedTransfers.update { it + t }
        return t
    }

    override suspend fun removeAttachment(transferId: String) {
        refusedTransfers.update { l -> l.filterNot { it.id == transferId } }
    }

    override fun transfers(ref: SessionRef): Flow<List<Transfer>> =
        refusedTransfers.map { l -> l.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId } }.distinctUntilChanged()

    override suspend fun download(transferId: String) = Unit

    override suspend fun cancelTransfer(transferId: String) = Unit

    override suspend fun deleteReceivedFile(transferId: String) = Unit

    override suspend fun localFile(transferId: String): File? = null

    // --- Réglages et données locales -----------------------------------------------

    override val settings: Flow<Settings> = store.settings

    override suspend fun updateSettings(transform: (Settings) -> Settings) = store.updateSettings(transform)

    override val storage: Flow<StorageUsage> = storageTick.flatMapLatest {
        flow {
            while (true) {
                call { decode(it.storageUsage(), WireStorage.serializer()) }.onSuccess { emit(it.toUsage()) }
                delay(10_000)
            }
        }
    }.distinctUntilChanged()

    override suspend fun purgeLocalData() {
        call { it.purgeHistory() }.onFailure { warn("purge", it) }
        store.clearDrafts()
        refusedTransfers.value = emptyList()
        withContext(io) {
            filesDir?.let {
                outgoingDir(it).deleteRecursively()
                File(it, "received").deleteRecursively()
            }
        }
        storageTick.update { it + 1 }
    }

    override val identity: DeviceIdentity get() = DeviceIdentity(deviceId, appVersion)

    // Phase 9 : le service de notifications s'en servira.
    override suspend fun setVisibleSession(ref: SessionRef?) = Unit

    // État du cœur, pour le diagnostic.
    suspend fun status(): WireStatus? = call { decode(it.status(), WireStatus.serializer()) }.getOrNull()
}
