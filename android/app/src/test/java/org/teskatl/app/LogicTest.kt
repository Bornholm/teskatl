package org.teskatl.app

import java.time.LocalDate
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.Transfer
import org.junit.Assert.assertNotNull
import org.teskatl.app.conversation.Timeline
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.data.Demo
import org.teskatl.app.markdown.Align
import org.teskatl.app.markdown.Block
import org.teskatl.app.markdown.DiffKind
import org.teskatl.app.markdown.DiffParser
import org.teskatl.app.markdown.Inline
import org.teskatl.app.markdown.Markdown
import org.teskatl.app.markdown.WebLinks
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Capability
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.LockScreenContent
import org.teskatl.app.model.MessageRole
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.NotificationSettings
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Origin
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus
import org.teskatl.app.notifications.NotificationAction
import org.teskatl.app.notifications.approvalNotification
import org.teskatl.app.ui.Ago
import org.teskatl.app.ui.ago
import org.teskatl.app.ui.conversation.Link
import org.teskatl.app.ui.conversation.SendKind
import org.teskatl.app.ui.conversation.composerModel
import org.teskatl.app.ui.conversation.formatArguments
import org.teskatl.app.ui.pairing.isPairingCode
import org.teskatl.app.ui.queue.queueEntries
import org.teskatl.app.ui.sessions.sortSessions
import org.teskatl.app.ui.share.shareGroups

class LogicTest {
    private val zone = ZoneId.of("Europe/Paris")
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(zone).toInstant()
    private val world = Demo.world(now)
    private fun t(s: Long) = now.plusSeconds(s)

    // --- Fil -----------------------------------------------------------------

    @Test
    fun timelineIgnoresDuplicatesAndUnknownEvents() {
        val b = TimelineBuilder()
        val start = SessionEvent.MessageStarted(1, t(0), "m1", "t1", MessageRole.AGENT, Origin.Agent)
                b.apply(start)
        b.apply(SessionEvent.MessageDelta(2, t(1), "m1", "Bon"))
        b.apply(SessionEvent.MessageDelta(2, t(1), "m1", "Bon"))
        b.apply(SessionEvent.Unknown(3, t(2), "future.kind"))
        b.apply(SessionEvent.MessageDelta(4, t(3), "m1", "jour"))
        val tl = b.build(emptyList(), emptyList())
        val msg = tl.items.single() as TimelineItem.AgentMessage
        assertEquals("Bonjour", msg.text)
        assertEquals(MessageStatus.STREAMING, msg.status)
        assertEquals(4, tl.lastSeq)
    }

    @Test
    fun toolResultJoinsItsCall() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.ToolCallStarted(1, t(0), ToolCall("c1", "t", "bash", "ls", status = ToolStatus.IN_PROGRESS, startedAt = t(0))))
        b.apply(SessionEvent.ToolCallEnded(2, t(4), "c1", ToolStatus.SUCCEEDED, "a\nb", totalLines = 2, exitCode = 0))
        val tool = b.build(emptyList(), emptyList()).items.single() as TimelineItem.Tool
        assertEquals(ToolStatus.SUCCEEDED, tool.call.status)
        assertEquals(0, tool.call.exitCode)
        assertEquals(t(4), tool.call.endedAt)
    }

    @Test
    fun approvalLifecycleAndLateResolutionIgnored() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.ToolCallStarted(1, t(0), ToolCall("c1", "t", "bash", "rm", status = ToolStatus.IN_PROGRESS, startedAt = t(0))))
        val req = ApprovalRequest("a1", "m", "s", "c1", "bash", "rm -rf x", requestedAt = t(0))
        b.apply(SessionEvent.ApprovalRequested(2, t(0), req))
        assertEquals("a1", b.build(emptyList(), emptyList()).pendingApproval?.id)
        b.apply(SessionEvent.ApprovalResolved(3, t(5), "a1", ApprovalState.ACCEPTED, Decider.LocalUi))
        b.apply(SessionEvent.ApprovalResolved(4, t(6), "a1", ApprovalState.REFUSED, Decider.Expiry))
        val tl = b.build(emptyList(), emptyList())
        assertNull(tl.pendingApproval)
        // La décision et son origine se lisent sur l'appel, sans carte à part.
        val decided = (tl.items.single() as TimelineItem.Tool).approval!!
        assertEquals(ApprovalState.ACCEPTED, decided.state)
        assertEquals(Decider.LocalUi, decided.decider)
    }

    @Test
    fun refusalIsShownOnTheToolCardOnly() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.ToolCallStarted(1, t(0), ToolCall("c1", "t", "bash", "rm", status = ToolStatus.IN_PROGRESS, startedAt = t(0))))
        b.apply(SessionEvent.ApprovalRequested(2, t(0), ApprovalRequest("a1", "m", "s", "c1", "bash", "rm", requestedAt = t(0))))
        b.apply(SessionEvent.ApprovalResolved(3, t(5), "a1", ApprovalState.REFUSED, Decider.LocalUi))
        val items = b.build(emptyList(), emptyList()).items
        assertEquals(1, items.size)
        assertEquals(ToolStatus.REFUSED, (items.single() as TimelineItem.Tool).call.status)
    }

    @Test
    fun commandsMergeWithTheirMessage() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.MessageStarted(1, t(0), "u1", "t1", MessageRole.USER, Origin.Device("x", true), "Salut", commandId = "cmd1"))
        val sent = OutgoingCommand("cmd1", "m", "s", "Salut", DeliveryMode.STANDARD, state = CommandState.ACCEPTED_BY_AGENT, createdAt = t(0))
        val queued = OutgoingCommand("cmd2", "m", "s", "Ensuite", DeliveryMode.STANDARD, state = CommandState.QUEUED, createdAt = t(1))
        val draft = queued.copy(id = "cmd3", state = CommandState.DRAFT)
        val items = b.build(listOf(queued, sent, draft), emptyList()).items.filterIsInstance<TimelineItem.UserMessage>()
        assertEquals(listOf("Salut", "Ensuite"), items.map { it.text })
        assertEquals(CommandState.ACCEPTED_BY_AGENT, items[0].command?.state)
    }

    // Un tour en erreur abandonne les instructions en file : sans message,
    // elles reprennent la place de leur date au lieu de suivre le fil.
    @Test
    fun acceptedInstructionWithoutMessageKeepsItsPlace() {
        val b = TimelineBuilder()
        fun sent(id: String, at: Long) = OutgoingCommand(id, "m", "s", id, DeliveryMode.STEER, state = CommandState.ACCEPTED_BY_AGENT, createdAt = t(at))
        // Écrite hors ligne avant tout le reste, acceptée pendant le second tour.
        val commands = listOf(sent("perdue", 5), sent("en attente", 3).copy(updatedAt = t(45)))
        fun shown() = b.build(commands, emptyList()).items.map {
            when (it) {
                is TimelineItem.UserMessage -> if (it.unread) "${it.text} (non lue)" else it.text
                is TimelineItem.TurnEnd -> "fin"
                else -> "?"
            }
        }
        b.apply(SessionEvent.TurnStarted(1, t(0), "t1"))
        b.apply(SessionEvent.MessageStarted(2, t(0), "u1", "t1", MessageRole.USER, Origin.LocalUi, "un"))
        // Le tour court encore : l'agent peut toujours les lire.
        assertEquals(listOf("un", "en attente", "perdue"), shown())
        b.apply(SessionEvent.TurnEnded(3, t(10), "t1", org.teskatl.app.model.TurnEndReason.ERROR))
        b.apply(SessionEvent.TurnStarted(4, t(40), "t2"))
        b.apply(SessionEvent.MessageStarted(5, t(40), "u2", "t2", MessageRole.USER, Origin.LocalUi, "deux"))
        assertEquals(listOf("un", "perdue (non lue)", "fin", "deux", "en attente"), shown())
        // Lue tard, l'instruction rejoint son message.
        b.apply(SessionEvent.MessageStarted(6, t(50), "u3", "t2", MessageRole.USER, Origin.Device("x", true), "perdue", commandId = "perdue"))
        assertEquals(listOf("un", "fin", "deux", "perdue", "en attente"), shown())
    }

    // Une instruction refusée reste où elle l'a été ; ce qui attend encore, ou
    // vise une session finie, suit le fil.
    @Test
    fun refusedInstructionKeepsItsPlace() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.MessageStarted(1, t(10), "u1", "t1", MessageRole.USER, Origin.LocalUi, "un"))
        b.apply(SessionEvent.MessageStarted(2, t(30), "u2", "t1", MessageRole.USER, Origin.LocalUi, "deux"))
        val refused = OutgoingCommand("refusée", "m", "s", "refusée", DeliveryMode.STANDARD, state = CommandState.FAILED, createdAt = t(1), updatedAt = t(20))
        val commands = listOf(
            refused,
            refused.copy(id = "finie", text = "finie", undeliverable = true),
            refused.copy(id = "en file", text = "en file", state = CommandState.QUEUED, createdAt = t(2)),
        )
        fun shown(since: java.time.Instant?) = b.build(commands, emptyList(), since).items.filterIsInstance<TimelineItem.UserMessage>()
        assertEquals(listOf("un", "refusée", "deux", "finie", "en file"), shown(t(10)).map { it.text })
        assertEquals(t(20), shown(null)[1].at)
        assertTrue(shown(null).none { it.unread })
        // Sa place est parmi les événements pas encore chargés.
        assertEquals(listOf("un", "deux", "finie", "en file"), shown(t(25)).map { it.text })
    }

    @Test
    fun unreadInstructionFollowsItsAcceptance() {
        fun build(reason: org.teskatl.app.model.TurnEndReason, since: java.time.Instant? = null, again: Boolean = false): List<TimelineItem> {
            val b = TimelineBuilder()
            b.apply(SessionEvent.MessageStarted(1, t(10), "u1", "t1", MessageRole.USER, Origin.LocalUi, "un"))
            b.apply(SessionEvent.TurnEnded(2, t(30), "t1", reason))
            if (again) b.apply(SessionEvent.TurnEnded(3, t(40), "t2", reason))
            // Écrite hors ligne avant le début du fil, acceptée pendant le tour.
            val c = OutgoingCommand("c", "m", "s", "c", DeliveryMode.STEER, state = CommandState.ACCEPTED_BY_AGENT, createdAt = t(1), updatedAt = t(20))
            return b.build(listOf(c), emptyList(), since).items
        }
        fun List<TimelineItem>.rank() = indexOfFirst { it is TimelineItem.UserMessage && it.unread }
        val lost = build(org.teskatl.app.model.TurnEndReason.ERROR, since = t(10))
        assertEquals(1, lost.rank())
        assertEquals(t(20), (lost[1] as TimelineItem.UserMessage).at)
        assertEquals(1, build(org.teskatl.app.model.TurnEndReason.INTERRUPTED).rank())
        // Après une fin normale, elle peut encore ouvrir le tour suivant.
        assertEquals(-1, build(org.teskatl.app.model.TurnEndReason.COMPLETED).rank())
        assertEquals(1, build(org.teskatl.app.model.TurnEndReason.COMPLETED, again = true).rank())
    }

    @Test
    fun gapDropsTurnDuration() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.TurnStarted(1, t(0), "t1"))
        b.apply(SessionEvent.HistoryGap(2, t(10), t(1), t(9)))
        b.apply(SessionEvent.TurnEnded(3, t(20), "t1", org.teskatl.app.model.TurnEndReason.COMPLETED))
        val end = b.build(emptyList(), emptyList()).items.filterIsInstance<TimelineItem.TurnEnd>().single()
        assertNull(end.startedAt)
    }

    // Lacune sans dates (cœur) : elle se place entre l'événement qui la
    // précède et celui qui la suit, et garde ses bornes en numéros.
    @Test
    fun gapWithoutDatesTakesNeighbourTimes() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.TurnStarted(3, t(1), "t1"))
        b.apply(SessionEvent.HistoryGap(9, t(50), null, null, fromSeq = 4, toSeq = 9, missing = 6))
        var gap = b.build(emptyList(), emptyList()).items.filterIsInstance<TimelineItem.Gap>().single()
        assertEquals(t(1), gap.from)
        assertNull(gap.to)
        b.apply(SessionEvent.TurnStarted(10, t(8), "t2"))
        gap = b.build(emptyList(), emptyList()).items.filterIsInstance<TimelineItem.Gap>().single()
        assertEquals(t(1), gap.from)
        assertEquals(t(8), gap.to)
        assertEquals(4L, gap.fromSeq)
        assertEquals(9L, gap.toSeq)
        assertEquals(6L, gap.missing)
        // La date du constat ne passe pas pour celle du dernier événement.
        assertEquals(t(8), b.build(emptyList(), emptyList()).lastEventAt)
    }

    // Un fichier offert dans le journal prend l'état du transfert du
    // téléphone qui porte le même identifiant de fichier.
    @Test
    fun offeredFileJoinsTransferByFileId() {
        val b = TimelineBuilder()
        val offered = Transfer(
            "offer-f1", TransferDirection.TO_DEVICE, "m", "s", "r.md", 10, null,
            state = TransferState.PROPOSED, createdAt = t(0), fileId = "f1",
        )
        b.apply(SessionEvent.FileOffered(1, t(0), offered))
        val current = offered.copy(id = "t-9", state = TransferState.VERIFIED)
        val file = b.build(emptyList(), listOf(current)).items.filterIsInstance<TimelineItem.File>().single()
        assertEquals("t-9", file.transfer.id)
        assertEquals(TransferState.VERIFIED, file.transfer.state)
    }

    @Test
    fun demoJournalsBuildWithoutErrors() {
        world.journals.forEach { (ref, events) ->
            val b = TimelineBuilder()
            events.forEach(b::apply)
            val tl = b.build(world.commands.filter { it.ref == ref }, world.transfers)
            assertTrue(tl.items.isNotEmpty())
        }
    }

    // --- Markdown et diff ---------------------------------------------------

    @Test
    fun markdownToleratesUnclosedCodeBlock() {
        val blocks = Markdown.parse("Texte avec `code\n\n```go\nfunc f() {")
        val code = blocks.filterIsInstance<Block.Code>().single()
        assertEquals("go", code.language)
        assertFalse(code.closed)
        assertEquals("func f() {", code.text)
    }

    @Test
    fun markdownIgnoresLeadingSpacesOfParagraphs() {
        // Réponse réelle d'un modèle : un espace avant le texte.
        val blocks = Markdown.parse(" Fait :\n  suite\n\n- `a.txt` créé")
        val para = blocks.first() as Block.Paragraph
        assertEquals(Markdown.inlines("Fait :\nsuite"), para.inlines)
    }

    @Test
    fun markdownParsesListsAndHeadings() {
        val blocks = Markdown.parse("# Titre\n\n- un\n- deux\n\n> cité")
        assertTrue(blocks[0] is Block.Heading)
        assertTrue(blocks.any { it is Block.ListBlock })
        assertTrue(blocks.any { it is Block.Quote })
    }

    private fun links(text: String): List<Pair<String, String>> {
        fun walk(l: List<Inline>): List<Inline.Link> = l.flatMap {
            when (it) {
                is Inline.Link -> listOf(it)
                is Inline.Strong -> walk(it.children)
                is Inline.Emphasis -> walk(it.children)
                else -> emptyList()
            }
        }
        return walk(Markdown.inlines(text)).map { it.text to it.url }
    }

    @Test
    fun `une adresse web écrite telle quelle est un lien`() {
        val pr = "https://example.org/a_b_c/pull/412"
        for (s in listOf(pr, "Voir $pr.", "($pr)", "**$pr**", "*$pr*", "« $pr »", "<$pr>", "PR : $pr, prête", "[$pr]($pr)")) {
            assertEquals(s, listOf(pr to pr), links(s))
        }
        val wiki = "https://example.org/wiki/A_(b)"
        assertEquals(listOf(wiki to wiki), links("(cf. $wiki)"))
        assertEquals(listOf("page" to wiki), links("[page]($wiki \"Titre\")"))
        for (s in listOf("`$pr`", "https://", "http", "xhttps://a.org", "<b>")) assertEquals(s, emptyList<Any>(), links(s))
        // Ce qui suit l'adresse sans espace n'en fait pas partie.
        for (s in listOf("https://a.org,https://b.org", "https://a.org;https://b.org")) assertEquals(s, listOf("https://a.org", "https://b.org"), links(s).map { it.second })
        for (s in listOf("(https://a.org)suite", "(https://a.org)[1]", "[https://a.org],", "https://a.org)))")) assertEquals(s, listOf("https://a.org"), links(s).map { it.second })
        for (s in listOf("http://[::1]:80/x", "https://a.org/1,2;3")) assertEquals(s, listOf(s), links(s).map { it.second })
        val text = "Voir <$pr>, [page]($wiki) et **$pr**"
        for (n in 0..text.length) Markdown.inlines(text.take(n))
    }

    @Test
    fun `un texte sans Markdown garde tout sauf ses adresses`() {
        assertEquals(
            listOf(Inline.Text("*Lis* "), Inline.Link("http://a.org/x", "http://a.org/x"), Inline.Text(".\nMerci")),
            WebLinks.split("*Lis* http://a.org/x.\nMerci"),
        )
        assertEquals("https://a.org/X", WebLinks.target("Https://a.org/X"))
        assertEquals("tel:+33100000000", WebLinks.target("tel:+33100000000"))
        for (s in listOf("src/main.go", "file:///etc/hosts", "intent://x", "")) assertEquals(s, null, WebLinks.target(s))
    }

    private fun cell(text: String) = Markdown.inlines(text)

    @Test
    fun markdownParsesTables() {
        val blocks = Markdown.parse("Verdicts :\n| PR | État | Nb |\n|---|:-:|--:|\n| #1 | **ok** | 3 |\n| #2 |\nSuite")
        assertEquals(3, blocks.size)
        val t = blocks[1] as Block.Table
        assertEquals(listOf("PR", "État", "Nb").map(::cell), t.header)
        assertEquals(listOf(Align.START, Align.CENTER, Align.END), t.aligns)
        assertEquals(listOf(listOf("#1", "**ok**", "3"), listOf("#2", "", "")).map { it.map(::cell) }, t.rows)
        assertEquals(Block.Paragraph(cell("Suite")), blocks[2])
    }

    @Test
    fun markdownTableCellsKeepTheirBars() {
        // Sans barres au bord, barre échappée, barre oubliée dans du code.
        val t = Markdown.parse("a | b\n--- | ---\nx \\| y | `p | q`\nun<br>deux | z\n- liste | non").let {
            assertTrue(it[1] is Block.ListBlock)
            it[0] as Block.Table
        }
        assertEquals(listOf(listOf("x | y", "`p | q`"), listOf("un\ndeux", "z")).map { it.map(::cell) }, t.rows)
    }

    @Test
    fun markdownTableLeavesCodeAndProseAlone() {
        val blocks = Markdown.parse("| a | b | c |\n|---|---|---|\n| `<br>` | u<BR/>v | w |\n1 | 2 | 3\nRéponds oui | non")
        assertEquals(listOf(listOf("`<br>`", "u\nv", "w"), listOf("1", "2", "3")).map { it.map(::cell) }, (blocks[0] as Block.Table).rows)
        assertEquals(Block.Paragraph(cell("Réponds oui | non")), blocks[1])
    }

    @Test
    fun markdownTableCutAnywhereStaysReadable() {
        val text = "Voici | là\n\n| a | b |\n|---|---|\n| `x\\|y` | 2 |\n"
        for (n in 0..text.length) {
            for (t in Markdown.parse(text.take(n)).filterIsInstance<Block.Table>()) assertTrue(t.rows.all { it.size == t.aligns.size })
        }
        // Ni tirets seuls, ni nombre de colonnes différent.
        for (s in listOf("a | b\n---", "| a | b |\n|---|", "a | b\nc | d", "|\n|")) assertTrue(s, Markdown.parse(s).none { it is Block.Table })
    }

    @Test
    fun diffCountsAndNumbersLines() {
        val d = DiffParser.parse("--- a/x.go\n+++ b/x.go\n@@ -10,3 +10,4 @@\n a\n-b\n+c\n+d\n e")
        assertEquals("x.go", d.file)
        assertEquals(2, d.added)
        assertEquals(1, d.removed)
        val added = d.lines.filter { it.kind == DiffKind.ADDED }
        assertEquals(listOf(11, 12), added.map { it.newNo })
        assertEquals(11, d.lines.first { it.kind == DiffKind.REMOVED }.oldNo)
    }

    // --- Temps --------------------------------------------------------------

    @Test
    fun relativeTimes() {
        assertEquals(Ago.Now, ago(now.minusSeconds(20), now, zone))
        assertEquals(Ago.Minutes(6), ago(now.minusSeconds(6 * 60 + 5), now, zone))
        assertTrue(ago(now.minusSeconds(3 * 3600), now, zone) is Ago.Hours)
        assertTrue(ago(now.minusSeconds(24 * 3600), now, zone) is Ago.Yesterday)
        assertTrue(ago(now.minusSeconds(5 * 24 * 3600), now, zone) is Ago.Date)
    }

    // --- Saisie ---------------------------------------------------------------

    private val atlas = world.sessions.first { it.id == "s-atlas-a3f2" }
    private val console = world.sessions.first { it.id == "s-console-9c41" }
    private val station = world.machines.first { it.id == Demo.STATION }
    private val idleTimeline = Timeline(emptyList(), 0, null, null, null)
    private val runningTimeline = Timeline(emptyList(), 0, "t9", null, null)

    @Test
    fun idleSessionSendsStandard() {
        val m = composerModel(atlas.copy(state = SessionState.IDLE), station, NetworkState.ONLINE, idleTimeline, "Bonjour", null, emptyList())
        assertEquals(Link.OK, m.link)
        assertTrue(m.canSend)
        assertEquals(SendKind.SEND, m.sendKind)
        assertFalse(m.showModeSelector)
        assertFalse(m.showInterrupt)
    }

    @Test
    fun runningSessionOffersDeclaredModesOnly() {
        val full = composerModel(atlas.copy(state = SessionState.RUNNING), station, NetworkState.ONLINE, runningTimeline, "x", null, emptyList())
        assertTrue(full.showModeSelector)
        assertEquals(DeliveryMode.STEER, full.mode)
        assertEquals(SendKind.STEER, full.sendKind)
        assertTrue(full.showInterrupt)

        val noSteer = composerModel(console, station, NetworkState.ONLINE, runningTimeline, "x", DeliveryMode.STEER, emptyList())
        assertFalse(noSteer.showModeSelector)
        assertEquals(DeliveryMode.FOLLOW_UP, noSteer.singleMode)
        assertEquals(DeliveryMode.FOLLOW_UP, noSteer.mode)

        val none = composerModel(console.copy(capabilities = setOf(Capability.STREAMING)), station, NetworkState.ONLINE, runningTimeline, "x", null, emptyList())
        assertFalse(none.showSend)
        assertFalse(none.showInterrupt)
        assertFalse(none.canAttach)
        assertTrue(none.noTurnInstruction)
    }

    @Test
    fun offlineAndUnavailableQueue() {
        val off = composerModel(atlas, station, NetworkState.OFFLINE, runningTimeline, "x", null, emptyList())
        assertEquals(Link.OFFLINE, off.link)
        assertEquals(SendKind.QUEUE, off.sendKind)
        assertFalse(off.showInterrupt)
        val unavailable = composerModel(atlas.copy(state = SessionState.UNAVAILABLE), station, NetworkState.ONLINE, idleTimeline, "x", null, emptyList())
        assertEquals(Link.UNAVAILABLE, unavailable.link)
        assertEquals(SendKind.QUEUE, unavailable.sendKind)
        assertFalse(unavailable.canAttach)
    }

    @Test
    fun endedAndDeniedAreReadOnly() {
        assertTrue(composerModel(atlas.copy(state = SessionState.ENDED), station, NetworkState.ONLINE, idleTimeline, "", null, emptyList()).readOnly)
        val denied = station.copy(connection = ConnectionState.ACCESS_DENIED)
        assertEquals(Link.DENIED, composerModel(atlas, denied, NetworkState.ONLINE, idleTimeline, "", null, emptyList()).link)
    }

    @Test
    fun pendingApprovalHidesSend() {
        val req = ApprovalRequest("a", "m", "s", "c", "bash", "rm", requestedAt = now)
        val m = composerModel(atlas, station, NetworkState.ONLINE, runningTimeline.copy(pendingApproval = req), "x", null, emptyList())
        assertTrue(m.approvalPending)
        assertFalse(m.showSend)
    }

    // --- Listes ---------------------------------------------------------------

    @Test
    fun sessionsSortedByPriority() {
        val (active, ended) = sortSessions(world.sessions.filter { it.machineId == Demo.STATION })
        assertEquals(SessionState.AWAITING_APPROVAL, active.first().state)
        assertEquals(SessionState.UNAVAILABLE, active.last().state)
        assertTrue(ended.all { it.state == SessionState.ENDED })
    }

    @Test
    fun queueNumbersPerSession() {
        val ref = world.sessions.first().ref
        val c = { id: String, s: Long -> OutgoingCommand(id, ref.machineId, ref.sessionId, id, DeliveryMode.STANDARD, state = CommandState.QUEUED, createdAt = t(s)) }
        val entries = queueEntries(listOf(c("b", 2), c("a", 1)), world.machines, world.sessions)
        assertEquals(listOf("a", "b"), entries.map { it.command.id })
        assertEquals(listOf(1, 2), entries.map { it.rank })
        assertEquals(2, entries[0].ofSession)
    }

    @Test
    fun shareHidesSessionsWithoutUpload() {
        val groups = shareGroups(world.machines, world.sessions.map { if (it.id == "s-console-9c41") it.copy(capabilities = it.capabilities - Capability.FILE_UPLOAD) else it })
        val ids = groups.flatMap { g -> g.sessions.map { it.id } }
        assertFalse("s-console-9c41" in ids)
        assertFalse(ids.any { id -> world.sessions.first { it.id == id }.state == SessionState.ENDED })
    }

    @Test
    fun pairingCodeFormat() {
        assertTrue(isPairingCode("482-cactus-violon-sable"))
        assertTrue(isPairingCode(" 482-Cactus-violon-sable "))
        assertFalse(isPairingCode("482-cactus-violon"))
        assertFalse(isPairingCode("48-cactus-violon-sable"))
    }

    @Test
    fun argumentsAligned() {
        assertEquals("command  ls\ncwd      ~", formatArguments(listOf("command" to "ls", "cwd" to "~")))
        // Une valeur longue, ou sur plusieurs lignes, passe sous son nom.
        assertTrue(org.teskatl.app.ui.fitsBeside("cwd", "~/src"))
        assertFalse(org.teskatl.app.ui.fitsBeside("path", "/tmp/conclave-review/responses.txt"))
        assertFalse(org.teskatl.app.ui.fitsBeside("text", "a\nb"))
        // Le choix du retour à la ligne est gardé avec les réglages.
        val s = org.teskatl.app.model.Settings(wrapLines = false)
        assertEquals(s, org.teskatl.app.data.StoredSettings.of(s).toSettings())
    }

    // --- Notifications ------------------------------------------------------

    @Test
    fun reducedNotificationOffersNoDecision() {
        val req = ApprovalRequest("a", station.id, atlas.id, "c", "bash", "rm -rf ./build", requestedAt = now)
        val s = NotificationSettings()
        val full = approvalNotification(req, station, atlas, s, LockScreenContent.FULL, muted = false, visible = null)!!
        assertTrue(NotificationAction.ACCEPT in full.actions)
        val reduced = approvalNotification(req, station, atlas, s, LockScreenContent.REDUCED, muted = false, visible = null)!!
        assertEquals(listOf(NotificationAction.OPEN), reduced.actions)
        assertNull(reduced.publicDetail)
        assertTrue(reduced.publicDestination)
        val hidden = approvalNotification(req, station, atlas, s, LockScreenContent.HIDDEN, muted = false, visible = null)!!
        assertEquals(listOf(NotificationAction.OPEN), hidden.actions)
        assertFalse(hidden.publicDestination)
        assertNull(approvalNotification(req, station, atlas, s, LockScreenContent.FULL, muted = true, visible = null))
    }

    @Test
    fun approvalNotificationNeedsCapabilityAndHiddenSession() {
        val req = ApprovalRequest("a", station.id, atlas.id, "c", "bash", "rm -rf ./build", requestedAt = now)
        val s = NotificationSettings()
        val other = SessionRef(station.id, "s-autre")
        assertNotNull(approvalNotification(req, station, atlas, s, LockScreenContent.FULL, muted = false, visible = null))
        assertNotNull(approvalNotification(req, station, atlas, s, LockScreenContent.FULL, muted = false, visible = other))
        // La session est à l'écran : la demande y est déjà visible (F16-09).
        assertNull(approvalNotification(req, station, atlas, s, LockScreenContent.FULL, muted = false, visible = atlas.ref))
        // Une session sans capacité d'approbation n'en produit pas (PF-09).
        val noApprovals = atlas.copy(capabilities = atlas.capabilities - Capability.APPROVALS)
        assertNull(approvalNotification(req, station, noApprovals, s, LockScreenContent.FULL, muted = false, visible = null))
    }
}
