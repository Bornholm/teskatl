package org.teskatl.app.ui.models

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.core.CoreException
import org.teskatl.app.data.core.toFailure
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.Machine
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.ModelPage
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.conversation.sessionLink

// Ce que devient un changement demandé.
sealed interface Change {
    data object Idle : Change

    // [target] : identifiant du modèle ou niveau demandé.
    data class InFlight(val target: String) : Change
    data class Applied(val level: Boolean) : Change
    data class Refused(val reason: Failure) : Change

    // Issue inconnue ; [checked] : la machine a redit le modèle en vigueur, ou
    // n'a pas pu ; null tant qu'elle est interrogée.
    data class Unsure(val checked: Boolean?) : Change
}

data class ModelList(
    val query: String = "",
    val models: List<ModelInfo> = emptyList(),
    val total: Int = 0,
    val loading: Boolean = true,
    // La réponse se fait attendre.
    val slow: Boolean = false,
    val failure: Failure? = null,
    // Rang, pour la machine, du modèle qui suit : ceux qu'elle répète d'une
    // page à l'autre ne sont montrés qu'une fois.
    val next: Int = models.size,
) {
    val more get() = next < total
}

data class ModelsUiState(
    val session: Session? = null,
    val machine: Machine? = null,
    val link: Link = Link.OK,
    val text: String = "",
    val list: ModelList = ModelList(),
    val recent: List<ModelInfo> = emptyList(),
    val change: Change = Change.Idle,
) {
    private val ready get() = link == Link.OK && change !is Change.InFlight
    val canModel get() = ready && session?.can(Capability.MODELS) == true
    val canReason get() = ready && session?.can(Capability.REASONING) == true
    val turnActive get() = session?.state == SessionState.RUNNING || session?.state == SessionState.AWAITING_APPROVAL
}

// Sections de la liste. Une recherche rend une liste simple, dans l'ordre de
// la machine.
data class ModelSection(val kind: Kind, val provider: String, val models: List<ModelInfo>) {
    enum class Kind { CURRENT, RECENT, FAVORITES, PROVIDER, RESULTS }
}

// Un modèle n'est montré qu'une fois : au premier endroit où il a sa place.
// Les fournisseurs gardent l'ordre de la machine ; une page qui suit prolonge
// le dernier ou en ouvre d'autres, sans rien déplacer.
fun modelSections(list: ModelList, recent: List<ModelInfo>, current: String?): List<ModelSection> {
    if (list.query.isNotEmpty()) return listOf(ModelSection(ModelSection.Kind.RESULTS, "", list.models)).filter { it.models.isNotEmpty() }
    val byId = list.models.associateBy { it.id }
    val shown = mutableSetOf<String>()
    fun take(l: List<ModelInfo>) = l.filter { shown.add(it.id) }
    val out = mutableListOf<ModelSection>()
    fun section(kind: ModelSection.Kind, l: List<ModelInfo>, provider: String = "") = take(l).takeIf { it.isNotEmpty() }?.let { out += ModelSection(kind, provider, it) }
    section(ModelSection.Kind.CURRENT, listOfNotNull(current?.let { byId[it] ?: ModelInfo(it) }))
    section(ModelSection.Kind.RECENT, recent.map { byId[it.id] ?: it })
    section(ModelSection.Kind.FAVORITES, list.models.filter { it.favorite })
    val rest = list.models.filter { it.id !in shown }
    var i = 0
    while (i < rest.size) {
        val p = rest[i].provider
        val run = rest.subList(i, rest.size).takeWhile { it.provider == p }
        section(ModelSection.Kind.PROVIDER, run, p)
        i += run.size
    }
    return out
}

private const val SEARCH_WAIT_MS = 300L
private const val SLOW_MS = 5_000L
private const val BUSY_RETRY_MS = 1_000L

@OptIn(ExperimentalCoroutinesApi::class)
class ModelsViewModel(private val repo: TeskatlRepository, private val ref: SessionRef) : ViewModel() {
    private val text = MutableStateFlow("")
    private val list = MutableStateFlow(ModelList())
    private val change = MutableStateFlow<Change>(Change.Idle)
    private var loading: Job? = null

    private val recent = repo.session(ref).map { it?.agent?.name }.distinctUntilChanged()
        .flatMapLatest { if (it == null) flowOf(emptyList()) else repo.recentModels(ref.machineId, it) }

    private val context = combine(repo.session(ref), repo.machine(ref.machineId), repo.network, recent) { s, m, n, r ->
        ModelsUiState(session = s, machine = m, link = s?.let { sessionLink(it, m, n) } ?: Link.UNREACHABLE, recent = r)
    }

    val state: StateFlow<ModelsUiState> = combine(context, text, list, change) { ctx, t, l, c -> ctx.copy(text = t, list = l, change = c) }
        .stateIn(viewModelScope, SharingStarted.Eagerly, ModelsUiState())

    init {
        // La liste ne se demande qu'une fois la session joignable et si elle
        // la permet ; elle repart après une coupure.
        viewModelScope.launch {
            context.map { it.session != null && it.link == Link.OK && it.session.can(Capability.MODELS) }.distinctUntilChanged().collect { ok ->
                if (ok && list.value.models.isEmpty()) load(text.value.trim(), 0)
                else if (!ok) list.update { it.copy(loading = false) }
            }
        }
    }

    // La machine cherche : une saisie en cours attend un instant, et une
    // recherche remplacée ne répond plus.
    fun search(value: String) {
        text.value = value
        val query = value.trim()
        if (query == list.value.query && list.value.failure == null) return
        load(query, SEARCH_WAIT_MS)
    }

    // Reprend là où la lecture a échoué, sans perdre les pages lues.
    fun retry() {
        val l = list.value
        if (l.models.isNotEmpty() && l.query == text.value.trim()) fetch(l.query, l.next, 0) else load(text.value.trim(), 0)
    }

    fun more() {
        val l = list.value
        if (!l.loading && l.more && l.failure == null) fetch(l.query, l.next, 0)
    }

    private fun load(query: String, wait: Long) {
        list.value = ModelList(query)
        fetch(query, 0, wait)
    }

    private fun fetch(query: String, offset: Int, wait: Long) {
        loading?.cancel()
        list.update { it.copy(loading = true, slow = false, failure = null) }
        loading = viewModelScope.launch {
            delay(wait)
            val slow = launch {
                delay(SLOW_MS)
                list.update { it.copy(slow = true) }
            }
            val r = try {
                ask(query, offset)
            } finally {
                slow.cancel()
            }
            r.onSuccess { page ->
                list.update { l ->
                    // Une liste qui a changé entre deux pages peut répéter un
                    // modèle, ou en annoncer plus qu'elle n'en rend.
                    val known = l.models.mapTo(HashSet()) { it.id }
                    val all = l.models + page.models.filter { known.add(it.id) }
                    val next = offset + page.models.size
                    l.copy(models = all, next = next, total = if (page.models.isEmpty()) next else page.total, loading = false, slow = false)
                }
            }.onFailure { e ->
                list.update { it.copy(loading = false, slow = false, failure = (e as? CoreException)?.toFailure() ?: Failure.of("internal", e.message)) }
            }
        }
    }

    // Machine encombrée : passager, redemandé quelques fois.
    private suspend fun ask(query: String, offset: Int): Result<ModelPage> {
        var r = repo.models(ref, query, offset)
        var wait = BUSY_RETRY_MS
        while (((r.exceptionOrNull() as? CoreException)?.code == FailureCode.BUSY.wire) && wait <= BUSY_RETRY_MS * 4) {
            delay(wait)
            wait *= 2
            r = repo.models(ref, query, offset)
        }
        return r
    }

    fun setModel(m: ModelInfo) {
        if (!state.value.canModel || m.id == state.value.session?.model) return
        apply(m.id, level = false) { repo.setModel(ref, m) }
    }

    fun setLevel(level: String) {
        if (!state.value.canReason || level == state.value.session?.reasoning?.level) return
        apply(level, level = true) { repo.setReasoning(ref, level) }
    }

    private fun apply(target: String, level: Boolean, send: suspend () -> ChangeResult) {
        if (change.value is Change.InFlight) return
        change.value = Change.InFlight(target)
        viewModelScope.launch {
            // Quitter l'écran n'annule ni un changement parti, ni la relève qui
            // le montre à la conversation. L'issue se dit avant la relève : une
            // machine lente ne bloque pas le changement suivant.
            withContext(NonCancellable) {
                val r = send()
                val refused = (r as? ChangeResult.Refused)?.reason
                val said = when {
                    refused == null -> Change.Applied(level)
                    (refused as? Failure.Known)?.kind in UNKNOWN -> Change.Unsure(checked = null)
                    else -> Change.Refused(refused)
                }
                change.value = said
                if (said is Change.Refused) return@withContext
                val refreshed = repo.refreshSession(ref)
                if (said is Change.Unsure) change.compareAndSet(said, Change.Unsure(refreshed))
            }
        }
    }

    private companion object {
        val UNKNOWN = setOf(FailureCode.RESULT_UNKNOWN, FailureCode.NOT_CONFIRMED, FailureCode.COMMAND_TIMEOUT)
    }
}
