package org.teskatl.app.ui.questions

import androidx.compose.foundation.background
import androidx.compose.foundation.border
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
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import org.teskatl.app.R
import org.teskatl.app.data.AnswerDraft
import org.teskatl.app.data.QuestionDraft
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.markdown.LinkedText
import org.teskatl.app.model.Decider
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionOption
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.Destination
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.RadioMark
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.conversation.VisibleSession
import org.teskatl.app.ui.conversation.answerText
import org.teskatl.app.ui.conversation.resolutionText
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.plural
import org.teskatl.app.ui.theme.Teskatl

class QuestionsActions(
    val back: () -> Unit = {},
    val edit: ((QuestionDraft) -> QuestionDraft) -> Unit = {},
    val send: () -> Unit = {},
    val decline: () -> Unit = {},
    val check: () -> Unit = {},
)

@Composable
fun QuestionsRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef, id: String) {
    val vm = viewModel(key = "questions/$id") { QuestionsViewModel(repo, ref, id) }
    val state by vm.state.collectAsStateWithLifecycle()
    VisibleSession(repo, ref)
    LaunchedEffect(state.sending) { if (state.sending == Sending.Done) nav.pop() }
    if (!state.loaded) return
    QuestionsScreen(state, QuestionsActions({ nav.pop() }, vm::edit, vm::send, vm::decline, vm::check))
}

// Réponse aux questions de l'agent : toutes sur un écran, envoyées
// ensemble. Closes ou hors de portée, elles restent lisibles.
@Composable
fun QuestionsScreen(state: QuestionsUiState, actions: QuestionsActions) {
    var declining by rememberSaveable { mutableStateOf(false) }
    val q = state.questionnaire
    Column(Modifier.fillMaxSize().imePadding()) {
        TopBar(
            if (q != null && q.questions.size > 1) stringResource(R.string.questions_title_many) else stringResource(R.string.questions_title),
            TkIcons.Back, stringResource(R.string.back_to_conversation), actions.back,
            subtitle = { Destination(state.machine?.localName ?: "", state.session?.displayName ?: "") },
        )
        Column(
            Modifier.weight(1f).verticalScroll(rememberScrollState()).padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(24.dp),
        ) {
            Status(state)
            q?.questions?.forEachIndexed { i, question -> QuestionBlock(state, q, i, question, actions.edit) }
            if (q != null && q.questions.size > 1 && (state.editable || state.draft.note.isNotBlank())) {
                NoteField(state.draft.note, stringResource(R.string.question_note_all), stringResource(R.string.question_add_note_all), state.editable) { v -> actions.edit { it.copy(note = v) } }
            }
            // Au bout des questions : rare, définitif, et loin du bouton
            // d'envoi.
            if (state.editable) {
                PillButton(stringResource(R.string.question_decline), { declining = true }, Modifier.fillMaxWidth(), BtnKind.OUTLINED, enabled = state.canDecline)
            }
        }
        Bottom(state, actions)
    }
    if (declining) {
        AlertDialog(
            onDismissRequest = { declining = false },
            containerColor = Teskatl.colors.surfaceContainerHigh,
            title = { Text(stringResource(R.string.question_decline_title), style = Teskatl.type.screenTitle, color = Teskatl.colors.onSurface) },
            text = { Text(stringResource(R.string.question_decline_body), style = Teskatl.type.body, color = Teskatl.colors.onSurfaceVariant) },
            confirmButton = {
                PillButton(stringResource(R.string.question_decline), { declining = false; actions.decline() }, kind = BtnKind.TEXT, enabled = state.canDecline)
            },
            dismissButton = { PillButton(stringResource(R.string.action_cancel), { declining = false }, kind = BtnKind.TEXT) },
        )
    }
}

// Ce qui empêche de répondre, ou ce qu'est devenue la réponse.
@Composable
private fun Status(state: QuestionsUiState) {
    val c = Teskatl.colors
    val q = state.questionnaire
    val sending = state.sending
    when {
        state.unreadable -> Notice(TkIcons.Warning, stringResource(R.string.history_failed), null, c.attention)
        q == null -> Notice(TkIcons.Help, stringResource(R.string.question_gone), null, c.onSurfaceVariant)
        state.closed -> Notice(
            TkIcons.Check,
            // La réponse retenue peut être celle de ce téléphone, connue par
            // le journal avant son accusé.
            stringResource(
                when {
                    (q.resolution?.decider as? Decider.Device)?.thisDevice == true -> R.string.question_yours_kept
                    q.resolution == null && state.link == Link.ENDED -> R.string.question_reason_ended
                    else -> R.string.question_already_closed
                },
            ),
            q.resolution?.let { resolutionText(it, null) } ?: stringResource(R.string.question_closed_unknown).takeIf { state.link != Link.ENDED }, c.attention,
        )
        // Le lien d'abord : hors ligne, l'absence ne dit rien de plus.
        state.link != Link.OK -> Notice(TkIcons.Offline, stringResource(R.string.question_readonly), stringResource(linkReason(state.link)), c.onSurfaceVariant)
        state.absent -> Notice(TkIcons.Help, stringResource(R.string.question_absent), stringResource(R.string.question_absent_help), c.attention)
        state.terminalOnly -> Notice(TkIcons.Lock, stringResource(R.string.question_terminal_only), null, c.onSurfaceVariant)
        sending is Sending.Unsure -> Notice(
            TkIcons.Help, stringResource(R.string.question_unsure),
            stringResource(if (sending.asking) R.string.question_checking else R.string.question_check_failed), c.attention,
        )
        sending == Sending.StillOpen -> Notice(TkIcons.Retry, stringResource(R.string.question_still_open), stringResource(R.string.question_still_open_help), c.attention)
        sending is Sending.Failed -> Notice(TkIcons.Warning, stringResource(R.string.question_not_sent), failureText(sending.reason), c.error)
    }
}

private fun linkReason(l: Link) = when (l) {
    Link.OFFLINE -> R.string.question_reason_offline
    Link.RECONNECTING, Link.UNREACHABLE -> R.string.question_reason_unreachable
    Link.UNAVAILABLE -> R.string.question_reason_unavailable
    else -> R.string.question_reason_ended
}

@Composable
private fun Notice(icon: ImageVector, title: String, body: String?, color: Color) {
    val c = Teskatl.colors
    CardBox(
        Modifier.fillMaxWidth().semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        border = color, radius = 12.dp, padding = PaddingValues(12.dp),
    ) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(icon, null, Modifier.size(20.dp), tint = color)
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(title, style = Teskatl.type.button, color = c.onSurface)
                if (body != null) Text(body, style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun QuestionBlock(state: QuestionsUiState, q: Questionnaire, i: Int, question: Question, edit: ((QuestionDraft) -> QuestionDraft) -> Unit) {
    val c = Teskatl.colors
    val answer = state.draft.answer(i)
    val enabled = state.editable
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        val rank = if (q.questions.size > 1) stringResource(R.string.question_rank, i + 1, q.questions.size) else null
        val label = listOfNotNull(rank, question.header).joinToString(" · ")
        if (label.isNotEmpty()) Text(label, style = Teskatl.type.labelStrong, color = c.primary)
        LinkedText(question.text, Teskatl.type.listTitle, c.onSurface, Modifier.semantics { heading() })
        val kept = q.resolution?.takeIf { it.outcome == QuestionOutcome.ANSWERED }
        if (kept != null) KeptAnswer(kept.answers.firstOrNull { it.question == i }?.let { answerText(question, it) })
        // Close ailleurs : la saisie reste lisible, sans passer pour la
        // réponse retenue.
        if (state.closed) {
            if (answer == AnswerDraft()) return@Column
            Text(stringResource(R.string.question_not_sent_draft), style = Teskatl.type.labelStrong, color = c.onSurfaceVariant, modifier = Modifier.padding(top = 8.dp))
        } else if (question.options.isNotEmpty()) {
            Text(
                stringResource(if (question.multiple) R.string.question_pick_many else R.string.question_pick_one),
                style = Teskatl.type.label, color = c.onSurfaceVariant,
            )
        }
        Column(
            Modifier.padding(top = 4.dp).then(if (question.multiple) Modifier else Modifier.selectableGroup()),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            question.options.forEachIndexed { o, option ->
                Choice(option, o in answer.options, question.multiple, enabled) { edit { d -> d.with(i) { it.pick(question, o) } } }
            }
            if (question.freeText) {
                // Seule possibilité : pas de choix à cocher, le champ suffit.
                if (question.options.isNotEmpty()) {
                    Choice(QuestionOption(stringResource(R.string.question_other)), answer.other, question.multiple, enabled) {
                        edit { d -> d.with(i) { it.pickOther(question) } }
                    }
                }
                if (question.options.isEmpty() || answer.other) {
                    LabeledField(
                        stringResource(R.string.question_your_answer), answer.text, { v -> if (enabled) edit { d -> d.with(i) { it.write(question, v) } } },
                        singleLine = false,
                    )
                }
            }
        }
        if (enabled || answer.note.isNotBlank()) {
            NoteField(answer.note, stringResource(R.string.question_note), stringResource(R.string.question_add_note), enabled) { v -> edit { d -> d.with(i) { it.copy(note = v) } } }
        }
    }
}

@Composable
private fun KeptAnswer(text: String?) {
    val c = Teskatl.colors
    Row(Modifier.padding(top = 4.dp).semantics(mergeDescendants = true) {}, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(TkIcons.ArrowRight, null, Modifier.padding(top = 2.dp).size(16.dp), tint = c.primary)
        Column {
            Text(stringResource(R.string.question_kept), style = Teskatl.type.label, color = c.onSurfaceVariant)
            Text(text ?: stringResource(R.string.question_no_answer), style = Teskatl.type.button, color = c.onSurface)
        }
    }
}

// Un choix : bouton rond ou case, libellé et description, sur toute la
// largeur.
@Composable
private fun Choice(option: QuestionOption, selected: Boolean, multiple: Boolean, enabled: Boolean, onPick: () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(12.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .alpha(if (enabled) 1f else 0.6f)
            .clip(shape)
            .background(if (selected) c.surfaceContainerHigh else c.surfaceContainer)
            .border(1.dp, if (selected) c.primary else c.outlineVariant, shape)
            .then(
                if (multiple) Modifier.toggleable(selected, enabled, Role.Checkbox) { onPick() }
                else Modifier.selectable(selected, enabled, Role.RadioButton, onClick = onPick),
            )
            .padding(horizontal = 12.dp, vertical = 12.dp),
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(Modifier.padding(top = 1.dp)) { if (multiple) CheckMark(selected) else RadioMark(selected) }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(option.label, style = Teskatl.type.button, color = c.onSurface)
            option.description?.let { Text(it, style = Teskatl.type.body, color = c.onSurfaceVariant) }
            if (option.preview) Text(stringResource(R.string.question_preview), style = Teskatl.type.label, color = c.onSurfaceVariant)
        }
    }
}

@Composable
private fun CheckMark(checked: Boolean) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(4.dp)
    Box(
        Modifier.size(20.dp).clip(shape).then(if (checked) Modifier.background(c.primary) else Modifier.border(2.dp, c.outline, shape)),
        contentAlignment = Alignment.Center,
    ) { if (checked) Icon(TkIcons.Check, null, Modifier.size(16.dp), tint = c.onPrimary) }
}

// Note facultative, repliée tant qu'elle ne sert pas.
@Composable
private fun NoteField(value: String, label: String, add: String, enabled: Boolean, onChange: (String) -> Unit) {
    var open by rememberSaveable { mutableStateOf(false) }
    if (open || value.isNotEmpty()) {
        LabeledField(label, value, { if (enabled) onChange(it) }, singleLine = false, modifier = Modifier.padding(top = 8.dp))
    } else {
        TextAction(add, { open = true }, TkIcons.Edit, small = true)
    }
}

@Composable
private fun Bottom(state: QuestionsUiState, actions: QuestionsActions) {
    val c = Teskatl.colors
    Column(
        Modifier.fillMaxWidth().background(c.surfaceContainer).padding(horizontal = 16.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        val sending = state.sending
        if (!state.editable && sending !is Sending.InFlight || sending is Sending.Unsure) {
            if (sending is Sending.Unsure && !state.closed) {
                PillButton(stringResource(R.string.question_check), actions.check, Modifier.fillMaxWidth(), icon = TkIcons.Retry, enabled = !sending.asking)
            }
            PillButton(stringResource(R.string.back_to_conversation), actions.back, Modifier.fillMaxWidth(), BtnKind.OUTLINED)
            return@Column
        }
        val missing = state.missing
        if (missing.isNotEmpty()) {
            val q = state.questionnaire ?: return@Column
            val text = if (q.questions.size == 1) stringResource(R.string.question_missing_one)
            else plural(R.plurals.question_missing, missing.size) + " " + missing.joinToString(", ") { i -> q.questions[i].header ?: "${i + 1}" }
            Text(text, style = Teskatl.type.label, color = c.onSurfaceVariant)
        }
        val label = when (sending) {
            Sending.InFlight -> R.string.question_sending
            Sending.StillOpen, is Sending.Failed -> R.string.question_resend
            else -> R.string.question_send
        }
        PillButton(stringResource(label), actions.send, Modifier.fillMaxWidth(), icon = TkIcons.Check, enabled = state.canSend)
    }
}
