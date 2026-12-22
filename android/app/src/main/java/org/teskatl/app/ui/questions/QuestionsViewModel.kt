package org.teskatl.app.ui.questions

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.QuestionDraft
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.answerable
import org.teskatl.app.data.missing
import org.teskatl.app.data.toAnswers
import org.teskatl.app.model.Capability
import org.teskatl.app.model.Failure
import org.teskatl.app.model.Machine
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.conversation.TimelineSource
import org.teskatl.app.ui.conversation.TimelineView
import org.teskatl.app.ui.conversation.sessionLink

// Ce que devient une réponse envoyée.
sealed interface Sending {
    data object Idle : Sending
    data object InFlight : Sending

    // Issue inconnue : la machine est interrogée avant tout nouvel envoi.
    // [asking] : la vérification est en cours.
    data class Unsure(val asking: Boolean) : Sending

    // Vérification faite : les questions attendent encore.
    data object StillOpen : Sending
    data class Failed(val reason: Failure) : Sending

    // Prise par l'agent : l'écran se ferme.
    data object Done : Sending
}

data class QuestionsUiState(
    val loaded: Boolean = false,
    // Null : les questions ne sont connues ni de la machine ni du journal.
    val questionnaire: Questionnaire? = null,
    val session: Session? = null,
    val machine: Machine? = null,
    val link: Link = Link.OK,
    // Closes, c'est constaté : une réponse est retenue (dans [questionnaire]
    // si elle est connue), une autre a précédé celle-ci, ou la session est
    // finie.
    val closed: Boolean = false,
    // Ni la machine ni le journal ne les donnent pour l'instant. Une absence
    // peut passer : la saisie est suspendue, pas perdue.
    val absent: Boolean = false,
    // Le journal ne se lit pas : ne rien savoir n'est pas « plus de question ».
    val unreadable: Boolean = false,
    val draft: QuestionDraft = QuestionDraft(),
    val sending: Sending = Sending.Idle,
) {
    // Réponse possible depuis ce téléphone, maintenant.
    val editable get() = questionnaire != null && !closed && !absent && !terminalOnly && link == Link.OK && sending !is Sending.InFlight && sending != Sending.Done

    // Seul le terminal peut répondre.
    val terminalOnly get() = session?.can(Capability.QUESTIONS) != true || questionnaire?.answerable() != true

    val missing get() = questionnaire?.let { draft.missing(it) }.orEmpty()
    val canSend get() = editable && sending !is Sending.Unsure && missing.isEmpty()
    val canDecline get() = editable && sending !is Sending.Unsure
}

private fun Timeline.asked(id: String): Questionnaire? =
    items.firstNotNullOfOrNull { (it as? TimelineItem.Asked)?.questionnaire?.takeIf { q -> q.id == id } }

class QuestionsViewModel(private val repo: TeskatlRepository, private val ref: SessionRef, private val id: String) : ViewModel() {
    // Dernier état connu : une réponse donnée ailleurs ne vide pas l'écran.
    private var last: Questionnaire? = null

    // Le journal n'est remonté que si la machine ne liste plus les questions.
    private val source = TimelineSource(repo, ref, viewModelScope) { tl -> tl.asked(id) != null || last != null }

    private data class Local(val draft: QuestionDraft? = null, val sending: Sending = Sending.Idle, val rejected: Boolean = false)

    private val local = MutableStateFlow(Local())

    val state: StateFlow<QuestionsUiState> = combine(
        repo.session(ref), repo.machine(ref.machineId), repo.network, source.view, local,
    ) { session, machine, network, view, l ->
        val listed = session?.questions?.firstOrNull { it.id == id }
        val logged = view.timeline.asked(id)
        val before = last
        val q = logged?.takeIf { it.resolution != null } ?: listed ?: logged ?: before
        last = q
        QuestionsUiState(
            loaded = l.draft != null && (q != null || view.opened),
            questionnaire = q,
            session = session,
            machine = machine,
            link = session?.let { sessionLink(it, machine, network) } ?: Link.UNREACHABLE,
            closed = q != null && (q.resolution != null || l.rejected || session?.state == SessionState.ENDED),
            absent = q != null && listed == null && logged == null,
            unreadable = q == null && !view.ready,
            draft = l.draft ?: QuestionDraft(),
            sending = l.sending,
        )
    }.stateIn(viewModelScope, SharingStarted.Eagerly, QuestionsUiState())

    init {
        viewModelScope.launch {
            val saved = repo.questionDraft(ref, id).first()
            local.update { if (it.draft == null) it.copy(draft = saved) else it }
        }
        // Closes : la saisie reste à l'écran, plus sur le disque. Une simple
        // absence n'efface rien.
        viewModelScope.launch {
            state.first { it.closed }
            save(null)
        }
    }

    // Écrit même si l'écran est quitté aussitôt : un brouillon survit à un
    // retour en arrière.
    private fun save(draft: QuestionDraft?) {
        viewModelScope.launch { withContext(NonCancellable) { repo.saveQuestionDraft(ref, id, draft) } }
    }

    fun edit(change: (QuestionDraft) -> QuestionDraft) {
        if (!state.value.editable) return
        val draft = change(local.value.draft ?: return)
        local.update { it.copy(draft = draft) }
        save(draft)
    }

    fun send() {
        val s = state.value
        val q = s.questionnaire ?: return
        if (s.canSend) reply(s.draft.toAnswers(q), s.draft.note.trim())
    }

    fun decline() {
        if (state.value.canDecline) reply(null, null)
    }

    private fun reply(answers: List<org.teskatl.app.model.QuestionAnswer>?, note: String?) {
        if (local.value.sending is Sending.InFlight) return
        local.update { it.copy(sending = Sending.InFlight) }
        viewModelScope.launch {
            // L'envoi va à son terme : quitter l'écran ne dit pas à la
            // machine d'oublier la réponse.
            val r = withContext(NonCancellable) {
                repo.answerQuestions(ref, id, answers, note).also { if (it == QuestionReplyResult.Applied) repo.saveQuestionDraft(ref, id, null) }
            }
            when {
                r == QuestionReplyResult.Applied -> local.update { it.copy(sending = Sending.Done) }
                r == QuestionReplyResult.Rejected -> {
                    local.update { it.copy(sending = Sending.Idle, rejected = true) }
                    repo.refreshSession(ref)
                }
                r is QuestionReplyResult.Failed && r.unknown -> check()
                r is QuestionReplyResult.Failed -> local.update { it.copy(sending = Sending.Failed(r.reason)) }
            }
        }
    }

    // Demande à la machine si les questions attendent encore. Rien n'est
    // renvoyé : la suite est à l'utilisateur.
    fun check() {
        if ((local.value.sending as? Sending.Unsure)?.asking == true) return
        local.update { it.copy(sending = Sending.Unsure(asking = true)) }
        viewModelScope.launch {
            val answered = repo.refreshSession(ref)
            local.update { it.copy(sending = if (answered) Sending.StillOpen else Sending.Unsure(asking = false)) }
        }
    }
}
