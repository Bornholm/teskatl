package org.teskatl.app

import java.time.Instant
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.timelineRows
import org.teskatl.app.data.AnswerDraft
import org.teskatl.app.data.EventPage
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.QuestionDraft
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.answerable
import org.teskatl.app.data.missing
import org.teskatl.app.data.toAnswers
import org.teskatl.app.model.Agent
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.Machine
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Origin
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Question
import org.teskatl.app.model.QuestionAnswer
import org.teskatl.app.model.QuestionOption
import org.teskatl.app.model.QuestionOutcome
import org.teskatl.app.model.QuestionReplyResult
import org.teskatl.app.model.QuestionResolution
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Task
import org.teskatl.app.model.TaskStatus
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.questions.QuestionsViewModel
import org.teskatl.app.ui.questions.Sending
import org.teskatl.app.ui.sessions.sortSessions

// Questions de l'agent : saisie, envoi, réponse concurrente, fil.
@OptIn(ExperimentalCoroutinesApi::class)
class QuestionsTest {
    private val t0 = Instant.parse("2026-12-21T10:00:00Z")
    private val ref = SessionRef("m1", "s1")
    private val base = Question("Quelle base ?", "Base", options = listOf(QuestionOption("SQLite"), QuestionOption("bbolt")), freeText = true)
    private val extras = Question("Quoi d'autre ?", "Options", multiple = true, options = listOf(QuestionOption("Tests"), QuestionOption("Docs"), QuestionOption("CI")), freeText = true)
    private val q = Questionnaire("q1", listOf(base, extras), toolCallId = "c1")
    private val main = StandardTestDispatcher()

    @Before
    fun setUp() = Dispatchers.setMain(main)

    @After
    fun tearDown() = Dispatchers.resetMain()

    // --- Saisie -----------------------------------------------------------

    @Test
    fun draftFollowsTheRulesOfTheMachine() {
        var d = QuestionDraft()
        assertTrue(d.isEmpty)
        assertEquals(listOf(0, 1), d.missing(q))
        d = d.with(0) { it.pick(base, 0) }.with(0) { it.pick(base, 1) }
        assertEquals(setOf(1), d.answer(0).options)
        // Un choix unique et une réponse libre s'excluent ; le texte reste.
        d = d.with(0) { it.write(base, "Postgres") }
        assertEquals(AnswerDraft(emptySet(), true, "Postgres"), d.answer(0))
        d = d.with(0) { it.pick(base, 0) }
        assertEquals(AnswerDraft(setOf(0), false, "Postgres"), d.answer(0))
        assertNull(d.toAnswers(q)[0].text)
        // Plusieurs choix : la réponse libre s'ajoute, écrite ou manquante.
        d = d.with(1) { it.pick(extras, 2) }.with(1) { it.pick(extras, 0) }.with(1) { it.pickOther(extras) }
        assertEquals(listOf(1), d.missing(q))
        d = d.with(1) { it.write(extras, " et la CI ") }
        assertTrue(d.missing(q).isEmpty())
        assertEquals(QuestionAnswer(1, listOf(0, 2), "et la CI"), d.toAnswers(q)[1])
        d = d.with(1) { it.pick(extras, 0) }.with(1) { it.pick(extras, 2) }.with(1) { it.pickOther(extras) }
        assertEquals(listOf(1), d.missing(q))
    }

    @Test
    fun questionWithoutChoiceNorFreeTextIsNotAnswerableHere() {
        assertFalse(Questionnaire("q", listOf(Question("?"))).answerable())
        assertTrue(Questionnaire("q", listOf(Question("?", freeText = true))).answerable())
    }

    // --- Écran ------------------------------------------------------------

    private inner class Repo(base: TeskatlRepository) : TeskatlRepository by base {
        val sessionState = MutableStateFlow<Session?>(
            Session("m1", "s1", Agent("essai"), setOf(Capability.QUESTIONS), "/w/xolo", state = SessionState.RUNNING, lastActivity = t0, questions = listOf(q)),
        )
        val net = MutableStateFlow(NetworkState.ONLINE)
        val live = Channel<SessionEvent>(Channel.UNLIMITED)
        val drafts = MutableStateFlow<Map<String, QuestionDraft>>(emptyMap())
        val sent = mutableListOf<List<QuestionAnswer>?>()
        var result = CompletableDeferred<QuestionReplyResult>()
        var refreshed = true
        var refreshes = 0
        override fun session(ref: SessionRef): Flow<Session?> = sessionState
        override fun machine(id: String): Flow<Machine?> = flowOf(Machine("m1", "Poste", "poste", pairedAt = t0, connection = ConnectionState.CONNECTED_DIRECT, lastSync = t0))
        override val network: Flow<NetworkState> = net
        var unreadable = false
        override suspend fun eventsBefore(ref: SessionRef, beforeSeq: Long, limit: Int) = if (unreadable) null else EventPage(emptyList(), false)
        override fun events(ref: SessionRef, afterSeq: Long): Flow<SessionEvent> = flow { for (e in live) emit(e) }
        override fun questionDraft(ref: SessionRef, id: String): Flow<QuestionDraft> = drafts.map { it[id] ?: QuestionDraft() }
        override suspend fun saveQuestionDraft(ref: SessionRef, id: String, draft: QuestionDraft?) {
            drafts.value = if (draft == null) drafts.value - id else drafts.value + (id to draft)
        }
        override suspend fun answerQuestions(ref: SessionRef, id: String, answers: List<QuestionAnswer>?, note: String?): QuestionReplyResult {
            sent += answers
            return result.await()
        }
        override suspend fun refreshSession(ref: SessionRef): Boolean {
            refreshes++
            return refreshed
        }
    }

    private fun TestScope.repo() = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
    private fun TestScope.settle() {
        advanceTimeBy(100)
        runCurrent()
    }

    private fun QuestionsViewModel.fill() {
        edit { d -> d.with(0) { it.pick(base, 1) } }
        edit { d -> d.with(1) { it.pick(extras, 0) } }
    }

    private fun closed(outcome: QuestionOutcome = QuestionOutcome.ANSWERED, by: Decider = Decider.LocalUi) =
        SessionEvent.QuestionClosed(1, t0, q.copy(resolution = QuestionResolution(outcome, listOf(QuestionAnswer(0, listOf(0))), decider = by)))

    @Test
    fun draftSurvivesLeavingTheScreen() = runTest(main) {
        val r = repo()
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        assertTrue(vm.state.value.loaded)
        assertFalse(vm.state.value.canSend)
        vm.edit { d -> d.with(0) { it.write(base, "Postgres") } }
        settle()
        val again = QuestionsViewModel(r, ref, "q1")
        settle()
        assertEquals("Postgres", again.state.value.draft.answer(0).text)
        assertEquals(listOf(1), again.state.value.missing)
    }

    @Test
    fun completeAnswerIsSentOnceAndForgetsItsDraft() = runTest(main) {
        val r = repo()
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        vm.send()
        vm.fill()
        settle()
        vm.send()
        vm.send()
        settle()
        assertEquals(1, r.sent.size)
        assertFalse(vm.state.value.editable)
        r.result.complete(QuestionReplyResult.Applied)
        settle()
        assertEquals(Sending.Done, vm.state.value.sending)
        assertTrue(r.drafts.value.isEmpty())
    }

    // Absentes un instant de la liste, ou session elle-même absente, les
    // questions ne sont pas closes pour autant : le brouillon reste sur le
    // disque et la saisie reprend quand elles reviennent.
    @Test
    fun passingAbsenceKeepsTheDraft() = runTest(main) {
        for (unreadable in listOf(false, true)) {
            val r = repo()
            r.unreadable = unreadable
            val vm = QuestionsViewModel(r, ref, "q1")
            settle()
            vm.edit { d -> d.with(0) { it.write(base, "Postgres") } }
            settle()
            val session = r.sessionState.value!!
            for (gone in listOf(session.copy(questions = emptyList()), null)) {
                r.sessionState.value = gone
                settle()
                assertFalse("brouillon effacé", r.drafts.value.isEmpty())
                assertFalse(vm.state.value.editable)
                r.sessionState.value = session
                settle()
                assertTrue(vm.state.value.editable)
                assertEquals("Postgres", vm.state.value.draft.answer(0).text)
            }
            // La fin de la session, elle, clôt.
            r.sessionState.value = session.copy(state = SessionState.ENDED)
            settle()
            assertTrue(vm.state.value.closed)
            assertTrue(r.drafts.value.isEmpty())
            // Sans quoi les reprises de lecture n'auraient pas de fin.
            androidx.lifecycle.ViewModelStore().apply { put("vm", vm) }.clear()
        }
    }

    // Réponse donnée au terminal pendant la saisie : l'écran le dit, montre
    // la réponse retenue et garde la saisie sous les yeux.
    @Test
    fun answerFromTheTerminalClosesTheScreenGently() = runTest(main) {
        val r = repo()
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        vm.edit { d -> d.with(0) { it.write(base, "Postgres") } }
        settle()
        r.sessionState.value = r.sessionState.value!!.copy(questions = emptyList())
        settle()
        assertTrue(vm.state.value.absent)
        assertFalse(vm.state.value.editable)
        assertEquals("Quelle base ?", vm.state.value.questionnaire!!.questions[0].text)
        r.live.trySend(closed())
        settle()
        val s = vm.state.value
        assertEquals(Decider.LocalUi, s.questionnaire!!.resolution!!.decider)
        assertEquals("Postgres", s.draft.answer(0).text)
        assertFalse(s.editable)
        vm.send()
        vm.decline()
        settle()
        assertTrue(r.sent.isEmpty())
        assertTrue(r.drafts.value.isEmpty())
    }

    @Test
    fun lateAnswerIsRejectedWithoutResending() = runTest(main) {
        val r = repo()
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        vm.fill()
        settle()
        vm.send()
        r.result.complete(QuestionReplyResult.Rejected)
        settle()
        assertTrue(vm.state.value.closed)
        assertFalse(vm.state.value.canSend)
        assertEquals(1, r.sent.size)
    }

    // Issue inconnue : la machine est interrogée, rien n'est renvoyé seul.
    @Test
    fun unknownOutcomeIsCheckedBeforeAnyNewSend() = runTest(main) {
        val r = repo()
        r.refreshed = false
        r.result.complete(QuestionReplyResult.Failed(Failure.Known(FailureCode.RESULT_UNKNOWN)))
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        vm.fill()
        settle()
        vm.send()
        settle()
        assertEquals(Sending.Unsure(asking = false), vm.state.value.sending)
        assertFalse(vm.state.value.canSend)
        vm.send()
        settle()
        assertEquals(1, r.sent.size)
        r.refreshed = true
        vm.check()
        settle()
        assertEquals(2, r.refreshes)
        assertEquals(Sending.StillOpen, vm.state.value.sending)
        assertTrue(vm.state.value.canSend)
        assertEquals(1, r.sent.size)
    }

    @Test
    fun offlineOrUnavailableIsReadOnly() = runTest(main) {
        val r = repo()
        val vm = QuestionsViewModel(r, ref, "q1")
        settle()
        vm.fill()
        settle()
        r.net.value = NetworkState.OFFLINE
        settle()
        assertEquals(Link.OFFLINE, vm.state.value.link)
        vm.send()
        vm.decline()
        vm.edit { QuestionDraft() }
        settle()
        assertTrue(r.sent.isEmpty())
        assertEquals(setOf(1), vm.state.value.draft.answer(0).options)
        r.net.value = NetworkState.ONLINE
        r.sessionState.value = r.sessionState.value!!.copy(state = SessionState.UNAVAILABLE)
        settle()
        assertFalse(vm.state.value.editable)
        r.sessionState.value = r.sessionState.value!!.copy(state = SessionState.RUNNING, capabilities = emptySet())
        settle()
        assertTrue(vm.state.value.terminalOnly)
        assertFalse(vm.state.value.canSend)
    }

    // --- Fil et liste -------------------------------------------------------

    @Test
    fun questionReplacesTheLineOfItsCall() {
        val b = TimelineBuilder()
        fun items() = b.build(emptyList(), emptyList()).items
        b.apply(SessionEvent.ToolCallStarted(1, t0, ToolCall("c1", "t", "ask", status = ToolStatus.IN_PROGRESS, startedAt = t0)))
        b.apply(SessionEvent.QuestionAsked(2, t0, q))
        assertNull((items().single() as TimelineItem.Asked).questionnaire.resolution)
        val end = closed(by = Decider.Device("Pixel", true))
        b.apply(end.copy(seq = 3))
        b.apply(SessionEvent.ToolCallEnded(4, t0, "c1", ToolStatus.SUCCEEDED, "bbolt"))
        assertEquals(QuestionOutcome.ANSWERED, (items().single() as TimelineItem.Asked).questionnaire.resolution!!.outcome)
        // Seule la clôture est dans la page : elle porte les questions.
        val page = TimelineBuilder().apply { apply(end) }.build(emptyList(), emptyList())
        assertEquals("Quelle base ?", (page.items.single() as TimelineItem.Asked).questionnaire.questions[0].text)
        // Un appel en échec garde sa ligne, avec sa raison.
        b.apply(SessionEvent.ToolCallStarted(5, t0, ToolCall("c1", "t", "ask", status = ToolStatus.FAILED, startedAt = t0)))
        assertEquals(2, items().size)
    }

    @Test
    fun extensionMessageHasItsOwnNameAndTasksFollowTheJournal() {
        val b = TimelineBuilder()
        fun say(n: Long, id: String, origin: Origin) {
            b.apply(SessionEvent.MessageStarted(n, t0, id, "t", MessageRole.AGENT, origin))
            b.apply(SessionEvent.MessageEnded(n + 1, t0, id, MessageStatus.COMPLETE, "texte"))
        }
        assertNull(b.build(emptyList(), emptyList()).tasks)
        say(1, "a", Origin.Agent)
        say(3, "b", Origin.Extension("revue"))
        say(5, "c", Origin.Agent)
        b.apply(SessionEvent.TasksUpdated(7, t0, listOf(Task("1", "Lire", TaskStatus.PENDING))))
        val tl = b.build(emptyList(), emptyList())
        assertEquals(listOf(null, "revue", null), tl.items.map { (it as TimelineItem.AgentMessage).extension })
        assertEquals(listOf(true, false, true), timelineRows(tl.items).map { it.labeled })
        assertEquals(1, tl.tasks!!.size)
        b.apply(SessionEvent.TasksUpdated(8, t0, emptyList()))
        assertTrue(b.build(emptyList(), emptyList()).tasks!!.isEmpty())
    }

    @Test
    fun waitingSessionsComeFirst() {
        fun s(id: String, state: SessionState, at: Long) = Session("m", id, Agent("a"), emptySet(), "/w", state = state, lastActivity = t0.plusSeconds(at))
        val list = listOf(
            s("court", SessionState.RUNNING, 9), s("question", SessionState.RUNNING, 2).copy(questions = listOf(q)),
            s("terminal", SessionState.RUNNING, 1).copy(localPrompt = LocalPrompt(PromptKind.CONFIRM)), s("accord", SessionState.AWAITING_APPROVAL, 3),
            s("ecran", SessionState.RUNNING, 8).copy(localPrompt = LocalPrompt(PromptKind.OTHER)), s("finie", SessionState.ENDED, 10).copy(questions = listOf(q)),
        )
        val (active, ended) = sortSessions(list)
        assertEquals(listOf("accord", "question", "terminal", "court", "ecran"), active.map { it.id })
        assertFalse(ended.single().awaitsAnswer)
        // L'agent n'écoute plus : rien n'est demandé.
        assertFalse(active[1].copy(state = SessionState.UNAVAILABLE).awaitsAnswer)
        assertFalse(active[2].copy(state = SessionState.UNAVAILABLE).awaitsTerminal)
    }
}
