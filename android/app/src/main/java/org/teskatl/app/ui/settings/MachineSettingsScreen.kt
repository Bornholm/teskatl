package org.teskatl.app.ui.settings

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.ui.failureText
import org.teskatl.app.data.RevocationResult
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Machine
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.KeyValueText
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.SettingRow
import org.teskatl.app.ui.TkCheckbox
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.longDate
import org.teskatl.app.ui.machines.connectionLook
import org.teskatl.app.ui.theme.Teskatl

data class MachineSettingsUiState(
    val machine: Machine? = null,
    val queued: Int = 0,
    val revocation: RevocationResult? = null,
    val loaded: Boolean = false,
)

class MachineSettingsViewModel(private val repo: TeskatlRepository, private val machineId: String) : ViewModel() {
    private val revocation = MutableStateFlow<RevocationResult?>(null)

    val state: StateFlow<MachineSettingsUiState> = combine(repo.machine(machineId), repo.outbox, revocation) { m, o, r ->
        MachineSettingsUiState(m, o.count { it.machineId == machineId }, r, true)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), MachineSettingsUiState())

    fun rename(name: String) {
        if (name.isBlank()) return
        viewModelScope.launch { repo.renameMachine(machineId, name.trim()) }
    }

    fun notifications(on: Boolean) {
        viewModelScope.launch { repo.setMachineNotifications(machineId, on) }
    }

    fun revoke() {
        viewModelScope.launch { revocation.value = repo.requestRevocation(machineId) }
    }

    fun forget(alsoRevoke: Boolean, done: () -> Unit) {
        viewModelScope.launch {
            repo.forgetMachine(machineId, alsoRevoke)
            done()
        }
    }
}

@Composable
fun MachineSettingsRoute(repo: TeskatlRepository, nav: Navigator, machineId: String) {
    val vm = viewModel(key = "machine-settings/$machineId") { MachineSettingsViewModel(repo, machineId) }
    val state by vm.state.collectAsStateWithLifecycle()
    if (!state.loaded) return
    if (state.machine == null) {
        LaunchedEffect(Unit) { nav.pop() }
        return
    }
    MachineSettingsScreen(
        state,
        onBack = { nav.pop() },
        onRename = vm::rename,
        onNotifications = vm::notifications,
        onRevoke = vm::revoke,
        onForget = { revoke -> vm.forget(revoke) { nav.popToRoot() } },
        revocationSupported = repo.features.revocation,
    )
}

@Composable
fun MachineSettingsScreen(
    state: MachineSettingsUiState,
    onBack: () -> Unit,
    onRename: (String) -> Unit,
    onNotifications: (Boolean) -> Unit,
    onRevoke: () -> Unit,
    onForget: (Boolean) -> Unit,
    initialForgetDialog: Boolean = false,
    // Révocation demandable depuis le téléphone ; sinon elle se fait sur la
    // machine, et l'interface ne la propose pas.
    revocationSupported: Boolean = true,
) {
    val c = Teskatl.colors
    val m = state.machine ?: return
    var name by rememberSaveable(m.id) { mutableStateOf(m.localName) }
    var forget by rememberSaveable { mutableStateOf(initialForgetDialog) }
    val reachable = m.connection.isConnected
    Column(Modifier.fillMaxSize()) {
        TopBar(m.localName, TkIcons.Back, stringResource(R.string.back_to_settings), onBack, subtitle = {
            Text(stringResource(R.string.machine_settings_title), style = Teskatl.type.label, color = c.onSurfaceVariant)
        })
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Box(Modifier.padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 8.dp)) {
                LabeledField(
                    stringResource(R.string.pairing_name_label), name, { name = it },
                    supporting = stringResource(R.string.machine_name_help), onDone = { onRename(name) },
                )
            }
            Column(Modifier.padding(horizontal = 16.dp)) {
                KeyValueText(stringResource(R.string.kv_identity), shortIdentity(m.id), mono = true)
                KeyValueText(stringResource(R.string.kv_paired_on), longDate(m.pairedAt))
                KeyValueText(stringResource(R.string.kv_connection), connectionShort(m.connection))
            }
            Divider()
            SettingRow(
                TkIcons.Clock, stringResource(R.string.machine_notifications),
                toggle = m.notificationsEnabled to onNotifications,
            )
            Divider()
            if (revocationSupported) Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton(stringResource(R.string.request_revocation), onRevoke, kind = BtnKind.OUTLINED, icon = TkIcons.Lock, enabled = reachable)
                Text(
                    stringResource(if (reachable) R.string.request_revocation_help else R.string.request_revocation_unreachable),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                )
                state.revocation?.let { r ->
                    Text(
                        when (r) {
                            RevocationResult.Confirmed -> stringResource(R.string.revocation_confirmed)
                            RevocationResult.NotRequested -> stringResource(R.string.revocation_not_requested)
                            is RevocationResult.NotConfirmed -> stringResource(R.string.revocation_not_confirmed, failureText(r.reason))
                        },
                        style = Teskatl.type.labelStrong, color = if (r == RevocationResult.Confirmed) c.primary else c.error,
                    )
                }
            }
            Column(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton(stringResource(R.string.forget_machine), { forget = true }, kind = BtnKind.DANGER_OUTLINED, icon = TkIcons.Trash)
                Text(stringResource(R.string.forget_help), style = Teskatl.type.label, color = c.onSurfaceVariant)
            }
        }
    }
    if (forget) {
        var revoke by rememberSaveable { mutableStateOf(reachable) }
        AlertDialog(
            onDismissRequest = { forget = false },
            containerColor = c.surfaceContainerHigh,
            title = { Text(stringResource(R.string.forget_title, m.localName), style = Teskatl.type.screenTitle, color = c.onSurface) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        if (state.queued > 0) pluralStringResource(R.plurals.forget_body_queued, state.queued, state.queued)
                        else stringResource(R.string.forget_body),
                        style = Teskatl.type.body, color = c.onSurfaceVariant,
                    )
                    if (reachable && revocationSupported) TkCheckbox(revoke, stringResource(R.string.forget_also_revoke)) { revoke = it }
                    if (!revocationSupported) Text(stringResource(R.string.forget_revoke_on_machine), style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
            },
            dismissButton = { PillButton(stringResource(R.string.action_cancel), { forget = false }, kind = BtnKind.TEXT) },
            confirmButton = {
                PillButton(stringResource(R.string.forget_confirm), {
                    forget = false
                    onForget(revoke && reachable && revocationSupported)
                }, kind = BtnKind.TEXT)
            },
        )
    }
}

@Composable
private fun connectionShort(s: ConnectionState) = when (s) {
    ConnectionState.CONNECTED_DIRECT -> stringResource(R.string.link_direct)
    ConnectionState.CONNECTED_RELAYED -> stringResource(R.string.link_relayed)
    else -> connectionLook(s).label
}

@Composable
private fun Divider() {
    Box(Modifier.fillMaxWidth().padding(vertical = 8.dp).height(1.dp).background(Teskatl.colors.outlineVariant))
}
