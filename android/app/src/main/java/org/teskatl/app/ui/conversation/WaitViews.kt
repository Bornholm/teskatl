package org.teskatl.app.ui.conversation

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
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
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.LifecycleResumeEffect
import java.time.Instant
import org.teskatl.app.R
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.markdown.LinkedText
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.QuestionResolution
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Task
import org.teskatl.app.model.TaskStatus
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.eventTime
import org.teskatl.app.ui.plural
import org.teskatl.app.ui.theme.Teskatl

// Session vue à l'écran tant que l'appelant est au premier plan : elle
// n'est pas notifiée (F16-09). Écran éteint ou application en
// arrière-plan, elle l'est de nouveau.
@Composable
fun VisibleSession(repo: TeskatlRepository, ref: SessionRef) {
    LifecycleResumeEffect(repo, ref) {
        repo.setVisibleSession(ref)
        onPauseOrDispose { if (repo.visibleSession.value == ref) repo.setVisibleSession(null) }
    }
}

// Issue de questions closes, avec son origine et sa date si elle est connue.
@Composable
fun resolutionText(r: QuestionResolution, at: Instant?): String {
    val who = r.decider?.let { deciderText(it) }.orEmpty()
    val text = when (r.outcome) {
        QuestionOutcome.ANSWERED -> stringResource(R.string.question_answered, who)
        QuestionOutcome.DECLINED -> stringResource(R.string.question_declined, who)
        QuestionOutcome.CLOSED -> stringResource(R.string.question_closed_unanswered)
    }.trim()
    return if (at == null) text else "$text · ${eventTime(at)}"
}

@Composable
fun answerText(q: Question, a: QuestionAnswer): String =
    (a.options.mapNotNull { q.options.getOrNull(it)?.label } + listOfNotNull(a.text)).joinToString("\n").ifEmpty { stringResource(R.string.question_no_answer) }

// Questions dans le fil : le texte entier, puis la réponse retenue.
@Composable
fun AskedCard(item: TimelineItem.Asked, onOpen: () -> Unit) {
    val c = Teskatl.colors
    val q = item.questionnaire
    val r = q.resolution
    CardBox(
        Modifier.fillMaxWidth().then(if (r == null) Modifier.clickable(role = Role.Button, onClickLabel = stringResource(R.string.question_open), onClick = onOpen) else Modifier),
        border = c.outlineVariant, radius = 12.dp, padding = PaddingValues(12.dp),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
            q.questions.forEachIndexed { i, question ->
                Column(Modifier.semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    question.header?.let { Text(it, style = Teskatl.type.labelStrong, color = c.onSurfaceVariant) }
                    LinkedText(question.text, Teskatl.type.body, c.onSurface)
                    val answer = r?.answers?.firstOrNull { it.question == i }
                    if (r?.outcome == QuestionOutcome.ANSWERED) {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Icon(TkIcons.ArrowRight, null, Modifier.padding(top = 2.dp).size(16.dp), tint = c.primary)
                            Text(
                                answer?.let { answerText(question, it) } ?: stringResource(R.string.question_no_answer),
                                style = Teskatl.type.button, color = c.onSurface,
                            )
                        }
                        answer?.note?.let { Text(stringResource(R.string.question_note_shown, it), style = Teskatl.type.body, color = c.onSurfaceVariant) }
                    }
                }
            }
            r?.note?.let { Text(stringResource(R.string.question_note_shown, it), style = Teskatl.type.body, color = c.onSurfaceVariant) }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(if (r == null) TkIcons.Hourglass else TkIcons.Help, null, Modifier.size(14.dp), tint = if (r == null) c.attention else c.onSurfaceVariant)
                Text(
                    if (r == null) stringResource(R.string.question_waiting) else resolutionText(r, item.at),
                    style = if (r == null) Teskatl.type.labelStrong else Teskatl.type.label, color = if (r == null) c.attention else c.onSurfaceVariant,
                )
            }
        }
    }
}

// Bandeau : l'agent attend une réponse. [answerable] : ce téléphone peut la
// donner maintenant ; sinon les questions se lisent.
@Composable
fun QuestionBanner(waiting: List<Questionnaire>, answerable: Boolean, onOpen: (Questionnaire) -> Unit) {
    val c = Teskatl.colors
    val q = waiting.firstOrNull() ?: return
    val count = waiting.sumOf { it.questions.size }
    WaitBox(TkIcons.Help, if (count == 1) stringResource(R.string.question_banner_one) else plural(R.plurals.question_banner, count)) {
        Text(
            q.questions.firstOrNull()?.text.orEmpty(), style = Teskatl.type.body, color = c.onAttentionContainer, maxLines = 3, overflow = TextOverflow.Ellipsis,
        )
        PillButton(stringResource(if (answerable) R.string.question_answer else R.string.question_read), { onOpen(q) }, Modifier.fillMaxWidth())
    }
}

// Bandeau d'un dialogue ouvert dans le terminal : rien à faire d'ici.
@Composable
fun LocalPromptBanner(p: LocalPrompt) {
    val c = Teskatl.colors
    WaitBox(TkIcons.Lock, stringResource(if (p.kind == PromptKind.OTHER) R.string.prompt_other else R.string.prompt_waiting)) {
        p.title?.let { Text(it, style = Teskatl.type.body, color = c.onAttentionContainer) }
        Text(stringResource(R.string.prompt_help), style = Teskatl.type.label, color = c.onAttentionContainer)
    }
}

@Composable
private fun WaitBox(icon: androidx.compose.ui.graphics.vector.ImageVector, title: String, content: @Composable () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(16.dp)
    Column(
        Modifier.padding(horizontal = 12.dp, vertical = 4.dp).fillMaxWidth().clip(shape).background(c.attentionContainer).border(1.dp, c.attention, shape).padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(icon, null, Modifier.size(20.dp), tint = c.onAttentionContainer)
            Text(title, style = Teskatl.type.button, color = c.onAttentionContainer)
        }
        content()
    }
}

@Composable
private fun taskLook(s: TaskStatus): Look {
    val c = Teskatl.colors
    return when (s) {
        TaskStatus.COMPLETED -> Look(stringResource(R.string.task_completed), TkIcons.Check, c.primary)
        TaskStatus.IN_PROGRESS -> Look(stringResource(R.string.task_in_progress), TkIcons.Spinner, c.primary)
        TaskStatus.PENDING -> Look(stringResource(R.string.task_pending), TkIcons.Circle, c.onSurfaceVariant)
    }
}

// Tâches de l'agent : une ligne sous l'en-tête, dépliable. Un agent garde sa
// liste une fois tout fait : sans rien à attendre, la ligne disparaît.
@Composable
fun TaskStrip(tasks: List<Task>) {
    if (tasks.all { it.status == TaskStatus.COMPLETED }) return
    val c = Teskatl.colors
    var expanded by rememberSaveable { mutableStateOf(false) }
    val done = tasks.count { it.status == TaskStatus.COMPLETED }
    val current = tasks.firstOrNull { it.status == TaskStatus.IN_PROGRESS }
    val now = current?.let { it.activity ?: it.title } ?: stringResource(R.string.tasks_none_running)
    Column(Modifier.fillMaxWidth().background(c.surfaceContainer)) {
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .clickable(role = Role.Button, onClickLabel = stringResource(if (expanded) R.string.action_collapse else R.string.action_expand)) { expanded = !expanded }
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Icon(TkIcons.DoubleCheck, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
            Text(stringResource(R.string.tasks_summary, done, tasks.size), style = Teskatl.type.labelStrong, color = c.onSurface)
            Text(now, style = Teskatl.type.label, color = c.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
            Icon(if (expanded) TkIcons.ChevronUp else TkIcons.ChevronDown, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
        }
        if (expanded) {
            val tallest = (LocalConfiguration.current.screenHeightDp * 0.4f).dp
            Column(
                Modifier.fillMaxWidth().heightIn(max = tallest).verticalScroll(rememberScrollState()).padding(start = 16.dp, end = 16.dp, bottom = 12.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                for (t in tasks) {
                    val look = taskLook(t.status)
                    Row(
                        Modifier.fillMaxWidth().semantics(mergeDescendants = true) { stateDescription = look.label },
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Icon(look.icon, null, Modifier.padding(top = 2.dp).size(16.dp), tint = look.color)
                        Column(Modifier.weight(1f)) {
                            Text(t.title, style = Teskatl.type.body, color = c.onSurface)
                            val waits = t.dependsOn.takeIf { t.status == TaskStatus.PENDING }.orEmpty()
                                .mapNotNull { id -> tasks.firstOrNull { it.id == id && it.status != TaskStatus.COMPLETED }?.title }
                            Text(
                                listOfNotNull(look.label, t.activity, waits.takeIf { it.isNotEmpty() }?.let { stringResource(R.string.task_waits, it.joinToString(", ")) }).joinToString(" · "),
                                style = Teskatl.type.label, color = look.color,
                            )
                        }
                    }
                }
            }
        }
    }
}
