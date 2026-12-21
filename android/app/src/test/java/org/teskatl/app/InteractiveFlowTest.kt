package org.teskatl.app

import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.TurnEndReason

// Parcours interactifs de la démonstration, vérifiés de bout en bout : le
// dépôt factice écrit les événements, TimelineBuilder construit le fil que
// l'écran affiche.
@OptIn(ExperimentalCoroutinesApi::class)
class InteractiveFlowTest {
    private val zone = ZoneId.of("Europe/Paris")
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(zone).toInstant()
    private val atlas = SessionRef(Demo.STATION, "s-atlas-a3f2")
    private val console = SessionRef(Demo.STATION, "s-console-9c41")
    private val site = SessionRef(Demo.STATION, "s-site-51be")

    private fun TestScope.repo() = FakeTeskatlRepository(backgroundScope, clock = { now }, chunkDelayMs = 10)

    // Fil construit à partir de tous les événements de la session.
    private class Thread(private val r: FakeTeskatlRepository, private val ref: SessionRef) {
        val builder = TimelineBuilder()
        fun timeline(): Timeline = builder.build(emptyList(), emptyList())
        fun items() = timeline().items
        fun agentTexts() = items().filterIsInstance<TimelineItem.AgentMessage>().map { it.text }
        fun userTexts() = items().filterIsInstance<TimelineItem.UserMessage>().map { it.text }
    }

    private fun TestScope.thread(r: FakeTeskatlRepository, ref: SessionRef): Thread {
        val t = Thread(r, ref)
        backgroundScope.launch { r.events(ref, 0).collect { t.builder.apply(it) } }
        runCurrent()
        return t
    }

    // Le dépôt factice travaille dans backgroundScope, qu'advanceUntilIdle
    // n'attend pas : on avance l'horloge virtuelle au-delà de toute simulation.
    private fun TestScope.settle() {
        advanceTimeBy(120_000)
        runCurrent()
    }

    private fun assertDistinctKeys(t: Thread) {
        val keys = t.items().map { it.key }
        assertEquals("clés en double : ${keys.groupBy { it }.filter { it.value.size > 1 }.keys}", keys.size, keys.toSet().size)
    }

    private fun indexOfUser(t: Thread, text: String) = t.items().indexOfFirst { it is TimelineItem.UserMessage && it.text == text }

    @Test
    fun sentInstructionGetsAgentReply() = runTest {
        val r = repo()
        val t = thread(r, site)
        r.sendInstruction(site, "cmd-1", "Corrige le décalage du pied de page.", DeliveryMode.STANDARD, null, emptyList())
        settle()
        val items = t.items()
        val u = indexOfUser(t, "Corrige le décalage du pied de page.")
        assertTrue(u >= 0)
        val after = items.drop(u + 1)
        val replies = after.filterIsInstance<TimelineItem.AgentMessage>()
        assertEquals(2, replies.size)
        assertTrue(replies[0].text.startsWith("Bien reçu"))
        assertTrue(replies.all { it.status == MessageStatus.COMPLETE })
        assertTrue(after.any { it is TimelineItem.Tool && it.call.name == "bash" && it.call.status == ToolStatus.SUCCEEDED })
        assertTrue(after.last() is TimelineItem.TurnEnd)
        assertNull(t.timeline().currentTurn)
        assertEquals(SessionState.IDLE, r.session(site).first()?.state)
        assertDistinctKeys(t)
    }

    @Test
    fun twoInstructionsInARowBothGetReplies() = runTest {
        val r = repo()
        val t = thread(r, site)
        r.sendInstruction(site, "cmd-1", "Première.", DeliveryMode.STANDARD, null, emptyList())
        settle()
        r.sendInstruction(site, "cmd-2", "Seconde.", DeliveryMode.STANDARD, null, emptyList())
        settle()
        val first = indexOfUser(t, "Première.")
        val second = indexOfUser(t, "Seconde.")
        assertTrue(first in 0 until second)
        val between = t.items().subList(first + 1, second).filterIsInstance<TimelineItem.AgentMessage>()
        val tail = t.items().drop(second + 1).filterIsInstance<TimelineItem.AgentMessage>()
        assertEquals(2, between.size)
        assertEquals(2, tail.size)
        assertTrue(tail[0].text.contains("Seconde."))
        assertDistinctKeys(t)
    }

    @Test
    fun acceptedApprovalRunsToolAndReplies() = runTest {
        val r = repo()
        val t = thread(r, atlas)
        val pending = checkNotNull(t.timeline().pendingApproval)
        val res = r.replyApproval(Demo.STATION, pending.id, ApprovalDecision.ACCEPT)
        assertEquals(ApprovalReplyResult.Applied(ApprovalState.ACCEPTED), res)
        settle()
        val tl = t.timeline()
        assertNull(tl.pendingApproval)
        val tool = tl.items.filterIsInstance<TimelineItem.Tool>().first { it.call.id == pending.toolCallId }
        assertEquals(ToolStatus.SUCCEEDED, tool.call.status)
        assertTrue(t.agentTexts().last().contains("1.8.0"))
        assertTrue(tl.items.last() is TimelineItem.TurnEnd)
        assertNull(tl.currentTurn)
        assertDistinctKeys(t)
    }

    @Test
    fun refusedApprovalStopsToolAndReplies() = runTest {
        val r = repo()
        val t = thread(r, atlas)
        val pending = t.timeline().pendingApproval!!
        val res = r.replyApproval(Demo.STATION, pending.id, ApprovalDecision.REFUSE)
        assertEquals(ApprovalReplyResult.Applied(ApprovalState.REFUSED), res)
        settle()
        val tl = t.timeline()
        assertNull(tl.pendingApproval)
        val tool = tl.items.filterIsInstance<TimelineItem.Tool>().first { it.call.id == pending.toolCallId }
        assertEquals(ToolStatus.REFUSED, tool.call.status)
        assertTrue(t.agentTexts().last().startsWith("Entendu"))
        assertTrue(tl.items.last() is TimelineItem.TurnEnd)
        assertDistinctKeys(t)
    }

    @Test
    fun interruptEndsTurnThenNextInstructionGetsReply() = runTest {
        val r = repo()
        val t = thread(r, console)
        val turn = checkNotNull(t.timeline().currentTurn)
        assertEquals(InterruptResult.Requested, r.interrupt(console, turn))
        settle()
        val tl = t.timeline()
        assertNull(tl.currentTurn)
        val end = tl.items.filterIsInstance<TimelineItem.TurnEnd>().last()
        assertEquals(TurnEndReason.INTERRUPTED, end.reason)
        assertTrue(tl.items.filterIsInstance<TimelineItem.AgentMessage>().none { it.status == MessageStatus.STREAMING })
        assertEquals(SessionState.IDLE, r.session(console).first()?.state)

        r.sendInstruction(console, "cmd-1", "Reprends sans les tests.", DeliveryMode.STANDARD, null, emptyList())
        settle()
        val u = indexOfUser(t, "Reprends sans les tests.")
        assertTrue(u >= 0)
        assertEquals(2, t.items().drop(u + 1).filterIsInstance<TimelineItem.AgentMessage>().size)
        assertDistinctKeys(t)
    }

    @Test
    fun steerDuringTurnJoinsTheTurn() = runTest {
        val r = repo()
        val t = thread(r, site)
        r.sendInstruction(site, "cmd-1", "Corrige le pied de page.", DeliveryMode.STANDARD, null, emptyList())
        advanceTimeBy(2_000)
        runCurrent()
        val turn = checkNotNull(t.timeline().currentTurn)
        r.sendInstruction(site, "cmd-2", "Garde la couleur actuelle.", DeliveryMode.STEER, turn, emptyList())
        settle()
        assertTrue(indexOfUser(t, "Garde la couleur actuelle.") > indexOfUser(t, "Corrige le pied de page."))
        assertEquals(CommandState.ACCEPTED_BY_AGENT, r.commands(site).first().first { it.id == "cmd-2" }.state)
        // Le tour se termine normalement, avec ses deux réponses.
        assertEquals(TurnEndReason.COMPLETED, (t.items().last() as TimelineItem.TurnEnd).reason)
        assertEquals(2, t.items().drop(indexOfUser(t, "Corrige le pied de page.") + 1).filterIsInstance<TimelineItem.AgentMessage>().size)
        assertNull(t.timeline().currentTurn)
        assertDistinctKeys(t)
    }

    @Test
    fun followUpDuringTurnStartsNextTurnAfterwards() = runTest {
        val r = repo()
        val t = thread(r, site)
        r.sendInstruction(site, "cmd-1", "Corrige le pied de page.", DeliveryMode.STANDARD, null, emptyList())
        advanceTimeBy(2_000)
        runCurrent()
        val turn = t.timeline().currentTurn!!
        r.sendInstruction(site, "cmd-2", "Ensuite, mets à jour le changelog.", DeliveryMode.FOLLOW_UP, turn, emptyList())
        settle()
        val first = indexOfUser(t, "Corrige le pied de page.")
        val second = indexOfUser(t, "Ensuite, mets à jour le changelog.")
        assertTrue(first in 0 until second)
        // La suite n'arrive qu'après la fin du premier tour.
        assertTrue(t.items().subList(first + 1, second).any { it is TimelineItem.TurnEnd })
        assertEquals(2, t.items().drop(second + 1).filterIsInstance<TimelineItem.AgentMessage>().size)
        assertEquals(CommandState.ACCEPTED_BY_AGENT, r.commands(site).first().first { it.id == "cmd-2" }.state)
        assertNull(t.timeline().currentTurn)
        assertDistinctKeys(t)
    }

    @Test
    fun offlineSendIsQueuedThenDeliveredWhenBackOnline() = runTest {
        val r = repo()
        val t = thread(r, site)
        r.setNetwork(NetworkState.OFFLINE)
        r.sendInstruction(site, "cmd-1", "Hors ligne.", DeliveryMode.STANDARD, null, emptyList())
        settle()
        assertEquals(CommandState.QUEUED, r.commands(site).first().first { it.id == "cmd-1" }.state)
        assertEquals(-1, indexOfUser(t, "Hors ligne."))
        r.setNetwork(NetworkState.ONLINE)
        settle()
        assertEquals(CommandState.ACCEPTED_BY_AGENT, r.commands(site).first().first { it.id == "cmd-1" }.state)
        val u = indexOfUser(t, "Hors ligne.")
        assertTrue(u >= 0)
        assertEquals(2, t.items().drop(u + 1).filterIsInstance<TimelineItem.AgentMessage>().size)
        assertDistinctKeys(t)
    }

    @Test
    fun followUpEndsWhenSessionDisappears() = runTest {
        val job = SupervisorJob(backgroundScope.coroutineContext[Job])
        val r = FakeTeskatlRepository(CoroutineScope(backgroundScope.coroutineContext + job), clock = { now }, chunkDelayMs = 10)
        r.sendInstruction(site, "cmd-1", "Corrige le pied de page.", DeliveryMode.STANDARD, null, emptyList())
        advanceTimeBy(2_000)
        runCurrent()
        r.sendInstruction(site, "cmd-2", "Ensuite, le changelog.", DeliveryMode.FOLLOW_UP, null, emptyList())
        advanceTimeBy(1_400)
        runCurrent()
        // La mise à la suite attend la fin du tour ; la machine est oubliée.
        r.forgetMachine(Demo.STATION, requestRevocation = false)
        settle()
        assertTrue("remise encore suspendue", job.children.none { it.isActive })
    }
}
