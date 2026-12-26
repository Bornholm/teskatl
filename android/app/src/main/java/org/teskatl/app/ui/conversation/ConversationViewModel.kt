package org.teskatl.app.ui.conversation

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import java.util.UUID
import kotlin.coroutines.cancellation.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.FlowPreview
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.debounce
import kotlinx.coroutines.flow.drop
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.Capability
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.FollowStatus
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Task
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferState
import org.teskatl.app.ui.ImportOutcome

// État du lien entre le téléphone et la session, du point de vue de la
// saisie.
enum class Link { OK, OFFLINE, RECONNECTING, UNREACHABLE, UNAVAILABLE, ENDED, DENIED }

enum class SendKind { SEND, STEER, FOLLOW_UP, QUEUE }

// Ce que la zone de saisie montre, calculé sans Compose pour être testé.
data class ComposerModel(
    val link: Link,
    // Saisie remplacée par une mention de lecture seule.
    val readOnly: Boolean,
    val turnActive: Boolean,
    // Modes proposés pendant un tour, parmi ceux que la session déclare.
    val modes: List<DeliveryMode>,
    val showModeSelector: Boolean,
    // Mode unique, expliqué sans sélecteur (session à une seule capacité).
    val singleMode: DeliveryMode?,
    val mode: DeliveryMode,
    val showSend: Boolean,
    val canSend: Boolean,
    val sendKind: SendKind,
    val showInterrupt: Boolean,
    val canAttach: Boolean,
    val approvalPending: Boolean,
    // Pendant un tour, la session n'accepte aucune instruction.
    val noTurnInstruction: Boolean,
)

// État du lien vers une session.
fun sessionLink(session: Session, machine: Machine?, network: NetworkState): Link = when {
    machine?.connection == ConnectionState.ACCESS_DENIED -> Link.DENIED
    session.state == SessionState.ENDED -> Link.ENDED
    network == NetworkState.OFFLINE -> Link.OFFLINE
    machine?.connection == ConnectionState.RECONNECTING -> Link.RECONNECTING
    machine == null || machine.connection == ConnectionState.UNREACHABLE -> Link.UNREACHABLE
    session.state == SessionState.UNAVAILABLE -> Link.UNAVAILABLE
    else -> Link.OK
}

fun composerModel(
    session: Session,
    machine: Machine?,
    network: NetworkState,
    timeline: Timeline,
    text: String,
    chosen: DeliveryMode?,
    attachments: List<Transfer>,
    // Le dépôt prend en charge l'envoi de fichiers.
    filesSupported: Boolean = true,
): ComposerModel {
    val link = sessionLink(session, machine, network)
    val readOnly = link == Link.ENDED || link == Link.DENIED
    val turnActive = session.state == SessionState.RUNNING || session.state == SessionState.AWAITING_APPROVAL || timeline.currentTurn != null
    val approvalPending = timeline.pendingApproval != null && session.can(Capability.APPROVALS)
    val modes = buildList {
        if (session.can(Capability.STEER)) add(DeliveryMode.STEER)
        if (session.can(Capability.FOLLOW_UP)) add(DeliveryMode.FOLLOW_UP)
    }
    val hasContent = text.isNotBlank() || attachments.any { it.state != TransferState.FAILED }
    val live = link == Link.OK
    val duringTurn = live && turnActive
    val mode = when {
        !duringTurn -> DeliveryMode.STANDARD
        chosen != null && chosen in modes -> chosen
        else -> modes.firstOrNull() ?: DeliveryMode.STANDARD
    }
    val noTurnInstruction = duringTurn && modes.isEmpty()
    val showSend = when {
        readOnly -> false
        !live -> true
        approvalPending -> false
        duringTurn -> hasContent && modes.isNotEmpty()
        else -> true
    }
    val kind = when {
        !live -> SendKind.QUEUE
        mode == DeliveryMode.STEER -> SendKind.STEER
        mode == DeliveryMode.FOLLOW_UP -> SendKind.FOLLOW_UP
        else -> SendKind.SEND
    }
    return ComposerModel(
        link = link,
        readOnly = readOnly,
        turnActive = turnActive,
        modes = modes,
        showModeSelector = duringTurn && !approvalPending && hasContent && modes.size >= 2,
        singleMode = if (duringTurn && !approvalPending && hasContent && modes.size == 1) modes.first() else null,
        mode = mode,
        showSend = showSend,
        canSend = showSend && hasContent,
        sendKind = kind,
        showInterrupt = live && turnActive && session.can(Capability.CANCEL),
        canAttach = filesSupported && !readOnly && session.can(Capability.FILE_UPLOAD) && link != Link.UNAVAILABLE,
        approvalPending = approvalPending && live,
        noTurnInstruction = noTurnInstruction && !approvalPending,
    )
}

// Message temporaire affiché en bas de la conversation.
sealed interface UiMessage {
    data class LateDecision(val effective: ApprovalState, val decider: Decider?) : UiMessage
    data class Error(val reason: org.teskatl.app.model.Failure) : UiMessage
    data object Copied : UiMessage
    // Le nouveau nom attend la fin du tour.
    data object RenameWaits : UiMessage
    // Fichiers choisis qui n'ont pas pu être joints.
    data class ImportFailed(val tooLarge: Int, val unreadable: Int) : UiMessage
}

data class ConversationUiState(
    val loaded: Boolean = false,
    val session: Session? = null,
    val machine: Machine? = null,
    val network: NetworkState = NetworkState.ONLINE,
    val timeline: Timeline = EMPTY_TIMELINE,
    val text: String = "",
    val chosenMode: DeliveryMode? = null,
    val attachments: List<Transfer> = emptyList(),
    val interruptPending: Boolean = false,
    val deciding: Boolean = false,
    val message: UiMessage? = null,
    val queued: Int = 0,
    val notificationsMuted: Boolean = false,
    // Fichiers pris en charge : sinon, ni pièce jointe ni liste des fichiers.
    val filesSupported: Boolean = true,
    // Suivi en direct de la session : arrêté par la machine, le fil ne
    // bouge plus et l'écran le dit.
    val follow: FollowStatus = FollowStatus.Live,
    // Événements plus anciens que le début du fil.
    val older: Older = Older.NONE,
) {
    // Questions qui attendent, d'après la machine, moins celles que le
    // journal, plus à jour que la liste, dit closes.
    val waiting: List<Questionnaire>
        get() {
            val s = session?.takeIf { it.awaitsAnswer } ?: return emptyList()
            val closed = timeline.items.mapNotNull { i -> (i as? TimelineItem.Asked)?.questionnaire?.takeIf { it.resolution != null }?.id }.toSet()
            return s.questions.filterNot { it.id in closed }
        }

    // Une image est jointe et le modèle courant ne les lit pas : `images` suit
    // le modèle là où il peut changer.
    val imageIgnored: Boolean
        get() = session != null && session.can(Capability.MODELS) && !session.can(Capability.IMAGES) &&
            attachments.any { it.mimeType?.startsWith("image/") == true && it.state != TransferState.FAILED }

    // Tâches : le journal suivi en direct, sinon la liste des sessions.
    val tasks: List<Task> get() = (timeline.tasks ?: session?.tasks).orEmpty()

    val composer: ComposerModel?
        get() = session?.let { composerModel(it, machine, network, timeline, text, chosenMode, attachments, filesSupported) }
}

@OptIn(FlowPreview::class)
class ConversationViewModel(
    private val repo: TeskatlRepository,
    private val ref: SessionRef,
    initialAttachments: List<AttachmentSource> = emptyList(),
    private val newId: () -> String = { UUID.randomUUID().toString() },
    private val io: CoroutineDispatcher = Dispatchers.IO,
) : ViewModel() {
    private val source = TimelineSource(repo, ref, viewModelScope)
    private val text = MutableStateFlow("")
    private val mode = MutableStateFlow<DeliveryMode?>(null)
    private val attachmentIds = MutableStateFlow<List<String>>(emptyList())
    private val interruptTurn = MutableStateFlow<String?>(null)
    private val deciding = MutableStateFlow(false)
    private val message = MutableStateFlow<UiMessage?>(null)
    private val draftLoaded = MutableStateFlow(false)

    // Clé d'idempotence de l'instruction en cours de rédaction (F08-14).
    private var commandId = newId()
    private var sending = false
    private var messageJob: Job? = null

    private val context = combine(repo.session(ref), repo.machine(ref.machineId), repo.network, repo.outbox, repo.settings) { s, m, n, o, st ->
        Context(s, m, n, o.size, ref in st.mutedSessions)
    }.combine(repo.interrupting(ref)) { c, i -> c.copy(interrupting = i) }
        .combine(repo.followStatus(ref)) { c, f -> c.copy(follow = f) }

    private data class Context(
        val session: Session?,
        val machine: Machine?,
        val network: NetworkState,
        val queued: Int,
        val muted: Boolean,
        // Tour en cours d'interruption, d'après le dépôt.
        val interrupting: String? = null,
        val follow: FollowStatus = FollowStatus.Live,
    )

    private data class Local(val text: String, val mode: DeliveryMode?, val attachments: List<String>, val interrupt: String?, val deciding: Boolean, val message: UiMessage?)

    private val local = combine(text, mode, attachmentIds, interruptTurn, deciding) { t, m, a, i, d -> Local(t, m, a, i, d, null) }
        .combine(message) { l, msg -> l.copy(message = msg) }

    val state: StateFlow<ConversationUiState> = combine(context, source.view, local, repo.transfers(ref), draftLoaded) { ctx, view, l, transfers, loaded ->
        val tl = view.timeline
        val byId = transfers.associateBy { it.id }
        ConversationUiState(
            loaded = loaded && view.opened && ctx.session != null,
            session = ctx.session,
            machine = ctx.machine,
            network = ctx.network,
            timeline = tl,
            text = l.text,
            chosenMode = l.mode,
            attachments = l.attachments.mapNotNull { byId[it] },
            // Demande en vol sur cet écran, ou interruption connue du dépôt ;
            // dans les deux cas, seulement tant que ce tour est en cours.
            interruptPending = tl.currentTurn != null && (tl.currentTurn == l.interrupt || tl.currentTurn == ctx.interrupting),
            deciding = l.deciding,
            message = l.message,
            queued = ctx.queued,
            notificationsMuted = ctx.muted,
            filesSupported = repo.features.files,
            follow = ctx.follow,
            older = view.older,
        )
    }.stateIn(viewModelScope, SharingStarted.Eagerly, ConversationUiState())

    init {
        viewModelScope.launch {
            text.value = repo.draft(ref).first()
            draftLoaded.value = true
            text.drop(1).debounce(400).collect { repo.saveDraft(ref, it) }
        }
        initialAttachments.forEach { attach(it) }
    }

    // Charge des événements plus anciens, demandés en remontant le fil.
    fun loadOlder() = source.loadOlder()

    fun edit(value: String) {
        text.value = value
    }

    fun choose(m: DeliveryMode) {
        mode.value = m
    }

    fun attach(source: AttachmentSource) {
        viewModelScope.launch {
            val t = repo.attach(ref, source)
            attachmentIds.value = attachmentIds.value + t.id
        }
    }

    // Copie les fichiers choisis puis les joint. L'import vit avec l'écran,
    // pas avec la composition : une rotation ne l'interrompt pas. Si l'écran
    // est quitté avant la fin, la copie s'arrête et ce qui a déjà été copié
    // sans être confié au dépôt est supprimé par [discard].
    fun importFiles(copy: (keepGoing: () -> Boolean) -> ImportOutcome, discard: (AttachmentSource) -> Unit) {
        viewModelScope.launch {
            var outcome: ImportOutcome? = null
            val pending = mutableListOf<AttachmentSource>()
            try {
                withContext(io) {
                    val active = coroutineContext
                    outcome = copy { active[Job]?.isActive != false }
                    pending += outcome!!.sources
                }
                val done = outcome!!
                while (pending.isNotEmpty()) {
                    val t = repo.attach(ref, pending.removeAt(0))
                    attachmentIds.value = attachmentIds.value + t.id
                }
                if (done.failed > 0) show(UiMessage.ImportFailed(done.tooLarge, done.unreadable))
            } catch (e: CancellationException) {
                pending.forEach(discard)
                throw e
            }
        }
    }

    fun removeAttachment(id: String) {
        attachmentIds.value = attachmentIds.value - id
        viewModelScope.launch { repo.removeAttachment(id) }
    }

    // Envoie l'instruction en un bloc, ou la met en file. Une double
    // activation ne crée qu'une commande : même clé, envoi déjà parti.
    fun send() {
        val s = state.value
        val composer = s.composer ?: return
        if (!composer.canSend || sending) return
        sending = true
        val id = commandId
        val usable = s.attachments.filter { it.state != TransferState.FAILED }.map { it.id }
        val target = if (composer.mode == DeliveryMode.STEER) s.timeline.currentTurn else null
        val mode = if (composer.sendKind == SendKind.QUEUE) DeliveryMode.STANDARD else composer.mode
        viewModelScope.launch {
            try {
                repo.sendInstruction(ref, id, s.text.trimEnd(), mode, target, usable)
                commandId = newId()
                text.value = ""
                attachmentIds.value = emptyList()
                repo.saveDraft(ref, "")
            } finally {
                sending = false
            }
        }
    }

    fun interrupt() {
        val turn = state.value.timeline.currentTurn ?: return
        interruptTurn.value = turn
        viewModelScope.launch {
            when (val r = repo.interrupt(ref, turn)) {
                InterruptResult.Requested -> Unit
                is InterruptResult.Refused -> {
                    interruptTurn.value = null
                    show(UiMessage.Error(r.reason))
                }
            }
        }
    }

    fun rename(name: String) {
        val title = name.trim()
        if (title.isEmpty() || title == state.value.session?.title) return
        viewModelScope.launch {
            when (val r = repo.renameSession(ref, title)) {
                ChangeResult.Applied -> {
                    repo.refreshSession(ref)
                    if (repo.session(ref).first()?.title != title) show(UiMessage.RenameWaits)
                }
                is ChangeResult.Refused -> show(UiMessage.Error(r.reason))
            }
        }
    }

    fun decide(decision: ApprovalDecision) {
        val approval = state.value.timeline.pendingApproval ?: return
        if (deciding.value) return
        deciding.value = true
        viewModelScope.launch {
            try {
                when (val r = repo.replyApproval(ref.machineId, approval.id, decision)) {
                    is ApprovalReplyResult.Applied -> Unit
                    is ApprovalReplyResult.Rejected -> show(UiMessage.LateDecision(r.effective, r.decider))
                    is ApprovalReplyResult.Failed -> show(UiMessage.Error(r.reason))
                }
            } finally {
                deciding.value = false
            }
        }
    }

    // Reprend le texte d'une commande en échec dans la saisie.
    fun editFailed(command: OutgoingCommand) {
        text.value = command.text
        viewModelScope.launch { repo.deleteCommand(command.id) }
    }

    // Relance une commande en échec, ou dont le résultat est inconnu : une
    // nouvelle commande part, avec une nouvelle clé (jamais automatique).
    fun retry(command: OutgoingCommand) {
        if (command.state != CommandState.FAILED && command.state != CommandState.UNKNOWN) return
        viewModelScope.launch { repo.retryCommand(command.id) }
    }

    // Retire une commande terminée sans la relancer.
    fun deleteCommand(command: OutgoingCommand) {
        viewModelScope.launch { repo.deleteCommand(command.id) }
    }

    fun retryAttachment(id: String) {
        viewModelScope.launch { repo.resumeTransfer(id) }
    }

    fun retryFollow() {
        viewModelScope.launch { repo.retryFollow(ref) }
    }

    // L'écran est quitté : les pièces jointes pas envoyées sont retirées,
    // avec leurs copies.
    override fun onCleared() {
        repo.releaseAttachments(attachmentIds.value)
    }

    fun toggleNotifications() {
        viewModelScope.launch {
            repo.updateSettings { s ->
                s.copy(mutedSessions = if (ref in s.mutedSessions) s.mutedSessions - ref else s.mutedSessions + ref)
            }
        }
    }

    fun show(m: UiMessage) {
        message.value = m
        messageJob?.cancel()
        messageJob = viewModelScope.launch {
            delay(5000)
            message.value = null
        }
    }

    fun dismissMessage() {
        message.value = null
    }
}

// Détail d'un appel d'outil et détail d'une approbation : même source. Le
// fil est remonté jusqu'à ce que [found] y trouve l'élément cherché.
class TimelineViewModel(private val repo: TeskatlRepository, ref: SessionRef, found: (Timeline) -> Boolean) : ViewModel() {
    private val source = TimelineSource(repo, ref, viewModelScope, found)
    val wrapLines = repo.settings.map { it.wrapLines }.stateIn(viewModelScope, SharingStarted.Eagerly, true)

    fun wrapLines(on: Boolean) {
        viewModelScope.launch { repo.updateSettings { it.copy(wrapLines = on) } }
    }

    val timeline: StateFlow<Timeline> = source.view.map { it.timeline }.stateIn(viewModelScope, SharingStarted.Eagerly, EMPTY_TIMELINE)
    val session = repo.session(ref).stateIn(viewModelScope, SharingStarted.Eagerly, null)
    val machine = repo.machine(ref.machineId).stateIn(viewModelScope, SharingStarted.Eagerly, null)
}
