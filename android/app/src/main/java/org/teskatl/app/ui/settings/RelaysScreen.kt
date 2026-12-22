package org.teskatl.app.ui.settings

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.RelayAddress
import org.teskatl.app.model.Settings
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.theme.Size
import org.teskatl.app.ui.theme.Teskatl

// Une adresse réglée. [info] : ce qu'elle a donné, null tant que le cœur ne
// l'a pas dit. [relay] et [rendezvous] : ce à quoi elle sert ; les deux pour
// une adresse ajoutée ici.
data class RelayRow(
    val address: String,
    val relay: Boolean = true,
    val rendezvous: Boolean = true,
    val info: RelayAddress? = null,
    val checking: Boolean = false,
    // Réglée, mais refusée par le cœur, qui s'en passe.
    val unused: Boolean = false,
)

data class RelaysUiState(
    val rows: List<RelayRow> = emptyList(),
    val input: String = "",
    // Lecture de l'adresse saisie en cours.
    val adding: Boolean = false,
    // Pourquoi l'adresse saisie n'a pas été ajoutée.
    val refused: RelayAddress? = null,
    // Le dernier changement n'a pas pu être écrit.
    val notSaved: Boolean = false,
    val loaded: Boolean = false,
) {
    val canAdd get() = input.isNotBlank() && !adding

    // Un site qui ne répond pas maintenant peut répondre plus tard : le cœur
    // le relit. Une adresse mal formée ne servira jamais.
    val canAddAnyway get() = !adding && refused != null && (refused.site || !refused.checked) && !refused.malformed
}

val Settings.relayAddresses get() = (relays + rendezvous).distinct()

class RelaysViewModel(private val repo: TeskatlRepository) : ViewModel() {
    private data class Local(
        val input: String = "",
        val adding: Boolean = false,
        val refused: RelayAddress? = null,
        val notSaved: Boolean = false,
        val infos: Map<String, RelayAddress> = emptyMap(),
        val checking: Set<String> = emptySet(),
    )

    private val local = MutableStateFlow(Local())
    private var adding: Job? = null

    // Un site muet occupe un appel plusieurs secondes : peu à la fois.
    private val reads = Semaphore(MAX_READS)

    val state: StateFlow<RelaysUiState> = combine(repo.settings, local, repo.coreHealth, repo.unusedRelays) { s, l, health, unused ->
        RelaysUiState(
            s.relayAddresses.map { RelayRow(it, it in s.relays, it in s.rendezvous, l.infos[it] ?: if (health == CoreHealth.Ready) null else unchecked(it), it in l.checking, it in unused) },
            l.input, l.adding, l.refused, l.notSaved, true,
        )
    }.stateIn(viewModelScope, SharingStarted.Eagerly, RelaysUiState())

    init {
        // Chaque fois que le cœur est prêt : la dernière réponse connue
        // d'abord ; ce qu'il n'a pas encore lu, ou ne connaît pas, est lu
        // maintenant, comme une saisie restée sans vérification.
        viewModelScope.launch {
            repo.coreHealth.map { it == CoreHealth.Ready }.distinctUntilChanged().filter { it }.collect {
                val known = repo.relays().associateBy { it.address }
                local.update { l -> l.copy(infos = known + l.infos.filterValues { it.checked }) }
                repo.settings.first().relayAddresses.forEach { a ->
                    val r = local.value.infos[a]
                    if (r == null || r.site && r.fetchedAt == null && r.failure == null) check(a)
                }
                if (local.value.refused?.checked == false) add()
            }
        }
    }

    private fun unchecked(a: String) = RelayAddress(a, site = !a.startsWith("/"), checked = false)

    // Une saisie modifiée rend sans objet la lecture de la précédente.
    fun edit(value: String) {
        adding?.cancel()
        local.update { it.copy(input = value, adding = false, refused = null, notSaved = false) }
    }

    fun add() {
        val input = local.value.input.trim()
        if (input.isEmpty() || local.value.adding) return
        local.update { it.copy(adding = true, refused = null) }
        adding = viewModelScope.launch {
            val r = repo.resolveRelay(input)
            if (r.failure == null) save(r) else local.update { it.copy(adding = false, refused = r) }
        }
    }

    fun addAnyway() {
        val r = local.value.refused?.takeIf { state.value.canAddAnyway } ?: return
        local.update { it.copy(adding = true, refused = null) }
        adding = viewModelScope.launch { save(r) }
    }

    private suspend fun save(r: RelayAddress) {
        // D'abord ce qu'elle a donné : une saisie reprise pendant l'écriture
        // ne laisse pas une ligne sans état.
        local.update { it.copy(infos = it.infos + (r.address to r)) }
        val saved = write { it.copy(relays = (it.relays + r.address).distinct(), rendezvous = (it.rendezvous + r.address).distinct()) }
        local.update { it.copy(input = if (saved) "" else it.input, adding = false, refused = null) }
    }

    // Écrit les réglages, ou dit que ce n'est pas fait (stockage plein…).
    private suspend fun write(change: (Settings) -> Settings): Boolean {
        val saved = try {
            repo.updateSettings(change)
            true
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            false
        }
        local.update { it.copy(notSaved = !saved) }
        return saved
    }

    fun check(address: String) {
        if (address in local.value.checking) return
        local.update { it.copy(checking = it.checking + address) }
        viewModelScope.launch {
            val r = reads.withPermit { repo.resolveRelay(address) }
            // Ajoutée sans vérification, elle prend la forme que le cœur garde.
            val kept = if (r.checked && !r.malformed) r.address else address
            local.update { it.copy(checking = it.checking - address, infos = it.infos + (kept to r)) }
            if (kept != address) write { s ->
                fun List<String>.renamed() = map { if (it == address) kept else it }.distinct()
                s.copy(relays = s.relays.renamed(), rendezvous = s.rendezvous.renamed())
            }
        }
    }

    fun remove(address: String) {
        viewModelScope.launch { write { it.copy(relays = it.relays - address, rendezvous = it.rendezvous - address) } }
    }

    private companion object {
        const val MAX_READS = 3
    }
}

class RelaysActions(
    val edit: (String) -> Unit = {},
    val add: () -> Unit = {},
    val addAnyway: () -> Unit = {},
    val check: (String) -> Unit = {},
    val remove: (String) -> Unit = {},
)

@Composable
fun RelaysRoute(repo: TeskatlRepository, nav: Navigator) {
    val vm = viewModel { RelaysViewModel(repo) }
    val state by vm.state.collectAsStateWithLifecycle()
    RelaysScreen(state, { nav.pop() }, RelaysActions(vm::edit, vm::add, vm::addAnyway, vm::check, vm::remove))
}

@Composable
fun RelaysScreen(state: RelaysUiState, onBack: () -> Unit, actions: RelaysActions) {
    if (!state.loaded) return
    val c = Teskatl.colors
    var removing by rememberSaveable { mutableStateOf<String?>(null) }
    Column(Modifier.fillMaxSize().imePadding()) {
        TopBar(stringResource(R.string.relays_title), TkIcons.Back, stringResource(R.string.back_to_settings), onBack)
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Text(stringResource(R.string.relays_help), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(horizontal = 16.dp))
            Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                LabeledField(
                    stringResource(R.string.relays_address), state.input, actions.edit, onDone = actions.add,
                    error = state.refused?.checked == true,
                    keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                )
                when {
                    state.adding -> Status(TkIcons.Clock, stringResource(R.string.relays_checking), c.onSurfaceVariant)
                    state.refused?.checked == false -> Status(TkIcons.Clock, stringResource(R.string.relays_unchecked), c.attention)
                    state.refused != null -> Status(TkIcons.Warning, state.refused.failure?.let { failureText(it) }.orEmpty(), c.error)
                }
                if (state.notSaved) Status(TkIcons.Warning, stringResource(R.string.relays_not_saved), c.error)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    PillButton(stringResource(R.string.relays_add), actions.add, enabled = state.canAdd)
                    if (state.canAddAnyway) PillButton(stringResource(R.string.relays_add_anyway), actions.addAnyway, kind = BtnKind.TEXT)
                }
            }
            Column {
                if (state.rows.isEmpty()) {
                    Text(stringResource(R.string.relays_none), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(horizontal = 16.dp))
                }
                state.rows.forEach { Relay(it, actions) { removing = it.address } }
            }
        }
    }
    removing?.let { a ->
        AlertDialog(
            onDismissRequest = { removing = null },
            containerColor = c.surfaceContainerHigh,
            title = { Text(stringResource(R.string.relays_remove_title), style = Teskatl.type.screenTitle, color = c.onSurface) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(a, style = Teskatl.type.code, color = c.onSurface)
                    Text(stringResource(R.string.relays_remove_body), style = Teskatl.type.body, color = c.onSurfaceVariant)
                }
            },
            dismissButton = { PillButton(stringResource(R.string.action_cancel), { removing = null }, kind = BtnKind.TEXT) },
            confirmButton = {
                PillButton(stringResource(R.string.relays_remove), {
                    actions.remove(a)
                    removing = null
                }, kind = BtnKind.TEXT)
            },
        )
    }
}

@Composable
private fun Relay(row: RelayRow, actions: RelaysActions, onRemove: () -> Unit) {
    val c = Teskatl.colors
    val info = row.info
    Row(
        Modifier.fillMaxWidth().heightIn(min = Size.listRow).padding(start = 16.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(row.address, style = if (row.address.startsWith("/")) Teskatl.type.codeMeta else Teskatl.type.listBody, color = c.onSurface)
            val failure = info?.failure
            when {
                row.checking -> Status(TkIcons.Clock, stringResource(R.string.relays_checking), c.onSurfaceVariant)
                info == null -> Unit
                !info.checked -> Status(TkIcons.Clock, stringResource(R.string.relays_unchecked), c.attention)
                failure != null -> {
                    val kept = info.fetchedAt != null
                    Status(TkIcons.Warning, failureText(failure), if (kept) c.attention else c.error)
                    if (kept && !row.unused) Text(stringResource(R.string.relays_kept), style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
                info.site -> {
                    Status(TkIcons.Check, stringResource(if (info.relays.isEmpty()) R.string.relays_found_rendezvous else R.string.relays_found), c.primary)
                    (info.relays + info.rendezvous).map(::shortMultiaddr).distinct().forEach {
                        Text(it, style = Teskatl.type.codeMeta, color = c.onSurfaceVariant)
                    }
                }
                else -> Text(
                    stringResource(if (!row.rendezvous) R.string.relays_only_relay else if (!row.relay) R.string.relays_only_rendezvous else R.string.relays_direct),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                )
            }
            if (row.unused) Status(TkIcons.Warning, stringResource(R.string.relays_ignored), c.error)
        }
        if (info != null && !row.checking && (!info.checked || info.site && info.failure != null)) {
            IconBtn(TkIcons.Retry, stringResource(R.string.relays_check, row.address), { actions.check(row.address) }, tint = c.onSurfaceVariant)
        }
        IconBtn(TkIcons.Trash, stringResource(R.string.relays_remove_one, row.address), onRemove, tint = c.onSurfaceVariant)
    }
}

// L'icône et le texte portent l'état, la couleur ne fait que l'appuyer.
@Composable
private fun Status(icon: ImageVector, text: String, color: Color) {
    Row(
        Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.Top, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(icon, null, Modifier.size(20.dp), tint = color)
        Text(text, style = Teskatl.type.label, color = Teskatl.colors.onSurface)
    }
}

// L'identité du pair n'apprend rien à qui lit l'écran.
fun shortMultiaddr(a: String) = a.substringBefore("/p2p/")
