package org.teskatl.app.ui.conversation

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.onLongClick
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import java.time.Duration
import org.teskatl.app.R
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.TimelineRow
import org.teskatl.app.conversation.failureReason
import org.teskatl.app.conversation.shortArgument
import org.teskatl.app.conversation.toolNames
import org.teskatl.app.markdown.LinkedText
import org.teskatl.app.markdown.MarkdownView
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.TurnEndReason
import org.teskatl.app.model.shortModel
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.LabeledDivider
import org.teskatl.app.ui.LocalNow
import org.teskatl.app.ui.ScrollIndicator
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.atTime
import org.teskatl.app.ui.dayTime
import org.teskatl.app.ui.duration
import org.teskatl.app.ui.eventTime
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.fileSize
import org.teskatl.app.ui.gapTime
import org.teskatl.app.ui.hhmm
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Teskatl

// --- Messages -------------------------------------------------------------

@Composable
fun originLabel(origin: Origin): String = when (origin) {
    is Origin.Device -> if (origin.thisDevice) stringResource(R.string.origin_this_phone) else stringResource(R.string.origin_device, origin.name)
    Origin.LocalUi -> stringResource(R.string.origin_local_ui)
    Origin.Agent, Origin.Daemon -> stringResource(R.string.origin_machine)
    is Origin.Extension -> stringResource(R.string.origin_extension, origin.name)
}

data class Look(val label: String, val icon: ImageVector, val color: Color)

@Composable
fun commandLook(state: CommandState): Look? {
    val c = Teskatl.colors
    return when (state) {
        CommandState.DRAFT -> null
        CommandState.QUEUED -> Look(stringResource(R.string.cmd_queued), TkIcons.Hourglass, c.onSurfaceVariant)
        CommandState.SENDING -> Look(stringResource(R.string.cmd_sending), TkIcons.Spinner, c.onSurfaceVariant)
        CommandState.RECEIVED_BY_MACHINE -> Look(stringResource(R.string.cmd_received), TkIcons.Check, c.onSurfaceVariant)
        CommandState.ACCEPTED_BY_AGENT -> Look(stringResource(R.string.cmd_accepted), TkIcons.DoubleCheck, c.primary)
        CommandState.FAILED -> Look(stringResource(R.string.cmd_failed), TkIcons.Warning, c.error)
        CommandState.UNKNOWN -> Look(stringResource(R.string.cmd_unknown), TkIcons.Help, c.attention)
    }
}

// Un appui long copie le message entier, tel qu'il a été écrit. Le geste est
// lu avant le contenu : un lien le prendrait pour un toucher et s'ouvrirait.
@Composable
private fun Modifier.copyOnLongPress(text: String, onCopied: () -> Unit): Modifier {
    val clipboard = LocalClipboardManager.current
    val haptic = LocalHapticFeedback.current
    val label = stringResource(R.string.action_copy_message)
    val copy by rememberUpdatedState {
        clipboard.setText(AnnotatedString(text))
        onCopied()
    }
    return semantics(mergeDescendants = true) {
        onLongClick(label) {
            copy()
            true
        }
    }.pointerInput(Unit) {
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            // Null si le doigt est encore posé, sans avoir bougé, au bout du délai.
            val ended = withTimeoutOrNull(viewConfiguration.longPressTimeoutMillis) {
                do {
                    val event = awaitPointerEvent(PointerEventPass.Initial)
                    val finger = event.changes.singleOrNull { it.id == down.id }
                    val still = finger != null && event.changes.size == 1 && finger.pressed &&
                        (finger.position - down.position).getDistance() <= viewConfiguration.touchSlop
                } while (still)
                true
            }
            if (ended != null) return@awaitEachGesture
            haptic.performHapticFeedback(HapticFeedbackType.LongPress)
            copy()
            do {
                val event = awaitPointerEvent(PointerEventPass.Initial)
                event.changes.forEach { it.consume() }
            } while (event.changes.any { it.pressed })
        }
    }
}

@Composable
fun UserMessageView(
    item: TimelineItem.UserMessage,
    offline: Boolean,
    onEdit: (OutgoingCommand) -> Unit,
    onRetry: (OutgoingCommand) -> Unit,
    onDelete: (OutgoingCommand) -> Unit = {},
    onCopied: () -> Unit = {},
) {
    val c = Teskatl.colors
    val cmd = item.command
    Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.End, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Column(
            Modifier
                .widthIn(max = 320.dp)
                .clip(RoundedCornerShape(20.dp, 20.dp, 4.dp, 20.dp))
                .background(c.primaryContainer)
                .then(if (item.text.isNotEmpty()) Modifier.copyOnLongPress(item.text, onCopied) else Modifier)
                .padding(horizontal = 14.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (item.text.isNotEmpty()) LinkedText(item.text, Teskatl.type.message, c.onPrimaryContainer)
            item.attachments.forEach { a ->
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Icon(TkIcons.Attach, null, Modifier.size(14.dp), tint = c.onPrimaryContainer)
                    Text("${a.name} · ${fileSize(a.size)}", style = Teskatl.type.codeMeta, color = c.onPrimaryContainer)
                }
            }
        }
        val origin = if (cmd != null) stringResource(R.string.origin_this_phone) else originLabel(item.origin)
        Row(
            Modifier.semantics(mergeDescendants = true) {},
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(if (item.at != null) "$origin · ${eventTime(item.at)}" else origin, style = Teskatl.type.label, color = c.onSurfaceVariant)
            cmd?.let { commandLook(it.state) }?.let { look ->
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    Icon(look.icon, null, Modifier.size(14.dp), tint = look.color)
                    Text(look.label, style = Teskatl.type.labelStrong, color = look.color)
                }
            }
        }
        if (cmd != null) {
            val note = when {
                item.unread -> stringResource(R.string.cmd_unread_note)
                cmd.undeliverable -> cmd.failure?.let { failureText(it) } ?: stringResource(R.string.cmd_undeliverable)
                cmd.state == CommandState.QUEUED -> stringResource(if (offline) R.string.cmd_queued_note_offline else R.string.cmd_queued_note)
                cmd.state == CommandState.UNKNOWN -> stringResource(R.string.cmd_unknown_note)
                cmd.state == CommandState.FAILED -> cmd.failure?.let { failureText(it) } ?: stringResource(R.string.cmd_failed_note)
                cmd.state == CommandState.RECEIVED_BY_MACHINE && cmd.mode == DeliveryMode.FOLLOW_UP -> stringResource(R.string.cmd_follow_up_note)
                cmd.state == CommandState.RECEIVED_BY_MACHINE && cmd.mode == DeliveryMode.STEER -> stringResource(R.string.cmd_steer_note)
                else -> null
            }
            if (note != null) Text(note, style = Teskatl.type.label, color = c.onSurfaceVariant, modifier = Modifier.widthIn(max = 320.dp))
            if (cmd.state == CommandState.FAILED && !cmd.undeliverable) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    TextAction(stringResource(R.string.action_edit), { onEdit(cmd) }, TkIcons.Edit)
                    TextAction(stringResource(R.string.action_retry), { onRetry(cmd) }, TkIcons.Retry)
                    // Sans texte : trois libellés ne tiennent pas sur un petit écran.
                    IconBtn(TkIcons.Trash, stringResource(R.string.action_delete), { onDelete(cmd) }, tint = c.onSurfaceVariant, iconSize = 18.dp)
                }
            }
            // Résultat inconnu : l'instruction a pu être traitée. Rien ne
            // repart seul ; l'utilisateur la relance ou la retire.
            if (cmd.state == CommandState.UNKNOWN) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    TextAction(stringResource(R.string.action_retry), { onRetry(cmd) }, TkIcons.Retry)
                    TextAction(stringResource(R.string.action_delete), { onDelete(cmd) }, TkIcons.Trash, color = Teskatl.colors.onSurfaceVariant)
                }
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
fun AgentMessageView(item: TimelineItem.AgentMessage, onCopied: () -> Unit) {
    val c = Teskatl.colors
    // Message d'une extension : le modèle ne l'a pas écrit, il est encadré
    // et nommé.
    if (item.extension != null) {
        CardBox(Modifier.fillMaxWidth(), border = c.outlineVariant, radius = 12.dp, padding = PaddingValues(12.dp)) {
            Text(
                if (item.extension.isBlank()) stringResource(R.string.origin_extension_unnamed) else stringResource(R.string.origin_extension, item.extension),
                style = Teskatl.type.labelStrong, color = c.onSurfaceVariant, modifier = Modifier.padding(bottom = 6.dp),
            )
            AgentMessageView(item.copy(extension = null), onCopied)
        }
        return
    }
    val clipboard = LocalClipboardManager.current
    val copyLabel = stringResource(R.string.action_copy_message)
    Column(
        Modifier.fillMaxWidth().combinedClickable(
            onClick = {}, onLongClickLabel = copyLabel,
            onLongClick = {
                clipboard.setText(AnnotatedString(item.text))
                onCopied()
            },
            indication = null, interactionSource = null,
        ),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        val streaming = item.status == MessageStatus.STREAMING
        // Encore vide, l'indicateur de génération suffit.
        if (item.text.isNotBlank()) MarkdownView(item.text, streaming)
        when (item.status) {
            MessageStatus.STREAMING -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(TkIcons.Spinner, null, Modifier.size(14.dp), tint = c.primary)
                Text(stringResource(R.string.msg_generating), style = Teskatl.type.labelStrong, color = c.primary)
            }
            MessageStatus.INTERRUPTED -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(TkIcons.Stop, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
                Text(stringResource(R.string.msg_interrupted), style = Teskatl.type.labelStrong, color = c.onSurfaceVariant)
            }
            MessageStatus.ERROR -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(TkIcons.Warning, null, Modifier.size(14.dp), tint = c.error)
                Text(stringResource(R.string.msg_error), style = Teskatl.type.labelStrong, color = c.error)
            }
            MessageStatus.COMPLETE -> Unit
        }
    }
}

// Nom de l'agent, en tête d'une suite de ses éléments.
@Composable
fun AgentLabel(agentName: String) =
    Text(agentName, style = Teskatl.type.labelStrong, color = Teskatl.colors.onSurfaceVariant, modifier = Modifier.padding(bottom = 4.dp))

// --- Appels d'outils ------------------------------------------------------

@Composable
fun toolLook(status: ToolStatus): Look {
    val c = Teskatl.colors
    return when (status) {
        ToolStatus.PENDING_APPROVAL -> Look(stringResource(R.string.tool_pending), TkIcons.Hourglass, c.attention)
        ToolStatus.IN_PROGRESS -> Look(stringResource(R.string.tool_running), TkIcons.Spinner, c.primary)
        ToolStatus.SUCCEEDED -> Look(stringResource(R.string.tool_succeeded), TkIcons.Check, c.primary)
        ToolStatus.FAILED -> Look(stringResource(R.string.tool_failed), TkIcons.Warning, c.error)
        ToolStatus.REFUSED -> Look(stringResource(R.string.tool_refused), TkIcons.Refused, c.onSurfaceVariant)
    }
}

@Composable
fun deciderText(d: Decider?): String = when (d) {
    Decider.LocalUi -> stringResource(R.string.decider_local_ui)
    is Decider.Device -> if (d.thisDevice) stringResource(R.string.decider_this_phone) else stringResource(R.string.decider_device, d.name)
    Decider.Expiry -> stringResource(R.string.decider_expiry)
    Decider.Cancellation -> stringResource(R.string.decider_cancel)
    null -> ""
}

// Précision qui suit l'état d'un appel : « 128 lignes », « depuis 6 s ».
@Composable
fun toolDetail(call: ToolCall, approval: ApprovalRequest?, stale: Boolean): String? {
    val now = LocalNow.current
    val elapsed = call.elapsed
    return when (call.status) {
        ToolStatus.IN_PROGRESS -> if (stale) stringResource(R.string.tool_stale) else stringResource(R.string.tool_since, org.teskatl.app.ui.countdown(Duration.between(call.startedAt, now)))
        ToolStatus.PENDING_APPROVAL -> stringResource(R.string.tool_requested_at, hhmm(approval?.requestedAt ?: call.startedAt))
        ToolStatus.REFUSED -> approval?.decider?.let { deciderText(it) }
        ToolStatus.SUCCEEDED, ToolStatus.FAILED -> when {
            call.exitCode != null && elapsed != null -> stringResource(R.string.tool_exit_duration, call.exitCode, duration(elapsed))
            call.totalLines != null -> org.teskatl.app.ui.plural(R.plurals.tool_lines, call.totalLines)
            elapsed != null -> duration(elapsed)
            else -> null
        }
    }
}

// Hauteur d'une ligne d'outil : celle d'une cible tactile.
private val TOOL_ROW = 48.dp

// Appel d'outil sur une ligne : état, nom, partie utile de l'argument. Un
// état à surveiller, ou une décision, se lit dessous en toutes lettres.
@Composable
fun ToolCallLine(
    item: TimelineItem.Tool,
    workingDirectory: String,
    details: Boolean,
    stale: Boolean,
    onOpen: () -> Unit,
) {
    val c = Teskatl.colors
    val call = item.call
    val look = toolLook(call.status)
    val quiet = call.status == ToolStatus.SUCCEEDED
    val detail = toolDetail(call, item.approval, stale)
    val accepted = item.approval?.takeIf { it.state == ApprovalState.ACCEPTED }
    val argument = call.mainArgument?.takeIf { details }?.let { shortArgument(it, workingDirectory) }
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = TOOL_ROW)
            .then(if (details) Modifier.clickable(role = Role.Button, onClickLabel = stringResource(R.string.tool_detail_title), onClick = onOpen) else Modifier)
            .semantics(mergeDescendants = true) { stateDescription = look.label }
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
        Column(Modifier.weight(1f)) {
            Text(
                buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.Medium, color = if (quiet) c.onSurfaceVariant else c.onSurface)) { append(call.name) }
                    if (!argument.isNullOrEmpty()) append("  $argument")
                },
                style = Teskatl.type.codeMeta, color = c.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            if (!quiet || accepted != null) {
                Text(
                    buildAnnotatedString {
                        if (!quiet) {
                            withStyle(SpanStyle(color = look.color, fontWeight = FontWeight.Medium)) { append(look.label) }
                            if (detail != null) append(" · $detail")
                        }
                        if (accepted != null) {
                            if (!quiet) append(" · ")
                            append(stringResource(R.string.approval_accepted) + " " + approvalOrigin(accepted))
                        }
                    },
                    style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis,
                )
            }
            if (details) failureReason(call)?.let {
                Text(it, style = Teskatl.type.label, color = c.onSurface, maxLines = 3, overflow = TextOverflow.Ellipsis)
            }
        }
        if (quiet && detail != null) Text(detail, style = Teskatl.type.label, color = c.onSurfaceVariant)
        if (details) Icon(TkIcons.ChevronRight, null, Modifier.size(16.dp), tint = c.onSurfaceVariant)
    }
}

// Appels terminés avec succès, repliés en une ligne.
@Composable
fun ToolGroupLine(group: TimelineRow.Group, onToggle: () -> Unit) {
    val c = Teskatl.colors
    val look = toolLook(ToolStatus.SUCCEEDED)
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = TOOL_ROW)
            .clickable(
                role = Role.Button,
                onClickLabel = stringResource(if (group.expanded) R.string.action_collapse else R.string.action_expand), onClick = onToggle,
            )
            .semantics(mergeDescendants = true) { stateDescription = look.label }
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(look.icon, null, Modifier.size(16.dp), tint = look.color)
        Text(
            buildAnnotatedString {
                withStyle(SpanStyle(fontWeight = FontWeight.Medium, color = c.onSurface)) {
                    append(org.teskatl.app.ui.plural(R.plurals.tool_group, group.calls.size))
                }
                append("  ")
                withStyle(SpanStyle(fontFamily = Mono)) { append(toolNames(group.calls.map { it.call })) }
            },
            style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        Icon(if (group.expanded) TkIcons.ChevronUp else TkIcons.ChevronDown, null, Modifier.size(16.dp), tint = c.onSurfaceVariant)
    }
}

// --- Approbations résolues -------------------------------------------------

@Composable
fun approvalLook(state: ApprovalState): Look {
    val c = Teskatl.colors
    return when (state) {
        ApprovalState.PENDING -> Look(stringResource(R.string.approval_pending), TkIcons.Warning, c.attention)
        ApprovalState.ACCEPTED -> Look(stringResource(R.string.approval_accepted), TkIcons.Check, c.primary)
        ApprovalState.REFUSED -> Look(stringResource(R.string.approval_refused), TkIcons.Refused, c.error)
        ApprovalState.EXPIRED -> Look(stringResource(R.string.approval_expired), TkIcons.Clock, c.attention)
        ApprovalState.CANCELLED -> Look(stringResource(R.string.approval_cancelled), TkIcons.Close, c.onSurfaceVariant)
    }
}

@Composable
fun approvalOrigin(r: ApprovalRequest): String {
    val at = r.decidedAt
    return when (r.state) {
        ApprovalState.EXPIRED -> {
            val after = r.deadline?.let { duration(Duration.between(r.requestedAt, it)) } ?: ""
            stringResource(R.string.approval_expired_detail, after)
        }
        ApprovalState.CANCELLED -> stringResource(R.string.approval_cancelled_detail)
        else -> if (at != null) stringResource(R.string.approval_origin_at, deciderText(r.decider), hhmm(at)) else deciderText(r.decider)
    }
}

@Composable
fun ApprovalDecidedCard(r: ApprovalRequest) {
    val c = Teskatl.colors
    val look = approvalLook(r.state)
    CardBox(
        Modifier.fillMaxWidth().semantics(mergeDescendants = true) {}, border = c.outlineVariant, radius = 12.dp,
        padding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
    ) {
        Text(
            buildAnnotatedString {
                withStyle(SpanStyle(fontWeight = FontWeight.Medium)) { append(r.toolName) }
                append("  ${r.summary}")
            },
            style = Teskatl.type.code, color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis,
        )
        Row(Modifier.padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Icon(look.icon, null, Modifier.size(14.dp), tint = look.color)
            Text(look.label, style = Teskatl.type.label.copy(fontWeight = FontWeight.Bold), color = look.color)
            Text(approvalOrigin(r), style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 2)
        }
    }
}

// --- Fichiers -------------------------------------------------------------

@Composable
fun typeLabel(t: Transfer): String {
    val ext = t.name.substringAfterLast('.', "").lowercase()
    return when {
        ext == "md" || t.mimeType == "text/markdown" -> stringResource(R.string.type_markdown)
        ext == "png" -> stringResource(R.string.type_png)
        ext == "jpg" || ext == "jpeg" -> stringResource(R.string.type_jpeg)
        ext == "csv" -> stringResource(R.string.type_csv)
        ext == "pdf" -> stringResource(R.string.type_pdf)
        ext == "zip" -> stringResource(R.string.type_zip)
        t.mimeType?.startsWith("text/") == true -> stringResource(R.string.type_text)
        else -> stringResource(R.string.type_binary)
    }
}

fun transferIconFor(mime: String?): ImageVector = if (mime?.startsWith("image/") == true) TkIcons.Image else TkIcons.File

fun transferIcon(t: Transfer): ImageVector = transferIconFor(t.mimeType)

// Fichier envoyé par l'agent, dans le fil ou dans la liste des fichiers.
@Composable
fun FileEntry(
    t: Transfer,
    autoLimit: Long,
    inCard: Boolean,
    timeLabel: String?,
    onOpen: () -> Unit,
    onShare: () -> Unit,
    onDownload: () -> Unit,
    onCancel: () -> Unit,
    onDelete: (() -> Unit)?,
) {
    val c = Teskatl.colors
    val body: @Composable () -> Unit = {
        Row(Modifier.semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(
                Modifier.size(40.dp).clip(RoundedCornerShape(8.dp)).background(if (inCard) c.surfaceContainerHigh else c.surfaceContainer),
                contentAlignment = Alignment.Center,
            ) { Icon(transferIcon(t), null, Modifier.size(22.dp), tint = c.onSurfaceVariant) }
            Column(Modifier.weight(1f)) {
                Text(t.name, style = Teskatl.type.code, color = c.onSurface, maxLines = if (inCard) 1 else 3, overflow = TextOverflow.Ellipsis)
                val meta = listOfNotNull(fileSize(t.size), typeLabel(t), timeLabel).joinToString(" · ")
                if (inCard && t.state == TransferState.VERIFIED) {
                    FlowRow(itemVerticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text("$meta ·", style = Teskatl.type.label, color = c.onSurfaceVariant)
                        Icon(TkIcons.Check, null, Modifier.size(14.dp), tint = c.primary)
                        Text(stringResource(R.string.file_verified), style = Teskatl.type.labelStrong, color = c.primary)
                    }
                } else {
                    Text(meta, style = Teskatl.type.label, color = c.onSurfaceVariant)
                }
            }
        }
        if (inCard && t.caption != null) Text(t.caption, style = Teskatl.type.body, color = c.onSurface)
        val status: Look? = when {
            t.removed -> Look(stringResource(R.string.file_removed), TkIcons.Trash, c.onSurfaceVariant)
            t.state == TransferState.VERIFIED -> if (inCard) null else Look(stringResource(R.string.file_verified_offline), TkIcons.Check, c.primary)
            t.state == TransferState.IN_PROGRESS -> Look(stringResource(R.string.file_downloading, (t.progress * 100).toInt()), TkIcons.Spinner, c.onSurfaceVariant)
            t.state == TransferState.SUSPENDED -> Look(stringResource(R.string.file_suspended), TkIcons.Hourglass, c.onSurfaceVariant)
            t.awaitingUser -> Look(stringResource(R.string.file_waiting_threshold, fileSize(autoLimit)), TkIcons.Hourglass, c.attention)
            t.state == TransferState.PROPOSED -> Look(stringResource(R.string.file_proposed), TkIcons.Hourglass, c.onSurfaceVariant)
            t.state == TransferState.EXPIRED -> Look(stringResource(R.string.file_expired), TkIcons.Clock, c.onSurfaceVariant)
            t.state == TransferState.FAILED -> Look(t.failure?.let { failureText(it) } ?: stringResource(R.string.file_failed), TkIcons.Warning, c.error)
            else -> null
        }
        if (status != null) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                Icon(status.icon, null, Modifier.size(14.dp), tint = status.color)
                Text(status.label, style = Teskatl.type.labelStrong, color = status.color)
            }
        }
        if (t.state == TransferState.IN_PROGRESS) ProgressBar(t.progress)
        if (t.removed) {
            TextAction(stringResource(R.string.file_download_again), onDownload, TkIcons.Download)
        } else Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
            when (t.state) {
                TransferState.VERIFIED -> {
                    TextAction(stringResource(R.string.action_open), onOpen, TkIcons.File)
                    TextAction(stringResource(R.string.action_share), onShare, TkIcons.Share)
                    if (onDelete != null) TextAction(stringResource(R.string.action_delete), onDelete, TkIcons.Trash, color = c.error)
                }
                TransferState.IN_PROGRESS -> TextAction(stringResource(R.string.action_cancel), onCancel, TkIcons.Close)
                TransferState.PROPOSED, TransferState.SUSPENDED -> {
                    TextAction(stringResource(R.string.file_download, fileSize(t.size)), onDownload, TkIcons.Download)
                    if (onDelete != null) TextAction(stringResource(R.string.action_ignore), onDelete, color = c.onSurfaceVariant)
                }
                TransferState.FAILED -> TextAction(stringResource(R.string.file_retry), onDownload, TkIcons.Retry)
                TransferState.EXPIRED -> if (onDelete != null) TextAction(stringResource(R.string.file_remove), onDelete, TkIcons.Trash, color = c.onSurfaceVariant)
            }
        }
    }
    if (inCard) {
        CardBox(Modifier.fillMaxWidth(), border = c.outlineVariant, radius = 12.dp, padding = PaddingValues(start = 12.dp, top = 12.dp, end = 4.dp, bottom = 4.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) { body() }
        }
    } else {
        Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 4.dp, top = 12.dp, bottom = 4.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) { body() }
    }
}

@Composable
fun ProgressBar(progress: Float, modifier: Modifier = Modifier) {
    val c = Teskatl.colors
    Box(modifier.fillMaxWidth().padding(end = 12.dp).height(4.dp).clip(RoundedCornerShape(2.dp)).background(c.outlineVariant)) {
        Box(Modifier.fillMaxWidth(progress.coerceIn(0f, 1f)).height(4.dp).clip(RoundedCornerShape(2.dp)).background(c.primary))
    }
}

// --- Séparateurs ----------------------------------------------------------

@Composable
fun TurnEndView(item: TimelineItem.TurnEnd) {
    val d = item.startedAt?.let { Duration.between(it, item.at) }?.takeIf { it.toMillis() >= 50 }?.let { duration(it) }
    when (item.reason) {
        TurnEndReason.COMPLETED -> LabeledDivider(
            if (d != null) stringResource(R.string.turn_done_duration, hhmmOrDay(item), d) else stringResource(R.string.turn_done, hhmmOrDay(item)),
            TkIcons.Check,
        )
        TurnEndReason.INTERRUPTED -> LabeledDivider(stringResource(R.string.turn_interrupted, hhmmOrDay(item)), TkIcons.Stop)
        TurnEndReason.ERROR -> LabeledDivider(stringResource(R.string.turn_error, hhmmOrDay(item), item.error ?: ""), TkIcons.Warning)
    }
}

@Composable
private fun hhmmOrDay(item: TimelineItem.TurnEnd) = atTime(item.at)

@Composable
fun GapView(item: TimelineItem.Gap) {
    val c = Teskatl.colors
    val stroke = c.outline
    Column(
        Modifier
            .fillMaxWidth()
            .drawBehind {
                drawRoundRect(
                    stroke, cornerRadius = CornerRadius(12.dp.toPx()),
                    style = Stroke(1.dp.toPx(), pathEffect = PathEffect.dashPathEffect(floatArrayOf(6.dp.toPx(), 4.dp.toPx()))),
                )
            }
            .padding(horizontal = 12.dp, vertical = 10.dp)
            .semantics(mergeDescendants = true) {},
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Icon(TkIcons.Warning, null, Modifier.size(16.dp), tint = c.onSurfaceVariant)
            Text(stringResource(R.string.gap_title), style = Teskatl.type.button, color = c.onSurface)
        }
        val text = if (item.from != null && item.to != null) {
            stringResource(R.string.gap_between, gapTime(item.from), gapTime(item.to))
        } else stringResource(R.string.gap_unknown)
        Text(text, style = Teskatl.type.label, color = c.onSurfaceVariant)
        if (item.missing != null && item.fromSeq != null && item.toSeq != null && item.missing > 0) {
            val n = item.missing.coerceAtMost(Int.MAX_VALUE.toLong()).toInt()
            Text(
                pluralStringResource(R.plurals.gap_missing, n, n, item.fromSeq, item.toSeq),
                style = Teskatl.type.label, color = c.onSurfaceVariant,
            )
        }
    }
}


@Composable
fun ModelChangedView(item: TimelineItem.ModelChanged) {
    val what = when {
        item.model == null -> stringResource(R.string.reasoning_changed, item.level.orEmpty())
        item.level == null -> stringResource(R.string.model_changed, shortModel(item.model))
        else -> stringResource(R.string.model_and_reasoning_changed, shortModel(item.model), item.level)
    }
    LabeledDivider(stringResource(R.string.model_changed_origin, what, originLabel(item.origin), eventTime(item.at)), TkIcons.Agent)
}

@Composable
fun HistoryStartView(whole: Boolean) = LabeledDivider(stringResource(if (whole) R.string.history_start_whole else R.string.history_start), TkIcons.Clock)

@Composable
fun AgentDisconnectedView(item: TimelineItem.AgentDisconnected) =
    LabeledDivider(stringResource(R.string.agent_disconnected, atTime(item.at)), TkIcons.Unplugged)

@Composable
fun SessionEndedView(item: TimelineItem.SessionEnded) =
    LabeledDivider(stringResource(R.string.session_ended_at, dayTime(item.at)), TkIcons.Stop)

@Composable
fun StaleView(lastEvent: java.time.Instant) =
    LabeledDivider(stringResource(R.string.stale_divider, hhmm(lastEvent)), TkIcons.Retry)

// Lecture de l'historique en échec : dit, et à redemander.
@Composable
fun OlderFailedView(onRetry: () -> Unit) {
    val c = Teskatl.colors
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(TkIcons.Warning, null, Modifier.size(16.dp), tint = c.attention)
        Text(stringResource(R.string.history_failed), style = Teskatl.type.label, color = c.onSurface, modifier = Modifier.weight(1f))
        TextAction(stringResource(R.string.action_retry), onRetry, TkIcons.Retry)
    }
}

@Composable
fun OlderLoadingView() {
    val label = stringResource(R.string.history_loading)
    Row(
        Modifier.fillMaxWidth().heightIn(min = 32.dp).semantics(mergeDescendants = true) {},
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
    ) {
        Icon(TkIcons.Spinner, null, Modifier.size(14.dp), tint = Teskatl.colors.onSurfaceVariant)
        Text(label, style = Teskatl.type.label, color = Teskatl.colors.onSurfaceVariant)
    }
}
