package org.teskatl.app.ui

import android.app.Application
import android.net.Uri
import android.os.Bundle
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.ViewModelStoreOwner
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.LocalViewModelStoreOwner
import java.io.File
import java.time.Instant
import java.util.UUID
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.deleteCopy
import org.teskatl.app.data.outgoingDir
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.approval.ApprovalDetailRoute
import org.teskatl.app.ui.conversation.ConversationRoute
import org.teskatl.app.ui.conversation.ToolDetailRoute
import org.teskatl.app.ui.files.FilesRoute
import org.teskatl.app.ui.machines.AccessDeniedRoute
import org.teskatl.app.ui.machines.MachinesRoute
import org.teskatl.app.ui.models.ModelsRoute
import org.teskatl.app.ui.pairing.PairingRoute
import org.teskatl.app.ui.questions.QuestionsRoute
import org.teskatl.app.ui.queue.QueueRoute
import org.teskatl.app.ui.sessions.SessionsRoute
import org.teskatl.app.ui.settings.MachineSettingsRoute
import org.teskatl.app.ui.settings.RelaysRoute
import org.teskatl.app.ui.settings.SettingsRoute
import org.teskatl.app.ui.share.ShareRoute
import org.teskatl.app.ui.theme.Teskatl

// Écrans de l'application (12.3) :
//
//   Machines ──► Sessions ──► Conversation ──► Détail d'un appel d'outil
//      │             │              ├────────► Approbation
//      │             │              ├────────► Questions de l'agent
//      │             │              ├────────► Modèle et raisonnement
//      │             │              └────────► Fichiers de la session
//      ├──► Appairage
//      └──► Réglages ──► File d'envoi, Réglages d'une machine
//   Bandeau hors ligne ──► File d'envoi
sealed interface Screen {
    data object Machines : Screen
    data class Pairing(val qrPayload: String? = null) : Screen
    data class Sessions(val machineId: String) : Screen
    data class AccessDenied(val machineId: String) : Screen
    data class Conversation(val ref: SessionRef, val attachments: List<AttachmentSource> = emptyList()) : Screen
    data class ToolDetail(val ref: SessionRef, val callId: String) : Screen
    data class Approval(val ref: SessionRef, val approvalId: String) : Screen
    data class Questions(val ref: SessionRef, val id: String) : Screen
    data class Models(val ref: SessionRef) : Screen
    data class Files(val ref: SessionRef) : Screen
    data object Queue : Screen
    data object Settings : Screen
    data object Relays : Screen
    data class MachineSettings(val machineId: String) : Screen
    // [tooLarge] et [unreadable] : contenus partagés qui n'ont pas pu être copiés.
    data class Share(val sources: List<AttachmentSource>, val tooLarge: Int = 0, val unreadable: Int = 0) : Screen
}

// Une entrée de la pile : un écran et ses ViewModels, libérés au retour.
class Entry(val screen: Screen, val id: Long) : ViewModelStoreOwner {
    override val viewModelStore = ViewModelStore()
}

class Navigator private constructor(entries: List<Entry>, private var ids: Long) {
    constructor(start: Screen) : this(listOf(Entry(start, 0)), 1)

    val stack = mutableStateListOf<Entry>().apply { addAll(entries) }
    val top get() = stack.last()

    // Machines dont les sessions terminées sont dépliées. L'état vit avec la
    // pile : il tient à la navigation et à la rotation, et chaque ouverture
    // de l'application les montre repliées.
    var endedShown by mutableStateOf(emptySet<String>())

    // Reçoit les copies d'un partage abandonné : celles d'un écran de
    // partage retiré de la pile, qu'aucun écran restant ne porte.
    var onDiscard: (List<AttachmentSource>) -> Unit = {}

    fun push(s: Screen) {
        stack.add(Entry(s, ids++))
    }

    fun pop(): Boolean {
        if (stack.size <= 1) return false
        change { stack.removeAt(stack.lastIndex) }
        return true
    }

    fun popToRoot() = change {
        while (stack.size > 1) stack.removeAt(stack.lastIndex)
    }

    // Remplace l'écran du dessus, par exemple au terme de l'appairage.
    fun replace(s: Screen) = change {
        stack.removeAt(stack.lastIndex)
        stack.add(Entry(s, ids++))
    }

    // Ouvre une conversation avec sa machine en dessous : le retour mène à
    // la liste des sessions de sa machine (12.3), comme depuis une
    // notification ou un partage.
    fun openConversation(ref: SessionRef, attachments: List<AttachmentSource> = emptyList()) = change {
        while (stack.size > 1) stack.removeAt(stack.lastIndex)
        push(Screen.Sessions(ref.machineId))
        push(Screen.Conversation(ref, attachments))
    }

    // Applique [block], libère les ViewModels des entrées retirées et
    // signale les copies abandonnées.
    private fun change(block: () -> Unit) {
        val before = stack.toList()
        block()
        val removed = before.filter { e -> stack.none { it === e } }
        removed.forEach { it.viewModelStore.clear() }
        val kept = stack.flatMap { sourcesOf(it.screen) }.map { it.path }.toSet()
        val dropped = removed.map { it.screen }.filterIsInstance<Screen.Share>().flatMap { it.sources }.filter { it.path !in kept }
        if (dropped.isNotEmpty()) onDiscard(dropped)
    }

    private fun sourcesOf(s: Screen) = when (s) {
        is Screen.Share -> s.sources
        is Screen.Conversation -> s.attachments
        else -> emptyList()
    }

    // Copies des partages encore dans la pile.
    fun pendingShares(): List<AttachmentSource> = stack.map { it.screen }.filterIsInstance<Screen.Share>().flatMap { it.sources }

    // Libère les ViewModels de toute la pile.
    fun clear() = stack.forEach { it.viewModelStore.clear() }

    // État enregistré de la pile : écrans et identifiants d'entrée, pour
    // retrouver l'état sauvegardé de chaque écran après la recréation du
    // processus. Les ViewModels, eux, sont recréés.
    //
    // Avec [outgoing], les copies de pièces jointes sont enregistrées par
    // leur chemin relatif à ce répertoire, jamais par leur chemin absolu.
    fun saveState(outgoing: File? = null): Bundle = Bundle().apply {
        val codec = ScreenCodec(outgoing)
        putLong("next", ids)
        putLongArray("ids", stack.map { it.id }.toLongArray())
        stack.forEachIndexed { i, e -> putStringArrayList("s$i", ArrayList(codec.encode(e.screen))) }
    }

    companion object {
        // Avec [outgoing], une copie disparue entre-temps (purge, envoi
        // vérifié) est retirée, et un écran de partage qui n'a plus rien à
        // envoyer ni à signaler est retiré de la pile. Une entrée illisible
        // est seule écartée ; la liste des machines reste en bas de la pile.
        fun restore(b: Bundle?, outgoing: File? = null): Navigator? {
            b ?: return null
            val ids = b.getLongArray("ids") ?: return null
            val codec = ScreenCodec(outgoing)
            val decoded = ids.toList().mapIndexedNotNull { i, id ->
                runCatching { b.getStringArrayList("s$i")?.let(codec::decode) }.getOrNull()?.let { Entry(it, id) }
            }
            val entries = decoded.filterNot { e ->
                e.screen is Screen.Share && e.screen.sources.isEmpty() && e.screen.tooLarge + e.screen.unreadable == 0
            }.toMutableList()
            if (entries.isEmpty()) return null
            var next = maxOf(b.getLong("next", 0), (ids.maxOrNull() ?: 0) + 1)
            if (entries.first().screen != Screen.Machines) entries.add(0, Entry(Screen.Machines, next++))
            return Navigator(entries, next)
        }
    }
}

// La pile appartient à l'activité, pas à sa vue : elle survit à une
// rotation avec ses ViewModels, et à la recréation du processus par l'état
// enregistré.
//
// Elle porte aussi l'import d'un partage reçu : la copie survit à une
// rotation, et les URI en attente sont enregistrées pour reprendre la copie
// après la recréation du processus.
class NavViewModel(application: Application, private val handle: SavedStateHandle) : AndroidViewModel(application) {
    private val outgoing = outgoingDir(application.filesDir)
    val nav: Navigator = Navigator.restore(handle.get<Bundle>(KEY), outgoing) ?: Navigator(Screen.Machines)

    init {
        handle.setSavedStateProvider(KEY) { nav.saveState(outgoing) }
        nav.onDiscard = { l -> l.forEach { deleteCopy(File(it.path), outgoing) } }
        val pending = pending()
        pending.keySet().forEach { batch -> pending.getStringArrayList(batch)?.let { import(batch, it.map(Uri::parse)) } }
    }

    // Imports en attente, un lot par partage reçu : chaque lot est retiré
    // à sa propre fin, sans toucher aux autres.
    private fun pending(): Bundle = handle.get<Bundle>(PENDING) ?: Bundle()

    private fun updatePending(change: Bundle.() -> Unit) {
        handle[PENDING] = Bundle(pending()).apply(change)
    }

    // Copie les contenus partagés, puis ouvre l'écran de partage. Une copie
    // interrompue par la fin de l'activité ne laisse rien (keepGoing).
    //
    // [redelivered] : intent de lancement d'une activité recréée (rotation,
    // fin du processus). Android lui rend toujours son intent d'origine,
    // jamais un nouveau partage : s'il a déjà été importé, il ne l'est pas
    // de nouveau. Un nouveau partage arrive à une activité neuve ou par
    // onNewIntent, et il est toujours importé, même pour le même contenu.
    fun importShared(uris: List<Uri>, redelivered: Boolean = false) {
        if (uris.isEmpty()) return
        val key = uris.joinToString("\n")
        if (redelivered && handle.get<String>(LAUNCHED) == key) return
        handle[LAUNCHED] = key
        val batch = UUID.randomUUID().toString()
        updatePending { putStringArrayList(batch, ArrayList(uris.map(Uri::toString))) }
        import(batch, uris)
    }

    private fun import(batch: String, uris: List<Uri>) {
        viewModelScope.launch {
            val job = coroutineContext[Job]
            val outcome = withContext(Dispatchers.IO) { importAttachments(getApplication(), uris) { job?.isActive != false } }
            updatePending { remove(batch) }
            // Même sans aucun fichier copié, l'écran de partage dit ce qui a échoué.
            nav.push(Screen.Share(outcome.sources, outcome.tooLarge, outcome.unreadable))
        }
    }

    // L'activité se termine : les partages restés sans destination sont
    // abandonnés.
    override fun onCleared() {
        nav.pendingShares().forEach { deleteCopy(File(it.path), outgoing) }
        nav.clear()
    }

    companion object {
        const val KEY = "teskatl.nav"
        const val PENDING = "teskatl.share.pending"
        const val LAUNCHED = "teskatl.share.launched"
    }
}

// Encodage d'un écran en liste de chaînes : nom, puis champs dans l'ordre.
// Avec [outgoing], le chemin d'une copie est relatif à ce répertoire ; au
// décodage, une copie absente ou hors du répertoire est écartée.
internal class ScreenCodec(private val outgoing: File? = null) {
    private companion object {
        const val NULL = "\u0000"
    }

    fun encode(s: Screen): List<String> = when (s) {
        Screen.Machines -> listOf("machines")
        is Screen.Pairing -> listOf("pairing", s.qrPayload ?: NULL)
        is Screen.Sessions -> listOf("sessions", s.machineId)
        is Screen.AccessDenied -> listOf("denied", s.machineId)
        is Screen.Conversation -> listOf("conversation") + ref(s.ref) + sources(s.attachments)
        is Screen.ToolDetail -> listOf("tool") + ref(s.ref) + s.callId
        is Screen.Approval -> listOf("approval") + ref(s.ref) + s.approvalId
        is Screen.Questions -> listOf("questions") + ref(s.ref) + s.id
        is Screen.Models -> listOf("models") + ref(s.ref)
        is Screen.Files -> listOf("files") + ref(s.ref)
        Screen.Queue -> listOf("queue")
        Screen.Settings -> listOf("settings")
        Screen.Relays -> listOf("relays")
        is Screen.MachineSettings -> listOf("machine-settings", s.machineId)
        is Screen.Share -> listOf("share", s.tooLarge.toString(), s.unreadable.toString()) + sources(s.sources)
    }

    fun decode(l: List<String>): Screen? = runCatching {
        val f = l.drop(1)
        when (l.first()) {
            "machines" -> Screen.Machines
            "pairing" -> Screen.Pairing(f[0].takeIf { it != NULL })
            "sessions" -> Screen.Sessions(f[0])
            "denied" -> Screen.AccessDenied(f[0])
            "conversation" -> Screen.Conversation(ref(f), readSources(f.drop(2)))
            "tool" -> Screen.ToolDetail(ref(f), f[2])
            "approval" -> Screen.Approval(ref(f), f[2])
            "questions" -> Screen.Questions(ref(f), f[2])
            "models" -> Screen.Models(ref(f))
            "files" -> Screen.Files(ref(f))
            "queue" -> Screen.Queue
            "settings" -> Screen.Settings
            "relays" -> Screen.Relays
            "machine-settings" -> Screen.MachineSettings(f[0])
            "share" -> Screen.Share(readSources(f.drop(2)), f[0].toInt(), f[1].toInt())
            else -> null
        }
    }.getOrNull()

    private fun ref(r: SessionRef) = listOf(r.machineId, r.sessionId)
    private fun ref(f: List<String>) = SessionRef(f[0], f[1])

    private fun sources(l: List<AttachmentSource>) = l.mapNotNull { s -> key(s.path)?.let { listOf(it, s.name, s.size.toString(), s.mimeType ?: NULL) } }.flatten()
    private fun readSources(f: List<String>) = f.chunked(4).mapNotNull { c ->
        path(c[0])?.let { AttachmentSource(it, c[1], c[2].toLong(), c[3].takeIf { m -> m != NULL }) }
    }

    private fun key(path: String): String? {
        val root = outgoing?.canonicalFile ?: return path
        val f = File(path).canonicalFile
        return f.relativeToOrNull(root)?.path?.takeIf { !it.startsWith("..") && it.isNotEmpty() }
    }

    private fun path(key: String): String? {
        val root = outgoing?.canonicalFile ?: return key
        val f = File(root, key).canonicalFile
        if (f.relativeToOrNull(root)?.path?.startsWith("..") != false || !f.isFile) return null
        return f.path
    }
}

@Composable
fun TeskatlApp(repo: TeskatlRepository, nav: Navigator, fixedNow: Instant? = null) {
    var now by androidx.compose.runtime.remember { mutableStateOf(fixedNow ?: Instant.now()) }
    if (fixedNow == null) {
        LaunchedEffect(Unit) {
            while (true) {
                delay(1000)
                now = Instant.now()
            }
        }
    }
    BackHandler(enabled = nav.stack.size > 1) { nav.pop() }
    val holder = rememberSaveableStateHolder()
    val entry = nav.top
    CompositionLocalProvider(LocalNow provides now) {
        Box(Modifier.fillMaxSize().background(Teskatl.colors.surface).safeDrawingPadding()) {
            holder.SaveableStateProvider(entry.id) {
                CompositionLocalProvider(LocalViewModelStoreOwner provides entry) {
                    Route(entry.screen, repo, nav)
                }
            }
        }
    }
}

@Composable
private fun Route(screen: Screen, repo: TeskatlRepository, nav: Navigator) {
    when (screen) {
        Screen.Machines -> MachinesRoute(repo, nav)
        is Screen.Pairing -> PairingRoute(repo, nav, screen.qrPayload)
        is Screen.Sessions -> SessionsRoute(repo, nav, screen.machineId)
        is Screen.AccessDenied -> AccessDeniedRoute(repo, nav, screen.machineId)
        is Screen.Conversation -> ConversationRoute(repo, nav, screen.ref, screen.attachments)
        is Screen.ToolDetail -> ToolDetailRoute(repo, nav, screen.ref, screen.callId)
        is Screen.Approval -> ApprovalDetailRoute(repo, nav, screen.ref, screen.approvalId)
        is Screen.Questions -> QuestionsRoute(repo, nav, screen.ref, screen.id)
        is Screen.Models -> ModelsRoute(repo, nav, screen.ref)
        is Screen.Files -> FilesRoute(repo, nav, screen.ref)
        Screen.Queue -> QueueRoute(repo, nav)
        Screen.Settings -> SettingsRoute(repo, nav)
        Screen.Relays -> RelaysRoute(repo, nav)
        is Screen.MachineSettings -> MachineSettingsRoute(repo, nav, screen.machineId)
        is Screen.Share -> ShareRoute(repo, nav, screen)
    }
}
