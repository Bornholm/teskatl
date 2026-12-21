package org.teskatl.app.ui.queue

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.flatMapLatest
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Machine
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.Session
import org.teskatl.app.ui.AgentChip
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.agentDisplay
import org.teskatl.app.ui.dayTime
import org.teskatl.app.ui.eventTimeAt
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Teskatl

// Une entrée de la file, avec son contexte et son rang dans sa session.
data class QueueEntry(
    val command: OutgoingCommand,
    val machine: Machine?,
    val session: Session?,
    val rank: Int,
    val ofSession: Int,
)

data class QueueUiState(val entries: List<QueueEntry> = emptyList(), val loaded: Boolean = false) {
    val waiting get() = entries.count { !it.command.undeliverable }
}

// Range la file dans l'ordre de soumission et numérote chaque instruction
// dans sa session (« 1 sur 2 »).
fun queueEntries(outbox: List<OutgoingCommand>, machines: List<Machine>, sessions: List<Session>): List<QueueEntry> {
    val sorted = outbox.sortedBy { it.createdAt }
    val bySession = sorted.groupBy { it.ref }
    return sorted.map { c ->
        val group = bySession.getValue(c.ref)
        QueueEntry(
            c, machines.firstOrNull { it.id == c.machineId },
            sessions.firstOrNull { it.machineId == c.machineId && it.id == c.sessionId },
            group.indexOf(c) + 1, group.size,
        )
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
class QueueViewModel(private val repo: TeskatlRepository) : ViewModel() {
    private val sessions = repo.machines.flatMapLatest { ms ->
        if (ms.isEmpty()) flowOf(emptyList()) else combine(ms.map { repo.sessions(it.id) }) { it.toList().flatten() }
    }

    val state: StateFlow<QueueUiState> = combine(repo.outbox, repo.machines, sessions) { o, m, s ->
        QueueUiState(queueEntries(o, m, s), true)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), QueueUiState())

    fun delete(id: String) {
        viewModelScope.launch { repo.deleteCommand(id) }
    }
}

@Composable
fun QueueRoute(repo: TeskatlRepository, nav: Navigator) {
    val vm = viewModel { QueueViewModel(repo) }
    val state by vm.state.collectAsStateWithLifecycle()
    if (!state.loaded) return
    QueueScreen(state, { nav.pop() }, vm::delete)
}

@Composable
fun QueueScreen(state: QueueUiState, onBack: () -> Unit, onDelete: (String) -> Unit) {
    val c = Teskatl.colors
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.queue_title), TkIcons.Back, stringResource(R.string.action_back), onBack, subtitle = {
            val n = state.entries.size
            Text(
                pluralStringResource(R.plurals.queue_count, n, n, state.waiting),
                style = Teskatl.type.label, color = c.onSurfaceVariant,
            )
        })
        LazyColumn(
            Modifier.fillMaxSize(),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            item { Text(stringResource(R.string.queue_intro), style = Teskatl.type.label, color = c.onSurfaceVariant) }
            if (state.entries.isEmpty()) {
                item { Text(stringResource(R.string.queue_empty), style = Teskatl.type.body, color = c.onSurfaceVariant) }
            }
            items(state.entries, key = { it.command.id }) { QueueCard(it, onDelete) }
        }
    }
}

@Composable
private fun QueueCard(e: QueueEntry, onDelete: (String) -> Unit) {
    val c = Teskatl.colors
    val clipboard = LocalClipboardManager.current
    val cmd = e.command
    CardBox(Modifier.fillMaxWidth(), border = c.outlineVariant, padding = PaddingValues(start = 14.dp, top = 12.dp, end = 4.dp, bottom = 12.dp)) {
        Row(verticalAlignment = Alignment.Top) {
            Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Icon(TkIcons.ArrowRight, null, Modifier.size(14.dp), tint = c.onSurface)
                    Text(
                        e.machine?.localName ?: cmd.machineId, style = Teskatl.type.labelStrong, color = c.onSurface,
                        maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false),
                    )
                    Icon(TkIcons.ChevronRight, null, Modifier.size(14.dp), tint = c.onSurface)
                    Text(
                        e.session?.displayName ?: cmd.sessionId, style = Teskatl.type.labelStrong.copy(fontFamily = Mono), color = c.onSurface,
                        maxLines = 1, overflow = TextOverflow.Ellipsis,
                    )
                    e.session?.let { AgentChip(agentDisplay(it.agent)) }
                }
                Text(cmd.text, style = Teskatl.type.message, color = c.onSurface)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    if (cmd.undeliverable) {
                        Icon(TkIcons.Warning, null, Modifier.size(14.dp), tint = c.error)
                        Text(cmd.failure ?: stringResource(R.string.queue_undeliverable), style = Teskatl.type.labelStrong, color = c.error)
                    } else {
                        Icon(TkIcons.Hourglass, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
                        Text(stringResource(R.string.cmd_queued), style = Teskatl.type.label, color = c.onSurfaceVariant)
                        Text("· ${queueDetail(e)}", style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 2)
                    }
                }
            }
            IconBtn(TkIcons.Trash, stringResource(R.string.queue_delete), { onDelete(cmd.id) }, tint = c.onSurfaceVariant)
        }
        if (cmd.undeliverable) {
            TextAction(stringResource(R.string.copy_text), { clipboard.setText(AnnotatedString(cmd.text)) }, TkIcons.Copy)
        }
    }
}

@Composable
private fun queueDetail(e: QueueEntry): String {
    val m = e.machine
    return if (m != null && m.connection == ConnectionState.UNREACHABLE) {
        stringResource(R.string.queue_unreachable_since, m.lastSync?.let { dayTime(it) } ?: "")
    } else {
        stringResource(R.string.queue_rank, e.rank, e.ofSession, eventTimeAt(e.command.createdAt))
    }
}
