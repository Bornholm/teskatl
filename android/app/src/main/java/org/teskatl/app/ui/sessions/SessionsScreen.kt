package org.teskatl.app.ui.sessions

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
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
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionState
import org.teskatl.app.ui.AgentChip
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.SectionHeader
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.dayTime
import org.teskatl.app.ui.machines.connectionLook
import org.teskatl.app.ui.relativeTime
import org.teskatl.app.ui.sessionStateChip
import org.teskatl.app.ui.theme.Teskatl

// Ordre d'affichage de F-06 : quelqu'un est attendu (approbation, question,
// dialogue du terminal), en cours, en attente,
// indisponible ; à égalité, la plus récente d'abord. Les terminées à part.
fun sortSessions(sessions: List<Session>): Pair<List<Session>, List<Session>> {
    val rank = mapOf(
        SessionState.AWAITING_APPROVAL to 0, SessionState.RUNNING to 1, SessionState.IDLE to 2,
        SessionState.UNAVAILABLE to 3, SessionState.ENDED to 4,
    )
    val (ended, active) = sessions.partition { it.state == SessionState.ENDED }
    return active.sortedWith(compareBy<Session> { if (it.awaitsAnswer || it.awaitsTerminal) 0 else rank.getValue(it.state) }.thenByDescending { it.lastActivity }) to
        ended.sortedByDescending { it.endedAt ?: it.lastActivity }
}

data class SessionsUiState(
    val machine: Machine? = null,
    val active: List<Session> = emptyList(),
    val ended: List<Session> = emptyList(),
    val network: NetworkState = NetworkState.ONLINE,
    val loaded: Boolean = false,
)

class SessionsViewModel(private val repo: TeskatlRepository, private val machineId: String) : ViewModel() {
    val state: StateFlow<SessionsUiState> = combine(repo.machine(machineId), repo.sessions(machineId), repo.network) { m, s, n ->
        val (active, ended) = sortSessions(s)
        SessionsUiState(m, active, ended, n, true)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), SessionsUiState())

    fun reconnect() {
        viewModelScope.launch { repo.reconnect(machineId) }
    }
}

@Composable
fun SessionsRoute(repo: TeskatlRepository, nav: Navigator, machineId: String) {
    val vm = viewModel { SessionsViewModel(repo, machineId) }
    val state by vm.state.collectAsStateWithLifecycle()
    if (!state.loaded) return
    if (state.machine == null) {
        androidx.compose.runtime.LaunchedEffect(Unit) { nav.pop() }
        return
    }
    SessionsScreen(
        state,
        onBack = { nav.pop() },
        onOpen = { nav.push(Screen.Conversation(it.ref)) },
        onMachineSettings = { nav.push(Screen.MachineSettings(machineId)) },
        onReconnect = vm::reconnect,
    )
}

@Composable
fun SessionsScreen(
    state: SessionsUiState,
    onBack: () -> Unit,
    onOpen: (Session) -> Unit,
    onMachineSettings: () -> Unit,
    onReconnect: () -> Unit,
) {
    val c = Teskatl.colors
    val m = state.machine ?: return
    val look = connectionLook(m.connection)
    var menu by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize()) {
        TopBar(m.localName, TkIcons.Back, stringResource(R.string.back_to_machines), onBack, subtitle = {
            Icon(look.icon, null, Modifier.size(14.dp), tint = look.color)
            Text(look.label, style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1)
        }) {
            Box {
                IconBtn(TkIcons.More, stringResource(R.string.action_more), { menu = true })
                DropdownMenu(menu, { menu = false }, containerColor = c.surfaceContainerHigh) {
                    DropdownMenuItem({ Text(stringResource(R.string.machine_settings_title)) }, {
                        menu = false
                        onMachineSettings()
                    })
                    if (!m.connection.isConnected && m.connection != ConnectionState.ACCESS_DENIED) {
                        DropdownMenuItem({ Text(stringResource(R.string.action_reconnect)) }, {
                            menu = false
                            onReconnect()
                        })
                    }
                }
            }
        }
        if (m.connection == ConnectionState.UNREACHABLE || m.connection == ConnectionState.RECONNECTING || state.network == NetworkState.OFFLINE) {
            CacheBanner(m, state.network, onReconnect)
        }
        LazyColumn(
            Modifier.fillMaxSize(),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            if (state.active.isEmpty() && state.ended.isEmpty()) {
                item { Text(stringResource(R.string.sessions_empty), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(8.dp)) }
            }
            if (state.active.isNotEmpty()) {
                item { SectionHeader(stringResource(R.string.sessions_active), Modifier.padding(start = 4.dp, top = 8.dp)) }
                items(state.active, key = { it.id }) { SessionCard(it) { onOpen(it) } }
            }
            if (state.ended.isNotEmpty()) {
                item { SectionHeader(stringResource(R.string.sessions_ended), Modifier.padding(start = 4.dp, top = 8.dp)) }
                items(state.ended, key = { it.id }) { SessionCard(it) { onOpen(it) } }
            }
        }
    }
}

// Bandeau des données en cache : machine injoignable ou hors ligne.
@Composable
private fun CacheBanner(m: Machine, network: NetworkState, onReconnect: () -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Offline, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
        val sync = m.lastSync?.let { dayTime(it) } ?: stringResource(R.string.never)
        Text(
            if (network == NetworkState.OFFLINE) stringResource(R.string.sessions_offline, sync) else stringResource(R.string.sessions_cached, sync),
            style = Teskatl.type.label, color = c.onSurface, modifier = Modifier.weight(1f).padding(vertical = 8.dp),
        )
        if (m.connection == ConnectionState.UNREACHABLE && network == NetworkState.ONLINE) {
            org.teskatl.app.ui.TextAction(stringResource(R.string.action_retry), onReconnect, TkIcons.Retry)
        }
    }
}

@Composable
fun SessionCard(s: Session, onClick: () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(16.dp)
    val attention = s.state == SessionState.AWAITING_APPROVAL || s.awaitsAnswer || s.awaitsTerminal
    Column(
        Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(c.surfaceContainer)
            .border(2.dp, if (attention) c.attention else Color.Transparent, shape)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 10.dp)
            .semantics(mergeDescendants = true) {},
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(s.displayName, style = Teskatl.type.listTitle, color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            Text(relativeTime(s.endedAt ?: s.lastActivity), style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1)
        }
        Text(
            "${s.workingDirectory} · ${s.shortId}", style = Teskatl.type.codeMeta, color = c.onSurfaceVariant,
            maxLines = 1, overflow = TextOverflow.Ellipsis,
        )
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            AgentChip(s.agent.name)
            sessionStateChip(s)
        }
        // Ce que l'agent demande, sans ouvrir la conversation.
        val asks = when {
            s.awaitsAnswer -> s.questions.first().questions.first().text
            s.awaitsTerminal -> s.localPrompt?.title
            else -> null
        }
        if (asks != null) Text(asks, style = Teskatl.type.body, color = c.onSurface, maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}
