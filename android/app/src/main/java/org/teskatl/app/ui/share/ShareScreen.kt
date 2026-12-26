package org.teskatl.app.ui.share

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
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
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
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.Capability
import org.teskatl.app.model.Machine
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.AgentChip
import org.teskatl.app.ui.BottomActions
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.agentDisplay
import org.teskatl.app.ui.conversation.transferIconFor
import org.teskatl.app.ui.fileSize
import org.teskatl.app.ui.machines.connectionLook
import org.teskatl.app.ui.sessionStateChip
import org.teskatl.app.ui.theme.Teskatl

// Sessions qui peuvent recevoir un fichier partagé, groupées par machine.
// Une session sans envoi de fichiers n'est pas proposée (PF-09).
data class ShareGroup(val machine: Machine, val sessions: List<Session>)

fun shareGroups(machines: List<Machine>, sessions: List<Session>): List<ShareGroup> = machines.map { m ->
    ShareGroup(m, sessions.filter { it.machineId == m.id && it.isActive && it.can(Capability.FILE_UPLOAD) })
}.filter { it.sessions.isNotEmpty() || !it.machine.connection.isConnected }

data class ShareUiState(val groups: List<ShareGroup> = emptyList(), val loaded: Boolean = false)

@OptIn(ExperimentalCoroutinesApi::class)
class ShareViewModel(repo: TeskatlRepository) : ViewModel() {
    val state: StateFlow<ShareUiState> = repo.machines.flatMapLatest { ms ->
        if (ms.isEmpty()) flowOf(ShareUiState(emptyList(), true))
        else combine(ms.map { repo.sessions(it.id) }) { ShareUiState(shareGroups(ms, it.toList().flatten()), true) }
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), ShareUiState())
}

@Composable
fun ShareRoute(repo: TeskatlRepository, nav: Navigator, screen: org.teskatl.app.ui.Screen.Share) {
    val sources = screen.sources
    val vm = viewModel { ShareViewModel(repo) }
    val state by vm.state.collectAsStateWithLifecycle()
    if (!state.loaded) return
    // Sans prise en charge des fichiers, aucune session n'est proposée.
    val supported = repo.features.files
    ShareScreen(
        if (supported) state else ShareUiState(emptyList(), true), sources,
        tooLarge = screen.tooLarge, unreadable = screen.unreadable, filesSupported = supported, onCancel = { nav.pop() },
    ) { ref -> nav.openConversation(ref, sources) }
}

@Composable
fun ShareScreen(
    state: ShareUiState,
    sources: List<AttachmentSource>,
    initial: SessionRef? = null,
    tooLarge: Int = 0,
    unreadable: Int = 0,
    filesSupported: Boolean = true,
    onCancel: () -> Unit,
    onContinue: (SessionRef) -> Unit,
) {
    val c = Teskatl.colors
    var selected by rememberSaveable { mutableStateOf(initial?.let { "${it.machineId}/${it.sessionId}" }) }
    val chosen = state.groups.flatMap { it.sessions }.firstOrNull { "${it.machineId}/${it.id}" == selected }
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.share_title), TkIcons.Close, stringResource(R.string.share_cancel), onCancel)
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(),
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            if (tooLarge + unreadable > 0) {
                item(key = "import-failed") {
                    Row(
                        Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(TkIcons.Warning, null, Modifier.size(18.dp), tint = c.error)
                        Text(org.teskatl.app.ui.importFailureText(tooLarge, unreadable), style = Teskatl.type.label, color = c.error)
                    }
                }
            }
            items(sources, key = { it.path }) { s ->
                Row(
                    Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).background(c.surfaceContainer).padding(12.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Icon(transferIconFor(s.mimeType), null, Modifier.size(20.dp), tint = c.onSurfaceVariant)
                    Text(
                        buildAnnotatedString {
                            append(s.name)
                            withStyle(SpanStyle(color = c.onSurfaceVariant)) { append(" · ${fileSize(s.size)}") }
                        },
                        style = Teskatl.type.code, color = c.onSurface, maxLines = 1,
                    )
                }
            }
            if (!filesSupported) {
                item(key = "unsupported") {
                    Row(
                        Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(TkIcons.Warning, null, Modifier.size(18.dp), tint = c.attention)
                        Text(stringResource(R.string.share_unsupported), style = Teskatl.type.label, color = c.onSurface)
                    }
                }
            } else if (state.groups.isEmpty()) {
                item { Text(stringResource(R.string.share_empty), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(8.dp)) }
            }
            state.groups.forEach { g ->
                item(key = "m-${g.machine.id}") {
                    val look = connectionLook(g.machine.connection)
                    Row(
                        Modifier.fillMaxWidth().padding(start = 4.dp, end = 4.dp, top = 12.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Icon(TkIcons.Desktop, null, tint = c.onSurface)
                        Text(g.machine.localName, style = Teskatl.type.listTitle, color = c.onSurface, modifier = Modifier.weight(1f, fill = false))
                        Icon(look.icon, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
                        Text(look.label, style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1)
                    }
                }
                items(g.sessions, key = { "s-${it.machineId}-${it.id}" }) { s ->
                    val key = "${s.machineId}/${s.id}"
                    SessionChoice(s, key == selected) { selected = key }
                }
            }
        }
        BottomActions {
            PillButton(
                if (chosen != null) stringResource(R.string.share_continue_to, chosen.displayName) else stringResource(R.string.share_choose),
                { chosen?.let { onContinue(it.ref) } }, Modifier.fillMaxWidth(), icon = TkIcons.ArrowRight, enabled = chosen != null && sources.isNotEmpty(),
            )
        }
    }
}

@Composable
private fun SessionChoice(s: Session, selected: Boolean, onClick: () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(12.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 64.dp)
            .clip(shape)
            .background(if (selected) c.primaryContainer else androidx.compose.ui.graphics.Color.Transparent)
            .clickable(role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp),
    ) {
        Box(
            Modifier.size(20.dp).border(2.dp, if (selected) c.primary else c.outline, CircleShape),
            contentAlignment = Alignment.Center,
        ) { if (selected) Box(Modifier.size(10.dp).clip(CircleShape).background(c.primary)) }
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(
                s.displayName, style = Teskatl.type.code.copy(fontWeight = FontWeight.Medium, fontSize = Teskatl.type.body.fontSize),
                color = if (selected) c.onPrimaryContainer else c.onSurface,
                maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                AgentChip(agentDisplay(s.agent))
                sessionStateChip(s)
            }
        }
    }
}
