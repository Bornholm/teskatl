package org.teskatl.app

import java.time.Instant
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.emitAll
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.background.ServiceCommand
import org.teskatl.app.background.StopReason
import org.teskatl.app.background.serviceCommand
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.Agent
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.LockScreenContent
import org.teskatl.app.model.Machine
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.NotificationSettings
import org.teskatl.app.model.Origin
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Question
import org.teskatl.app.model.Questionnaire
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Settings
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.TurnEndReason
import org.teskatl.app.notifications.NotificationAction
import org.teskatl.app.notifications.NotificationKind
import org.teskatl.app.notifications.NotificationSink
import org.teskatl.app.notifications.Notifier
import org.teskatl.app.notifications.Posted
import org.teskatl.app.notifications.approvalKey
import org.teskatl.app.notifications.eventKey
import org.teskatl.app.notifications.questionKey
import org.teskatl.app.notifications.watchedSessions

// Quand le service tourne, quand notifier, avec quelles actions (F-16).
@OptIn(ExperimentalCoroutinesApi::class)
class NotifierTest {
    private val t0: Instant = Instant.parse("2026-12-22T09:00:00Z")
    private val machine = Machine("m1", "Poste", "poste", pairedAt = t0, connection = ConnectionState.CONNECTED_DIRECT, lastSync = t0)
    private val session = Session(
        "m1", "s1", Agent("test-agent"), setOf(Capability.APPROVALS), "/home/dev/projet",
        state = SessionState.RUNNING, lastActivity = t0, lastSeq = 10,
    )
    private val ref = session.ref
    private val approval = ApprovalRequest("a1", "m1", "s1", "c1", "bash", "rm -rf build", requestedAt = t0)

    // Dépôt dont le test pilote les flux ; le reste vient du dépôt factice.
    private class Repo(base: TeskatlRepository) : TeskatlRepository by base {
        val machineList = MutableStateFlow<List<Machine>>(emptyList())
        val sessionList = MutableStateFlow<List<Session>>(emptyList())
        val pending = MutableStateFlow<List<ApprovalRequest>>(emptyList())
        val settingsState = MutableStateFlow(Settings(lockScreen = LockScreenContent.FULL))
        val live = MutableSharedFlow<Pair<SessionRef, SessionEvent>>(extraBufferCapacity = 64)
        val follows = mutableListOf<Pair<SessionRef, Long>>()
        val replies = mutableListOf<String>()
        var reply: ApprovalReplyResult = ApprovalReplyResult.Applied(ApprovalState.ACCEPTED)
        private val visible = MutableStateFlow<SessionRef?>(null)

        override val machines: Flow<List<Machine>> = machineList
        override fun sessions(machineId: String): Flow<List<Session>> = sessionList.map { l -> l.filter { it.machineId == machineId } }
        override val pendingApprovals: Flow<List<ApprovalRequest>> = pending
        override val settings: Flow<Settings> = settingsState
        override val visibleSession: StateFlow<SessionRef?> = visible
        override fun setVisibleSession(ref: SessionRef?) {
            visible.value = ref
        }
        override fun events(ref: SessionRef, afterSeq: Long): Flow<SessionEvent> = flow {
            follows += ref to afterSeq
            emitAll(live.filter { it.first == ref }.map { it.second })
        }
        override suspend fun replyApproval(machineId: String, approvalId: String, decision: ApprovalDecision): ApprovalReplyResult {
            replies += "$approvalId:$decision"
            return reply
        }
    }

    private class Sink : NotificationSink {
        val posted = mutableListOf<Posted>()
        val cancelled = mutableListOf<String>()
        val decided = mutableListOf<Pair<String, ApprovalReplyResult>>()
        override fun post(n: Posted) {
            posted += n
        }
        override fun cancel(key: String) {
            cancelled += key
        }
        override fun decided(n: Posted, decision: ApprovalDecision, result: ApprovalReplyResult) {
            decided += n.key to result
        }
    }

    private fun TestScope.setup(): Triple<Repo, Sink, Notifier> {
        val repo = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
        val sink = Sink()
        val n = Notifier(repo, backgroundScope, sink)
        n.start()
        repo.machineList.value = listOf(machine)
        repo.sessionList.value = listOf(session)
        runCurrent()
        return Triple(repo, sink, n)
    }

    @Test
    fun serviceRunsOnlyWithSomethingToFollow() {
        assertEquals(ServiceCommand.START, serviceCommand(keepInBackground = true, hasMachines = true, stopped = null, foreground = true, running = false))
        // Jamais démarré depuis l'arrière-plan : Android le refuserait.
        assertEquals(ServiceCommand.NONE, serviceCommand(true, true, null, foreground = false, running = false))
        assertEquals(ServiceCommand.NONE, serviceCommand(true, true, null, foreground = false, running = true))
        assertEquals(ServiceCommand.STOP, serviceCommand(keepInBackground = false, hasMachines = true, stopped = null, foreground = true, running = true))
        assertEquals(ServiceCommand.STOP, serviceCommand(true, hasMachines = false, stopped = null, foreground = true, running = true))
        // Arrêté par l'utilisateur ou par Android : pas de reprise avant la
        // prochaine ouverture (qui lève l'arrêt).
        assertEquals(ServiceCommand.STOP, serviceCommand(true, true, StopReason.TIMEOUT, foreground = false, running = true))
        assertEquals(ServiceCommand.NONE, serviceCommand(true, true, StopReason.USER, foreground = true, running = false))
        assertEquals(ServiceCommand.NONE, serviceCommand(false, true, null, foreground = true, running = false))
    }

    @Test
    fun followsLiveSessionsOfSyncedMachinesOnly() {
        val all = Settings()
        assertEquals(setOf(ref), watchedSessions(listOf(machine), listOf(session), all))
        // Machine pas encore relevée : son dernier numéro n'est pas sûr.
        assertEquals(emptySet<SessionRef>(), watchedSessions(listOf(machine.copy(lastSync = null)), listOf(session), all))
        assertEquals(emptySet<SessionRef>(), watchedSessions(listOf(machine.copy(notificationsEnabled = false)), listOf(session), all))
        assertEquals(emptySet<SessionRef>(), watchedSessions(listOf(machine), listOf(session.copy(state = SessionState.ENDED)), all))
        assertEquals(emptySet<SessionRef>(), watchedSessions(listOf(machine), listOf(session), all.copy(mutedSessions = setOf(ref))))
        // Seules les approbations notifiées : aucun suivi.
        val approvalsOnly = all.copy(notifications = NotificationSettings(approvals = true, turnEnded = false, fileReceived = false, turnFailed = false))
        assertEquals(emptySet<SessionRef>(), watchedSessions(listOf(machine), listOf(session), approvalsOnly))
    }

    @Test
    fun approvalNotifiedWithDecisionsOnlyWhenContentIsShown() = runTest {
        val (repo, sink, _) = setup()
        repo.pending.value = listOf(approval)
        runCurrent()
        val full = sink.posted.single()
        assertEquals(approvalKey("m1", "a1"), full.key)
        assertEquals(listOf(NotificationAction.ACCEPT, NotificationAction.REFUSE, NotificationAction.OPEN), full.content.actions)
        // Pas de seconde notification pour la même demande.
        repo.pending.value = listOf(approval)
        runCurrent()
        assertEquals(1, sink.posted.size)

        // Contenu réduit : aucune décision depuis la notification (F16-19).
        repo.settingsState.value = repo.settingsState.value.copy(lockScreen = LockScreenContent.REDUCED)
        runCurrent()
        repo.pending.value = listOf(approval, approval.copy(id = "a2"))
        runCurrent()
        assertEquals(listOf(NotificationAction.OPEN), sink.posted.last().content.actions)
    }

    @Test
    fun approvalDecidedElsewhereIsWithdrawn() = runTest {
        val (repo, sink, _) = setup()
        repo.pending.value = listOf(approval)
        runCurrent()
        repo.pending.value = emptyList()
        runCurrent()
        assertEquals(listOf(approvalKey("m1", "a1")), sink.cancelled)
    }

    @Test
    fun decisionFromNotificationTakesTheSamePathAndShowsItsResult() = runTest {
        val (repo, sink, notifier) = setup()
        repo.pending.value = listOf(approval)
        runCurrent()
        repo.reply = ApprovalReplyResult.Rejected(ApprovalState.REFUSED, Decider.LocalUi)
        val r = notifier.decide("m1", "a1", ApprovalDecision.ACCEPT)
        assertEquals(listOf("a1:ACCEPT"), repo.replies)
        assertEquals(repo.reply, r)
        assertEquals(approvalKey("m1", "a1") to repo.reply, sink.decided.single())
        // La demande quitte la liste : le résultat affiché n'est pas retiré.
        repo.pending.value = emptyList()
        runCurrent()
        assertTrue(sink.cancelled.isEmpty())
        // Ni aux émissions suivantes : Android l'efface à son échéance.
        repo.pending.value = listOf(approval.copy(id = "a2"))
        runCurrent()
        repo.settingsState.value = repo.settingsState.value.copy(lockScreen = LockScreenContent.REDUCED)
        runCurrent()
        repo.pending.value = emptyList()
        runCurrent()
        assertFalse(approvalKey("m1", "a1") in sink.cancelled)
    }

    @Test
    fun visibleSessionIsNotNotifiedAndItsNotificationsAreWithdrawn() = runTest {
        val (repo, sink, _) = setup()
        repo.pending.value = listOf(approval)
        runCurrent()
        repo.setVisibleSession(ref)
        runCurrent()
        assertEquals(listOf(approvalKey("m1", "a1")), sink.cancelled)
        repo.pending.value = listOf(approval, approval.copy(id = "a2"))
        runCurrent()
        assertEquals(1, sink.posted.size)
        repo.live.emit(ref to SessionEvent.TurnEnded(11, t0, "t1", TurnEndReason.COMPLETED))
        runCurrent()
        assertEquals(1, sink.posted.size)
    }

    // Un tour sans réponse, comme celui d'une commande de shell, ne cite pas
    // la réponse du précédent.
    @Test
    fun turnWithoutAnswerDoesNotQuoteThePreviousOne() = runTest {
        val (repo, sink, _) = setup()
        repo.live.emit(ref to SessionEvent.TurnStarted(11, t0, "t1"))
        repo.live.emit(ref to SessionEvent.MessageStarted(12, t0, "m", "t1", MessageRole.AGENT, Origin.Agent, "Fini."))
        repo.live.emit(ref to SessionEvent.TurnEnded(13, t0, "t1", TurnEndReason.COMPLETED))
        repo.live.emit(ref to SessionEvent.TurnStarted(14, t0, "t2"))
        repo.live.emit(ref to SessionEvent.TurnEnded(15, t0, "t2", TurnEndReason.COMPLETED))
        runCurrent()
        assertEquals(listOf("Fini.", null), sink.posted.map { it.content.detail })
    }

    // Une demande encore en attente est notifiée dès que la raison de ne pas
    // la notifier disparaît : conversation quittée (sans alerte, elle a été
    // vue), session de nouveau notifiée, réglage réactivé.
    @Test
    fun pendingApprovalIsNotifiedOnceTheReasonNotToGoesAway() = runTest {
        val (repo, sink, _) = setup()
        repo.setVisibleSession(ref)
        repo.pending.value = listOf(approval)
        runCurrent()
        assertTrue(sink.posted.isEmpty())
        repo.setVisibleSession(null)
        runCurrent()
        val n = sink.posted.single()
        assertEquals(approvalKey("m1", "a1"), n.key)
        assertTrue(n.quiet)

        // Session muette, puis de nouveau notifiée.
        repo.settingsState.value = repo.settingsState.value.copy(mutedSessions = setOf(ref))
        runCurrent()
        repo.pending.value = listOf(approval, approval.copy(id = "a2"))
        runCurrent()
        assertEquals(1, sink.posted.size)
        repo.settingsState.value = repo.settingsState.value.copy(mutedSessions = emptySet())
        runCurrent()
        assertEquals(approvalKey("m1", "a2"), sink.posted.last().key)
        assertFalse(sink.posted.last().quiet)

        // Approbations coupées dans les réglages, puis réactivées.
        val notif = repo.settingsState.value.notifications
        repo.settingsState.value = repo.settingsState.value.copy(notifications = notif.copy(approvals = false))
        runCurrent()
        repo.pending.value = listOf(approval, approval.copy(id = "a2"), approval.copy(id = "a3"))
        runCurrent()
        assertEquals(2, sink.posted.size)
        repo.settingsState.value = repo.settingsState.value.copy(notifications = notif)
        runCurrent()
        assertEquals(approvalKey("m1", "a3"), sink.posted.last().key)

        // Vue de nouveau puis quittée : retirée, puis remontrée sans alerte.
        repo.setVisibleSession(ref)
        runCurrent()
        repo.setVisibleSession(null)
        runCurrent()
        assertEquals(6, sink.posted.size)
        assertTrue(sink.posted.takeLast(3).all { it.quiet })
    }

    // Une question ou un dialogue du terminal : une notification chacun,
    // retirée quand quelqu'un a répondu, sans action de réponse, et dont le
    // contenu suit le réglage de l'écran verrouillé.
    @Test
    fun questionsAndTerminalDialogsAreNotified() = runTest {
        val (repo, sink, _) = setup()
        val q = Questionnaire("q1", listOf(Question("Quelle base ?", freeText = true)))
        val asking = session.copy(questions = listOf(q))
        repo.sessionList.value = listOf(asking)
        runCurrent()
        repo.sessionList.value = listOf(asking.copy(lastSeq = 11))
        runCurrent()
        val n = sink.posted.single()
        assertEquals(questionKey(ref, "q1"), n.key)
        assertEquals("q1", n.questionId)
        assertEquals("Quelle base ?", n.content.publicDetail)
        assertEquals(listOf(NotificationAction.OPEN), n.content.actions)
        repo.sessionList.value = listOf(session)
        runCurrent()
        assertEquals(listOf(n.key), sink.cancelled)

        // Contenu réduit, puis masqué.
        for ((level, destination) in listOf(LockScreenContent.REDUCED to true, LockScreenContent.HIDDEN to false)) {
            repo.settingsState.value = repo.settingsState.value.copy(lockScreen = level)
            repo.sessionList.value = listOf(session.copy(questions = listOf(q.copy(id = level.name))))
            runCurrent()
            assertEquals(null, sink.posted.last().content.publicDetail)
            assertEquals(destination, sink.posted.last().content.publicDestination)
        }

        // Dialogue du terminal ; un écran quelconque n'attend personne.
        val before = sink.posted.size
        repo.sessionList.value = listOf(session.copy(localPrompt = LocalPrompt(PromptKind.OTHER, "Aide", t0)))
        runCurrent()
        assertEquals(before, sink.posted.size)
        repo.sessionList.value = listOf(session.copy(localPrompt = LocalPrompt(PromptKind.CONFIRM, "Continuer ?", t0)))
        runCurrent()
        assertEquals(NotificationKind.LOCAL_PROMPT, sink.posted.last().content.kind)
        repo.sessionList.value = listOf(session.copy(localPrompt = LocalPrompt(PromptKind.CONFIRM, "Continuer ?", t0.plusSeconds(5))))
        runCurrent()
        assertEquals(before + 2, sink.posted.size)

        // Deux dialogues sans date : deux notifications, chacune à son titre.
        for (title in listOf("Écraser ?", "Supprimer ?")) {
            repo.sessionList.value = listOf(session.copy(localPrompt = LocalPrompt(PromptKind.CONFIRM, title)))
            runCurrent()
            assertEquals(title, sink.posted.last().content.detail)
        }
        val dialogs = sink.posted.size

        // Réglage coupé ; question vue à l'écran, puis quittée : sans alerte.
        val notif = repo.settingsState.value.notifications
        repo.settingsState.value = repo.settingsState.value.copy(notifications = notif.copy(questions = false))
        repo.sessionList.value = listOf(asking)
        runCurrent()
        assertEquals(dialogs, sink.posted.size)
        repo.setVisibleSession(ref)
        repo.settingsState.value = repo.settingsState.value.copy(notifications = notif)
        runCurrent()
        repo.setVisibleSession(null)
        runCurrent()
        assertTrue(sink.posted.last().quiet)
        assertEquals("q1", sink.posted.last().questionId)
    }

    @Test
    fun turnEndsFailuresAndFilesAreNotifiedOnceBeyondTheLastKnownEvent() = runTest {
        val (repo, sink, _) = setup()
        // Suivi depuis le dernier numéro connu de la machine.
        assertEquals(listOf(ref to 10L), repo.follows)
        // Rejoué depuis l'historique : jamais notifié (F16-17).
        repo.live.emit(ref to SessionEvent.TurnEnded(9, t0, "t0", TurnEndReason.COMPLETED))
        repo.live.emit(ref to SessionEvent.MessageStarted(11, t0, "msg", "t1", MessageRole.AGENT, Origin.Agent, "Tous les tests "))
        repo.live.emit(ref to SessionEvent.MessageDelta(12, t0, "msg", "passent."))
        repo.live.emit(ref to SessionEvent.MessageEnded(13, t0, "msg", MessageStatus.COMPLETE))
        repo.live.emit(ref to SessionEvent.TurnEnded(14, t0, "t1", TurnEndReason.COMPLETED))
        runCurrent()
        val ended = sink.posted.single()
        assertEquals(eventKey(NotificationKind.TURN_ENDED, ref), ended.key)
        assertEquals("Tous les tests passent.", ended.content.detail)

        repo.live.emit(ref to SessionEvent.TurnEnded(14, t0, "t1", TurnEndReason.COMPLETED))
        repo.live.emit(ref to SessionEvent.TurnEnded(15, t0, "t2", TurnEndReason.INTERRUPTED))
        runCurrent()
        assertEquals(1, sink.posted.size)

        repo.live.emit(ref to SessionEvent.TurnEnded(16, t0, "t3", TurnEndReason.ERROR, "modèle indisponible"))
        runCurrent()
        assertEquals(NotificationKind.TURN_FAILED, sink.posted.last().content.kind)
        assertEquals("modèle indisponible", sink.posted.last().content.detail)

        // Fichier reçu : coupé par défaut, notifié une fois activé.
        val file = Transfer("f", TransferDirection.TO_DEVICE, "m1", "s1", "rapport.md", 50, null, state = TransferState.PROPOSED, createdAt = t0)
        repo.live.emit(ref to SessionEvent.FileOffered(17, t0, file))
        runCurrent()
        assertEquals(2, sink.posted.size)
        repo.settingsState.value = repo.settingsState.value.copy(notifications = NotificationSettings(fileReceived = true))
        runCurrent()
        repo.live.emit(ref to SessionEvent.FileOffered(18, t0, file))
        runCurrent()
        assertEquals(NotificationKind.FILE_RECEIVED, sink.posted.last().content.kind)
        assertEquals("rapport.md", sink.posted.last().content.detail)
        // Fin de tour : seule l'action d'ouvrir.
        assertEquals(listOf(NotificationAction.OPEN), ended.content.actions)
    }
}
