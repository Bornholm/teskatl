package org.teskatl.app.ui.pairing

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.Failure
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.ui.failureText
import org.teskatl.app.model.PairingStep
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.machines.CommandHint
import org.teskatl.app.ui.machines.ResultHeader
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Teskatl

// Étapes de l'écran d'appairage.
sealed interface PairingStage {
    data object Scan : PairingStage
    data class Code(val text: String, val invalid: Boolean = false) : PairingStage
    data class Progress(val done: Set<PairingStep>, val current: PairingStep) : PairingStage
    data class Name(val machineId: String, val proposed: String, val name: String) : PairingStage
    data class Failed(val code: String, val remaining: Int) : PairingStage
    data class Exhausted(val code: String) : PairingStage
    data object Expired : PairingStage
    data class AlreadyPaired(val name: String) : PairingStage
    // Échec sans tentative décomptée, avec son motif.
    data class Error(val reason: Failure) : PairingStage
}

// Format du code court : trois chiffres, puis trois mots.
private val CODE = Regex("^\\d{3}([-.\\s]+[a-zà-ÿ]+){3}$")

fun isPairingCode(text: String) = CODE.matches(text.trim().lowercase())

// Contenu d'un QR code d'appairage, collé à la place du code court (caméra
// absente ou refusée) : il garde sa casse.
fun isPairingInvite(text: String) = text.trim().startsWith("teskatl1:", ignoreCase = true)

class PairingViewModel(private val repo: TeskatlRepository, qrPayload: String?) : ViewModel() {
    private val _stage = MutableStateFlow<PairingStage>(PairingStage.Scan)
    val stage: StateFlow<PairingStage> = _stage
    private var job: Job? = null
    private var lastCode = ""

    init {
        if (qrPayload != null) start(PairingInput.QrPayload(qrPayload))
    }

    fun showCode() {
        _stage.value = PairingStage.Code(lastCode)
    }

    fun showScan() {
        _stage.value = PairingStage.Scan
    }

    fun edit(text: String) {
        _stage.value = PairingStage.Code(if (isPairingInvite(text)) text else text.lowercase())
    }

    fun submitCode() {
        val text = (_stage.value as? PairingStage.Code)?.text?.trim() ?: return
        if (isPairingInvite(text)) {
            start(PairingInput.QrPayload(text))
            return
        }
        if (!isPairingCode(text)) {
            _stage.value = PairingStage.Code(text, invalid = true)
            return
        }
        lastCode = text
        start(PairingInput.Code(text))
    }

    fun scanned(payload: String) {
        if (_stage.value == PairingStage.Scan) start(PairingInput.QrPayload(payload))
    }

    private fun start(input: PairingInput) {
        job?.cancel()
        job = viewModelScope.launch {
            repo.pair(input).collect { p ->
                _stage.value = when (p) {
                    is PairingProgress.InProgress -> PairingStage.Progress(p.done, p.current)
                    is PairingProgress.Succeeded -> PairingStage.Name(p.machineId, p.proposedName, p.proposedName)
                    is PairingProgress.AttemptFailed -> PairingStage.Failed(p.code, p.remainingAttempts)
                    is PairingProgress.Exhausted -> PairingStage.Exhausted(p.code)
                    PairingProgress.Expired -> PairingStage.Expired
                    is PairingProgress.AlreadyPaired -> PairingStage.AlreadyPaired(p.localName)
                    PairingProgress.Cancelled -> PairingStage.Scan
                    is PairingProgress.Failed -> PairingStage.Error(p.reason)
                }
            }
        }
    }

    fun rename(name: String) {
        (_stage.value as? PairingStage.Name)?.let { _stage.value = it.copy(name = name) }
    }

    // Termine l'appairage ; renvoie l'identifiant de la machine.
    suspend fun finish(): String? {
        val s = _stage.value as? PairingStage.Name ?: return null
        repo.finishPairing(s.machineId, s.name.ifBlank { s.proposed })
        return s.machineId
    }

    fun cancel() {
        job?.cancel()
        viewModelScope.launch { repo.cancelPairing() }
    }

    // Écran quitté (retour système) pendant l'échange : le cœur l'abandonne
    // aussitôt au lieu de le mener seul à son terme.
    override fun onCleared() {
        if (_stage.value is PairingStage.Progress) CoroutineScope(Dispatchers.Default).launch { repo.cancelPairing() }
    }
}

@Composable
fun PairingRoute(repo: TeskatlRepository, nav: Navigator, qrPayload: String?) {
    val vm = viewModel { PairingViewModel(repo, qrPayload) }
    val stage by vm.stage.collectAsStateWithLifecycle()
    val context = LocalContext.current
    var granted by remember {
        mutableStateOf(ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED)
    }
    var asked by remember { mutableStateOf(false) }
    val permission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) {
        granted = it
        asked = true
    }
    LaunchedEffect(stage) {
        if (stage == PairingStage.Scan && !granted && !asked) permission.launch(Manifest.permission.CAMERA)
    }
    val finishScope = androidx.compose.runtime.rememberCoroutineScope()
    PairingScreen(
        stage,
        camera = { m ->
            if (granted) QrScanner(m, vm::scanned) else CameraPlaceholder(m, refused = asked)
        },
        onCancel = {
            vm.cancel()
            nav.pop()
        },
        onEnterCode = vm::showCode,
        onScan = vm::showScan,
        onCodeChange = vm::edit,
        onSubmit = vm::submitCode,
        onRename = vm::rename,
        onFinish = {
            finishScope.launch {
                vm.finish()
                nav.pop()
            }
        },
    )
}

@Composable
fun PairingScreen(
    stage: PairingStage,
    camera: @Composable (Modifier) -> Unit,
    onCancel: () -> Unit,
    onEnterCode: () -> Unit,
    onScan: () -> Unit,
    onCodeChange: (String) -> Unit,
    onSubmit: () -> Unit,
    onRename: (String) -> Unit,
    onFinish: () -> Unit,
) {
    val c = Teskatl.colors
    val step = when (stage) {
        is PairingStage.Progress -> 2
        is PairingStage.Name -> 3
        else -> 1
    }
    Column(Modifier.fillMaxSize()) {
        if (stage is PairingStage.Name || stage is PairingStage.AlreadyPaired) {
            TopBar(stringResource(R.string.pairing_title))
        } else {
            TopBar(stringResource(R.string.pairing_title), TkIcons.Close, stringResource(R.string.pairing_cancel_label), onCancel)
        }
        Stepper(step)
        Column(
            Modifier.weight(1f).fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            when (stage) {
                PairingStage.Scan -> {
                    CommandHint(R.string.pairing_scan_before, R.string.pairing_scan_after, c.onSurface, small = false)
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) { camera(Modifier.size(300.dp)) }
                    Text(stringResource(R.string.pairing_scan_fallback), style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
                is PairingStage.Code -> {
                    CommandHint(R.string.pairing_code_before, R.string.pairing_code_after, c.onSurface, small = false)
                    LabeledField(
                        stringResource(R.string.pairing_code_label), stage.text, onCodeChange,
                        supporting = stringResource(if (stage.invalid) R.string.pairing_code_invalid else R.string.pairing_code_help),
                        mono = true, error = stage.invalid, onDone = onSubmit,
                        keyboard = KeyboardOptions(capitalization = KeyboardCapitalization.None, keyboardType = KeyboardType.Ascii, autoCorrectEnabled = false),
                    )
                    TerminalBox(listOf("$ teskatl pair", stringResource(R.string.pairing_example_code), stringResource(R.string.pairing_example_expiry)))
                }
                is PairingStage.Progress -> {
                    Text(stringResource(R.string.pairing_progress_intro), style = Teskatl.type.body, color = c.onSurface)
                    ProgressList(stage.done, stage.current)
                    Text(stringResource(R.string.pairing_progress_note), style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
                is PairingStage.Name -> {
                    ResultHeader(TkIcons.Check, c.primary, stringResource(R.string.pairing_done_title), stringResource(R.string.pairing_done_body))
                    LabeledField(
                        stringResource(R.string.pairing_name_label), stage.name, onRename,
                        supporting = stringResource(R.string.pairing_name_help, stage.proposed), onDone = onFinish,
                    )
                }
                is PairingStage.Failed -> {
                    ResultHeader(TkIcons.Warning, c.error, stringResource(R.string.pairing_failed_title), stringResource(R.string.pairing_failed_body))
                    CardBox(Modifier.fillMaxWidth(), radius = 12.dp, padding = PaddingValues(horizontal = 16.dp, vertical = 12.dp)) {
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Text(stringResource(R.string.pairing_check_title), style = Teskatl.type.button, color = c.onSurface)
                            Text(stringResource(R.string.pairing_check_code, stage.code), style = Teskatl.type.label, color = c.onSurfaceVariant)
                            Text(stringResource(R.string.pairing_check_network), style = Teskatl.type.label, color = c.onSurfaceVariant)
                            Text(stringResource(R.string.pairing_attempts_left, stage.remaining), style = Teskatl.type.label.copy(fontWeight = FontWeight.Medium), color = c.onSurface)
                        }
                    }
                }
                is PairingStage.Exhausted, PairingStage.Expired -> {
                    val exhausted = stage is PairingStage.Exhausted
                    ResultHeader(
                        if (exhausted) TkIcons.Lock else TkIcons.Clock, c.attention,
                        stringResource(if (exhausted) R.string.pairing_exhausted_title else R.string.pairing_expired_title),
                        stringResource(if (exhausted) R.string.pairing_exhausted_body else R.string.pairing_expired_body),
                    )
                    CommandHint(R.string.pairing_relaunch_before, R.string.pairing_relaunch_after, c.onSurface, small = false)
                    TerminalBox(listOf("$ teskatl pair"))
                }
                is PairingStage.Error -> {
                    ResultHeader(TkIcons.Warning, c.error, stringResource(R.string.pairing_error_title), failureText(stage.reason))
                }
                is PairingStage.AlreadyPaired -> {
                    ResultHeader(TkIcons.Desktop, c.primary, stringResource(R.string.pairing_known_title), stringResource(R.string.pairing_known_body, stage.name))
                }
            }
        }
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val full = Modifier.fillMaxWidth()
            when (stage) {
                PairingStage.Scan -> {
                    PillButton(stringResource(R.string.pairing_enter_code), onEnterCode, full, BtnKind.OUTLINED, TkIcons.Keyboard)
                    PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.TEXT)
                }
                is PairingStage.Code -> {
                    PillButton(stringResource(R.string.action_continue), onSubmit, full, enabled = stage.text.isNotBlank())
                    PillButton(stringResource(R.string.pairing_scan), onScan, full, BtnKind.OUTLINED, TkIcons.Qr)
                    PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.TEXT)
                }
                is PairingStage.Progress -> PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.OUTLINED)
                is PairingStage.Name -> PillButton(stringResource(R.string.action_finish), onFinish, full)
                is PairingStage.Failed -> {
                    PillButton(stringResource(R.string.pairing_fix_code), onEnterCode, full, icon = TkIcons.Edit)
                    PillButton(stringResource(R.string.pairing_scan), onScan, full, BtnKind.OUTLINED, TkIcons.Qr)
                    PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.TEXT)
                }
                is PairingStage.Error -> {
                    PillButton(stringResource(R.string.pairing_enter_code), onEnterCode, full, icon = TkIcons.Keyboard)
                    PillButton(stringResource(R.string.pairing_scan), onScan, full, BtnKind.OUTLINED, TkIcons.Qr)
                    PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.TEXT)
                }
                is PairingStage.Exhausted, PairingStage.Expired -> {
                    PillButton(stringResource(R.string.pairing_scan_new), onScan, full, icon = TkIcons.Qr)
                    PillButton(stringResource(R.string.pairing_enter_new), onEnterCode, full, BtnKind.OUTLINED, TkIcons.Keyboard)
                    PillButton(stringResource(R.string.action_cancel), onCancel, full, BtnKind.TEXT)
                }
                is PairingStage.AlreadyPaired -> PillButton(stringResource(R.string.action_finish), onCancel, full)
            }
        }
    }
}

// Trois étapes : Code, Connexion, Nom.
@Composable
private fun Stepper(current: Int) {
    val c = Teskatl.colors
    val labels = listOf(R.string.pairing_step_code, R.string.pairing_step_connection, R.string.pairing_step_name)
    val desc = stringResource(R.string.cd_pairing_step, current, labels.size, stringResource(labels[current - 1]))
    Row(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 8.dp).semantics(mergeDescendants = true) { contentDescription = desc },
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        labels.forEachIndexed { i, label ->
            val n = i + 1
            val reached = n <= current
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Box(Modifier.fillMaxWidth().height(4.dp).clip(RoundedCornerShape(2.dp)).background(if (reached) c.primary else c.outlineVariant))
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    val style = Teskatl.type.label.copy(fontWeight = if (n == current) FontWeight.Bold else FontWeight.Normal)
                    val color = if (reached) c.onSurface else c.onSurfaceVariant
                    if (n < current) Icon(TkIcons.Check, null, Modifier.size(14.dp), tint = c.primary) else Text("$n.", style = style, color = color)
                    Text(stringResource(label), style = style, color = color)
                }
            }
        }
    }
}

@Composable
private fun ProgressList(done: Set<PairingStep>, current: PairingStep) {
    val c = Teskatl.colors
    val labels = mapOf(
        PairingStep.CODE_READ to R.string.pairing_step_read,
        PairingStep.MACHINE_FOUND to R.string.pairing_step_found,
        PairingStep.SECURE_EXCHANGE to R.string.pairing_step_exchange,
        PairingStep.REGISTRATION to R.string.pairing_step_register,
    )
    CardBox(Modifier.fillMaxWidth(), padding = PaddingValues(horizontal = 16.dp, vertical = 4.dp)) {
        PairingStep.entries.forEach { s ->
            val state = when {
                s in done -> 0
                s == current -> 1
                else -> 2
            }
            Row(
                Modifier.fillMaxWidth().heightIn(min = 56.dp).semantics(mergeDescendants = true) {},
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                when (state) {
                    0 -> Icon(TkIcons.Check, null, tint = c.primary)
                    1 -> Icon(TkIcons.Spinner, null, tint = c.primary)
                    else -> Icon(TkIcons.Circle, null, tint = c.outline)
                }
                Text(
                    stringResource(labels.getValue(s)),
                    style = Teskatl.type.listBody.copy(fontWeight = if (state == 1) FontWeight.Medium else FontWeight.Normal),
                    color = c.onSurface, modifier = Modifier.weight(1f),
                )
                Text(
                    stringResource(listOf(R.string.step_done, R.string.step_running, R.string.step_pending)[state]),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                )
            }
        }
    }
}

@Composable
private fun TerminalBox(lines: List<String>) {
    val c = Teskatl.colors
    CardBox(Modifier.fillMaxWidth(), border = c.outlineVariant, radius = 12.dp, padding = PaddingValues(12.dp)) {
        lines.forEach { Text(it, style = Teskatl.type.code, color = c.onSurface) }
    }
}

// Cadre de l'aperçu de la caméra, avec ses quatre coins de visée.
@Composable
fun CameraFrame(modifier: Modifier, content: @Composable () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(24.dp)
    Box(
        modifier.clip(shape).background(c.deep).border(1.dp, c.outlineVariant, shape)
            .drawBehind {
                val len = 40.dp.toPx()
                val inset = 40.dp.toPx()
                val w = 4.dp.toPx()
                val pts = listOf(
                    Offset(inset, inset) to Pair(1f, 1f),
                    Offset(size.width - inset, inset) to Pair(-1f, 1f),
                    Offset(inset, size.height - inset) to Pair(1f, -1f),
                    Offset(size.width - inset, size.height - inset) to Pair(-1f, -1f),
                )
                pts.forEach { (o, d) ->
                    drawLine(c.primary, o, Offset(o.x + d.first * len, o.y), w, StrokeCap.Round)
                    drawLine(c.primary, o, Offset(o.x, o.y + d.second * len), w, StrokeCap.Round)
                }
            },
        contentAlignment = Alignment.Center,
    ) { content() }
}

@Composable
fun CameraPlaceholder(modifier: Modifier, refused: Boolean = false) {
    CameraFrame(modifier) {
        Text(
            stringResource(if (refused) R.string.pairing_camera_refused else R.string.pairing_camera_preview),
            style = Teskatl.type.label, color = Teskatl.colors.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 56.dp),
        )
    }
}
