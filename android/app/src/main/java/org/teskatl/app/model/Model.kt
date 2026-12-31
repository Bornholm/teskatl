package org.teskatl.app.model

import java.time.Duration
import java.time.Instant

// Modèle du domaine, calqué sur la section 13 de la spécification. Il ne
// connaît que le modèle commun : aucun type, aucun nom n'y est propre à un
// agent. L'agent d'une session est une donnée (Agent), ses possibilités sont
// des capacités déclarées (Capability).

// --- Machines (13.1) -------------------------------------------------------

// État de la connexion à une machine (10.6).
enum class ConnectionState {
    CONNECTED_DIRECT,
    CONNECTED_RELAYED,
    RECONNECTING,
    UNREACHABLE,
    ACCESS_DENIED;

    val isConnected get() = this == CONNECTED_DIRECT || this == CONNECTED_RELAYED
}

data class Machine(
    // Identité réseau, stable : elle seule fait l'unicité de la machine.
    val id: String,
    // Nom donné par l'utilisateur, local au téléphone.
    val localName: String,
    // Nom fourni par la machine à l'appairage.
    val proposedName: String,
    // Relais, points de rendez-vous, dernières adresses.
    val addresses: List<String> = emptyList(),
    val pairedAt: Instant,
    val connection: ConnectionState,
    // Dernière synchronisation réussie ; null si jamais synchronisée.
    val lastSync: Instant? = null,
    // Nombre de sessions actives, si connu.
    val activeSessions: Int? = null,
    // Nombre de sessions connues en cache, toutes confondues.
    val knownSessions: Int = 0,
    // Demandes d'approbation en attente connues.
    val pendingApprovals: Int = 0,
    val notificationsEnabled: Boolean = true,
)

// --- Sessions (13.3) -------------------------------------------------------

// Nom et version de l'agent, déclarés par l'adaptateur.
data class Agent(val name: String, val version: String? = null)

// Capacités du modèle commun (F-20). Les valeurs filaires sont celles du
// contrat ; une capacité inconnue est ignorée sans erreur (F20-11).
enum class Capability(val wire: String) {
    STREAMING("streaming"),
    STEER("steer"),
    FOLLOW_UP("follow_up"),
    CANCEL("cancel"),
    APPROVALS("approvals"),
    IMAGES("images"),
    FILE_UPLOAD("file_upload"),
    FILE_OFFER("file_offer"),
    HISTORY("history"),
    TOOL_DETAILS("tool_details"),
    LOCAL_UI("local_ui"),
    SESSION_LINKS("session_links"),
    QUESTIONS("questions"),
    MODELS("models"),
    REASONING("reasoning"),

    // Un changement de modèle ou de niveau devient aussi le réglage par défaut
    // des prochaines sessions de l'agent.
    MODEL_DEFAULT("model_default"),
    TITLE("title"),

    // « !commande » lance une commande de shell, sans passer par l'agent.
    SHELL("shell");

    companion object {
        // Lit une liste de capacités du contrat, en ignorant les inconnues.
        fun parse(wire: Collection<String>): Set<Capability> =
            wire.mapNotNull { w -> entries.firstOrNull { it.wire == w } }.toSet()
    }
}

private val SHELL = Regex("""(!!?)\s*[^!\s][\s\S]*""")

// Préfixe d'une commande de shell : « ! », ou « !! » si l'agent n'en sait
// rien ; null pour une instruction. Même règle que les adaptateurs.
fun shellPrefix(text: String): String? = SHELL.matchEntire(text.trim())?.groupValues?.get(1)

// États d'une session (10.1).
enum class SessionState { IDLE, RUNNING, AWAITING_APPROVAL, UNAVAILABLE, ENDED }

enum class SessionRelation { FOLLOWS, RESUMES, FORKS }

data class SessionLink(val relation: SessionRelation, val sessionId: String?)

// Désigne une session : son identifiant n'est unique que sur sa machine.
data class SessionRef(val machineId: String, val sessionId: String)

data class Session(
    val machineId: String,
    val id: String,
    val agent: Agent,
    val capabilities: Set<Capability>,
    val workingDirectory: String,
    val model: String? = null,
    // Nom donné à la session par son agent ou son utilisateur.
    val title: String? = null,
    val state: SessionState,
    val origin: SessionLink? = null,
    val endReason: String? = null,
    val endedAt: Instant? = null,
    val lastActivity: Instant,
    // Premier et dernier numéros de séquence conservés par la machine.
    val firstSeq: Long = 0,
    val lastSeq: Long = 0,
    // Données propres à l'agent, ignorables (F20-10).
    val extra: Map<String, String> = emptyMap(),
    // Questions de l'agent sans réponse, des plus anciennes aux plus récentes.
    val questions: List<Questionnaire> = emptyList(),
    // Liste de tâches de l'agent ; null s'il n'en tient pas.
    val tasks: List<Task>? = null,
    // Dialogue ouvert dans le terminal, auquel ce téléphone ne peut répondre.
    val localPrompt: LocalPrompt? = null,
    // Réglage du raisonnement ; null si le modèle n'en a pas.
    val reasoning: Reasoning? = null,
    // L'agent garde un adaptateur plus ancien que la machine.
    val outdated: Boolean = false,
) {
    // L'agent attend quelqu'un : une question, ou un dialogue du terminal.
    // Une session indisponible n'attend personne : son agent n'écoute plus.
    private val listening get() = isActive && state != SessionState.UNAVAILABLE
    val awaitsAnswer get() = listening && questions.isNotEmpty()
    val awaitsTerminal get() = listening && localPrompt != null && localPrompt.kind != PromptKind.OTHER

    val ref get() = SessionRef(machineId, id)

    // Nom court affiché : le titre de la session, sinon le dernier élément du
    // répertoire de travail.
    val displayName get() = title ?: workingDirectory.trimEnd('/').substringAfterLast('/').ifEmpty { workingDirectory }

    // Identifiant distinctif court (F06-03).
    val shortId get() = id.takeLast(4)

    fun can(c: Capability) = c in capabilities

    val isActive get() = state != SessionState.ENDED
}

// --- Modèle et raisonnement -------------------------------------------------

// Niveau de raisonnement du modèle courant, et ceux qu'il accepte, du plus
// bas au plus haut. L'agent les nomme : ils s'affichent tels quels.
data class Reasoning(val level: String, val levels: List<String>)

data class ModelInfo(
    // Opaque.
    val id: String,
    val name: String = id,
    val provider: String = "",
    val images: Boolean = false,
    val reasoning: Boolean = false,
    // Taille du contexte, en jetons.
    val context: Long? = null,
    val current: Boolean = false,
    // Retenu dans les réglages de l'agent.
    val favorite: Boolean = false,
)

data class ModelPage(val models: List<ModelInfo>, val total: Int)

// Nom court d'un modèle dont on n'a que l'identifiant.
fun shortModel(id: String) = id.trimEnd('/').substringAfterLast('/').ifEmpty { id }

sealed interface ChangeResult {
    data object Applied : ChangeResult
    data class Refused(val reason: Failure) : ChangeResult
}

// --- Questions, tâches, dialogue du terminal ---------------------------------

// Questions posées ensemble par l'agent : une réponse complète, et une
// seule, les clôt.
data class Questionnaire(
    val id: String,
    val questions: List<Question>,
    val turnId: String? = null,
    // Appel d'outil qui pose les questions.
    val toolCallId: String? = null,
    val askedAt: Instant? = null,
    val resolution: QuestionResolution? = null,
)

data class Question(
    val text: String,
    // Étiquette courte.
    val header: String? = null,
    val multiple: Boolean = false,
    val options: List<QuestionOption> = emptyList(),
    val freeText: Boolean = false,
)

// [preview] : le terminal montre un aperçu que le téléphone ne reçoit pas.
data class QuestionOption(val label: String, val description: String? = null, val preview: Boolean = false)

// Réponse à la question de rang [question] ; [options] sont des rangs.
data class QuestionAnswer(val question: Int, val options: List<Int> = emptyList(), val text: String? = null, val note: String? = null)

enum class QuestionOutcome { ANSWERED, DECLINED, CLOSED }

data class QuestionResolution(
    val outcome: QuestionOutcome,
    val answers: List<QuestionAnswer> = emptyList(),
    val note: String? = null,
    val decider: Decider? = null,
)

// Issue d'une réponse envoyée par ce téléphone.
sealed interface QuestionReplyResult {
    data object Applied : QuestionReplyResult
    // Une autre réponse l'a précédée.
    data object Rejected : QuestionReplyResult
    data class Failed(val reason: Failure) : QuestionReplyResult {
        // La réponse est partie, et rien ne dit si l'agent l'a prise.
        val unknown get() = (reason as? Failure.Known)?.kind.let { it == FailureCode.RESULT_UNKNOWN || it == FailureCode.NOT_CONFIRMED || it == FailureCode.COMMAND_TIMEOUT }
    }
}

enum class TaskStatus { PENDING, IN_PROGRESS, COMPLETED }

data class Task(val id: String, val title: String, val status: TaskStatus, val activity: String? = null, val dependsOn: List<String> = emptyList())

enum class PromptKind { CONFIRM, SELECT, INPUT, OTHER }

// [PromptKind.OTHER] : un écran dont on ne sait pas s'il attend une réponse.
data class LocalPrompt(val kind: PromptKind, val title: String? = null, val openedAt: Instant? = null)

// --- Événements (13.4, 14.4) ----------------------------------------------

// Origine d'un événement ou d'un message utilisateur.
sealed interface Origin {
    data object Agent : Origin
    data object LocalUi : Origin
    data object Daemon : Origin
    // Une extension de l'agent : le modèle n'a pas écrit le message.
    data class Extension(val name: String) : Origin
    // Un client Teskatl ; thisDevice vaut vrai pour ce téléphone.
    data class Device(val name: String, val thisDevice: Boolean) : Origin
}

enum class MessageRole { USER, AGENT }

enum class MessageStatus { STREAMING, COMPLETE, INTERRUPTED, ERROR }

enum class TurnEndReason { COMPLETED, INTERRUPTED, ERROR }

// Une référence de fichier jointe à un message utilisateur.
data class AttachmentRef(val name: String, val size: Long, val mimeType: String?)

// Événement du modèle commun, numéroté par la machine. Les types inconnus
// arrivent en Unknown et sont ignorés par l'affichage (F20-11).
sealed interface SessionEvent {
    val seq: Long
    val at: Instant

    // [at] est la date de l'événement. Fausse, il vient d'un historique
    // importé sans dates : [at] n'est que celle de l'import, à ne pas
    // montrer.
    val dated: Boolean get() = true

    data class StateChanged(override val seq: Long, override val at: Instant, val state: SessionState) : SessionEvent

    data class SessionEnded(override val seq: Long, override val at: Instant, val reason: String?) : SessionEvent

    data class SessionLinked(override val seq: Long, override val at: Instant, val link: SessionLink) : SessionEvent

    data class TurnStarted(override val seq: Long, override val at: Instant, val turnId: String) : SessionEvent

    data class TurnEnded(
        override val seq: Long,
        override val at: Instant,
        val turnId: String,
        val reason: TurnEndReason,
        val error: String? = null,
    ) : SessionEvent

    // Début d'un message. Un message utilisateur arrive complet ; commandId
    // le relie à la commande qui l'a produit (RG-020).
    data class MessageStarted(
        override val seq: Long,
        override val at: Instant,
        val messageId: String,
        val turnId: String?,
        val role: MessageRole,
        val origin: Origin,
        val text: String = "",
        val attachments: List<AttachmentRef> = emptyList(),
        val commandId: String? = null,
        override val dated: Boolean = true,
    ) : SessionEvent

    data class MessageDelta(override val seq: Long, override val at: Instant, val messageId: String, val text: String) : SessionEvent

    // Fin d'un message ; text, s'il est présent, remplace le contenu reçu
    // par fragments.
    data class MessageEnded(
        override val seq: Long,
        override val at: Instant,
        val messageId: String,
        val status: MessageStatus,
        val text: String? = null,
        override val dated: Boolean = true,
    ) : SessionEvent

    data class ToolCallStarted(override val seq: Long, override val at: Instant, val call: ToolCall) : SessionEvent {
        override val dated get() = call.dated
    }

    // Mise à jour partielle : seuls les champs non nuls changent.
    data class ToolCallUpdated(
        override val seq: Long,
        override val at: Instant,
        val callId: String,
        val status: ToolStatus? = null,
        val output: String? = null,
        val truncated: Boolean? = null,
        val totalLines: Int? = null,
        val exitCode: Int? = null,
    ) : SessionEvent

    data class ToolCallEnded(
        override val seq: Long,
        override val at: Instant,
        val callId: String,
        val status: ToolStatus,
        val output: String? = null,
        val truncated: Boolean = false,
        val totalLines: Int? = null,
        val exitCode: Int? = null,
        override val dated: Boolean = true,
    ) : SessionEvent

    // Changement de modèle ou de niveau de raisonnement ; null : inchangé.
    data class ModelChanged(override val seq: Long, override val at: Instant, val model: String?, val level: String?, val origin: Origin) : SessionEvent

    data class QuestionAsked(override val seq: Long, override val at: Instant, val questionnaire: Questionnaire) : SessionEvent

    // [questionnaire] porte sa résolution.
    data class QuestionClosed(override val seq: Long, override val at: Instant, val questionnaire: Questionnaire) : SessionEvent

    // Liste entière ; vide, elle est effacée.
    data class TasksUpdated(override val seq: Long, override val at: Instant, val tasks: List<Task>) : SessionEvent

    data class ApprovalRequested(override val seq: Long, override val at: Instant, val request: ApprovalRequest) : SessionEvent

    data class ApprovalResolved(
        override val seq: Long,
        override val at: Instant,
        val approvalId: String,
        val state: ApprovalState,
        val decider: Decider,
    ) : SessionEvent

    data class FileOffered(override val seq: Long, override val at: Instant, val transfer: Transfer) : SessionEvent

    data class FileReceivedByAgent(override val seq: Long, override val at: Instant, val transferId: String, val name: String) : SessionEvent

    // Des événements manquent entre from et to (journal purgé, coupure).
    // [fromSeq] et [toSeq] bornent la lacune par numéros quand ils sont
    // connus, [missing] compte les événements perdus.
    data class HistoryGap(
        override val seq: Long,
        override val at: Instant,
        val from: Instant?,
        val to: Instant?,
        val fromSeq: Long? = null,
        val toSeq: Long? = null,
        val missing: Long? = null,
    ) : SessionEvent

    data class Unknown(override val seq: Long, override val at: Instant, val kind: String) : SessionEvent
}

// --- Messages et appels d'outils (13.5, 13.6) -------------------------------

enum class ToolStatus { PENDING_APPROVAL, IN_PROGRESS, SUCCEEDED, FAILED, REFUSED }

data class ToolCall(
    val id: String,
    val turnId: String?,
    // Nom tel que l'agent le donne.
    val name: String,
    // Argument principal, affiché à côté du nom.
    val mainArgument: String? = null,
    // Arguments détaillés, par paires nom et valeur, si disponibles.
    val arguments: List<Pair<String, String>> = emptyList(),
    val status: ToolStatus,
    val output: String? = null,
    val truncated: Boolean = false,
    val totalLines: Int? = null,
    val exitCode: Int? = null,
    val startedAt: Instant,
    val endedAt: Instant? = null,
    // Faux : [startedAt] ou [endedAt] est la date d'un import, pas celle de
    // l'appel.
    val dated: Boolean = true,
) {
    // Durée d'un appel terminé, null si elle est inconnue ou trop courte
    // pour dire quelque chose.
    val elapsed: Duration?
        get() = endedAt?.takeIf { dated }?.let { Duration.between(startedAt, it) }?.takeIf { it.toMillis() >= 50 }
}

// --- Approbations (13.7, 10.4) ---------------------------------------------

enum class ApprovalState {
    PENDING, ACCEPTED, REFUSED, EXPIRED, CANCELLED;

    val isTerminal get() = this != PENDING
}

enum class ApprovalDecision { ACCEPT, REFUSE }

// Qui a rendu une demande terminale.
sealed interface Decider {
    data object LocalUi : Decider
    data class Device(val name: String, val thisDevice: Boolean) : Decider
    data object Expiry : Decider
    data object Cancellation : Decider
}

enum class ApprovalSource { AGENT, ADAPTER_POLICY }

data class ApprovalRequest(
    val id: String,
    val machineId: String,
    val sessionId: String,
    val toolCallId: String,
    val toolName: String,
    // Commande ou argument principal, montré dans le bandeau.
    val summary: String,
    val arguments: List<Pair<String, String>> = emptyList(),
    val workingDirectory: String? = null,
    val source: ApprovalSource = ApprovalSource.ADAPTER_POLICY,
    val requestedAt: Instant,
    val deadline: Instant? = null,
    val state: ApprovalState = ApprovalState.PENDING,
    val decider: Decider? = null,
    val decidedAt: Instant? = null,
)

// --- Motifs d'échec ---------------------------------------------------------

// Codes d'échec connus du téléphone. Les premiers sont les codes stables du
// contrat du démon (proto/model.go, Code*), même nom sur le fil. Les
// suivants sont constatés par le téléphone lui-même, ou propres à un
// échange que le contrat ne couvre pas encore ; ils gardent la même forme
// pour pouvoir y entrer tels quels.
enum class FailureCode(val wire: String) {
    BAD_REQUEST("bad_request"),
    UNSUPPORTED_VERSION("unsupported_version"),
    UNKNOWN_SESSION("unknown_session"),
    AMBIGUOUS_SESSION("ambiguous_session"),
    SESSION_ENDED("session_ended"),
    SESSION_UNAVAILABLE("session_unavailable"),
    CAPABILITY_MISSING("capability_missing"),
    AGENT_REJECTED("agent_rejected"),
    NOT_CONFIRMED("not_confirmed"),
    LAGGING("lagging"),
    COMMAND_TIMEOUT("command_timeout"),
    INTERNAL("internal"),

    // La machine ne répond pas, ou le téléphone est hors ligne.
    MACHINE_UNREACHABLE("machine_unreachable"),
    // La demande d'approbation n'existe pas sur la machine.
    UNKNOWN_APPROVAL("unknown_approval"),
    // Le tour visé par une interruption est déjà terminé.
    TURN_ENDED("turn_ended"),
    // Le fichier dépasse la taille acceptée par la machine.
    FILE_TOO_LARGE("file_too_large"),
    // La machine refuse ce téléphone : un nouvel appairage est nécessaire.
    UNAUTHORIZED("unauthorized"),
    // La demande d'approbation est déjà tranchée.
    APPROVAL_RESOLVED("approval_resolved"),
    UNKNOWN_QUESTION("unknown_question"),
    UNKNOWN_MODEL("unknown_model"),
    MODEL_UNAVAILABLE("model_unavailable"),
    UNKNOWN_LEVEL("unknown_level"),
    QUESTION_CLOSED("question_closed"),
    // Commande « / » que l'agent n'exécute que dans son terminal.
    TERMINAL_ONLY("terminal_only"),
    // Interrompu dans son terminal, l'agent y attend la prochaine saisie.
    TERMINAL_INPUT("terminal_input_required"),
    // Commande « / » impossible pendant un tour.
    AGENT_BUSY("agent_busy"),
    // La purge du journal de la machine a rattrapé une relecture.
    CURSOR_EXPIRED("cursor_expired"),
    // La machine a déjà un appairage en cours avec un autre appareil.
    PAIRING_BUSY("pairing_busy"),
    // Trop de demandes en attente sur la machine : passager.
    BUSY("busy"),

    // Codes propres au cœur du téléphone (façade mobile).
    // Connexion perdue après l'envoi, avant la réponse : issue inconnue.
    RESULT_UNKNOWN("result_unknown"),
    UNKNOWN_MACHINE("unknown_machine"),
    // Fonction prévue mais pas encore prise en charge (fichiers, révocation).
    NOT_SUPPORTED("not_supported"),
    CLOSED("closed"),
    // Un appairage est déjà en cours sur ce téléphone.
    PAIRING_IN_PROGRESS("pairing_in_progress"),
    UNKNOWN_COMMAND("unknown_command"),
    // Commande en cours de transmission : ni suppression ni nouvel essai.
    COMMAND_IN_FLIGHT("command_in_flight"),
    // Historique local illisible ou impossible à écrire.
    STORAGE("storage"),
    BAD_CODE("bad_code"),
    MACHINE_NOT_FOUND("machine_not_found"),
    PAIRING_REFUSED("pairing_refused"),
    PAIRING_FAILED("pairing_failed"),

    // Lecture d'une adresse de relais.
    RELAY_BAD_ADDRESS("relay_bad_address"),
    RELAY_NAME_NOT_FOUND("relay_name_not_found"),
    RELAY_NO_ANSWER("relay_no_answer"),
    RELAY_CERTIFICATE("relay_certificate"),
    RELAY_NO_DOCUMENT("relay_no_document"),
    RELAY_INVALID_DOCUMENT("relay_invalid_document"),
    ;

    companion object {
        private val byWire = entries.associateBy { it.wire }
        fun of(wire: String): FailureCode? = byWire[wire]
    }
}

// Failure est le motif d'un échec. Il porte un code, jamais de prose à
// afficher : l'interface le traduit. Le message de la machine, quand il y
// en a un, sert au diagnostic.
sealed interface Failure {
    val code: String
    val message: String?

    data class Known(val kind: FailureCode, override val message: String? = null) : Failure {
        override val code get() = kind.wire
    }

    // Code que ce téléphone ne connaît pas : gardé brut, avec le message.
    data class Other(override val code: String, override val message: String?) : Failure

    companion object {
        fun of(code: String, message: String? = null): Failure =
            FailureCode.of(code)?.let { Known(it, message) } ?: Other(code, message)
    }
}

// Résultat d'une réponse à une demande d'approbation.
sealed interface ApprovalReplyResult {
    data class Applied(val state: ApprovalState) : ApprovalReplyResult
    // Décision tardive : la demande était déjà terminale (F11-13).
    data class Rejected(val effective: ApprovalState, val decider: Decider?) : ApprovalReplyResult
    data class Failed(val reason: Failure) : ApprovalReplyResult
}

// --- Commandes sortantes (13.8, 10.3) --------------------------------------

enum class DeliveryMode { STANDARD, STEER, FOLLOW_UP }

enum class CommandState { DRAFT, QUEUED, SENDING, RECEIVED_BY_MACHINE, ACCEPTED_BY_AGENT, FAILED, UNKNOWN }

data class OutgoingCommand(
    // Identifiant d'idempotence, créé par le client (RG-020).
    val id: String,
    // Destination fixée à la création (RG-021).
    val machineId: String,
    val sessionId: String,
    val text: String,
    val mode: DeliveryMode,
    // Tour visé, pour une réorientation.
    val targetTurn: String? = null,
    val attachments: List<AttachmentRef> = emptyList(),
    val state: CommandState,
    val createdAt: Instant,
    // Motif d'échec ou d'impossibilité de distribution.
    val failure: Failure? = null,
    // Vrai si la session visée est terminée : la commande ne partira jamais.
    val undeliverable: Boolean = false,
    // Dernier changement d'état : l'acceptation, pour une commande acceptée.
    // Bien après [createdAt] si elle a été écrite hors ligne.
    val updatedAt: Instant = createdAt,
) {
    val ref get() = SessionRef(machineId, sessionId)
}

sealed interface InterruptResult {
    data object Requested : InterruptResult
    data class Refused(val reason: Failure) : InterruptResult
}

// --- Transferts (13.9, 10.5) -----------------------------------------------

enum class TransferDirection { TO_AGENT, TO_DEVICE }

enum class TransferState { PROPOSED, IN_PROGRESS, SUSPENDED, VERIFIED, FAILED, EXPIRED }

data class Transfer(
    val id: String,
    val direction: TransferDirection,
    val machineId: String,
    val sessionId: String,
    val name: String,
    val size: Long,
    val mimeType: String?,
    val digest: String? = null,
    // Légende, pour un fichier de l'agent.
    val caption: String? = null,
    val state: TransferState,
    // Avancement entre 0 et 1, pendant un transfert.
    val progress: Float = 0f,
    // Motif d'un transfert refusé ou échoué.
    val failure: Failure? = null,
    val createdAt: Instant,
    // Vrai si le fichier dépasse le seuil de téléchargement automatique et
    // attend une action de l'utilisateur (F15-08).
    val awaitingUser: Boolean = false,
    // Identifiant du fichier sur la machine : relie un fichier offert dans
    // le journal au transfert du téléphone.
    val fileId: String? = null,
    // Un envoi en échec peut être relancé là où il en était.
    val resumable: Boolean = false,
    // Fichier reçu puis supprimé de ce téléphone (état du cœur
    // `deleted_locally`) : il se récupère de nouveau tant que la machine le
    // garde.
    val removed: Boolean = false,
)

// Taille maximale d'une pièce jointe copiée par le téléphone. Une machine
// peut accepter moins : elle refuse alors le transfert (FILE_TOO_LARGE).
const val MAX_ATTACHMENT_BYTES = 25L * 1000 * 1000

// Pièce jointe choisie sur le téléphone, avant transfert. [path] est une
// copie privée, dans le stockage de l'application, faite dès réception tant
// que l'autorisation de lecture de l'expéditeur était valide ; jamais une URI
// de contenu, dont l'autorisation peut être retirée avant l'envoi.
data class AttachmentSource(val path: String, val name: String, val size: Long, val mimeType: String?)

// --- Appairage (F-02, 10.7) ------------------------------------------------

sealed interface PairingInput {
    // Contenu brut du QR code affiché par `teskatl pair`.
    data class QrPayload(val payload: String) : PairingInput
    // Code court saisi à la main.
    data class Code(val code: String) : PairingInput
}

enum class PairingStep { CODE_READ, MACHINE_FOUND, SECURE_EXCHANGE, REGISTRATION }

sealed interface PairingProgress {
    // Étapes terminées et étape en cours.
    data class InProgress(val done: Set<PairingStep>, val current: PairingStep) : PairingProgress
    // Réussi : la machine est enregistrée, reste à confirmer son nom.
    data class Succeeded(val machineId: String, val proposedName: String) : PairingProgress
    // Tentative échouée : la procédure reste ouverte avec le même code.
    data class AttemptFailed(val code: String, val remainingAttempts: Int) : PairingProgress
    // Tentatives épuisées : un nouveau code est nécessaire.
    data class Exhausted(val code: String) : PairingProgress
    data object Expired : PairingProgress
    data class AlreadyPaired(val machineId: String, val localName: String) : PairingProgress
    data object Cancelled : PairingProgress
    // Échec sans tentative décomptée : code mal formé, machine introuvable,
    // appairage refusé ou interrompu.
    data class Failed(val reason: Failure) : PairingProgress
}

// --- Réglages et données locales (F-17, 13.10) -----------------------------

enum class ThemeChoice { DARK, LIGHT, SYSTEM }

enum class LockScreenContent { FULL, REDUCED, HIDDEN }

data class NotificationSettings(
    val approvals: Boolean = true,
    val turnEnded: Boolean = true,
    val fileReceived: Boolean = false,
    val turnFailed: Boolean = true,
    // Questions de l'agent et dialogues du terminal.
    val questions: Boolean = true,
)

// Ce que donne une adresse de relais réglée ou saisie.
data class RelayAddress(
    // Forme à garder dans les réglages ; la saisie telle quelle si elle est
    // mal formée.
    val address: String,
    // Site https, à lire pour connaître les adresses du relais ; sinon
    // l'adresse est une multiaddr.
    val site: Boolean,
    // Multiaddrs trouvées. Avec [failure], celles de la dernière bonne
    // réponse, qui servent encore.
    val relays: List<String> = emptyList(),
    val rendezvous: List<String> = emptyList(),
    val fetchedAt: Instant? = null,
    val checkedAt: Instant? = null,
    val failure: Failure? = null,
    // Faux si le cœur n'a pas pu la regarder : [failure] dit pourquoi, et
    // [site] n'est que l'apparence de l'adresse.
    val checked: Boolean = true,
) {
    val malformed get() = (failure as? Failure.Known)?.kind == FailureCode.RELAY_BAD_ADDRESS
}

data class Settings(
    val theme: ThemeChoice = ThemeChoice.DARK,
    val notifications: NotificationSettings = NotificationSettings(),
    val lockScreen: LockScreenContent = LockScreenContent.REDUCED,
    // Seuil de téléchargement automatique, en octets.
    val autoDownloadLimit: Long = 10_000_000L,
    // Sessions dont les notifications sont coupées.
    val mutedSessions: Set<SessionRef> = emptySet(),
    // Nom de ce téléphone, proposé aux machines à l'appairage ; vide : le
    // modèle du téléphone.
    val deviceName: String = "",
    // Serveurs de rendez-vous interrogés en plus de ceux des machines :
    // nécessaires pour un appairage par code hors du réseau local. Adresses
    // de site (https://) ou multiaddrs, comme [relays].
    val rendezvous: List<String> = emptyList(),
    // Relais connus d'avance, pour joindre une machine appairée par code hors
    // du réseau local. Une adresse ajoutée dans l'application est dans les
    // deux listes ; un réglage plus ancien peut n'en servir qu'une.
    val relays: List<String> = emptyList(),
    // Maintien du lien en arrière-plan par un service au premier plan
    // (F16-12), et son démarrage avec le téléphone.
    val keepInBackground: Boolean = true,
    val startAtBoot: Boolean = true,
    // Lignes longues coupées à la largeur de l'écran dans les détails.
    val wrapLines: Boolean = true,
    // Demande à GitHub, une fois par jour, s'il y a une nouvelle version.
    val checkUpdates: Boolean = true,
)

// État du suivi en direct d'une session ouverte à l'écran.
sealed interface FollowStatus {
    // Les événements arrivent (ou arriveront dès la connexion).
    data object Live : FollowStatus
    // Le suivi s'est arrêté pour [reason]. [retrying] : une reprise est
    // programmée (à la reconnexion, ou après un délai) ; sinon elle ne se
    // fera qu'à la demande.
    data class Stopped(val reason: Failure, val retrying: Boolean) : FollowStatus
}

// État du cœur local (historique, file d'envoi, transferts). Indisponible :
// son ouverture a échoué ; une nouvelle tentative est programmée à
// [nextAttempt], et l'utilisateur peut la devancer.
sealed interface CoreHealth {
    data object Opening : CoreHealth
    data object Ready : CoreHealth
    data class Unavailable(val attempts: Int, val nextAttempt: Instant?) : CoreHealth
}

// Fonctions prises en charge par le dépôt. L'interface masque celles qui
// ne le sont pas, plutôt que d'offrir une action vouée à l'échec.
data class Features(
    // Envoi et réception de fichiers.
    val files: Boolean = true,
    // Révocation demandée depuis le téléphone.
    val revocation: Boolean = true,
)

data class StorageUsage(val historyBytes: Long, val filesBytes: Long)

data class DeviceIdentity(val id: String, val appVersion: String)

// État du réseau du téléphone, indépendant de chaque machine.
enum class NetworkState { ONLINE, OFFLINE }
