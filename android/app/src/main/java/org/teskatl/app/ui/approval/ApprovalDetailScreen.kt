package org.teskatl.app.ui.approval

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
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import java.time.Duration
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.ArgumentsCard
import org.teskatl.app.ui.Destination
import org.teskatl.app.ui.DetailSection
import org.teskatl.app.ui.KeyValue
import org.teskatl.app.ui.KeyValueText
import org.teskatl.app.ui.LineWrap
import org.teskatl.app.ui.LocalNow
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.agentDisplay
import org.teskatl.app.ui.conversation.TimelineViewModel
import org.teskatl.app.ui.conversation.approvalLook
import org.teskatl.app.ui.conversation.approvalOrigin
import org.teskatl.app.ui.conversation.formatArguments
import org.teskatl.app.ui.countdown
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.hhmm
import org.teskatl.app.ui.theme.Teskatl

private fun Timeline.approval(id: String): ApprovalRequest? = pendingApproval?.takeIf { it.id == id }
    ?: items.firstNotNullOfOrNull { item ->
        when (item) {
            is TimelineItem.ApprovalDecided -> item.request.takeIf { it.id == id }
            is TimelineItem.Tool -> item.approval?.takeIf { it.id == id }
            else -> null
        }
    }

@Composable
fun ApprovalDetailRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef, approvalId: String) {
    val vm = viewModel(key = "approval/$approvalId") { TimelineViewModel(repo, ref) { it.approval(approvalId) != null } }
    org.teskatl.app.ui.conversation.VisibleSession(repo, ref)
    val timeline by vm.timeline.collectAsStateWithLifecycle()
    val session by vm.session.collectAsStateWithLifecycle()
    val machine by vm.machine.collectAsStateWithLifecycle()
    val wrap by vm.wrapLines.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()
    var busy by remember { mutableStateOf(false) }
    var late by remember { mutableStateOf<ApprovalReplyResult?>(null) }
    val request = timeline.approval(approvalId) ?: return
    val s = session ?: return
    ApprovalDetailScreen(
        request, s, machine?.localName ?: "", busy, late,
        onBack = { nav.pop() },
        wrap = LineWrap(wrap, vm::wrapLines),
        onDecide = { d ->
            busy = true
            scope.launch {
                when (val r = repo.replyApproval(ref.machineId, approvalId, d)) {
                    is ApprovalReplyResult.Applied -> nav.pop()
                    else -> late = r
                }
                busy = false
            }
        },
    )
}

@Composable
fun ApprovalDetailScreen(
    r: ApprovalRequest,
    session: Session,
    machine: String,
    busy: Boolean,
    error: ApprovalReplyResult?,
    onBack: () -> Unit,
    onDecide: (ApprovalDecision) -> Unit,
    wrap: LineWrap = LineWrap(),
) {
    val c = Teskatl.colors
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.approval_title), TkIcons.Back, stringResource(R.string.back_to_conversation), onBack, subtitle = {
            Destination(machine, session.displayName)
        })
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 16.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column {
                KeyValueText(stringResource(R.string.kv_machine), machine)
                KeyValueText(stringResource(R.string.kv_session), "${session.displayName} · ${session.shortId}", mono = true)
                KeyValueText(stringResource(R.string.kv_agent), agentDisplay(session.agent))
                KeyValueText(stringResource(R.string.kv_tool), r.toolName, mono = true)
                KeyValueText(stringResource(R.string.kv_requested), stringResource(R.string.at_time, hhmm(r.requestedAt)))
                if (r.state == ApprovalState.PENDING) {
                    r.deadline?.let { d ->
                        val left = Duration.between(LocalNow.current, d).coerceAtLeast(Duration.ZERO)
                        KeyValueText(stringResource(R.string.kv_expires), stringResource(R.string.expires_at_in, hhmm(d), countdown(left)))
                    }
                } else {
                    val look = approvalLook(r.state)
                    KeyValue(stringResource(R.string.kv_decision)) {
                        Column {
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
                                Text(look.label, style = Teskatl.type.button, color = look.color)
                            }
                            Text(approvalOrigin(r), style = Teskatl.type.label, color = c.onSurfaceVariant)
                        }
                    }
                }
            }
            val args = r.arguments.ifEmpty { listOf("command" to r.summary) }
            Column {
                DetailSection(stringResource(R.string.section_arguments), formatArguments(args), wrap, args.map { it.second })
                ArgumentsCard(args, wrap.on)
            }
            if (r.state == ApprovalState.PENDING) {
                Text(
                    stringResource(if (session.can(Capability.LOCAL_UI)) R.string.approval_note_local else R.string.approval_note),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                )
            }
            val reason = when (error) {
                is ApprovalReplyResult.Rejected -> org.teskatl.app.ui.conversation.lateReason(error.effective, error.decider)
                is ApprovalReplyResult.Failed -> failureText(error.reason)
                else -> null
            }
            if (reason != null) Text(stringResource(R.string.approval_not_applied, reason), style = Teskatl.type.label, color = c.error)
        }
        if (r.state == ApprovalState.PENDING) {
            Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                PillButton(stringResource(R.string.action_refuse), { onDecide(ApprovalDecision.REFUSE) }, Modifier.weight(1f), BtnKind.ON_ATTENTION_OUTLINED, TkIcons.Close, enabled = !busy)
                PillButton(stringResource(R.string.action_accept), { onDecide(ApprovalDecision.ACCEPT) }, Modifier.weight(1f), icon = TkIcons.Check, enabled = !busy)
            }
        }
    }
}
