package org.teskatl.app

import java.time.Instant
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.Serializable
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.timelineRows
import org.teskatl.app.data.EventPage
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.data.core.WireRecord
import org.teskatl.app.data.core.toEvent
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TurnEndReason
import org.teskatl.app.ui.conversation.Older
import org.teskatl.app.ui.conversation.TimelineSource
import org.teskatl.app.ui.conversation.TimelineView

@OptIn(ExperimentalCoroutinesApi::class)
class TimelineSourceTest {
    private val ref = SessionRef("m", "s")
    private val t0 = Instant.parse("2026-12-21T10:00:00Z")

    // Dépôt au journal local connu ; le contexte est ce qu'un repli complet
    // laisse ouvert, donné ici par tout ce qui précède.
    private class Repo(base: TeskatlRepository, val journal: MutableList<SessionEvent>) : TeskatlRepository by base {
        val live = Channel<SessionEvent>(Channel.UNLIMITED)
        val reads = mutableListOf<Long>()
        var fail = false
        var during: () -> Unit = {}
        var sent = emptyList<OutgoingCommand>()

        override suspend fun eventsBefore(ref: SessionRef, beforeSeq: Long, limit: Int): EventPage? {
            reads += beforeSeq
            if (fail) return null
            val older = journal.filter { beforeSeq == 0L || it.seq < beforeSeq }
            during()
            return EventPage(older.takeLast(limit), older.size > limit)
        }
        var failContext = false
        override suspend fun openBefore(ref: SessionRef, beforeSeq: Long): List<SessionEvent>? =
            if (failContext) null else journal.filter { it.seq < beforeSeq && (it is SessionEvent.TurnStarted || it is SessionEvent.ApprovalRequested) }.takeLast(1)
        override fun events(ref: SessionRef, afterSeq: Long): Flow<SessionEvent> = flow {
            var last = afterSeq
            journal.toList().forEach { if (it.seq > last) { emit(it); last = it.seq } }
            for (e in live) if (e.seq > last) { emit(e); last = e.seq }
        }
        override fun commands(ref: SessionRef): Flow<List<OutgoingCommand>> = flowOf(sent)
        override fun transfers(ref: SessionRef): Flow<List<Transfer>> = flowOf(emptyList())
    }

    private fun TestScope.repo(journal: List<SessionEvent>) = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }), journal.toMutableList())

    private class Writer(private val t0: Instant) {
        val out = mutableListOf<SessionEvent>()
        fun add(make: (Long, Instant) -> SessionEvent) { out += make(out.size + 1L, t0.plusSeconds(out.size + 1L)) }
        fun turn(n: Int, tools: Int, deltas: Int) {
            val turn = "t$n"
            add { s, t -> SessionEvent.TurnStarted(s, t, turn) }
            add { s, t -> SessionEvent.MessageStarted(s, t, "u$n", turn, MessageRole.USER, Origin.LocalUi, "Question $n") }
            repeat(tools) { i ->
                add { s, t -> SessionEvent.ToolCallStarted(s, t, ToolCall("c$n-$i", turn, "bash", "ls", status = ToolStatus.IN_PROGRESS, startedAt = t)) }
                add { s, t -> SessionEvent.ToolCallEnded(s, t, "c$n-$i", ToolStatus.SUCCEEDED) }
            }
            add { s, t -> SessionEvent.MessageStarted(s, t, "m$n", turn, MessageRole.AGENT, Origin.Agent) }
            repeat(deltas) { add { s, t -> SessionEvent.MessageDelta(s, t, "m$n", "mot ") } }
            add { s, t -> SessionEvent.MessageEnded(s, t, "m$n", MessageStatus.COMPLETE, "Réponse $n") }
            add { s, t -> SessionEvent.TurnEnded(s, t, turn, TurnEndReason.COMPLETED) }
        }
    }

    private fun fold(events: List<SessionEvent>): Timeline {
        val b = TimelineBuilder()
        events.forEach(b::apply)
        return b.build(emptyList(), emptyList())
    }

    @Serializable
    private data class Cut(val before: Long, val context: List<WireRecord>)

    @Serializable
    private data class Cuts(val events: List<WireRecord>, val cuts: List<Cut>)

    // Le cœur donne le contexte de chaque coupure d'un journal difficile
    // (mobile/testdata/history_cuts.json) : contexte et page se replient
    // comme le journal entier, tour en cours et demande en attente compris.
    @Test
    fun everyCutFoldsLikeTheWholeJournal() {
        val golden = cuts("history_cuts.json")
        val events = golden.events.map { it.toEvent() }
        val whole = fold(events)
        assertEquals("t2", whole.currentTurn)
        assertEquals("ap1", whole.pendingApproval?.id)
        assertEquals("part0 part1 part2 ", (whole.items.last() as TimelineItem.AgentMessage).text)
        assertEquals(events.size, golden.cuts.size)
        checkCuts(golden, events, whole)
    }

    // Le même journal rangé (mobile/testdata/history_packed.json) : les
    // fragments des messages terminés n'y sont plus. Le fil est le même, à
    // toute coupure, et pour un lecteur qui en avait déjà reçu le début.
    @Test
    fun packedJournalFoldsLikeTheWholeJournal() {
        val full = cuts("history_cuts.json").events.map { it.toEvent() }
        val golden = cuts("history_packed.json")
        val events = golden.events.map { it.toEvent() }
        val whole = fold(full)
        assertTrue(events.size < full.size)
        checkCuts(golden, events, whole)
        for (n in 0..full.size) {
            val have = full.take(n)
            val last = have.lastOrNull()?.seq ?: 0
            assertEquals("reprise après $last", whole, fold(have + events.filter { it.seq > last }))
        }
    }

    private fun cuts(name: String) =
        WireJson.decodeFromString(Cuts.serializer(), javaClass.classLoader!!.getResource("journal/$name")!!.readText())

    private fun checkCuts(golden: Cuts, events: List<SessionEvent>, whole: Timeline) {
        for (cut in golden.cuts) {
            val page = events.filter { it.seq >= cut.before }
            val tl = fold(cut.context.map { it.toEvent() } + page)
            val where = "coupure avant ${cut.before}"
            assertEquals(where, whole.currentTurn, tl.currentTurn)
            assertEquals(where, whole.pendingApproval, tl.pendingApproval)
            assertEquals(where, whole.lastSeq, tl.lastSeq)
            // Les éléments montrés sont ceux du fil entier, à l'identique et
            // dans l'ordre, et rien de ce que la page commence ne manque.
            assertEquals(where, whole.items.filter { i -> tl.items.any { it.key == i.key } }, tl.items)
            // (Une demande dont l'appel est hors de la page aurait sa carte à
            // elle, sans le contexte.)
            val shown = whole.items.map { it.key }.toSet()
            assertTrue(where, tl.items.map { it.key }.containsAll(fold(page).items.map { it.key }.filter { it in shown }))
        }
    }

    // Une réponse en flux de milliers de fragments : la lecture s'étend
    // jusqu'à remplir l'écran, sans lire tout le journal.
    @Test
    fun opensOnTheLastRowsWhateverTheirNumberOfEvents() = runTest {
        val w = Writer(t0)
        repeat(100) { w.turn(it, tools = 5, deltas = 60) }
        val r = repo(w.out)
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        val v = s.view.value
        assertTrue(v.ready)
        assertEquals(Older.AVAILABLE, v.older)
        assertTrue(timelineRows(v.timeline.items).size >= 30)
        assertEquals("Réponse 99", (v.timeline.items.last { it is TimelineItem.AgentMessage } as TimelineItem.AgentMessage).text)
        assertTrue("lu : ${r.reads}", r.reads.last() == 0L || r.reads.last() > w.out.size / 2)
    }

    @Test
    fun climbsToTheStartWithoutGapNorDuplicateWhileLiveGoesOn() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val r = repo(w.out)
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        var tail = s.view.value.timeline.items
        var steps = 0
        while (s.view.value.older == Older.AVAILABLE) {
            // Du direct arrive pendant la lecture de la page.
            r.during = {
                r.during = {}
                val at = r.journal.size
                w.turn(1000 + steps, tools = 1, deltas = 2)
                w.out.drop(at).forEach { r.live.trySend(it) }
            }
            s.loadOlder()
            s.loadOlder()
            runCurrent()
            advanceTimeBy(100)
            runCurrent()
            val now = s.view.value.timeline.items
            assertTrue(now.size > tail.size)
            tail = now
            assertTrue(++steps < 100)
        }
        assertEquals(fold(w.out).items, tail)
        assertEquals(r.reads.size, r.reads.toSet().size)
    }

    @Test
    fun failedPageCanBeAskedAgain() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val r = repo(w.out)
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        val before = s.view.value.timeline.items.size
        r.fail = true
        s.loadOlder()
        advanceTimeBy(200)
        runCurrent()
        assertEquals(Older.FAILED, s.view.value.older)
        r.fail = false
        s.loadOlder()
        advanceTimeBy(200)
        runCurrent()
        assertTrue(s.view.value.timeline.items.size > before)
    }

    // Sans le contexte d'une page, le fil serait faux : la page est refusée
    // et redemandée, plutôt que repliée comme si rien n'était ouvert.
    @Test
    fun pageWithoutItsContextIsNotShown() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val r = repo(w.out)
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        val before = s.view.value.timeline.items
        r.failContext = true
        s.loadOlder()
        advanceTimeBy(200)
        runCurrent()
        assertEquals(Older.FAILED, s.view.value.older)
        assertEquals(before, s.view.value.timeline.items)
        r.failContext = false
        s.loadOlder()
        advanceTimeBy(200)
        runCurrent()
        assertTrue(s.view.value.timeline.items.size > before.size)
    }

    // Première page illisible : l'échec se voit, la lecture reprend seule ou
    // sur demande, et rien du direct arrivé entre-temps ne manque.
    @Test
    fun firstPageIsReadAgainAfterAFailure() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val r = repo(w.out)
        r.fail = true
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        assertEquals(Older.FAILED, s.view.value.older)
        // Rien n'est lu : le fil n'est pas prêt, et l'échec répété ne
        // redessine rien.
        assertFalse(s.view.value.ready)
        val states = mutableListOf<TimelineView>()
        backgroundScope.launch { s.view.collect { states += it } }
        advanceTimeBy(1_100)
        runCurrent()
        assertEquals(2, r.reads.size)
        assertEquals(1, states.size)
        r.fail = false
        s.loadOlder()
        runCurrent()
        advanceTimeBy(100)
        runCurrent()
        assertTrue(s.view.value.ready)
        assertEquals(Older.AVAILABLE, s.view.value.older)
        assertEquals(w.out.last().seq, s.view.value.timeline.lastSeq)
        val at = w.out.size
        w.turn(99, tools = 0, deltas = 1)
        w.out.drop(at).forEach { r.live.trySend(it) }
        advanceTimeBy(200)
        runCurrent()
        assertEquals(w.out.last().seq, s.view.value.timeline.lastSeq)
    }

    // La cible d'un écran de détail peut n'être que dans le contexte de la
    // page : il est replié avant d'être cherché, la montée s'arrête là.
    @Test
    fun targetFoundInTheContextOfThePage() = runTest {
        val w = Writer(t0)
        w.add { n, t -> SessionEvent.ApprovalRequested(n, t, ApprovalRequest("ap", "m", "s", "c", "bash", "rm", requestedAt = t)) }
        repeat(300) { i -> w.add { n, t -> SessionEvent.MessageStarted(n, t, "u$i", "t", MessageRole.USER, Origin.LocalUi, "Question") } }
        repeat(100) { w.add { n, t -> SessionEvent.Unknown(n, t, "bruit") } }
        val r = repo(w.out)
        val s = TimelineSource(r, ref, backgroundScope) { it.pendingApproval?.id == "ap" }
        runCurrent()
        assertEquals("ap", s.view.value.timeline.pendingApproval?.id)
        assertEquals(Older.AVAILABLE, s.view.value.older)
    }

    // Le détail d'un appel ancien est trouvé en remontant.
    @Test
    fun climbsUntilTheItemIsFound() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val found = { tl: Timeline -> tl.items.any { it.key == "tool-c2-1" } }
        val s = TimelineSource(repo(w.out), ref, backgroundScope, found)
        runCurrent()
        assertTrue(found(s.view.value.timeline))
    }

    // Une instruction acceptée dont le message est plus ancien que la page
    // ne s'affiche pas en bas du fil, comme si elle attendait encore.
    @Test
    fun acceptedCommandOlderThanThePageStaysInItsPage() = runTest {
        val w = Writer(t0)
        repeat(60) { w.turn(it, tools = 3, deltas = 20) }
        val r = repo(w.out)
        fun cmd(id: String, state: CommandState) = OutgoingCommand(id, "m", "s", id, DeliveryMode.STANDARD, state = state, createdAt = t0)
        r.sent = listOf(cmd("ancienne", CommandState.ACCEPTED_BY_AGENT), cmd("attente", CommandState.QUEUED))
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        assertEquals(listOf("cmd-attente"), s.view.value.timeline.items.map { it.key }.filter { it.startsWith("cmd-") })
    }

    // Historique importé sans aucune date : la date de l'import suffit à
    // reconnaître une instruction plus ancienne que la page.
    @Test
    fun acceptedCommandStaysOutOfAnUndatedPage() = runTest {
        val w = Writer(t0)
        repeat(300) { i -> w.add { n, t -> SessionEvent.MessageStarted(n, t, "u$i", null, MessageRole.USER, Origin.LocalUi, "Question", dated = false) } }
        val r = repo(w.out)
        r.sent = listOf(OutgoingCommand("ancienne", "m", "s", "x", DeliveryMode.STANDARD, state = CommandState.ACCEPTED_BY_AGENT, createdAt = t0.minusSeconds(60)))
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        assertEquals(Older.AVAILABLE, s.view.value.older)
        assertTrue(s.view.value.timeline.items.none { it.key == "cmd-ancienne" })
    }

    // La date d'origine d'une entrée importée ne situe pas une instruction :
    // celle-ci est plus ancienne que la page dès qu'elle précède l'import.
    // Préférer le premier événement daté la ferait revenir en bas du fil.
    @Test
    fun acceptedCommandIsPlacedByTheImportNotByOriginalDates() = runTest {
        val w = Writer(t0)
        repeat(300) { i ->
            w.add { n, t ->
                SessionEvent.MessageStarted(n, if (i % 2 == 1) t.minusSeconds(86_400) else t, "u$i", null, MessageRole.USER, Origin.LocalUi, "Question", dated = i % 2 == 1)
            }
        }
        val r = repo(w.out)
        r.sent = listOf(OutgoingCommand("ancienne", "m", "s", "x", DeliveryMode.STANDARD, state = CommandState.ACCEPTED_BY_AGENT, createdAt = t0.minusSeconds(3_600)))
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        assertTrue(s.view.value.timeline.items.none { it.key == "cmd-ancienne" })
    }

    // Un rattrapage de milliers d'événements ne refait pas le fil à chacun.
    @Test
    fun catchUpDoesNotRebuildForEachEvent() = runTest {
        val w = Writer(t0)
        repeat(20) { w.turn(it, tools = 3, deltas = 100) }
        val r = repo(emptyList())
        val s = TimelineSource(r, ref, backgroundScope)
        runCurrent()
        val seen = mutableSetOf<Long>()
        val job = backgroundScope.launch { s.view.collect { seen += it.timeline.lastSeq } }
        w.out.forEach { r.live.trySend(it) }
        advanceTimeBy(500)
        runCurrent()
        assertEquals(w.out.size.toLong(), s.view.value.timeline.lastSeq)
        assertTrue("${seen.size} états", seen.size <= 12)
        job.cancel()
    }
}
