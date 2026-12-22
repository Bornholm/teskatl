package org.teskatl.app.ui.settings

import android.Manifest
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.PowerManager
import android.provider.Settings as AndroidSettings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.LifecycleResumeEffect
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.TeskatlApplication
import org.teskatl.app.background.LinkService
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.defaultDeviceName
import org.teskatl.app.model.DeviceIdentity
import org.teskatl.app.model.Features
import org.teskatl.app.model.LockScreenContent
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NotificationSettings
import org.teskatl.app.model.Settings
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.RadioMark
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.Segmented
import org.teskatl.app.ui.SettingRow
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.fileSize
import org.teskatl.app.ui.machines.connectionLook
import org.teskatl.app.ui.storageSize
import org.teskatl.app.ui.theme.Teskatl

data class SettingsUiState(
    val settings: Settings = Settings(),
    val machines: List<Machine> = emptyList(),
    val queued: Int = 0,
    val storage: StorageUsage = StorageUsage(0, 0),
    val loaded: Boolean = false,
)

class SettingsViewModel(private val repo: TeskatlRepository) : ViewModel() {
    val identity: DeviceIdentity = repo.identity

    val state: StateFlow<SettingsUiState> = combine(repo.settings, repo.machines, repo.outbox, repo.storage) { s, m, o, st ->
        SettingsUiState(s, m, o.count { !it.undeliverable }, st, true)
    }.stateIn(viewModelScope, SharingStarted.WhileSubscribed(5000), SettingsUiState())

    fun update(t: (Settings) -> Settings) {
        viewModelScope.launch { repo.updateSettings(t) }
    }

    fun purge() {
        viewModelScope.launch { repo.purgeLocalData() }
    }
}

// État d'Android pour le suivi en arrière-plan, montré dans les réglages ;
// null sans service (variante demo).
data class BackgroundInfo(
    val notificationsAllowed: Boolean,
    val batteryOptimized: Boolean,
    val bootRefused: Boolean,
    val allowNotifications: () -> Unit = {},
    val batterySettings: () -> Unit = {},
)

// Seuils proposés pour le téléchargement automatique (F15-08).
val AUTO_DOWNLOAD_LIMITS = listOf(0L, 1_000_000L, 10_000_000L, 25_000_000L, 100_000_000L)

private const val LICENSE = "AGPL-3.0-or-later"
private const val SOURCE_URL = "https://github.com/Bornholm/teskatl"

@Composable
fun SettingsRoute(repo: TeskatlRepository, nav: Navigator) {
    val vm = viewModel { SettingsViewModel(repo) }
    val state by vm.state.collectAsStateWithLifecycle()
    if (!state.loaded) return
    val background = backgroundInfo()
    SettingsScreen(
        state, vm.identity,
        onBack = { nav.pop() },
        onUpdate = vm::update,
        onMachine = { nav.push(Screen.MachineSettings(it)) },
        onQueue = { nav.push(Screen.Queue) },
        onPurge = vm::purge,
        features = repo.features,
        background = background,
    )
}

@Composable
fun SettingsScreen(
    state: SettingsUiState,
    identity: DeviceIdentity,
    onBack: () -> Unit,
    onUpdate: ((Settings) -> Settings) -> Unit,
    onMachine: (String) -> Unit,
    onQueue: () -> Unit,
    onPurge: () -> Unit,
    initialDialog: String? = null,
    features: Features = Features(),
    background: BackgroundInfo? = null,
    // Nom proposé quand aucun n'est choisi : le modèle du téléphone.
    defaultName: String = defaultDeviceName(),
) {
    val c = Teskatl.colors
    val s = state.settings
    var dialog by rememberSaveable { mutableStateOf(initialDialog) }
    val clipboard = LocalClipboardManager.current
    fun notif(t: (NotificationSettings) -> NotificationSettings) = onUpdate { it.copy(notifications = t(it.notifications)) }
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.settings_title), TkIcons.Back, stringResource(R.string.back_to_machines), onBack)
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(bottom = 24.dp)) {
            Header(R.string.settings_appearance)
            Segmented(
                listOf(
                    ThemeChoice.DARK to stringResource(R.string.theme_dark),
                    ThemeChoice.LIGHT to stringResource(R.string.theme_light),
                    ThemeChoice.SYSTEM to stringResource(R.string.theme_system),
                ),
                s.theme, { t -> onUpdate { it.copy(theme = t) } }, Modifier.padding(horizontal = 16.dp),
            )
            Header(R.string.settings_notifications)
            SettingRow(
                null, stringResource(R.string.notif_approvals), stringResource(R.string.notif_approvals_help),
                toggle = s.notifications.approvals to { v -> notif { it.copy(approvals = v) } },
            )
            SettingRow(
                null, stringResource(R.string.notif_questions), stringResource(R.string.notif_questions_help),
                toggle = s.notifications.questions to { v -> notif { it.copy(questions = v) } },
            )
            SettingRow(null, stringResource(R.string.notif_turn_ended), toggle = s.notifications.turnEnded to { v -> notif { it.copy(turnEnded = v) } })
            SettingRow(null, stringResource(R.string.notif_file), toggle = s.notifications.fileReceived to { v -> notif { it.copy(fileReceived = v) } })
            SettingRow(null, stringResource(R.string.notif_turn_failed), toggle = s.notifications.turnFailed to { v -> notif { it.copy(turnFailed = v) } })
            SettingRow(null, stringResource(R.string.lock_screen_title), lockHelp(s.lockScreen))
            Segmented(
                listOf(
                    LockScreenContent.FULL to stringResource(R.string.lock_full),
                    LockScreenContent.REDUCED to stringResource(R.string.lock_reduced),
                    LockScreenContent.HIDDEN to stringResource(R.string.lock_hidden),
                ),
                s.lockScreen, { l -> onUpdate { it.copy(lockScreen = l) } }, Modifier.padding(horizontal = 16.dp),
            )
            if (background != null) {
                if (!background.notificationsAllowed) {
                    SettingRow(TkIcons.Warning, stringResource(R.string.notif_permission_title), stringResource(R.string.notif_permission_help), onClick = background.allowNotifications)
                }
                Header(R.string.settings_background)
                SettingRow(
                    null, stringResource(R.string.background_keep),
                    stringResource(if (s.keepInBackground) R.string.background_keep_help else R.string.background_keep_off_help),
                    toggle = s.keepInBackground to { v -> onUpdate { it.copy(keepInBackground = v) } },
                )
                if (s.keepInBackground) {
                    SettingRow(
                        null, stringResource(R.string.background_boot),
                        stringResource(if (s.startAtBoot && background.bootRefused) R.string.background_boot_refused else R.string.background_boot_help),
                        toggle = s.startAtBoot to { v -> onUpdate { it.copy(startAtBoot = v) } },
                    )
                    SettingRow(
                        null, stringResource(R.string.battery_title),
                        stringResource(if (background.batteryOptimized) R.string.battery_on else R.string.battery_off),
                        onClick = background.batterySettings,
                    )
                }
            }
            if (features.files) {
                Header(R.string.settings_files)
                SettingRow(
                    TkIcons.Download, stringResource(R.string.auto_download), autoHelp(s.autoDownloadLimit),
                    onClick = { dialog = "limit" },
                )
            }
            Header(R.string.settings_machines)
            state.machines.forEach { m ->
                SettingRow(TkIcons.Desktop, m.localName, connectionLook(m.connection).label, onClick = { onMachine(m.id) })
            }
            Header(R.string.settings_send)
            SettingRow(
                TkIcons.Queue, stringResource(R.string.queue_title), pluralStringResource(R.plurals.queue_waiting, state.queued, state.queued),
                onClick = onQueue,
            )
            Header(R.string.settings_storage)
            SettingRow(TkIcons.Clock, stringResource(R.string.storage_history)) {
                Text(storageSize(state.storage.historyBytes), style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
            if (features.files) SettingRow(TkIcons.Folder, stringResource(R.string.storage_files)) {
                Text(storageSize(state.storage.filesBytes), style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
            Box(Modifier.padding(horizontal = 16.dp, vertical = 8.dp)) {
                PillButton(stringResource(R.string.purge), { dialog = "purge" }, kind = BtnKind.DANGER_OUTLINED, icon = TkIcons.Trash)
            }
            Header(R.string.settings_device)
            SettingRow(
                TkIcons.Phone, stringResource(R.string.device_name),
                s.deviceName.ifBlank { stringResource(R.string.device_name_default, defaultName) },
                onClick = { dialog = "name" },
            )
            Header(R.string.settings_network)
            val reach = s.rendezvous + s.relays
            SettingRow(
                TkIcons.Relay, stringResource(R.string.rendezvous_title),
                if (reach.isEmpty()) stringResource(R.string.rendezvous_none) else reach.joinToString("\n"),
                subtitleMono = reach.isNotEmpty(),
                onClick = { dialog = "rendezvous" },
            )
            Header(R.string.settings_about)
            SettingRow(TkIcons.Lock, stringResource(R.string.device_identity), shortIdentity(identity.id), subtitleMono = true) {
                IconBtn(TkIcons.Copy, stringResource(R.string.copy_identity), { clipboard.setText(AnnotatedString(identity.id)) }, tint = c.onSurfaceVariant)
            }
            SettingRow(TkIcons.Help, stringResource(R.string.version)) {
                Text(identity.appVersion, style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
            SettingRow(TkIcons.File, stringResource(R.string.license), stringResource(R.string.license_help)) {
                Text(LICENSE, style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
            // Accès au code source, que l'AGPL demande de donner.
            val uri = LocalUriHandler.current
            val context = LocalContext.current
            SettingRow(
                TkIcons.Code, stringResource(R.string.source_code), SOURCE_URL, subtitleMono = true,
                onClick = { runCatching { uri.openUri(SOURCE_URL) }.onFailure { clipboard.setText(AnnotatedString(SOURCE_URL)); android.widget.Toast.makeText(context, R.string.source_copied, android.widget.Toast.LENGTH_LONG).show() } },
            )
        }
    }
    when (dialog) {
        "name" -> NameDialog(s.deviceName.ifBlank { defaultName }, { dialog = null }) { v ->
            onUpdate { it.copy(deviceName = if (v.trim() == defaultName) "" else v.trim()) }
            dialog = null
        }
        "rendezvous" -> RendezvousDialog(s.rendezvous, s.relays, { dialog = null }) { r, relays ->
            onUpdate { it.copy(rendezvous = r, relays = relays) }
            dialog = null
        }
        "limit" -> LimitDialog(s.autoDownloadLimit, { dialog = null }) { v ->
            onUpdate { it.copy(autoDownloadLimit = v) }
            dialog = null
        }
        "purge" -> AlertDialog(
            onDismissRequest = { dialog = null },
            containerColor = c.surfaceContainerHigh,
            title = { Text(stringResource(R.string.purge_title), style = Teskatl.type.screenTitle, color = c.onSurface) },
            text = { Text(stringResource(R.string.purge_body), style = Teskatl.type.body, color = c.onSurfaceVariant) },
            dismissButton = { PillButton(stringResource(R.string.action_cancel), { dialog = null }, kind = BtnKind.TEXT) },
            confirmButton = {
                PillButton(stringResource(R.string.purge_confirm), {
                    onPurge()
                    dialog = null
                }, kind = BtnKind.TEXT)
            },
        )
    }
}

fun shortIdentity(id: String) = if (id.length > 12) id.take(7) + "…" + id.takeLast(4) else id

@Composable
private fun Header(id: Int) {
    Text(
        stringResource(id), style = Teskatl.type.button, color = Teskatl.colors.primary,
        modifier = Modifier.padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 8.dp),
    )
}

@Composable
private fun lockHelp(l: LockScreenContent) = stringResource(
    when (l) {
        LockScreenContent.FULL -> R.string.lock_full_help
        LockScreenContent.REDUCED -> R.string.lock_reduced_help
        LockScreenContent.HIDDEN -> R.string.lock_hidden_help
    },
)

@Composable
private fun autoHelp(limit: Long) =
    if (limit <= 0) stringResource(R.string.auto_download_off) else stringResource(R.string.auto_download_help, fileSize(limit))

@Composable
private fun RendezvousDialog(rendezvous: List<String>, relays: List<String>, onDismiss: () -> Unit, onSave: (List<String>, List<String>) -> Unit) {
    val c = Teskatl.colors
    var rdvText by rememberSaveable { mutableStateOf(rendezvous.joinToString("\n")) }
    var relayText by rememberSaveable { mutableStateOf(relays.joinToString("\n")) }
    val rdv = parseRendezvous(rdvText)
    val relay = parseRendezvous(relayText)
    val badRdv = rdv.firstOrNull { !validRendezvous(it) }
    val badRelay = relay.firstOrNull { !validRendezvous(it) }
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = c.surfaceContainerHigh,
        title = { Text(stringResource(R.string.rendezvous_title), style = Teskatl.type.screenTitle, color = c.onSurface) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                LabeledField(
                    stringResource(R.string.rendezvous_servers), rdvText, { rdvText = it },
                    supporting = badRdv?.let { stringResource(R.string.rendezvous_invalid, it) } ?: stringResource(R.string.rendezvous_help),
                    mono = true, error = badRdv != null, singleLine = false,
                    keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                )
                LabeledField(
                    stringResource(R.string.relays_title), relayText, { relayText = it },
                    supporting = badRelay?.let { stringResource(R.string.rendezvous_invalid, it) } ?: stringResource(R.string.relays_help),
                    mono = true, error = badRelay != null, singleLine = false,
                    keyboard = KeyboardOptions(keyboardType = KeyboardType.Uri, autoCorrectEnabled = false),
                )
            }
        },
        dismissButton = { PillButton(stringResource(R.string.action_cancel), onDismiss, kind = BtnKind.TEXT) },
        confirmButton = {
            PillButton(stringResource(R.string.action_save), { onSave(rdv, relay) }, kind = BtnKind.TEXT, enabled = badRdv == null && badRelay == null)
        },
    )
}

// Adresses saisies, une par ligne (virgules et espaces acceptés).
fun parseRendezvous(text: String): List<String> =
    text.split(Regex("[\\s,]+")).map { it.trim() }.filter { it.isNotEmpty() }.distinct()

// Multiadresse libp2p d'un serveur : commence par « / » et nomme le pair.
fun validRendezvous(a: String): Boolean = a.startsWith("/") && Regex("/p2p/[1-9A-HJ-NP-Za-km-z]{20,}$").containsMatchIn(a)

@Composable
private fun NameDialog(current: String, onDismiss: () -> Unit, onSave: (String) -> Unit) {
    val c = Teskatl.colors
    var name by rememberSaveable { mutableStateOf(current) }
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = c.surfaceContainerHigh,
        title = { Text(stringResource(R.string.device_name), style = Teskatl.type.screenTitle, color = c.onSurface) },
        text = {
            LabeledField(
                stringResource(R.string.device_name), name, { name = it },
                supporting = stringResource(R.string.device_name_help), onDone = { if (name.isNotBlank()) onSave(name) },
            )
        },
        dismissButton = { PillButton(stringResource(R.string.action_cancel), onDismiss, kind = BtnKind.TEXT) },
        confirmButton = { PillButton(stringResource(R.string.action_save), { onSave(name) }, kind = BtnKind.TEXT, enabled = name.isNotBlank()) },
    )
}

@Composable
private fun LimitDialog(current: Long, onDismiss: () -> Unit, onPick: (Long) -> Unit) {
    val c = Teskatl.colors
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = c.surfaceContainerHigh,
        title = { Text(stringResource(R.string.auto_download), style = Teskatl.type.screenTitle, color = c.onSurface) },
        text = {
            Column(Modifier.selectableGroup()) {
                AUTO_DOWNLOAD_LIMITS.forEach { v ->
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp).selectable(v == current, role = Role.RadioButton) { onPick(v) },
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                        RadioMark(v == current)
                        Text(
                            if (v == 0L) stringResource(R.string.auto_download_never) else stringResource(R.string.auto_download_upto, fileSize(v)),
                            style = Teskatl.type.listBody, color = c.onSurface,
                        )
                    }
                }
            }
        },
        confirmButton = { PillButton(stringResource(R.string.action_cancel), onDismiss, kind = BtnKind.TEXT) },
    )
}


// État d'Android relu à chaque retour sur l'écran : l'utilisateur a pu
// changer une autorisation dans les réglages du système.
@Composable
private fun backgroundInfo(): BackgroundInfo? {
    val context = LocalContext.current
    val app = TeskatlApplication.from(context)
    val store = app.store ?: return null
    if (app.background == null) return null
    var resumed by remember { mutableIntStateOf(0) }
    LifecycleResumeEffect(Unit) {
        resumed++
        onPauseOrDispose { }
    }
    val data by store.data.collectAsStateWithLifecycle(null)
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        resumed++
        if (granted) LinkService.refresh(context)
    }
    val allowed = remember(resumed) {
        Build.VERSION.SDK_INT < 33 || context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED
    }
    val optimized = remember(resumed) {
        context.getSystemService(PowerManager::class.java)?.isIgnoringBatteryOptimizations(context.packageName) == false
    }
    return BackgroundInfo(
        notificationsAllowed = allowed,
        batteryOptimized = optimized,
        bootRefused = data?.bootStartRefused == true,
        allowNotifications = {
            // Après un refus, Android ne repose la question qu'une fois ;
            // ensuite, les réglages de l'application dans Android.
            val activity = context as? Activity
            if (Build.VERSION.SDK_INT >= 33 && activity?.shouldShowRequestPermissionRationale(Manifest.permission.POST_NOTIFICATIONS) == true) {
                permission.launch(Manifest.permission.POST_NOTIFICATIONS)
            } else {
                context.startActivity(Intent(AndroidSettings.ACTION_APP_NOTIFICATION_SETTINGS).putExtra(AndroidSettings.EXTRA_APP_PACKAGE, context.packageName))
            }
        },
        batterySettings = { context.startActivity(Intent(AndroidSettings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)) },
    )
}
