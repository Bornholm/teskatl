package org.teskatl.app.ui.machines

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.ui.BrandMark
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.ChipTone
import org.teskatl.app.ui.ExtendedFab
import org.teskatl.app.ui.FAB_HEIGHT
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.InlineCode
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.StatusChip
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.dayTime
import org.teskatl.app.ui.relativeTime
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.ui.updates.UpdateStrip
import org.teskatl.app.ui.updates.rememberUpdate
import org.teskatl.app.updates.Release

data class MachinesUiState(
    val machines: List<Machine> = emptyList(),
    val network: NetworkState = NetworkState.ONLINE,
    val loaded: Boolean = false,
    val core: CoreHealth = CoreHealth.Ready,
)

class MachinesViewModel(private val repo: TeskatlRepository) : ViewModel() {
    val state: StateFlow<MachinesUiState> = combine(repo.machines, repo.network, repo.coreHealth) { m, n, h -> MachinesUiState(m, n, true, h) }
        .stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), MachinesUiState())

    fun reconnect(id: String) {
        viewModelScope.launch { repo.reconnect(id) }
    }

    fun retryCore() {
        viewModelScope.launch { repo.retryCore() }
    }
}

@Composable
fun MachinesRoute(repo: TeskatlRepository, nav: Navigator) {
    val vm = viewModel { MachinesViewModel(repo) }
    val state by vm.state.collectAsStateWithLifecycle()
    val update = rememberUpdate()
    if (!state.loaded) return
    MachinesScreen(
        state,
        onOpen = { m ->
            nav.push(if (m.connection == ConnectionState.ACCESS_DENIED) Screen.AccessDenied(m.id) else Screen.Sessions(m.id))
        },
        onAdd = { nav.push(Screen.Pairing()) },
        onSettings = { nav.push(Screen.Settings) },
        onRetry = vm::reconnect,
        onRepair = { nav.push(Screen.Pairing()) },
        onRetryCore = vm::retryCore,
        update = update?.state?.takeIf { !it.postponed }?.available,
        onUpdate = { update?.open() },
    )
}

@Composable
fun MachinesScreen(
    state: MachinesUiState,
    onOpen: (Machine) -> Unit,
    onAdd: () -> Unit,
    onSettings: () -> Unit,
    onRetry: (String) -> Unit,
    onRepair: () -> Unit,
    onRetryCore: () -> Unit = {},
    // Nouvelle version de l'application à proposer.
    update: Release? = null,
    onUpdate: () -> Unit = {},
) {
    val core = state.core as? CoreHealth.Unavailable
    if (state.machines.isEmpty()) {
        Column(Modifier.fillMaxSize()) {
            if (core != null) CoreStrip(core, onRetryCore)
            if (update != null) UpdateStrip(update, onUpdate)
            Box(Modifier.weight(1f)) { NoMachineScreen(onAdd, onSettings) }
        }
        return
    }
    Box(Modifier.fillMaxSize()) {
        Column(Modifier.fillMaxSize()) {
            TopBar(stringResource(R.string.machines_title)) {
                IconBtn(TkIcons.Settings, stringResource(R.string.action_settings), onSettings)
            }
            if (core != null) CoreStrip(core, onRetryCore)
            if (state.network == NetworkState.OFFLINE) OfflineStrip()
            if (update != null) UpdateStrip(update, onUpdate)
            LazyColumn(
                Modifier.fillMaxSize(),
                // Le dernier élément défile au-dessus du bouton flottant : hauteur du
                // bouton, sa marge basse, et un écart.
                contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = FAB_HEIGHT + FAB_MARGIN + 32.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                items(state.machines, key = { it.id }) { m ->
                    MachineCard(m, { onOpen(m) }, { onRetry(m.id) }, onRepair)
                }
            }
        }
        ExtendedFab(
            stringResource(R.string.machines_add), TkIcons.Plus, onAdd,
            Modifier.align(Alignment.BottomEnd).padding(end = 16.dp, bottom = FAB_MARGIN),
        )
    }
}

private val FAB_MARGIN = 24.dp

@Composable
private fun OfflineStrip() {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(horizontal = 16.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Offline, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
        Text(stringResource(R.string.machines_offline), style = Teskatl.type.label, color = c.onSurface)
    }
}

// Cœur local indisponible : l'application ne montre plus que ce qu'elle a
// en mémoire. Une reprise est programmée ; l'utilisateur peut la devancer.
@Composable
private fun CoreStrip(core: CoreHealth.Unavailable, onRetry: () -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(start = 16.dp, end = 4.dp, top = 8.dp, bottom = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Warning, null, Modifier.size(18.dp), tint = c.error)
        Column(Modifier.weight(1f)) {
            Text(stringResource(R.string.core_unavailable), style = Teskatl.type.labelStrong, color = c.onSurface)
            core.nextAttempt?.let { Text(stringResource(R.string.core_next_attempt, dayTime(it)), style = Teskatl.type.label, color = c.onSurfaceVariant) }
        }
        PillButton(stringResource(R.string.action_retry), onRetry, kind = BtnKind.TEXT)
    }
}

// Libellé, icône et couleur d'un état de connexion (jamais la couleur seule).
data class ConnectionLook(val label: String, val icon: ImageVector, val color: Color)

@Composable
fun connectionLook(state: ConnectionState): ConnectionLook {
    val c = Teskatl.colors
    return when (state) {
        ConnectionState.CONNECTED_DIRECT -> ConnectionLook(stringResource(R.string.connection_direct), TkIcons.Check, c.primary)
        ConnectionState.CONNECTED_RELAYED -> ConnectionLook(stringResource(R.string.connection_relayed), TkIcons.Relay, c.primary)
        ConnectionState.RECONNECTING -> ConnectionLook(stringResource(R.string.connection_reconnecting), TkIcons.Retry, c.onSurfaceVariant)
        ConnectionState.UNREACHABLE -> ConnectionLook(stringResource(R.string.connection_unreachable), TkIcons.Offline, c.error)
        ConnectionState.ACCESS_DENIED -> ConnectionLook(stringResource(R.string.connection_denied), TkIcons.Lock, c.error)
    }
}

@Composable
fun MachineCard(m: Machine, onOpen: () -> Unit, onRetry: () -> Unit, onRepair: () -> Unit) {
    val c = Teskatl.colors
    val look = connectionLook(m.connection)
    CardBox(
        Modifier.fillMaxWidth().clip(RoundedCornerShape(16.dp)).clickable(role = Role.Button, onClick = onOpen),
        padding = PaddingValues(16.dp),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(Modifier.semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                Box(Modifier.size(40.dp).clip(CircleShape).background(c.surfaceContainerHigh), contentAlignment = Alignment.Center) {
                    Icon(TkIcons.Desktop, null, Modifier.size(22.dp), tint = c.onSurface)
                }
                Column(Modifier.weight(1f)) {
                    Text(m.localName, style = Teskatl.type.listTitle, color = c.onSurface)
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
                        Text(look.label, style = Teskatl.type.button, color = look.color)
                    }
                }
                Icon(TkIcons.ChevronRight, null, Modifier.size(20.dp), tint = c.onSurfaceVariant)
            }
            when (m.connection) {
                ConnectionState.CONNECTED_DIRECT, ConnectionState.CONNECTED_RELAYED -> FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    // Avant la première relève, le nombre n'est pas connu :
                    // pas de « 0 session » trompeur.
                    m.activeSessions?.let { n -> StatusChip(pluralStringResource(R.plurals.machine_active_sessions, n, n)) }
                    if (m.pendingApprovals > 0) {
                        StatusChip(
                            pluralStringResource(R.plurals.machine_pending_approvals, m.pendingApprovals, m.pendingApprovals),
                            TkIcons.Warning, ChipTone.ATTENTION,
                        )
                    }
                }
                ConnectionState.RECONNECTING -> FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    StatusChip(pluralStringResource(R.plurals.machine_sessions, m.knownSessions, m.knownSessions))
                    m.lastSync?.let {
                        Text(stringResource(R.string.machine_cached_synced, relativeTime(it)), style = Teskatl.type.label, color = c.onSurfaceVariant)
                    }
                }
                ConnectionState.UNREACHABLE -> {
                    Text(
                        stringResource(R.string.machine_unreachable_detail, m.lastSync?.let { dayTime(it) } ?: stringResource(R.string.never)),
                        style = Teskatl.type.label, color = c.onSurfaceVariant,
                    )
                    Row { PillButton(stringResource(R.string.action_retry), onRetry, kind = BtnKind.TONAL, icon = TkIcons.Retry) }
                }
                ConnectionState.ACCESS_DENIED -> {
                    Text(stringResource(R.string.machine_denied_detail), style = Teskatl.type.label, color = c.onSurfaceVariant)
                    Row { PillButton(stringResource(R.string.action_pair_again), onRepair, kind = BtnKind.TONAL, icon = TkIcons.Qr) }
                }
            }
        }
    }
}

// Écran sans machine : la marque, une phrase, une action.
@Composable
fun NoMachineScreen(onAdd: () -> Unit, onSettings: () -> Unit) {
    val c = Teskatl.colors
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.machines_title)) {
            IconBtn(TkIcons.Settings, stringResource(R.string.action_settings), onSettings)
        }
        Column(
            Modifier.weight(1f).fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Column(
                Modifier.fillMaxWidth().padding(top = 48.dp, start = 8.dp, end = 8.dp, bottom = 8.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                BrandMark()
                Text(stringResource(R.string.machines_empty_title), style = Teskatl.type.screenTitle, color = c.onSurface, textAlign = TextAlign.Center)
                Text(stringResource(R.string.machines_empty_body), style = Teskatl.type.body, color = c.onSurfaceVariant, textAlign = TextAlign.Center)
            }
            Spacer(Modifier.weight(1f))
            CommandHint(R.string.machines_empty_hint_before, R.string.machines_empty_hint_after)
        }
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp)) {
            PillButton(stringResource(R.string.machines_add), onAdd, Modifier.fillMaxWidth(), icon = TkIcons.Plus)
        }
    }
}

// Phrase qui cite la commande `teskatl pair`.
@Composable
fun CommandHint(before: Int, after: Int, color: Color = Teskatl.colors.onSurfaceVariant, small: Boolean = true) {
    FlowRow(itemVerticalAlignment = Alignment.CenterVertically, modifier = Modifier.semantics(mergeDescendants = true) {}) {
        val style = if (small) Teskatl.type.label else Teskatl.type.body
        stringResource(before).split(' ').filter { it.isNotEmpty() }.forEach { Text("$it ", style = style, color = color) }
        InlineCode("teskatl pair")
        val a = stringResource(after)
        val words = a.split(' ').filter { it.isNotEmpty() }
        words.forEachIndexed { i, w ->
            val glued = i == 0 && (w.startsWith(".") || w.startsWith(","))
            Text((if (i == 0 && !glued) " " else "") + w + " ", style = style, color = color)
        }
    }
}

// Accès refusé : explication et action d'appairage (12.5).
@Composable
fun AccessDeniedRoute(repo: TeskatlRepository, nav: Navigator, machineId: String) {
    val machine by repo.machine(machineId).collectAsStateWithLifecycle(null)
    val scope = rememberCoroutineScope()
    val m = machine ?: return
    AccessDeniedScreen(
        m,
        onBack = { nav.pop() },
        onRepair = { nav.push(Screen.Pairing()) },
        onHistory = { nav.push(Screen.Sessions(m.id)) },
        onForget = {
            scope.launch {
                repo.forgetMachine(m.id, requestRevocation = false)
                nav.pop()
            }
        },
    )
}

@Composable
fun AccessDeniedScreen(m: Machine, onBack: () -> Unit, onRepair: () -> Unit, onHistory: () -> Unit, onForget: () -> Unit) {
    val c = Teskatl.colors
    Column(Modifier.fillMaxSize()) {
        TopBar(m.localName, TkIcons.Back, stringResource(R.string.back_to_machines), onBack, subtitle = {
            Icon(TkIcons.Lock, null, Modifier.size(14.dp), tint = c.error)
            Text(stringResource(R.string.connection_denied), style = Teskatl.type.label, color = c.onSurfaceVariant)
        })
        Column(Modifier.weight(1f).padding(horizontal = 16.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            ResultHeader(TkIcons.Lock, c.error, stringResource(R.string.connection_denied), stringResource(R.string.denied_body, m.localName))
            CardBox(Modifier.fillMaxWidth(), radius = 12.dp, padding = PaddingValues(horizontal = 16.dp, vertical = 12.dp)) {
                Text(stringResource(R.string.denied_available_title), style = Teskatl.type.button, color = c.onSurface)
                Spacer(Modifier.height(4.dp))
                Text(
                    stringResource(R.string.denied_available_history, m.lastSync?.let { dayTime(it) } ?: stringResource(R.string.never)),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                )
                Spacer(Modifier.height(4.dp))
                Text(stringResource(R.string.denied_available_send), style = Teskatl.type.label, color = c.onSurfaceVariant)
            }
        }
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            PillButton(stringResource(R.string.action_pair_again), onRepair, Modifier.fillMaxWidth(), icon = TkIcons.Qr)
            PillButton(stringResource(R.string.denied_history), onHistory, Modifier.fillMaxWidth(), kind = BtnKind.OUTLINED)
            PillButton(stringResource(R.string.forget_machine), onForget, Modifier.fillMaxWidth(), kind = BtnKind.TEXT)
        }
    }
}

// En-tête des écrans de résultat : icône ronde, titre, texte.
@Composable
fun ResultHeader(icon: ImageVector, tint: Color, title: String, body: String) {
    val c = Teskatl.colors
    Column(
        Modifier.fillMaxWidth().padding(top = 32.dp, start = 8.dp, end = 8.dp, bottom = 8.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        org.teskatl.app.ui.ResultIcon(icon, tint)
        Text(title, style = Teskatl.type.screenTitle, color = c.onSurface, textAlign = TextAlign.Center)
        Text(body, style = Teskatl.type.body, color = c.onSurfaceVariant, textAlign = TextAlign.Center)
    }
}
