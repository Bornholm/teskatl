package org.teskatl.app.ui.conversation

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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import org.teskatl.app.R
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.failureReason
import org.teskatl.app.conversation.isWholeReason
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.ui.ArgumentsCard
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.Destination
import org.teskatl.app.ui.DetailSection
import org.teskatl.app.ui.DetailText
import org.teskatl.app.ui.KeyValue
import org.teskatl.app.ui.KeyValueText
import org.teskatl.app.ui.LineWrap
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.duration
import org.teskatl.app.ui.eventTime
import org.teskatl.app.ui.theme.Teskatl

// Arguments alignés « nom  valeur », pour la copie.
fun formatArguments(args: List<Pair<String, String>>): String {
    val w = args.maxOfOrNull { it.first.length } ?: 0
    return args.joinToString("\n") { (k, v) -> k.padEnd(w + 2) + v }
}

private fun Timeline.tool(callId: String): TimelineItem.Tool? =
    items.firstNotNullOfOrNull { item -> (item as? TimelineItem.Tool)?.takeIf { it.call.id == callId } }

@Composable
fun ToolDetailRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef, callId: String) {
    val vm = viewModel(key = "tool/$callId") { TimelineViewModel(repo, ref) { it.tool(callId) != null } }
    val timeline by vm.timeline.collectAsStateWithLifecycle()
    val session by vm.session.collectAsStateWithLifecycle()
    val machine by vm.machine.collectAsStateWithLifecycle()
    val item = timeline.tool(callId) ?: return
    val wrap by vm.wrapLines.collectAsStateWithLifecycle()
    ToolDetailScreen(item.call, item.approval, machine?.localName ?: "", session?.displayName ?: "", LineWrap(wrap, vm::wrapLines)) { nav.pop() }
}

@Composable
fun ToolDetailScreen(call: ToolCall, approval: ApprovalRequest?, machine: String, session: String, wrap: LineWrap, onBack: () -> Unit) {
    val c = Teskatl.colors
    // Raison d'un échec, en tête. Une sortie courte est la raison entière :
    // elle n'est pas répétée plus bas.
    val reason = failureReason(call)
    val output = call.output?.takeIf { reason == null || !isWholeReason(it) }
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.tool_detail_title), TkIcons.Back, stringResource(R.string.back_to_conversation), onBack, subtitle = {
            Destination(machine, session)
        })
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (reason != null) FailureCard(call, if (output == null) call.output.orEmpty().trim() else reason)
            Column {
                KeyValueText(stringResource(R.string.kv_tool), call.name, mono = true)
                if (reason == null) KeyValue(stringResource(R.string.kv_state)) { ToolState(call) }
                // Décision et origine d'un appel soumis à approbation (F11-10).
                if (approval != null && approval.state != ApprovalState.PENDING) {
                    KeyValueText(stringResource(R.string.kv_approval), approvalLook(approval.state).label + " " + approvalOrigin(approval))
                }
                // Sans date connue (historique importé), rien plutôt que
                // l'heure de l'import.
                if (call.dated) {
                    val started = eventTime(call.startedAt)
                    KeyValueText(
                        stringResource(R.string.kv_turn),
                        call.elapsed?.let { stringResource(R.string.tool_started_duration, started, duration(it)) }
                            ?: stringResource(R.string.tool_started, started),
                    )
                }
            }
            if (call.arguments.isNotEmpty()) {
                Column {
                    DetailSection(stringResource(R.string.section_arguments), formatArguments(call.arguments), wrap, call.arguments.map { it.second })
                    ArgumentsCard(call.arguments, wrap.on)
                }
            }
            if (output != null) OutputSection(call, output, wrap)
            else if (call.status == ToolStatus.IN_PROGRESS) {
                Text(stringResource(R.string.output_pending), style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
            // Donnée de diagnostic : en bas, à sélectionner au besoin.
            SelectionContainer {
                Text(stringResource(R.string.tool_call_id, call.id), style = Teskatl.type.label, color = c.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun ToolState(call: ToolCall) {
    val look = toolLook(call.status)
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
        val text = if (call.exitCode != null && call.status != ToolStatus.IN_PROGRESS) {
            stringResource(R.string.tool_state_exit, look.label, call.exitCode)
        } else look.label
        Text(text, style = Teskatl.type.button, color = look.color)
    }
}

// État et raison d'un appel en échec ou refusé. La raison se lit en entier,
// toujours coupée à la largeur.
@Composable
private fun FailureCard(call: ToolCall, reason: String) {
    val c = Teskatl.colors
    val clipboard = LocalClipboardManager.current
    CardBox(Modifier.fillMaxWidth(), border = toolLook(call.status).color, radius = 12.dp, padding = PaddingValues(start = 12.dp, bottom = 12.dp)) {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.weight(1f)) { ToolState(call) }
            TextAction(stringResource(R.string.action_copy), { clipboard.setText(AnnotatedString(reason)) }, TkIcons.Copy, small = true)
        }
        Text(reason, style = Teskatl.type.message, color = c.onSurface, modifier = Modifier.padding(end = 12.dp))
    }
}

@Composable
private fun OutputSection(call: ToolCall, output: String, wrap: LineWrap) {
    val c = Teskatl.colors
    val lines = output.trimEnd('\n').lines()
    val total = maxOf(call.totalLines ?: lines.size, lines.size)
    var shown by rememberSaveable(call.id) { mutableIntStateOf(minOf(PAGE, lines.size)) }
    Column {
        DetailSection(stringResource(R.string.section_output), output, wrap)
        DetailText(lines.take(shown).joinToString("\n"), wrap.on)
        // Rien à dire d'une sortie montrée en entier.
        if (shown < lines.size) {
            Text(
                stringResource(R.string.output_lines, 1, shown, total), style = Teskatl.type.label, color = c.onSurfaceVariant,
                modifier = Modifier.padding(vertical = 8.dp),
            )
            PillButton(stringResource(R.string.output_more), { shown = minOf(shown + PAGE, lines.size) }, kind = BtnKind.TONAL, icon = TkIcons.ChevronDown)
        } else if (lines.size < total) {
            Text(
                stringResource(R.string.output_truncated, lines.size, total), style = Teskatl.type.label, color = c.onSurfaceVariant,
                modifier = Modifier.padding(top = 8.dp),
            )
        }
    }
}

private const val PAGE = 40
