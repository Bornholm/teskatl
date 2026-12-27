package org.teskatl.app.ui.sessions

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.ui.AgentChip
import org.teskatl.app.ui.FilterChip
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PathLine
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.SearchField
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
    return active.sortedWith(compareBy<Session> { if (it.awaitsYou) 0 else rank.getValue(it.state) }.thenByDescending { it.lastActivity }) to
        ended.sortedByDescending { it.endedAt ?: it.lastActivity }
}

data class SessionsUiState(
    val machine: Machine? = null,
    val active: List<Session> = emptyList(),
    val ended: List<Session> = emptyList(),
    val network: NetworkState = NetworkState.ONLINE,
    val loaded: Boolean = false,
    // Envois en attente par session : instructions en file, fichiers en
    // route vers l'agent.
    val outgoing: Map<String, Int> = emptyMap(),
) {
    // Terminées avec des envois en attente : montrées sans déplier, il reste
    // quelque chose à décider.
    val endedWaiting get() = ended.filter { (outgoing[it.id] ?: 0) > 0 }
    val endedQuiet get() = ended.filterNot { (outgoing[it.id] ?: 0) > 0 }
}

@OptIn(ExperimentalCoroutinesApi::class)
class SessionsViewModel(private val repo: TeskatlRepository, private val machineId: String) : ViewModel() {
    // Fichiers en route vers les sessions terminées seulement : les autres
    // ont leur conversation pour le dire.
    private val uploads: Flow<Map<String, Int>> = repo.sessions(machineId)
        .map { l -> l.filter { it.state == SessionState.ENDED }.map { it.ref } }
        .distinctUntilChanged()
        .flatMapLatest { refs ->
            if (refs.isEmpty()) flowOf(emptyMap())
            else combine(refs.map { repo.transfers(it) }) { lists ->
                refs.indices.associate { i ->
                    refs[i].sessionId to lists[i].count {
                        it.direction == TransferDirection.TO_AGENT && (it.state == TransferState.PROPOSED || it.state == TransferState.IN_PROGRESS || it.state == TransferState.SUSPENDED)
                    }
                }
            }
        }

    val state: StateFlow<SessionsUiState> = combine(
        repo.machine(machineId), repo.sessions(machineId), repo.network, repo.outbox, uploads.onStart { emit(emptyMap()) },
    ) { m, s, n, outbox, files ->
        val (active, ended) = sortSessions(s)
        val queued = outbox.filter { it.machineId == machineId }.groupingBy { it.sessionId }.eachCount()
        SessionsUiState(m, active, ended, n, true, (queued.keys + files.keys).associateWith { (queued[it] ?: 0) + (files[it] ?: 0) })
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), SessionsUiState())

    fun reconnect() {
        viewModelScope.launch { repo.reconnect(machineId) }
    }
}

@Composable
fun SessionsRoute(repo: TeskatlRepository, nav: Navigator, machineId: String) {
    val vm = viewModel { SessionsViewModel(repo, machineId) }
    val state by vm.state.collectAsStateWithLifecycle()
    // Tient à l'aller et retour vers une conversation et à la rotation ;
    // l'écran quitté, la liste revient entière.
    var filter by rememberSaveable(stateSaver = SessionFilter.Saver) { mutableStateOf(SessionFilter()) }
    if (!state.loaded) return
    if (state.machine == null) {
        LaunchedEffect(Unit) { nav.pop() }
        return
    }
    SessionsScreen(
        state,
        onBack = { nav.pop() },
        onOpen = { nav.push(Screen.Conversation(it.ref)) },
        onMachineSettings = { nav.push(Screen.MachineSettings(machineId)) },
        onReconnect = vm::reconnect,
        endedShown = machineId in nav.endedShown,
        onToggleEnded = { nav.endedShown = if (machineId in nav.endedShown) nav.endedShown - machineId else nav.endedShown + machineId },
        filter = filter,
        onFilter = { filter = it },
    )
}

@Composable
fun SessionsScreen(
    state: SessionsUiState,
    onBack: () -> Unit,
    onOpen: (Session) -> Unit,
    onMachineSettings: () -> Unit,
    onReconnect: () -> Unit,
    endedShown: Boolean = false,
    onToggleEnded: () -> Unit = {},
    filter: SessionFilter = SessionFilter(),
    onFilter: (SessionFilter) -> Unit = {},
) {
    val c = Teskatl.colors
    val shown = remember(state, filter) { state.matching(filter) }
    val list = rememberLazyListState()
    val scope = rememberCoroutineScope()
    // Un autre filtre donne une autre liste : elle se lit depuis le haut.
    val change = { f: SessionFilter ->
        onFilter(f)
        scope.launch { list.scrollToItem(0) }
        Unit
    }
    BackHandler(enabled = filter.text != null) { change(filter.copy(text = null)) }
    // Le clavier ne s'ouvre que sur demande, pas au retour d'une conversation.
    var justOpened by remember { mutableStateOf(false) }
    val m = state.machine ?: return
    val look = connectionLook(m.connection)
    var menu by remember { mutableStateOf(false) }
    Column(Modifier.fillMaxSize().imePadding()) {
        TopBar(m.localName, TkIcons.Back, stringResource(R.string.back_to_machines), onBack, subtitle = {
            Icon(look.icon, null, Modifier.size(14.dp), tint = look.color)
            Text(look.label, style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1)
        }) {
            if (filter.text != null) {
                IconBtn(TkIcons.Search, stringResource(R.string.sessions_search_close), { change(filter.copy(text = null)) }, tint = c.primary)
            } else if (state.active.isNotEmpty() || state.ended.isNotEmpty()) {
                IconBtn(TkIcons.Search, stringResource(R.string.sessions_search), {
                    justOpened = true
                    change(filter.copy(text = ""))
                })
            }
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
        if (filter.text != null) {
            val focus = remember { FocusRequester() }
            SearchField(filter.text, stringResource(R.string.sessions_search), { change(filter.copy(text = it)) }, Modifier.focusRequester(focus))
            LaunchedEffect(Unit) {
                if (justOpened) focus.requestFocus()
                justOpened = false
            }
        }
        if (state.showsChips(filter)) Filters(state.agents(filter), filter, change)
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(), state = list,
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            val none = state.active.isEmpty() && state.ended.isEmpty()
            if (none) {
                item { Text(stringResource(R.string.sessions_empty), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(8.dp)) }
            }
            if (shown.active.isNotEmpty()) {
                item(key = "active") {
                    SectionHeader(
                        // Le nombre rappelle que des sessions sont cachées.
                        if (filter.isActive) stringResource(R.string.sessions_active_filtered, shown.active.size, state.active.size) else stringResource(R.string.sessions_active),
                        Modifier.padding(start = 4.dp, top = 8.dp),
                    )
                }
                items(shown.active, key = { it.id }) { SessionCard(it) { onOpen(it) } }
            }
            if (!none && shown.active.isEmpty() && (filter.isActive || shown.ended.isNotEmpty())) {
                item(key = "none-active") {
                    Text(stringResource(if (filter.isActive) R.string.sessions_none_match else R.string.sessions_none_active), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(8.dp))
                }
            }
            items(shown.endedWaiting, key = { it.id }) { s -> SessionCard(s, shown.outgoing[s.id] ?: 0) { onOpen(s) } }
            if (shown.endedQuiet.isNotEmpty()) {
                item(key = "ended") { EndedLine(shown.endedQuiet.size, endedShown, onToggleEnded) }
                if (endedShown) items(shown.endedQuiet, key = { it.id }) { SessionCard(it) { onOpen(it) } }
            }
        }
    }
}

// Filtres d'un seul appui : l'agent, puis ce que fait la session.
@Composable
private fun Filters(agents: List<String>, filter: SessionFilter, onChange: (SessionFilter) -> Unit) {
    Row(
        Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for (a in agents) FilterChip(a, a == filter.agent, TkIcons.Agent) { onChange(filter.copy(agent = if (it) a else null)) }
        for (x in Activity.entries) {
            val (label, icon) = when (x) {
                Activity.WAITS_FOR_YOU -> R.string.filter_waits_for_you to TkIcons.Warning
                Activity.RUNNING -> R.string.state_running to TkIcons.Spinner
                Activity.IDLE -> R.string.state_idle to TkIcons.Dots
            }
            FilterChip(stringResource(label), x == filter.activity, icon) { onChange(filter.copy(activity = if (it) x else null)) }
        }
    }
}

// Sessions terminées, repliées en une ligne.
@Composable
private fun EndedLine(count: Int, shown: Boolean, onToggle: () -> Unit) {
    val c = Teskatl.colors
    val state = stringResource(if (shown) R.string.state_expanded else R.string.state_collapsed)
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(role = Role.Button, onClickLabel = stringResource(if (shown) R.string.action_collapse else R.string.action_expand), onClick = onToggle)
            .semantics(mergeDescendants = true) { stateDescription = state }
            .padding(horizontal = 4.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(stringResource(R.string.sessions_ended_count, count), style = Teskatl.type.button, color = c.onSurfaceVariant, modifier = Modifier.weight(1f))
        Icon(if (shown) TkIcons.ChevronUp else TkIcons.ChevronDown, null, Modifier.size(20.dp), tint = c.onSurfaceVariant)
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
fun SessionCard(s: Session, outgoing: Int = 0, onClick: () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(16.dp)
    val attention = s.awaitsYou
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
        PathLine(s.workingDirectory, suffix = " · ${s.shortId}")
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            AgentChip(s.agent.name)
            sessionStateChip(s)
        }
        if (outgoing > 0) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(TkIcons.Hourglass, null, Modifier.size(14.dp), tint = c.attention)
                Text(org.teskatl.app.ui.plural(R.plurals.session_outgoing, outgoing), style = Teskatl.type.labelStrong, color = c.attention)
            }
        }
        // Ce que l'agent demande, sans ouvrir la conversation.
        val asks = when {
            s.awaitsAnswer -> s.questions.first().questions.firstOrNull()?.text
            s.awaitsTerminal -> s.localPrompt?.title
            else -> null
        }
        if (asks != null) Text(asks, style = Teskatl.type.body, color = c.onSurface, maxLines = 2, overflow = TextOverflow.Ellipsis)
    }
}
