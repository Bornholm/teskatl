package org.teskatl.app.data

import java.io.File
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.flowOf
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Failure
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
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.RelayAddress
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Settings
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.Transfer

/**
 * Contrat entre l'interface et le cœur mobile.
 *
 * Cette interface décrit tout ce que l'interface attend de la façade
 * gomobile (phase 7 du plan) : machines et connexions, appairage, sessions,
 * journal d'événements avec curseur, commandes, approbations, fichiers, file
 * d'envoi, réglages. La façade réelle l'implémentera en adaptant ses appels
 * JSON et son interface de rappel ; [FakeTeskatlRepository] en est une mise en
 * œuvre de démonstration, sans réseau.
 *
 * Règles communes :
 * - Les flux ([Flow]) émettent immédiatement leur valeur courante, puis
 *   chaque changement. Ils restent valides hors ligne : ils servent alors
 *   les données en cache (F-13).
 * - Les fonctions suspendues ne lèvent pas d'exception pour un refus
 *   fonctionnel : le résultat le décrit. Une exception signale une panne.
 * - Un motif d'échec est un [Failure] : un code, jamais une phrase à
 *   afficher. Les codes du contrat du démon (proto, Code*) passent tels
 *   quels ; un code inconnu arrive en [Failure.Other] avec le message de la
 *   machine, pour le diagnostic. L'interface traduit le code.
 * - Rien ici ne dépend d'un agent : l'agent d'une session et ses capacités
 *   sont des données (PF-09).
 */
interface TeskatlRepository {

    // --- Machines (F-03, F-19) ---------------------------------------------

    /** Machines appairées, avec leur état de connexion, dans l'ordre d'appairage. */
    val machines: Flow<List<Machine>>

    /** État du réseau du téléphone. Hors ligne, les envois partent en file. */
    val network: Flow<NetworkState>

    /** Une machine, ou null si elle a été oubliée. */
    fun machine(machineId: String): Flow<Machine?>

    /** Demande une tentative de connexion immédiate (F03-07). */
    suspend fun reconnect(machineId: String)

    /** Change le nom local, sans toucher à l'identité réseau (F03-06). */
    suspend fun renameMachine(machineId: String, name: String)

    /**
     * Retire la machine et ses données locales : historique, fichiers reçus,
     * brouillons, copies des pièces jointes, instructions en file, et toute
     * tâche en cours pour ses sessions (F03-10). Si [requestRevocation] est vrai, demande
     * aussi à la machine de révoquer ce téléphone ; le résultat indique si la
     * machine l'a confirmé (F-04, « oubli » et « révocation » distincts).
     */
    suspend fun forgetMachine(machineId: String, requestRevocation: Boolean): RevocationResult

    /**
     * Demande à la machine de retirer l'autorisation de ce téléphone. Ne
     * touche à aucune donnée locale : la machine reste dans la liste, son
     * historique reste lisible. Seul [forgetMachine] efface.
     */
    suspend fun requestRevocation(machineId: String): RevocationResult

    /** Coupe ou rétablit les notifications d'une machine (F16-11). */
    suspend fun setMachineNotifications(machineId: String, enabled: Boolean)

    // --- Appairage (F-02) --------------------------------------------------

    /**
     * Lance une tentative d'appairage et en suit la progression. Le flux se
     * termine sur un état final : réussite, tentative échouée (le même code
     * reste utilisable, avec le nombre de tentatives restantes), tentatives
     * épuisées, code expiré, machine déjà appairée ou annulation. Aucun accès
     * n'est accordé avant [PairingProgress.Succeeded].
     */
    fun pair(input: PairingInput): Flow<PairingProgress>

    /** Abandonne la tentative en cours, avant sa confirmation (F02-06). */
    suspend fun cancelPairing()

    /** Fixe le nom local d'une machine qui vient d'être appairée (F02-11). */
    suspend fun finishPairing(machineId: String, localName: String)

    // --- Sessions (F-06, F-20) ---------------------------------------------

    /** Sessions connues d'une machine, actives et terminées, à jour en direct. */
    fun sessions(machineId: String): Flow<List<Session>>

    /** Une session, ou null si elle est inconnue. */
    fun session(ref: SessionRef): Flow<Session?>

    /**
     * Événements d'une session dont le numéro de séquence est strictement
     * supérieur à [afterSeq] : d'abord l'historique local et le rattrapage
     * auprès de la machine, puis le direct (CE-11). Un événement n'est émis
     * qu'une fois par collecte. Si la machine ne conserve plus une partie du
     * journal, un [SessionEvent.HistoryGap] marque la lacune (CE-12). Les types
     * d'événements inconnus arrivent en [SessionEvent.Unknown].
     */
    fun events(ref: SessionRef, afterSeq: Long = 0): Flow<SessionEvent>

    /**
     * Page de l'historique local qui précède [beforeSeq] (0 : la fin), dans
     * l'ordre, d'au plus [limit] événements ; null si la lecture échoue.
     * La conversation s'ouvre sur la fin, puis collecte [events] à partir du
     * dernier numéro lu : ni trou ni doublon.
     */
    suspend fun eventsBefore(ref: SessionRef, beforeSeq: Long, limit: Int): EventPage?

    /**
     * Ce qui est ouvert juste avant [beforeSeq] (tour, demande d'approbation,
     * appel d'outil, message), à replier avant une page qui commence là ;
     * null si la lecture échoue, ce qui n'est pas « rien d'ouvert ».
     */
    suspend fun openBefore(ref: SessionRef, beforeSeq: Long): List<SessionEvent>?

    /**
     * État du suivi en direct d'une session pendant que [events] est
     * collecté : un arrêt définitif côté machine est signalé ici, avec la
     * reprise prévue, plutôt que de laisser la conversation se figer.
     */
    fun followStatus(ref: SessionRef): Flow<FollowStatus> = flowOf(FollowStatus.Live)

    /** Reprend tout de suite le suivi arrêté d'une session. */
    suspend fun retryFollow(ref: SessionRef) = Unit

    /** Demandes d'approbation en attente, toutes machines confondues (notifications). */
    val pendingApprovals: Flow<List<ApprovalRequest>>

    // --- Commandes (F-08, F-09, F-11, F-13) ---------------------------------

    /**
     * Envoie une instruction à une session, ou la met en file si la machine
     * ou la session n'est pas joignable. [commandId] est la clé
     * d'idempotence : un second appel avec la même clé ne crée rien
     * (F08-14). [attachments] sont des transferts vers l'agent déjà lancés
     * par [attach] ; l'instruction n'est remise qu'après leur vérification
     * (F14-11). L'état de la commande se suit par [commands].
     */
    suspend fun sendInstruction(
        ref: SessionRef,
        commandId: String,
        text: String,
        mode: DeliveryMode,
        targetTurn: String?,
        attachments: List<String>,
    ): OutgoingCommand

    /** Commandes sortantes d'une session émises depuis ce téléphone, avec leur état (10.3). */
    fun commands(ref: SessionRef): Flow<List<OutgoingCommand>>

    /** File d'envoi : commandes en attente de transmission, toutes machines (F13-08). */
    val outbox: Flow<List<OutgoingCommand>>

    /** Supprime une commande encore non transmise (F13-07). */
    suspend fun deleteCommand(commandId: String)

    /** Relance une commande en échec, avec une nouvelle clé d'idempotence. */
    suspend fun retryCommand(commandId: String)

    /**
     * Demande l'interruption du tour [turnId]. Jamais mise en file (F09-12) :
     * hors connexion, le résultat est un refus.
     */
    suspend fun interrupt(ref: SessionRef, turnId: String): InterruptResult

    /**
     * Tour dont l'interruption est demandée et pas encore constatée, ou null.
     * La valeur revient à null à la fin du tour, quel que soit l'écran
     * ouvert : une conversation rouverte entre-temps l'affiche encore.
     */
    fun interrupting(ref: SessionRef): Flow<String?>

    /**
     * Répond à une demande d'approbation. Jamais mise en file (F13-13). Une
     * réponse tardive est rejetée avec la décision effective et son origine
     * (F11-13).
     */
    suspend fun replyApproval(machineId: String, approvalId: String, decision: ApprovalDecision): ApprovalReplyResult

    /**
     * Répond au questionnaire [id], en entier, ou refuse d'y répondre
     * ([answers] null). Jamais mis en file ni renvoyé : après une issue
     * inconnue, [refreshSession] dit s'il attend encore.
     */
    suspend fun answerQuestions(ref: SessionRef, id: String, answers: List<QuestionAnswer>?, note: String?): QuestionReplyResult

    /**
     * Page des modèles utilisables dans la session : le courant, ceux retenus
     * dans l'agent, puis les autres. [query] est cherchée par la machine.
     * Rien n'est gardé hors ligne.
     */
    suspend fun models(ref: SessionRef, query: String, offset: Int): Result<ModelPage>

    /**
     * Change le modèle de la session, et d'elle seule. Jamais mis en file ni
     * renvoyé. Un changement appliqué entre dans [recentModels].
     */
    suspend fun setModel(ref: SessionRef, model: ModelInfo): ChangeResult

    suspend fun setReasoning(ref: SessionRef, level: String): ChangeResult

    /**
     * Renomme la session dans l'agent. Pendant un tour, l'agent peut attendre
     * la fin pour l'appliquer.
     */
    suspend fun renameSession(ref: SessionRef, title: String): ChangeResult

    /** Modèles choisis depuis ce téléphone pour cet agent, les derniers d'abord. */
    fun recentModels(machineId: String, agent: String): Flow<List<ModelInfo>>

    /** Relève l'état d'une session auprès de sa machine ; faux si elle ne répond pas. */
    suspend fun refreshSession(ref: SessionRef): Boolean

    // --- Brouillons (F08-13) -----------------------------------------------

    /** Brouillon d'une session, conservé sur le téléphone. */
    fun draft(ref: SessionRef): Flow<String>

    suspend fun saveDraft(ref: SessionRef, text: String)

    /** Réponse en cours de saisie à un questionnaire ; null l'efface. */
    fun questionDraft(ref: SessionRef, id: String): Flow<QuestionDraft>

    suspend fun saveQuestionDraft(ref: SessionRef, id: String, draft: QuestionDraft?)

    // --- Fichiers (F-14, F-15) ---------------------------------------------

    /**
     * Commence l'envoi d'une pièce jointe vers une session et renvoie le
     * transfert créé. Un refus (taille, type, session terminée) arrive comme
     * un transfert en échec avec son motif (F14-14). [source] désigne une
     * copie privée du contenu, faite à la réception ; le dépôt en devient
     * responsable et la supprime quand le transfert est vérifié, refusé ou
     * retiré.
     */
    suspend fun attach(ref: SessionRef, source: AttachmentSource): Transfer

    /** Retire une pièce jointe pas encore utilisée par une instruction (F14-05). */
    suspend fun removeAttachment(transferId: String)

    /**
     * Retire, sans attendre, les pièces jointes d'une saisie abandonnée
     * (écran quitté sans envoi) : leurs envois s'arrêtent et leurs copies
     * sont supprimées.
     */
    fun releaseAttachments(transferIds: List<String>)

    /** Transferts d'une session, dans les deux sens. */
    fun transfers(ref: SessionRef): Flow<List<Transfer>>

    /** Lance le téléchargement d'un fichier de l'agent en attente (F15-08). */
    suspend fun download(transferId: String)

    /** Annule un transfert en cours. */
    suspend fun cancelTransfer(transferId: String)

    /** Relance un transfert en échec ou annulé, là où il en était. */
    suspend fun resumeTransfer(transferId: String)

    /** Supprime un fichier reçu du téléphone, fichier local compris, ou le retire de la liste (F15-13). */
    suspend fun deleteReceivedFile(transferId: String)

    /**
     * Fichier local d'un transfert vérifié, pour l'ouvrir ou le partager ;
     * null sinon (F15-07). Le nom du transfert vient de la machine et n'est
     * pas sûr : le fichier est nommé par [receivedFile], qui le réduit à son
     * nom de base, refuse « .. », un nom vide et le caractère nul, et vérifie
     * que le chemin canonique reste dans le répertoire des fichiers reçus.
     * Un nom refusé donne null.
     */
    suspend fun localFile(transferId: String): File?

    // --- Réglages (F-17) ---------------------------------------------------

    val settings: Flow<Settings>

    suspend fun updateSettings(transform: (Settings) -> Settings)

    /** Place occupée par l'historique local et les fichiers reçus (F17-06). */
    val storage: Flow<StorageUsage>

    /**
     * Dit ce que donne une adresse de relais saisie : site https, lu
     * maintenant (10 s au plus), ou multiaddr. Ne change aucun réglage.
     */
    suspend fun resolveRelay(address: String): RelayAddress

    /** Adresses de relais réglées, avec leur dernière réponse. Sans réseau. */
    suspend fun relays(): List<RelayAddress>

    /** Adresses de relais réglées dont le cœur ne se sert pas : il les refuse. */
    val unusedRelays: StateFlow<Set<String>> get() = NO_RELAYS

    /**
     * Efface l'historique local, les fichiers reçus, les brouillons et les
     * copies des pièces jointes (les envois en cours sont retirés). Les
     * machines restent appairées et la file d'envoi est conservée ;
     * l'historique d'une machine connectée se resynchronise.
     */
    suspend fun purgeLocalData()

    /** Identité de ce téléphone et version de l'application (F17-07). */
    val identity: DeviceIdentity

    /**
     * Fonctions prises en charge. Une fonction absente rend un échec
     * [org.teskatl.app.model.FailureCode.NOT_SUPPORTED] ; l'interface ne la
     * propose pas.
     */
    val features: Features get() = Features()

    /** État du cœur local ; indisponible, l'interface le dit et propose [retryCore]. */
    val coreHealth: StateFlow<CoreHealth> get() = READY

    /** Tente aussitôt de rouvrir un cœur indisponible. */
    suspend fun retryCore() {}

    // --- Arrière-plan (F-16) ----------------------------------------------

    /**
     * Session affichée à l'écran, ou null. Les notifications
     * ([org.teskatl.app.notifications.Notifier]) ne signalent pas ce que
     * l'utilisateur voit déjà (F16-09). La conversation la déclare quand elle
     * passe au premier plan, et la retire quand elle le quitte.
     */
    val visibleSession: StateFlow<SessionRef?>

    fun setVisibleSession(ref: SessionRef?)
}

/** Page d'historique ; [more] : il reste des événements plus anciens. */
data class EventPage(val events: List<SessionEvent>, val more: Boolean)

private val NO_RELAYS: StateFlow<Set<String>> = MutableStateFlow(emptySet())
private val READY: StateFlow<CoreHealth> = MutableStateFlow(CoreHealth.Ready)

sealed interface RevocationResult {
    data object Confirmed : RevocationResult
    data object NotRequested : RevocationResult
    data class NotConfirmed(val reason: Failure) : RevocationResult
}
