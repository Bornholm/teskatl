package org.teskatl.app.ui.conversation

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import java.time.Duration
import org.teskatl.app.R
import org.teskatl.app.ui.Destination
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.CodeCard
import org.teskatl.app.ui.KeyValue
import org.teskatl.app.ui.KeyValueText
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.SectionHeader
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.duration
import org.teskatl.app.ui.hhmm
import org.teskatl.app.ui.theme.Teskatl

// Arguments alignés « nom  valeur », comme dans les maquettes.
fun formatArguments(args: List<Pair<String, String>>): String {
    val w = args.maxOfOrNull { it.first.length } ?: 0
    return args.joinToString("\n") { (k, v) -> k.padEnd(w + 2) + v }
}

@Composable
fun ToolDetailRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef, callId: String) {
    val vm = viewModel(key = "tool/$callId") { TimelineViewModel(repo, ref) }
    val timeline by vm.timeline.collectAsStateWithLifecycle()
    val session by vm.session.collectAsStateWithLifecycle()
    val machine by vm.machine.collectAsStateWithLifecycle()
    val call = timeline.items.filterIsInstance<TimelineItem.Tool>().firstOrNull { it.call.id == callId }?.call ?: return
    ToolDetailScreen(call, machine?.localName ?: "", session?.displayName ?: "") { nav.pop() }
}

@Composable
fun ToolDetailScreen(call: ToolCall, machine: String, session: String, onBack: () -> Unit) {
    val c = Teskatl.colors
    val look = toolLook(call.status)
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.tool_detail_title), TkIcons.Back, stringResource(R.string.back_to_conversation), onBack, subtitle = {
            Destination(machine, session)
        })
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column {
                KeyValueText(stringResource(R.string.kv_tool), call.name, mono = true)
                KeyValue(stringResource(R.string.kv_state)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
                        val text = if (call.exitCode != null && call.status != ToolStatus.IN_PROGRESS) {
                            stringResource(R.string.tool_state_exit, look.label, call.exitCode)
                        } else look.label
                        Text(text, style = Teskatl.type.button, color = look.color)
                    }
                }
                KeyValueText(stringResource(R.string.kv_id), call.id, mono = true)
                val started = hhmm(call.startedAt)
                KeyValueText(
                    stringResource(R.string.kv_turn),
                    call.endedAt?.let { stringResource(R.string.tool_started_duration, started, duration(Duration.between(call.startedAt, it))) }
                        ?: stringResource(R.string.tool_started, started),
                )
            }
            if (call.arguments.isNotEmpty()) {
                SectionHeader(stringResource(R.string.section_arguments))
                CodeCard(stringResource(R.string.code_text), formatArguments(call.arguments))
            }
            val output = call.output
            if (output != null) {
                SectionHeader(stringResource(R.string.section_output))
                val lines = output.lines()
                val total = maxOf(call.totalLines ?: lines.size, lines.size)
                var shown by rememberSaveable(call.id) { mutableIntStateOf(minOf(PAGE, lines.size)) }
                CodeCard(stringResource(R.string.output_lines, 1, shown, total), lines.take(shown).joinToString("\n"))
                if (shown < lines.size) {
                    PillButton(stringResource(R.string.output_more), { shown = minOf(shown + PAGE, lines.size) }, kind = BtnKind.TONAL, icon = TkIcons.ChevronDown)
                } else if (lines.size < total) {
                    Text(stringResource(R.string.output_truncated, lines.size, total), style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
            } else if (call.status == ToolStatus.IN_PROGRESS) {
                Text(stringResource(R.string.output_pending), style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
        }
    }
}

private const val PAGE = 40
