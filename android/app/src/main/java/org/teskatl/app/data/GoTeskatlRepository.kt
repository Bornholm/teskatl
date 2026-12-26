package org.teskatl.app.data

import android.util.Log
import java.io.File
import java.time.Instant
import java.util.Collections
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.CopyOnWriteArraySet
import java.util.concurrent.atomic.AtomicReference
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.channels.SendChannel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.channelFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.drop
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
import kotlinx.serialization.builtins.serializer
import org.teskatl.app.data.core.CoreApi
import org.teskatl.app.data.core.CoreException
import org.teskatl.app.data.core.CoreListener
import org.teskatl.app.data.core.WireAnswer
import org.teskatl.app.data.core.WireApprovalResult
import org.teskatl.app.data.core.WireChangeResult
import org.teskatl.app.data.core.WireCommand
import org.teskatl.app.data.core.WireFailure
import org.teskatl.app.data.core.WireHistoryPage
import org.teskatl.app.data.core.WireInterruptResult
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.data.core.WireMachine
import org.teskatl.app.data.core.WireModelsPage
import org.teskatl.app.data.core.WirePairResult
import org.teskatl.app.data.core.WirePendingApproval
import org.teskatl.app.data.core.WireQuestionAnswer
import org.teskatl.app.data.core.WireQuestionResult
import org.teskatl.app.data.core.WireRecord
import org.teskatl.app.data.core.WireRelay
import org.teskatl.app.data.core.WireSession
import org.teskatl.app.data.core.WireStatus
import org.teskatl.app.data.core.WireStorage
import org.teskatl.app.data.core.WireTransfer
import org.teskatl.app.data.core.attachmentRef
import org.teskatl.app.data.core.coreError
import org.teskatl.app.data.core.instantOf
import org.teskatl.app.data.core.pairingStepOf
import org.teskatl.app.data.core.pending
import org.teskatl.app.data.core.toCommand
import org.teskatl.app.data.core.toEvent
import org.teskatl.app.data.core.toFailure
import org.teskatl.app.data.core.toMachine
import org.teskatl.app.data.core.toModel
import org.teskatl.app.data.core.toProgress
import org.teskatl.app.data.core.toRelay
import org.teskatl.app.data.core.toReply
import org.teskatl.app.data.core.toRequest
import org.teskatl.app.data.core.toResult
import org.teskatl.app.data.core.toSession
import org.teskatl.app.data.core.toTransfer
import org.teskatl.app.data.core.toUsage
import org.teskatl.app.data.core.wire
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.Features
import org.teskatl.app.model.FollowStatus
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.Machine
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.ModelPage
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.RelayAddress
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

// Motifs d'arrêt d'un suivi qui ne se lèvent pas seuls : la reprise attend
// une demande de l'utilisateur.
private val FINAL_FOLLOW = setOf("unknown_session", "session_ended", "unauthorized")

// Délai avant la n-ième reprise d'une ouverture du cœur ratée : 2 s, 4 s,
// 8 s… jusqu'à 5 min.
fun openRetryDelay(failures: Int): Long = (2_000L shl (failures - 1).coerceIn(0, 8)).coerceAtMost(300_000L)

// Décisions de ce téléphone gardées d'un démarrage à l'autre.
private const val MAX_OWN_DECISIONS = 200

// Moyens de joindre les machines réglés dans l'application, en plus de
// ceux qu'elles donnent : serveurs de rendez-vous et relais, chacun une
// adresse de site ou une multiaddr.
data class Reach(val rendezvous: List<String> = emptyList(), val relays: List<String> = emptyList()) {
    val addresses get() = (relays + rendezvous).distinct()
    operator fun plus(o: Reach) = Reach((rendezvous + o.rendezvous).distinct(), (relays + o.relays).distinct())
    operator fun minus(refused: Set<String>) = Reach(rendezvous - refused, relays - refused)
}

// Code d'appairage saisi, mis sous la forme canonique : minuscules, un
// tiret entre le numéro et chaque mot. La façade accepte aussi les points
// et les espaces, mais une seule forme part au cœur.
fun normalizePairingCode(code: String): String =
    code.trim().lowercase().split(Regex("[-.\\s]+")).filter { it.isNotEmpty() }.joinToString("-")

/**
 * Dépôt branché sur le cœur Go (façade gomobile, mobile/SCHEMA.md).
 *
 * Le cœur est ouvert par [start], hors du fil principal, avec ce dépôt pour
 * récepteur des rappels. Les rappels arrivent sur un fil Go : ils ne font
 * que décoder le JSON et mettre à jour des états ([MutableStateFlow]) ou
 * déposer dans des canaux sans limite, sans jamais bloquer ni lever.
 *
 * Le cœur est fermé puis rouvert quand il signale un historique
 * inutilisable (erreur `storage`). Le nom du téléphone et les relais
 * changent à chaud, sans couper les connexions ouvertes.
 *
 * Fichiers : les copies privées des pièces jointes ([outgoingDir])
 * appartiennent au dépôt dès [attach]. Chacune est supprimée quand son
 * envoi est vérifié par la machine, quand le transfert est retiré, à la
 * purge et à l'oubli de sa machine ; un envoi en échec la garde, pour être
 * relancé. Les fichiers reçus sont écrits sous `received/<machine>/`.
 *
 * La révocation demandée par le téléphone passe par le cœur ; confirmée,
 * la machine est oubliée comme par [forgetMachine].
 *
 * Une ouverture du cœur qui échoue est retentée à délai croissant
 * ([coreHealth]) ; l'utilisateur peut la devancer ([retryCore]).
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
    // Relais des options d'essai, en plus de ceux des réglages.
    private val extraReach: () -> Reach = { Reach() },
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val clock: () -> Instant = Instant::now,
    private val open: (deviceName: String, reach: Reach, listener: CoreListener) -> CoreApi,
) : TeskatlRepository, CoreListener {

    // Cœur en cours d'ouverture, ouvert, ou impossible à ouvrir.
    private sealed interface Slot {
        data object Opening : Slot
        data class Ready(val api: CoreApi) : Slot
        data object Closed : Slot
    }

    private val slot = MutableStateFlow<Slot>(Slot.Opening)
    private val lifecycle = Mutex()
    @Volatile private var lastStorageReopen: Instant? = null

    private val health = MutableStateFlow<CoreHealth>(CoreHealth.Opening)
    override val coreHealth: StateFlow<CoreHealth> = health

    // Échecs d'ouverture de suite et reprise programmée (sous [lifecycle]).
    private var openFailures = 0
    private var openRetry: Job? = null
    @Volatile private var deviceId = ""
    @Volatile private var foregroundNow = true

    // État tenu à jour par les rappels.
    private val machineWire = MutableStateFlow<List<WireMachine>?>(null)
    private val sessionWire = MutableStateFlow<Map<String, List<WireSession>>>(emptyMap())
    private val commandWire = MutableStateFlow<Map<String, WireCommand>>(emptyMap())
    private val transferWire = MutableStateFlow<Map<String, WireTransfer>>(emptyMap())
    private val interruptingState = MutableStateFlow<Map<SessionRef, String>>(emptyMap())
    private val pendingWire = MutableStateFlow<List<WirePendingApproval>>(emptyList())
    private val networkState = MutableStateFlow(NetworkState.ONLINE)
    private val storageTick = MutableStateFlow(0)

    // Instructions refusées par le téléphone avant d'entrer dans la file du
    // cœur (erreur de la façade) : gardées pour que leur texte reste
    // récupérable.
    private val localFailed = MutableStateFlow<List<OutgoingCommand>>(emptyList())

    // Pièces jointes refusées avant d'entrer dans le cœur (fichier
    // illisible, machine inconnue…).
    private val localTransfers = MutableStateFlow<List<Transfer>>(emptyList())

    // Transferts retirés : un résultat d'appel arrivé après le rappel de
    // retrait ne les fait pas renaître.
    private val removedTransfers: MutableSet<String> = ConcurrentHashMap.newKeySet()

    // Fichiers proposés dont la récupération automatique a été demandée.
    private val autoRequested: MutableSet<String> = ConcurrentHashMap.newKeySet()

    // Première fois qu'une demande d'approbation a été vue, faute de date
    // dans la liste des sessions.
    private val approvalSeen: MutableMap<String, Instant> = ConcurrentHashMap()

    // Collecteurs d'événements en direct, par session.
    private val subscribers: MutableMap<SessionRef, MutableSet<SendChannel<WireRecord>>> = ConcurrentHashMap()

    // Suivis ouverts auprès du cœur, comptés par collecteur.
    private val follows = HashMap<SessionRef, Int>()
    private val followLock = Mutex()

    // Suivis arrêtés par la machine, reprises programmées et échecs de suite.
    private val followStopped = MutableStateFlow<Map<SessionRef, FollowStatus.Stopped>>(emptyMap())
    private val followRetries: MutableMap<SessionRef, Job> = ConcurrentHashMap()
    private val followFailures: MutableMap<SessionRef, Int> = ConcurrentHashMap()

    // Sessions et commandes déjà relues auprès du cœur.
    private val sessionsLoaded: MutableSet<String> = ConcurrentHashMap.newKeySet()
    private val commandsLoaded: MutableSet<SessionRef> = ConcurrentHashMap.newKeySet()

    // Rappel de progression de l'appairage en cours, propre à son flux.
    private val pairingSteps = AtomicReference<((PairingStep) -> Unit)?>(null)

    override val features = Features(files = true, revocation = true)

    // Ouvre le cœur, relit son état, puis lui transmet le réseau et le
    // premier plan.
    fun start() {
        scope.launch { lifecycle.withLock { openCore() } }
        scope.launch {
            networkSource.collect { n ->
                networkState.value = n
                call { it.setNetworkAvailable(n == NetworkState.ONLINE) }
            }
        }
        scope.launch {
            foreground.collect { fg ->
                foregroundNow = fg
                call { it.setForeground(fg) }
            }
        }
        // Les relais changent à chaud : les connexions ouvertes restent.
        scope.launch {
            store.settings.map { Reach(it.rendezvous, it.relays) }.distinctUntilChanged().drop(1).collect { applyReach() }
        }
        // Le nom du téléphone change à chaud : chaque machine le reçoit à sa
        // prochaine connexion.
        scope.launch {
            store.settings.map { it.deviceName.ifBlank { defaultDeviceName } }.distinctUntilChanged().drop(1).collect { name ->
                call { it.setDeviceName(name) }.onFailure { warn("nom du téléphone", it) }
            }
        }
    }

    // À appeler sous [lifecycle].
    private suspend fun openCore() {
        runCatching { store.data.first().ownDecisions }.onSuccess { ownDecisions += it }
        val settings = runCatching { store.settings.first() }.getOrNull()
        val name = settings?.deviceName.orEmpty().ifBlank { defaultDeviceName }
        var reach = Reach()
        val c = withContext(io) {
            try {
                reach = extraReach() + Reach(settings?.rendezvous.orEmpty(), settings?.relays.orEmpty())
                openWith(name, reach)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Throwable) {
                warn("ouverture du cœur impossible", e)
                null
            }
        }
        if (c == null) {
            slot.value = Slot.Closed
            if (machineWire.value == null) machineWire.value = emptyList()
            openFailures++
            val wait = openRetryDelay(openFailures)
            health.value = CoreHealth.Unavailable(openFailures, clock().plusMillis(wait))
            openRetry = scope.launch {
                delay(wait)
                reopen(null)
            }
            return
        }
        openFailures = 0
        health.value = CoreHealth.Ready
        withContext(io) {
            deviceId = runCatching { c.deviceID() }.getOrDefault("")
            runCatching { c.setNetworkAvailable(networkState.value == NetworkState.ONLINE) }
            runCatching { c.setForeground(foregroundNow) }
        }
        slot.value = Slot.Ready(c)
        withContext(io) { reload(c) }
        if (applied != reach) applyReach()
        // Les suivis ouverts avant une réouverture reprennent.
        val open = followLock.withLock { follows.keys.toList() }
        open.forEach { ref -> call { it.follow(ref.machineId, ref.sessionId) } }
    }

    // Relais dont le cœur se sert, adresses qu'il a refusées une à une, et
    // celles des réglages dont il ne se sert pas, pour quelque raison que ce
    // soit.
    @Volatile private var applied = Reach()
    @Volatile private var refused = emptySet<String>()
    private val unused = MutableStateFlow<Set<String>>(emptySet())
    override val unusedRelays: StateFlow<Set<String>> = unused
    private val reachLock = Mutex()

    // Un relais refusé n'empêche pas l'application de s'ouvrir : le cœur
    // démarre sans aucun, et [applyReach] lui donne ensuite les autres.
    private fun openWith(name: String, reach: Reach): CoreApi {
        val c = try {
            open(name, reach, this).also { applied = reach }
        } catch (e: CoreException) {
            if (e.code != FailureCode.BAD_REQUEST.wire || reach == Reach()) throw e
            warn("relais refusés", e)
            open(name, Reach(), this).also { applied = Reach() }
        }
        unused.value = reach.addresses.toSet() - applied.addresses.toSet()
        return c
    }

    // Donne au cœur les relais des réglages. Il refuse une liste entière sans
    // dire quelle adresse est en cause : la liste est réessayée sans celles
    // déjà refusées, puis construite adresse par adresse. Tout est local, le
    // cœur lit les sites de son côté. Une panne laisse les relais d'avant.
    private suspend fun applyReach() = reachLock.withLock {
        val reach = extraReach() + store.settings.first().let { Reach(it.rendezvous, it.relays) }
        call { c ->
            fun accepts(r: Reach): Boolean = try {
                c.setReach(r)
                applied = r
                true
            } catch (e: CoreException) {
                if (e.code != FailureCode.BAD_REQUEST.wire) throw e
                false
            }
            val known = reach - refused
            if (accepts(reach) || known != reach && known != Reach() && accepts(known)) return@call
            var kept = Reach()
            for (a in reach.addresses) {
                currentCoroutineContext().ensureActive()
                val more = kept + Reach(reach.rendezvous.filter { it == a }, reach.relays.filter { it == a })
                if (accepts(more)) kept = more
            }
            if (kept == Reach()) accepts(kept)
            refused = reach.addresses.toSet() - kept.addresses.toSet()
        }.onFailure { warn("relais", it) }
        unused.value = reach.addresses.toSet() - applied.addresses.toSet()
    }

    private fun CoreApi.setReach(r: Reach) {
        val list = ListSerializer(String.serializer())
        setRelays(WireJson.encodeToString(list, r.relays), WireJson.encodeToString(list, r.rendezvous))
    }

    // Ferme le cœur et le rouvre. [failed] : cœur qui a signalé un
    // historique inutilisable ; rien n'est fait s'il a déjà été remplacé,
    // ni plus d'une fois par minute pour cette raison.
    // Une reprise après un échec d'ouverture passe aussi par ici
    // ([failed] nul). Seule une réouverture réussie compte pour la limite.
    private suspend fun reopen(failed: CoreApi?) = lifecycle.withLock {
        val current = (slot.value as? Slot.Ready)?.api
        val now = clock()
        if (failed != null) {
            if (current !== failed) return@withLock
            val last = lastStorageReopen
            if (last != null && now.isBefore(last.plusSeconds(60))) return@withLock
            warn("historique inutilisable : réouverture du cœur", null)
        }
        openRetry?.takeIf { it !== currentCoroutineContext()[Job] }?.cancel()
        openRetry = null
        slot.value = Slot.Opening
        health.value = CoreHealth.Opening
        if (current != null) withContext(io) { runCatching { current.close() }.onFailure { warn("fermeture du cœur", it) } }
        sessionsLoaded.clear()
        commandsLoaded.clear()
        openCore()
        if (failed != null && slot.value is Slot.Ready) lastStorageReopen = now
    }

    override suspend fun retryCore() {
        if (slot.value is Slot.Closed) reopen(null)
    }

    private fun reload(c: CoreApi) {
        runCatching { machineWire.value = decode(c.machines(), ListSerializer(WireMachine.serializer())) }
            .onFailure { warn("machines", it); if (machineWire.value == null) machineWire.value = emptyList() }
        runCatching { decode(c.outbox(), ListSerializer(WireCommand.serializer())).forEach(::putCommand) }
            .onFailure { warn("file d'envoi", it) }
        runCatching {
            val list = decode(c.transfers("", ""), ListSerializer(WireTransfer.serializer()))
            transferWire.value = list.associateBy { it.id }
            list.forEach(::maybeAutoDownload)
        }.onFailure { warn("transferts", it) }
        refreshApprovals(c)
    }

    private fun refreshApprovals(c: CoreApi) {
        runCatching { pendingWire.value = decode(c.pendingApprovals(), ListSerializer(WirePendingApproval.serializer())) }
            .onFailure { warn("approbations", it) }
    }

    // Appelle le cœur hors du fil principal. Une erreur de la façade est
    // rendue en échec, jamais levée. Une erreur `storage` fait rouvrir le
    // cœur.
    private suspend fun <T> call(block: suspend (CoreApi) -> T): Result<T> {
        val c = (slot.first { it !is Slot.Opening } as? Slot.Ready)?.api
            ?: return Result.failure(CoreException(FailureCode.CLOSED.wire, "cœur indisponible"))
        return withContext(io) {
            try {
                Result.success(block(c))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                val err = coreError(e)
                if (err.code == FailureCode.STORAGE.wire) scope.launch { reopen(c) }
                Result.failure(err)
            }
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
        scope.launch { call(::refreshApprovals) }
    }

    override fun onEvent(machineId: String, sessionId: String, eventJson: String) = safely("événement") {
        val rec = decode(eventJson, WireRecord.serializer())
        val ref = SessionRef(machineId, sessionId)
        // Un événement reçu : le suivi marche de nouveau.
        followFailures.remove(ref)
        if (followStopped.value.containsKey(ref)) followStopped.update { it - ref }
        subscribers[ref]?.forEach { it.trySend(rec) }
    }

    override fun onFollowEnded(machineId: String, sessionId: String, failureJson: String) = safely("fin de suivi") {
        val ref = SessionRef(machineId, sessionId)
        val reason = runCatching { decode(failureJson, WireFailure.serializer()).toFailure() }.getOrElse { Failure.of("internal") }
        val retrying = reason.code !in FINAL_FOLLOW
        warn("suivi arrêté $machineId/$sessionId : ${reason.code}", null)
        followStopped.update { it + (ref to FollowStatus.Stopped(reason, retrying)) }
        if (retrying) scheduleFollowRetry(ref)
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
        pairingStepOf(step)?.let { pairingSteps.get()?.invoke(it) }
    }

    override fun onTransfer(transferJson: String) = safely("transfert") {
        val t = decode(transferJson, WireTransfer.serializer())
        if (t.deleted) {
            removedTransfers += t.id
            val before = transferWire.value[t.id]
            transferWire.update { it - t.id }
            if ((before ?: t).direction == "to_agent") dropCopy(before?.sourcePath ?: t.sourcePath)
            return@safely
        }
        transferWire.update { it + (t.id to t) }
        // Une pièce jointe vérifiée par la machine n'a plus besoin de sa copie.
        if (t.direction == "to_agent" && t.state == "verified") dropCopy(t.sourcePath)
        maybeAutoDownload(t)
    }

    private fun putCommand(c: WireCommand) = commandWire.update { it + (c.id to c) }

    // Résultat d'un appel : ne remplace pas un état plus récent déjà livré
    // par un rappel, ni ne fait renaître un transfert retiré.
    private fun putTransferResult(t: WireTransfer) {
        if (t.id in removedTransfers) return
        transferWire.update { if (it.containsKey(t.id)) it else it + (t.id to t) }
    }

    // Identifiants des réponses d'approbation et des interruptions de ce
    // téléphone : la machine les rend dans le décideur d'une demande.
    // Les plus récentes seulement, comme sur disque.
    private val ownDecisions: MutableSet<String> = Collections.synchronizedSet(
        Collections.newSetFromMap(object : LinkedHashMap<String, Boolean>() {
            override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Boolean>?) = size > MAX_OWN_DECISIONS
        }),
    )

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
        // Révocation confirmée : la machine est déjà oubliée.
        val result = if (requestRevocation) requestRevocation(machineId) else RevocationResult.NotRequested
        if (result != RevocationResult.Confirmed) forgetLocally(machineId, inCore = true)
        return result
    }

    // Oubli par le téléphone : le cœur (sauf s'il l'a déjà fait, après une
    // révocation), puis ce que le dépôt garde de la machine.
    private suspend fun forgetLocally(machineId: String, inCore: Boolean) {
        // Le cœur arrête et retire les transferts de la machine ; les copies
        // de ses pièces jointes sont à la charge du dépôt.
        val copies = transferWire.value.values.filter { it.machineId == machineId && it.direction == "to_agent" }.mapNotNull { it.sourcePath }
        if (inCore) call { it.forgetMachine(machineId) }.onFailure { warn("oubli", it) }
        copies.forEach(::dropCopy)
        sessionWire.update { it - machineId }
        sessionsLoaded.remove(machineId)
        commandWire.update { m -> m.filterValues { it.machineId != machineId } }
        commandsLoaded.removeAll { it.machineId == machineId }
        localFailed.update { l -> l.filterNot { it.machineId == machineId } }
        interruptingState.update { m -> m.filterKeys { it.machineId != machineId } }
        pendingWire.update { l -> l.filterNot { it.machineId == machineId } }
        transferWire.update { m -> m.filterValues { it.machineId != machineId } }
        localTransfers.update { l -> l.filterNot { it.machineId == machineId } }
        followStopped.update { m -> m.filterKeys { it.machineId != machineId } }
        followRetries.keys.filter { it.machineId == machineId }.forEach { followRetries.remove(it)?.cancel() }
        followFailures.keys.removeAll { it.machineId == machineId }
        machineWire.update { l -> l?.filterNot { it.id == machineId } }
        store.forgetMachine(machineId)
        withContext(io) { receivedDir(machineId)?.deleteRecursively() }
    }

    // La machine révoque ce téléphone et confirme ; le cœur l'oublie alors
    // de lui-même, le dépôt fait le reste.
    override suspend fun requestRevocation(machineId: String): RevocationResult =
        call { it.requestRevocation(machineId) }.fold(
            {
                forgetLocally(machineId, inCore = false)
                RevocationResult.Confirmed
            },
            { RevocationResult.NotConfirmed(failureOf(it)) },
        )

    override suspend fun setMachineNotifications(machineId: String, enabled: Boolean) = store.setMachineNotifications(machineId, enabled)

    // --- Appairage -----------------------------------------------------------------

    override fun pair(input: PairingInput): Flow<PairingProgress> = channelFlow {
        val text = when (input) {
            is PairingInput.Code -> normalizePairingCode(input.code)
            is PairingInput.QrPayload -> input.payload.trim()
        }
        val done = LinkedHashSet<PairingStep>()
        var current = PairingStep.CODE_READ
        send(PairingProgress.InProgress(emptySet(), current))
        // Propre à ce flux : un appairage précédent qui finit tard ne
        // retire pas le rappel de celui-ci.
        val sink: (PairingStep) -> Unit = { step ->
            synchronized(done) {
                if (step != current) {
                    PairingStep.entries.filter { it.ordinal < step.ordinal }.forEach { done += it }
                    current = step
                }
                trySend(PairingProgress.InProgress(done.toSet(), current))
            }
        }
        // La façade n'ouvre qu'un appairage à la fois : le second est refusé
        // ici, sans retirer au premier le suivi de ses étapes.
        if (!pairingSteps.compareAndSet(null, sink)) {
            send(PairingProgress.Failed(Failure.Known(FailureCode.PAIRING_IN_PROGRESS)))
            return@channelFlow
        }
        val result = try {
            call { decode(it.pair(text), WirePairResult.serializer()) }
        } finally {
            pairingSteps.compareAndSet(sink, null)
        }
        send(result.fold({ it.toProgress() }, { PairingProgress.Failed(failureOf(it)) }))
    }

    override suspend fun cancelPairing() {
        call { it.cancelPairing() }
    }

    override suspend fun finishPairing(machineId: String, localName: String) = renameMachine(machineId, localName)

    // --- Sessions ----------------------------------------------------------------------

    // Relit la liste gardée d'une machine, puis demande une relève. Un échec
    // est réessayé quelques fois, puis à la collecte suivante.
    private fun ensureSessions(machineId: String) {
        if (!sessionsLoaded.add(machineId)) return
        scope.launch {
            var wait = 1_000L
            repeat(5) { attempt ->
                val r = call { decode(it.sessions(machineId), ListSerializer(WireSession.serializer())) }
                r.onSuccess { list ->
                    sessionWire.update { m -> if (m.containsKey(machineId)) m else m + (machineId to list) }
                    call { it.refreshSessions(machineId) }
                    return@launch
                }
                warn("sessions (essai ${attempt + 1})", r.exceptionOrNull())
                delay(wait)
                wait *= 2
            }
            sessionsLoaded.remove(machineId)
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

    override suspend fun eventsBefore(ref: SessionRef, beforeSeq: Long, limit: Int): EventPage? {
        loadCommands(ref)
        return page(ref) { it.historyBefore(ref.machineId, ref.sessionId, beforeSeq, limit.toLong()) }
    }

    override suspend fun openBefore(ref: SessionRef, beforeSeq: Long): List<SessionEvent>? =
        page(ref) { it.historyContext(ref.machineId, ref.sessionId, beforeSeq) }?.events

    private suspend fun page(ref: SessionRef, read: (CoreApi) -> String): EventPage? {
        val cwd = cwdOf(ref)
        return call {
            val p = decode(read(it), WireHistoryPage.serializer())
            EventPage(p.events.map { e -> e.toEvent(::mine, cwd) }, p.more)
        }.getOrElse { warn("historique", it); null }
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
        if (!last) return
        followRetries.remove(ref)?.cancel()
        followFailures.remove(ref)
        followStopped.update { it - ref }
        call { it.unfollow(ref.machineId, ref.sessionId) }
    }

    // Reprend un suivi arrêté par la machine : à la connexion de la machine,
    // après un délai qui double à chaque échec de suite (une minute au plus).
    private fun scheduleFollowRetry(ref: SessionRef) {
        val n = followFailures.merge(ref, 1, Int::plus) ?: 1
        val wait = (2_000L shl (n - 1).coerceAtMost(5)).coerceAtMost(60_000L)
        followRetries.remove(ref)?.cancel()
        followRetries[ref] = scope.launch {
            machineWire.first { l -> l?.firstOrNull { it.id == ref.machineId }?.link?.state.let { it == "direct" || it == "relayed" } }
            delay(wait)
            refollow(ref)
        }
    }

    private suspend fun refollow(ref: SessionRef) {
        if (!followLock.withLock { follows.containsKey(ref) }) return
        call { it.follow(ref.machineId, ref.sessionId) }
            .onSuccess { followStopped.update { it - ref } }
            .onFailure { e ->
                val reason = failureOf(e)
                val retrying = reason.code !in FINAL_FOLLOW
                followStopped.update { it + (ref to FollowStatus.Stopped(reason, retrying)) }
                if (retrying) scheduleFollowRetry(ref)
            }
    }

    override fun followStatus(ref: SessionRef): Flow<FollowStatus> =
        followStopped.map { it[ref] ?: FollowStatus.Live }.distinctUntilChanged()

    override suspend fun retryFollow(ref: SessionRef) {
        followRetries.remove(ref)?.cancel()
        refollow(ref)
    }

    override val pendingApprovals: Flow<List<ApprovalRequest>> = pendingWire.map { list ->
        list.map { p ->
            // Date de la machine ; à défaut (machine plus ancienne), celle où
            // le téléphone a vu la demande.
            val at = instantOf(p.createdAt) ?: instantOf(p.approval.requestedAt) ?: approvalSeen.computeIfAbsent(p.approval.id) { clock() }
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
        // Seules les pièces jointes confiées au cœur partent.
        val files = attachments.filter { transferWire.value.containsKey(it) }
        return call {
            val json = if (files.isEmpty()) {
                it.sendInstruction(ref.machineId, ref.sessionId, commandId, text, mode.wire(), targetTurn.orEmpty())
            } else {
                val ids = WireJson.encodeToString(ListSerializer(String.serializer()), files)
                it.sendInstructionWithFiles(ref.machineId, ref.sessionId, commandId, text, mode.wire(), targetTurn.orEmpty(), ids)
            }
            decode(json, WireCommand.serializer())
        }.fold(
            { w -> putCommand(w); w.toCommand(::attachmentOf) },
            { e ->
                val failed = OutgoingCommand(
                    commandId, ref.machineId, ref.sessionId, text, mode, targetTurn,
                    attachments = files.mapNotNull(::attachmentOf),
                    state = CommandState.FAILED, createdAt = clock(), failure = failureOf(e),
                )
                localFailed.update { it + failed }
                failed
            },
        )
    }

    private fun attachmentOf(transferId: String) = transferWire.value[transferId]?.attachmentRef()

    override fun commands(ref: SessionRef): Flow<List<OutgoingCommand>> =
        combine(commandWire, localFailed, transferWire) { wire, local, transfers ->
            val att = { id: String -> transfers[id]?.attachmentRef() }
            wire.values.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId }.sortedBy { it.order }.map { it.toCommand(att) } +
                local.filter { it.ref == ref }
        }.distinctUntilChanged().onStart { scope.launch { loadCommands(ref) } }

    override val outbox: Flow<List<OutgoingCommand>> =
        commandWire.map { m -> m.values.filter { it.pending() }.sortedBy { it.order }.map { it.toCommand() } }.distinctUntilChanged()

    // Une commande supprimée libère ses pièces jointes : elles sont retirées
    // avec leur copie.
    override suspend fun deleteCommand(commandId: String) {
        if (localFailed.value.any { it.id == commandId }) {
            localFailed.update { l -> l.filterNot { it.id == commandId } }
            return
        }
        val attached = commandWire.value[commandId]?.attachments.orEmpty()
        call { it.deleteCommand(commandId) }
            .onSuccess { attached.forEach { id -> removeTransfer(id) } }
            .onFailure { warn("suppression de commande", it) }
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

    override suspend fun answerQuestions(ref: SessionRef, id: String, answers: List<QuestionAnswer>?, note: String?): QuestionReplyResult {
        val body = WireQuestionAnswer(
            answers.orEmpty().map { WireAnswer(it.question, it.options, it.text, it.note) }, note?.takeIf { it.isNotBlank() }, decline = answers == null,
        )
        val command = newDecision()
        return call {
            decode(it.answerQuestions(ref.machineId, ref.sessionId, id, WireJson.encodeToString(WireQuestionAnswer.serializer(), body), command), WireQuestionResult.serializer())
        }.fold({ it.toResult() }, { QuestionReplyResult.Failed(failureOf(it)) })
    }

    override suspend fun models(ref: SessionRef, query: String, offset: Int): Result<ModelPage> =
        call { decode(it.models(ref.machineId, ref.sessionId, query, offset.toLong(), 0), WireModelsPage.serializer()) }
            .map { p -> ModelPage(p.models.filter { it.id.isNotBlank() }.map { it.toModel() }, p.total) }

    override suspend fun setModel(ref: SessionRef, model: ModelInfo): ChangeResult {
        val r = change { api, id -> api.setModel(ref.machineId, ref.sessionId, model.id, id) }
        val agent = sessionWire.value[ref.machineId]?.firstOrNull { it.id == ref.sessionId }?.agent?.name
        if (r == ChangeResult.Applied && agent != null) store.addRecentModel(ref.machineId, agent, StoredModel(model.id, model.name, model.provider))
        return r
    }

    override suspend fun setReasoning(ref: SessionRef, level: String): ChangeResult =
        change { api, id -> api.setReasoning(ref.machineId, ref.sessionId, level, id) }

    override suspend fun renameSession(ref: SessionRef, title: String): ChangeResult =
        change { api, id -> api.setTitle(ref.machineId, ref.sessionId, title, id) }

    private suspend fun change(send: (CoreApi, String) -> String): ChangeResult {
        val id = newDecision()
        return call { decode(send(it, id), WireChangeResult.serializer()) }.fold({ it.toResult() }, { ChangeResult.Refused(failureOf(it)) })
    }

    override fun recentModels(machineId: String, agent: String): Flow<List<ModelInfo>> =
        store.recentModels(machineId, agent).map { l -> l.map { ModelInfo(it.id, it.name, it.provider) } }

    override suspend fun refreshSession(ref: SessionRef): Boolean =
        call {
            it.refreshSessions(ref.machineId)
            it.sessions(ref.machineId)
        }.onSuccess { onSessions(ref.machineId, it) }.onFailure { warn("relève", it) }.isSuccess

    private fun newDecision() = UUID.randomUUID().toString().also { id ->
        ownDecisions += id
        scope.launch { store.update { d -> d.copy(ownDecisions = (d.ownDecisions + id).takeLast(MAX_OWN_DECISIONS)) } }
    }

    // --- Brouillons ------------------------------------------------------------------------

    override fun draft(ref: SessionRef): Flow<String> = store.draft(ref)

    override suspend fun saveDraft(ref: SessionRef, text: String) = store.saveDraft(ref, text)

    override fun questionDraft(ref: SessionRef, id: String): Flow<QuestionDraft> = store.questionDraft(ref, id)

    override suspend fun saveQuestionDraft(ref: SessionRef, id: String, draft: QuestionDraft?) = store.saveQuestionDraft(ref, id, draft)

    // --- Fichiers ---------------------------------------------------------------------------

    // Répertoire des fichiers reçus d'une machine : un par machine, pour
    // que l'oubli d'une machine retire ses fichiers et eux seuls.
    private fun receivedDir(machineId: String): File? = filesDir?.let { receivedFile(File(it, "received"), machineId) }

    // Supprime la copie privée d'une pièce jointe ; rien hors de [outgoingDir].
    private fun dropCopy(path: String?) {
        if (path.isNullOrEmpty()) return
        val dir = filesDir ?: return
        runCatching { deleteCopy(File(path), outgoingDir(dir)) }.onFailure { warn("copie", it) }
    }

    // Récupère seul un fichier proposé sous le seuil réglé (F15-08).
    private fun maybeAutoDownload(t: WireTransfer) {
        if (t.direction != "to_client" || t.state != "offered" || t.id in autoRequested) return
        scope.launch {
            val limit = runCatching { store.settings.first().autoDownloadLimit }.getOrDefault(0L)
            if (t.size <= limit && autoRequested.add(t.id)) download(t.id)
        }
    }

    override suspend fun attach(ref: SessionRef, source: AttachmentSource): Transfer {
        val r = call { decode(it.sendFile(ref.machineId, ref.sessionId, source.path, source.name, source.mimeType.orEmpty()), WireTransfer.serializer()) }
        return r.fold(
            { w -> putTransferResult(w); w.toTransfer() },
            { e ->
                // Refus avant le cœur : la copie ne servira pas.
                withContext(io) { dropCopy(source.path) }
                val t = Transfer(
                    "local-" + UUID.randomUUID().toString().take(8), TransferDirection.TO_AGENT, ref.machineId, ref.sessionId,
                    source.name, source.size, source.mimeType, state = TransferState.FAILED, failure = failureOf(e), createdAt = clock(),
                )
                localTransfers.update { it + t }
                t
            },
        )
    }

    // Retire un transfert du cœur ; une pièce jointe perd aussi sa copie.
    // Un fichier reçu vérifié dont on efface la copie reste connu du cœur,
    // en `deleted_locally`, et se récupère de nouveau, sauf avec [forget].
    private suspend fun removeTransfer(transferId: String, deleteLocal: Boolean = false, forget: Boolean = false): Boolean {
        val before = transferWire.value[transferId]
        val kept = !forget && deleteLocal && before?.direction == "to_client" && before.state == "verified"
        return call { it.removeTransfer(transferId, deleteLocal) }
            .onSuccess {
                if (kept) {
                    refreshTransfer(transferId)
                } else {
                    removedTransfers += transferId
                    transferWire.update { it - transferId }
                }
                if (before?.direction == "to_agent") withContext(io) { dropCopy(before.sourcePath) }
            }
            .onFailure { warn("retrait du transfert", it) }
            .isSuccess
    }

    // Relit un transfert dans le cœur, sans attendre son rappel.
    private suspend fun refreshTransfer(transferId: String) {
        call { decode(it.transfer(transferId), WireTransfer.serializer()) }
            .onSuccess { w -> if (!w.deleted) transferWire.update { m -> m + (w.id to w) } }
    }

    override suspend fun removeAttachment(transferId: String) {
        if (localTransfers.value.any { it.id == transferId }) {
            localTransfers.update { l -> l.filterNot { it.id == transferId } }
            return
        }
        removeTransfer(transferId)
    }

    override fun releaseAttachments(transferIds: List<String>) {
        if (transferIds.isEmpty()) return
        scope.launch { transferIds.forEach { removeAttachment(it) } }
    }

    override fun transfers(ref: SessionRef): Flow<List<Transfer>> =
        combine(
            transferWire, localTransfers, store.settings.map { it.autoDownloadLimit }.distinctUntilChanged(),
        ) { wire, local, limit ->
            val mine = wire.values.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId }
            mine.sortedBy { it.createdAt }.map { it.toTransfer(limit) } +
                local.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId }
        }.distinctUntilChanged()

    // Demande un fichier proposé, ou relance une récupération en échec ou
    // annulée.
    override suspend fun download(transferId: String) {
        val t = transferWire.value[transferId] ?: return
        when {
            t.direction != "to_client" -> resumeTransfer(transferId)
            // Proposé, ou reçu puis effacé du téléphone.
            t.state == "offered" || t.state == "deleted_locally" -> {
                val dir = receivedDir(t.machineId) ?: return
                withContext(io) { dir.mkdirs() }
                call { decode(it.downloadFile(t.machineId, transferId, dir.path), WireTransfer.serializer()) }
                    .onSuccess { w -> transferWire.update { m -> if (m[w.id]?.state == t.state) m + (w.id to w) else m } }
                    .onFailure { warn("récupération", it) }
            }
            t.state == "failed" || t.state == "cancelled" -> resumeTransfer(transferId)
        }
    }

    override suspend fun cancelTransfer(transferId: String) {
        call { it.cancelTransfer(transferId) }.onFailure { warn("annulation du transfert", it) }
    }

    override suspend fun resumeTransfer(transferId: String) {
        call { decode(it.resumeTransfer(transferId), WireTransfer.serializer()) }.onFailure { warn("reprise du transfert", it) }
    }

    override suspend fun deleteReceivedFile(transferId: String) {
        removeTransfer(transferId, deleteLocal = true)
    }

    override suspend fun localFile(transferId: String): File? {
        val t = transferWire.value[transferId] ?: return null
        if (t.state != "verified" || t.direction != "to_client") return null
        val path = t.localPath?.takeIf { it.isNotEmpty() } ?: return null
        val dir = receivedDir(t.machineId) ?: return null
        return withContext(io) {
            val f = File(path)
            // Le nom vient de la machine : le fichier doit rester sous le
            // répertoire de sa machine, liens résolus.
            val safe = receivedFile(dir, f.name)
            if (safe != null && safe == f.canonicalFile && safe.isFile) safe else null
        }
    }

    // --- Réglages et données locales -----------------------------------------------

    override val settings: Flow<Settings> = store.settings

    override suspend fun updateSettings(transform: (Settings) -> Settings) = store.updateSettings(transform)

    override suspend fun resolveRelay(address: String): RelayAddress =
        call { decode(it.resolveRelay(address), WireRelay.serializer()).toRelay() }
            .getOrElse { RelayAddress(address, site = !address.trim().startsWith("/"), failure = failureOf(it), checked = false) }

    override suspend fun relays(): List<RelayAddress> =
        call { decode(it.relays(), ListSerializer(WireRelay.serializer())).map { r -> r.toRelay() } }
            .onFailure { warn("relais", it) }.getOrDefault(emptyList())

    override val storage: Flow<StorageUsage> = storageTick.flatMapLatest {
        flow {
            while (true) {
                call { decode(it.storageUsage(), WireStorage.serializer()) }.onSuccess { emit(it.toUsage()) }
                delay(10_000)
            }
        }
    }.distinctUntilChanged()

    // Efface l'historique, les fichiers reçus, les brouillons et les copies
    // des pièces jointes : les envois en cours sont annulés et retirés. La
    // file d'envoi est conservée ; une instruction qui attendait une pièce
    // jointe retirée échoue (attachment_failed).
    override suspend fun purgeLocalData() {
        call { it.purgeHistory() }.onFailure { warn("purge", it) }
        store.clearDrafts()
        for (t in transferWire.value.values.toList()) {
            when {
                t.direction == "to_agent" -> {
                    if (t.state in RUNNING) call { it.cancelTransfer(t.id) }
                    if (!removeTransfer(t.id)) withContext(io) { dropCopy(t.sourcePath) }
                }
                t.state != "offered" -> {
                    if (t.state in RUNNING) call { it.cancelTransfer(t.id) }
                    // Un fichier reçu vérifié resterait connu en
                    // `deleted_locally` : un second retrait l'efface.
                    if (removeTransfer(t.id, deleteLocal = true, forget = true) && t.direction == "to_client" && t.state == "verified") {
                        removeTransfer(t.id, forget = true)
                    }
                }
            }
        }
        localTransfers.value = emptyList()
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
    private val visible = MutableStateFlow<SessionRef?>(null)
    override val visibleSession: StateFlow<SessionRef?> = visible

    override fun setVisibleSession(ref: SessionRef?) {
        visible.value = ref
    }

    // État du cœur, pour le diagnostic.
    suspend fun status(): WireStatus? = call { decode(it.status(), WireStatus.serializer()) }.getOrNull()

    private companion object {
        val RUNNING = setOf("queued", "in_progress", "suspended")
    }
}
