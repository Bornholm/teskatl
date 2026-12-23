package org.teskatl.app

import java.time.Duration
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.conversation.Space
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.TimelineRow
import org.teskatl.app.conversation.failureReason
import org.teskatl.app.conversation.shortArgument
import org.teskatl.app.conversation.shortenPath
import org.teskatl.app.conversation.timelineRows
import org.teskatl.app.conversation.toolNames
import org.teskatl.app.data.core.WireJson
import org.teskatl.app.data.core.WireRecord
import org.teskatl.app.data.core.toEvent
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionLink
import org.teskatl.app.model.SessionRelation
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.model.TurnEndReason

// Construction des lignes d'un fil : messages vides, groupes d'appels.
class TimelineRowsTest {
    private val t0 = Instant.parse("2026-12-21T10:00:00Z")

    private class Journal(private val t0: Instant) {
        val builder = TimelineBuilder()
        var seq = 0L
        fun at() = t0.plusSeconds(seq)
        fun add(make: (Long, Instant) -> SessionEvent) = builder.apply(make(++seq, at()))
        fun user(id: String) = add { n, t -> SessionEvent.MessageStarted(n, t, id, "t", MessageRole.USER, Origin.LocalUi, "Fais-le") }
        fun open(id: String) = add { n, t -> SessionEvent.MessageStarted(n, t, id, "t", MessageRole.AGENT, Origin.Agent) }
        fun say(id: String, text: String?, status: MessageStatus = MessageStatus.COMPLETE) {
            open(id)
            add { n, t -> SessionEvent.MessageEnded(n, t, id, status, text) }
        }
        fun start(id: String, name: String = "bash") =
            add { n, t -> SessionEvent.ToolCallStarted(n, t, ToolCall(id, "t", name, "ls", status = ToolStatus.IN_PROGRESS, startedAt = t)) }
        fun end(id: String, status: ToolStatus = ToolStatus.SUCCEEDED) = add { n, t -> SessionEvent.ToolCallEnded(n, t, id, status) }

        // Un appel précédé du message vide qui le demande.
        fun call(id: String, status: ToolStatus = ToolStatus.SUCCEEDED, name: String = "bash") {
            say("m-$id", null)
            start(id, name)
            end(id, status)
        }
        fun items() = builder.build(emptyList(), emptyList()).items
        fun rows(expanded: Set<String> = emptySet()) = timelineRows(items(), expanded)
    }

    private fun shape(rows: List<TimelineRow>) = rows.map { r ->
        when (r) {
            is TimelineRow.Group -> "group:" + r.ids.joinToString(",")
            is TimelineRow.Member -> "member:" + r.item.call.id
            is TimelineRow.Single -> when (val i = r.item) {
                is TimelineItem.Tool -> i.call.id + ":" + i.call.status
                is TimelineItem.AgentMessage -> "agent"
                is TimelineItem.UserMessage -> "user"
                else -> "other"
            }
        }
    }

    @Test
    fun emptyMessagesShowOnlyTheirActivityOrTheirFailure() {
        val j = Journal(t0)
        j.say("m1", null)
        j.say("m2", "  \n")
        assertTrue(j.items().isEmpty())
        j.open("m3")
        assertEquals(MessageStatus.STREAMING, (j.items().single() as TimelineItem.AgentMessage).status)
        j.add { n, t -> SessionEvent.MessageEnded(n, t, "m3", MessageStatus.COMPLETE) }
        assertTrue(j.items().isEmpty())
        j.say("m4", null, MessageStatus.INTERRUPTED)
        j.say("m5", null, MessageStatus.ERROR)
        assertEquals(listOf(MessageStatus.INTERRUPTED, MessageStatus.ERROR), j.items().map { (it as TimelineItem.AgentMessage).status })
    }

    @Test
    fun successfulCallsAreGroupedAroundAFailure() {
        val j = Journal(t0)
        j.user("u1")
        listOf("c1", "c2", "c3").forEach { j.call(it) }
        j.call("c4", ToolStatus.FAILED)
        j.call("c5")
        j.call("c6", name = "read")
        j.say("m1", "Voilà.")
        j.user("u2")
        j.call("c7")
        val rows = j.rows()
        assertEquals(listOf("user", "group:c1,c2,c3", "c4:FAILED", "group:c5,c6", "agent", "user", "c7:SUCCEEDED"), shape(rows))
        // Le nom de l'agent ouvre chaque suite, une seule fois ; le tour
        // suivant est nettement séparé.
        assertEquals(listOf(false, true, false, false, false, false, true), rows.map { it.labeled })
        assertEquals(Space.TURN, rows[5].space)
        assertEquals(Space.NONE, rows[2].space)
        assertEquals("bash ×2, read", toolNames((rows[1] as TimelineRow.Group).calls.map { it.call }.drop(1) + (rows[3] as TimelineRow.Group).calls[1].call))
    }

    // En direct, un appel en cours reste hors du groupe, puis le rejoint ;
    // la clé et l'état déplié tiennent.
    @Test
    fun liveCallJoinsTheGroupWithoutMovingIt() {
        val j = Journal(t0)
        j.call("c1")
        val alone = j.rows().single()
        j.say("m-c2", null)
        j.start("c2")
        assertEquals(listOf("c1:SUCCEEDED", "c2:IN_PROGRESS"), shape(j.rows()))
        j.end("c2")
        val expanded = setOf("c1", "c2")
        assertEquals(alone.key, j.rows().single().key)
        j.start("c3")
        assertEquals(listOf("group:c1,c2", "member:c1", "member:c2", "c3:IN_PROGRESS"), shape(j.rows(expanded)))
        j.end("c3")
        assertEquals(listOf("group:c1,c2,c3", "member:c1", "member:c2", "member:c3"), shape(j.rows(expanded)))
        assertEquals(alone.key, j.rows(expanded).first().key)
        assertEquals(j.rows(expanded).size, j.rows(expanded).map { it.key }.toSet().size)
        // Un message en cours, encore vide, suit le groupe sans le couper.
        j.open("m-c4")
        assertEquals(listOf("group:c1,c2,c3", "agent"), shape(j.rows()))
    }

    // Une demande en attente reste seule ; acceptée puis réussie, l'appel
    // entre dans le groupe, sa décision avec lui.
    @Test
    fun approvedCallJoinsTheGroup() {
        val j = Journal(t0)
        j.call("c1")
        j.start("c2")
        j.add { n, t -> SessionEvent.ApprovalRequested(n, t, ApprovalRequest("a", "m", "s", "c2", "bash", "rm x", requestedAt = t)) }
        assertEquals(listOf("c1:SUCCEEDED", "c2:PENDING_APPROVAL"), shape(j.rows()))
        j.add { n, t -> SessionEvent.ApprovalResolved(n, t, "a", ApprovalState.ACCEPTED, Decider.Device("Pixel", true)) }
        assertEquals(listOf("c1:SUCCEEDED", "c2:IN_PROGRESS"), shape(j.rows()))
        j.end("c2")
        val group = j.rows().single() as TimelineRow.Group
        assertEquals(Decider.Device("Pixel", true), group.calls.last().approval?.decider)
    }

    private fun event(json: String) = WireJson.decodeFromString(WireRecord.serializer(), json).toEvent()

    // Historique importé : la date d'origine sert si elle est transmise,
    // sinon ni heure ni durée, la seule date connue étant celle de l'import.
    @Test
    fun importedHistoryIsDatedFromItsOriginOrNotAtAll() {
        fun fold(at: (String) -> String): Pair<TimelineItem.UserMessage, ToolCall> {
            val b = TimelineBuilder()
            val rec = { seq: Int, event: String -> """{"seq":$seq,"time":"2026-12-21T10:00:00.00${seq}Z","event":{$event}}""" }
            b.apply(event(rec(1, """"kind":"message_started","message_id":"h1","role":"user","content":[{"type":"text","text":"a"}],"key":"k1"${at("2026-12-19T08:00:00Z")}""")))
            b.apply(event(rec(2, """"kind":"tool_call_started","tool_call":{"id":"c","name":"bash"},"key":"k2"${at("2026-12-19T08:00:05Z")}""")))
            b.apply(event(rec(3, """"kind":"tool_call_ended","tool_call":{"id":"c","status":"completed"},"key":"k2"${at("2026-12-19T08:00:17Z")}""")))
            val tl = b.build(emptyList(), emptyList())
            assertEquals(if (at("x").isEmpty()) null else Instant.parse("2026-12-19T08:00:17Z"), tl.lastEventAt)
            return tl.items[0] as TimelineItem.UserMessage to (tl.items[1] as TimelineItem.Tool).call
        }
        val (dated, call) = fold { ""","at":"$it"""" }
        assertEquals(Instant.parse("2026-12-19T08:00:00Z"), dated.at)
        assertEquals(Duration.ofSeconds(12), call.elapsed)
        val (undated, unknown) = fold { "" }
        assertNull(undated.at)
        assertNull(unknown.elapsed)
        assertFalse(unknown.dated)
        assertEquals(ToolStatus.SUCCEEDED, unknown.status)
        // En direct, l'appel appartient à un tour : sa date est la bonne.
        val live = event("""{"seq":1,"time":"2026-12-21T10:00:00Z","event":{"kind":"tool_call_started","turn_id":"t1","tool_call":{"id":"c"},"key":"k"}}""")
        assertTrue(live.dated)
        // Une date d'origine postérieure à l'enregistrement est fausse.
        val future = event("""{"seq":1,"time":"2026-12-21T10:00:00Z","event":{"kind":"message_started","message_id":"m","key":"k","at":"2030-01-01T00:00:00Z"}}""")
        assertEquals(Instant.parse("2026-12-21T10:00:00Z"), future.at)
    }

    // Un lien vers une autre session ne s'affiche pas et ne coupe pas la série.
    @Test
    fun sessionLinkDoesNotSplitAGroup() {
        val j = Journal(t0)
        j.call("c1")
        j.add { n, t -> SessionEvent.SessionLinked(n, t, SessionLink(SessionRelation.RESUMES, null)) }
        j.call("c2")
        assertEquals(listOf("group:c1,c2"), shape(j.rows()))
    }

    // Un appel bloqué par une extension de l'agent arrive en échec, avec le
    // motif pour sortie.
    @Test
    fun failureShowsItsReason() {
        fun call(status: ToolStatus, output: String?) = ToolCall("c", "t", "bash", status = status, output = output, startedAt = t0)
        assertEquals("Bloqué : commande interdite", failureReason(call(ToolStatus.FAILED, "Bloqué :\n  commande interdite\n")))
        assertEquals("exit status 1", failureReason(call(ToolStatus.FAILED, "ok pkg\n".repeat(100) + "exit status 1\n\n")))
        assertNull(failureReason(call(ToolStatus.FAILED, "ok pkg\n".repeat(100)).copy(truncated = true)))
        assertNull(failureReason(call(ToolStatus.FAILED, "ok pkg\n".repeat(100)).copy(totalLines = 400)))
        assertNull(failureReason(call(ToolStatus.FAILED, " ")))
        // Coupée entre deux mots, et la coupure se voit.
        val long = failureReason(call(ToolStatus.FAILED, "motif ".repeat(60)))!!
        assertTrue(long, long.length <= 240 && long.endsWith("motif…"))
        assertNull(failureReason(call(ToolStatus.SUCCEEDED, "ok")))
    }

    @Test
    fun argumentShowsItsUsefulPart() {
        val dir = "/home/dev/workspace/xolo"
        fun s(a: String) = shortArgument(a, dir)
        assertEquals("go test ./...", s("cd $dir && go test ./..."))
        assertEquals("git status", s("cd \"/home/dev/un autre\" && cd sub;\n git   status"))
        assertEquals("internal/a.go", s("$dir/internal/a.go"))
        assertEquals("grep -rn x internal \"cmd/b\" .", s("grep -rn x $dir/internal \"$dir/cmd/b\" $dir"))
        assertEquals("ls $dir-wt-287/internal", s("ls $dir-wt-287/internal"))
        assertEquals("cat /mnt$dir/a", s("cat /mnt$dir/a"))
        assertEquals("cd $dir-2", s("cd $dir-2"))
        assertEquals("ls ../$dir", shortArgument("ls ../$dir", "/"))
    }

    @Test
    fun pathIsCutFromItsStart() {
        val p = "/home/dev/workspace/xolo"
        assertEquals(p, shortenPath(p) { true })
        assertEquals("…/workspace/xolo", shortenPath(p) { it.length <= 16 })
        assertEquals("…/xolo", shortenPath(p) { false })
    }

    @Test
    fun repeatedDisconnectionsMakeOneRow() {
        val j = Journal(t0)
        fun drop() {
            j.add { n, t -> SessionEvent.StateChanged(n, t, SessionState.UNAVAILABLE) }
            j.add { n, t -> SessionEvent.StateChanged(n, t, SessionState.IDLE) }
        }
        j.say("m1", "un")
        repeat(3) { drop() }
        j.say("m2", "deux")
        drop()
        val cuts = j.items().filterIsInstance<TimelineItem.AgentDisconnected>()
        assertEquals(2, cuts.size)
        // L'heure de la dernière coupure : ses événements sont 3 à 8.
        assertEquals(t0.plusSeconds(7), cuts[0].at)
    }
}
