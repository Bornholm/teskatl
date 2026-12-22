package org.teskatl.app.data

import androidx.datastore.core.DataStore
import java.io.File
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.data.core.CoreApi
import org.teskatl.app.data.core.CoreException
import org.teskatl.app.data.core.CoreListener
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalReplyResult
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.InterruptResult
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingStep
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.TransferState

private const val M = "12D3KooWmachine"

private fun machineJson(state: String = "direct", name: String = "Bureau") =
    """{"id":"$M","name":"$name","proposed_name":"poste","paired_at":"2026-12-21T09:30:00Z","last_sync":"2026-12-21T09:31:00Z","link":{"state":"$state"},"known_sessions":1,"active_sessions":1}"""

private fun record(seq: Long, kind: String = "turn_started", extra: String = "\"turn_id\":\"t$seq\"") =
    """{"machine_id":"$M","session_id":"s1","seq":$seq,"time":"2026-12-21T09:30:00Z","event":{"kind":"$kind",$extra}}"""

private fun command(id: String, state: String = "queued", deleted: Boolean = false, order: Long = 1) =
    """{"id":"$id","machine_id":"$M","session_id":"s1","text":"bonjour","delivery":"standard","state":"$state","created_at":"2026-12-21T09:30:00Z","order":$order${if (deleted) ",\"deleted\":true" else ""}}"""

// Cœur simulé : réponses JSON du schéma, appels enregistrés.
class FakeCore : CoreApi {
    lateinit var listener: CoreListener
    val calls = CopyOnWriteArrayList<String>()
    var machinesJson = "[${machineJson()}]"
    var sessionsJson = """[{"machine_id":"$M","id":"s1","agent":{"name":"agent-x"},"capabilities":["approvals","cancel"],"cwd":"/home/dev/projet","state":"running"}]"""
    // Historique local : numéros croissants.
    val history = CopyOnWriteArrayList<String>()
    var pageSize = 2
    var onFollow: () -> Unit = {}
    var pairResult = """{"outcome":"succeeded","machine":${machineJson()}}"""
    var pairSteps = listOf("code_read", "machine_found", "secure_exchange", "registration")
    var sendError: CoreException? = null
    var pendingJson = """[{"machine_id":"$M","session_id":"s1","cwd":"/home/dev/projet","approval":{"id":"ap-1","tool_call":{"id":"c1","name":"bash","arguments":{"command":"ls"}},"source":"policy"}}]"""
    var lastReplyId = ""
    var replyJson = """{"outcome":"applied","resolution":{"outcome":"accepted","decided_by":{"kind":"client","client":"Pixel"}}}"""

    private fun seqOf(json: String) = Regex("\"seq\":(\\d+)").find(json)!!.groupValues[1].toLong()

    override fun close() { calls += "close" }
    override fun status() = """{"schema_version":1}"""
    override fun deviceID() = "12D3KooWphone"
    override fun setNetworkAvailable(available: Boolean) { calls += "network:$available" }
    override fun setForeground(foreground: Boolean) { calls += "foreground:$foreground" }
    override fun reconnect(machineId: String) { calls += "reconnect:$machineId" }
    override fun machines() = machinesJson
    override fun renameMachine(machineId: String, name: String): String { calls += "rename:$name"; return machineJson(name = name) }
    override fun forgetMachine(machineId: String) { calls += "forget:$machineId" }
    override fun requestRevocation(machineId: String) { throw CoreException("not_supported", "révocation") }
    override fun pair(input: String): String {
        calls += "pair:$input"
        pairSteps.forEach { listener.onPairingStep(it) }
        return pairResult
    }
    override fun cancelPairing() { calls += "cancelPairing" }
    override fun sessions(machineId: String) = sessionsJson
    override fun refreshSessions(machineId: String) { calls += "refresh:$machineId" }
    override fun pendingApprovals() = pendingJson
    override fun follow(machineId: String, sessionId: String) { calls += "follow:$sessionId"; onFollow() }
    override fun unfollow(machineId: String, sessionId: String) { calls += "unfollow:$sessionId" }
    override fun history(machineId: String, sessionId: String, afterSeq: Long, limit: Long): String {
        calls += "history:$afterSeq"
        val after = history.filter { seqOf(it) > afterSeq }
        val page = after.take(pageSize)
        return """{"events":[${page.joinToString(",")}],"more":${after.size > page.size}}"""
    }
    override fun sendInstruction(machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String): String {
        sendError?.let { throw it }
        calls += "send:$commandId:$delivery"
        return command(commandId)
    }
    override fun commands(machineId: String, sessionId: String) = "[]"
    override fun outbox() = "[]"
    override fun deleteCommand(commandId: String) { calls += "delete:$commandId" }
    override fun retryCommand(commandId: String, newCommandId: String): String { calls += "retry:$commandId"; return command("nouvelle") }
    override fun replyApproval(machineId: String, sessionId: String, approvalId: String, decision: String, commandId: String): String {
        calls += "reply:$sessionId:$approvalId:$decision"
        lastReplyId = commandId
        return replyJson
    }
    override fun interrupt(machineId: String, sessionId: String, turnId: String, commandId: String): String {
        calls += "interrupt:$turnId"
        return """{"outcome":"refused","failure":{"code":"turn_ended"}}"""
    }
    override fun interrupting(machineId: String, sessionId: String) = ""
    override fun storageUsage() = """{"history_bytes":10,"database_bytes":4096,"files_bytes":0}"""
    override fun purgeHistory() { calls += "purge" }
}

// DataStore en mémoire, pour les tests.
class MemoryStore(initial: AppData = AppData()) : DataStore<AppData> {
    val state = MutableStateFlow(initial)
    override val data: Flow<AppData> = state
    override suspend fun updateData(transform: suspend (t: AppData) -> AppData): AppData {
        val v = transform(state.value)
        state.value = v
        return v
    }
}

@OptIn(ExperimentalCoroutinesApi::class)
class GoRepositoryTest {
    private val dispatcher = StandardTestDispatcher()
    private val ref = SessionRef(M, "s1")

    private class Setup(val repo: GoTeskatlRepository, val core: FakeCore, val store: MemoryStore, val network: MutableStateFlow<NetworkState>, val foreground: MutableStateFlow<Boolean>)

    private fun TestScope.setup(core: FakeCore = FakeCore(), filesDir: File? = null, fail: Boolean = false, data: AppData = AppData()): Setup {
        val store = MemoryStore(data)
        val network = MutableStateFlow(NetworkState.ONLINE)
        val foreground = MutableStateFlow(true)
        val repo = GoTeskatlRepository(
            backgroundScope, AppStore(store), "0.1.0", "Pixel 8", network, foreground,
            filesDir = filesDir, io = dispatcher,
        ) { name, l ->
            if (fail) throw CoreException("storage", "historique illisible")
            core.calls += "open:$name"
            core.listener = l
            core
        }
        repo.start()
        runCurrent()
        return Setup(repo, core, store, network, foreground)
    }

    @Test
    fun opensWithDeviceNameAndForwardsNetworkAndForeground() = runTest(dispatcher) {
        val s = setup(data = AppData(settings = StoredSettings(deviceName = "Téléphone de Lou")))
        assertTrue("open:Téléphone de Lou" in s.core.calls)
        assertTrue("network:true" in s.core.calls)
        assertTrue("foreground:true" in s.core.calls)
        s.network.value = NetworkState.OFFLINE
        s.foreground.value = false
        runCurrent()
        assertTrue("network:false" in s.core.calls)
        assertTrue("foreground:false" in s.core.calls)
        assertEquals(NetworkState.OFFLINE, s.repo.network.first())
        assertEquals("12D3KooWphone", s.repo.identity.id)
    }

    @Test
    fun defaultDeviceNameWhenNoneChosen() = runTest(dispatcher) {
        val s = setup()
        assertTrue("open:Pixel 8" in s.core.calls)
    }

    @Test
    fun machinesFollowCallbacksAndNotificationSetting() = runTest(dispatcher) {
        val s = setup()
        val m = s.repo.machines.first().single()
        assertEquals("Bureau", m.localName)
        assertEquals(ConnectionState.CONNECTED_DIRECT, m.connection)
        assertTrue(m.notificationsEnabled)

        s.core.listener.onLinkState(M, "offline", "coupure")
        assertEquals(ConnectionState.UNREACHABLE, s.repo.machine(M).first()!!.connection)
        s.core.listener.onMachines("[${machineJson("relayed", "Atelier")}]")
        assertEquals("Atelier", s.repo.machine(M).first()!!.localName)
        assertEquals(ConnectionState.CONNECTED_RELAYED, s.repo.machine(M).first()!!.connection)

        s.repo.setMachineNotifications(M, false)
        assertFalse(s.repo.machine(M).first()!!.notificationsEnabled)

        // Un rappel illisible est ignoré, sans lever vers le fil Go.
        s.core.listener.onMachines("pas du json")
        s.core.listener.onEvent(M, "s1", "{")
        assertEquals("Atelier", s.repo.machine(M).first()!!.localName)
    }

    @Test
    fun sessionsLoadedThenRefreshed() = runTest(dispatcher) {
        val s = setup()
        val first = backgroundScope.launch { s.repo.sessions(M).collect {} }
        runCurrent()
        assertEquals("agent-x", s.repo.session(ref).first()!!.agent.name)
        assertTrue("refresh:$M" in s.core.calls)
        s.core.listener.onSessions(M, """[{"machine_id":"$M","id":"s1","agent":{"name":"agent-x"},"cwd":"/p","state":"ended"}]""")
        assertEquals(org.teskatl.app.model.SessionState.ENDED, s.repo.session(ref).first()!!.state)
        first.cancel()
    }

    // Historique par pages, suivi, puis direct : chaque événement une fois,
    // dans l'ordre, y compris ce qui est gardé entre la lecture et le suivi.
    @Test
    fun eventsReadHistoryThenFollowWithoutLossOrDuplicate() = runTest(dispatcher) {
        val core = FakeCore()
        (1L..5L).forEach { core.history += record(it) }
        val s = setup(core)
        // Gardé entre la lecture et le suivi : seule la relecture le donne.
        core.onFollow = { core.history += record(6) }
        val got = mutableListOf<Long>()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect { got += it.seq } }
        runCurrent()
        assertEquals((1L..6L).toList(), got)
        assertTrue(core.calls.count { it.startsWith("history:") } >= 4)
        assertEquals(1, core.calls.count { it == "follow:s1" })

        core.listener.onEvent(M, "s1", record(5))
        core.listener.onEvent(M, "s1", record(7))
        core.listener.onEvent(M, "s1", record(7))
        core.listener.onEvent(M, "s1", record(8, "message_started", "\"message_id\":\"m1\",\"role\":\"agent\""))
        runCurrent()
        assertEquals((1L..8L).toList(), got)

        // Un second collecteur partage le suivi ; il n'est fermé qu'au dernier.
        val other = backgroundScope.launch { s.repo.events(ref, 6).collect {} }
        runCurrent()
        assertEquals(1, core.calls.count { it == "follow:s1" })
        job.cancel()
        runCurrent()
        assertFalse("unfollow:s1" in core.calls)
        other.cancel()
        runCurrent()
        assertTrue("unfollow:s1" in core.calls)
    }

    @Test
    fun eventsAfterCursor() = runTest(dispatcher) {
        val core = FakeCore()
        (1L..4L).forEach { core.history += record(it) }
        val s = setup(core)
        val got = mutableListOf<SessionEvent>()
        val job = backgroundScope.launch { s.repo.events(ref, 2).collect { got += it } }
        runCurrent()
        assertEquals(listOf(3L, 4L), got.map { it.seq })
        assertTrue(got.first() is SessionEvent.TurnStarted)
        job.cancel()
    }

    @Test
    fun instructionsCommandsAndOutbox() = runTest(dispatcher) {
        val s = setup()
        val c = s.repo.sendInstruction(ref, "cmd-1", "bonjour", DeliveryMode.FOLLOW_UP, null, emptyList())
        assertEquals(CommandState.QUEUED, c.state)
        assertTrue("send:cmd-1:follow_up" in s.core.calls)
        assertEquals(listOf("cmd-1"), s.repo.outbox.first().map { it.id })

        s.core.listener.onCommand(command("cmd-1", "accepted"))
        assertEquals(CommandState.ACCEPTED_BY_AGENT, s.repo.commands(ref).first().single().state)
        assertTrue(s.repo.outbox.first().isEmpty())

        s.core.listener.onCommand(command("cmd-1", "accepted", deleted = true))
        assertTrue(s.repo.commands(ref).first().isEmpty())

        s.repo.retryCommand("cmd-x")
        assertTrue("retry:cmd-x" in s.core.calls)
        assertEquals(listOf("nouvelle"), s.repo.outbox.first().map { it.id })
    }

    // Une instruction refusée par la façade elle-même reste visible, en
    // échec avec son motif : son texte n'est pas perdu.
    @Test
    fun instructionRefusedByTheCoreStaysAsFailedCommand() = runTest(dispatcher) {
        val core = FakeCore().apply { sendError = CoreException("unknown_machine", "machine inconnue") }
        val s = setup(core)
        val c = s.repo.sendInstruction(ref, "cmd-2", "texte précieux", DeliveryMode.STANDARD, null, emptyList())
        assertEquals(CommandState.FAILED, c.state)
        assertEquals(Failure.Known(FailureCode.UNKNOWN_MACHINE, "machine inconnue"), c.failure)
        assertEquals(listOf("texte précieux"), s.repo.commands(ref).first().map { it.text })
        // Même clé : rien de nouveau.
        assertEquals(c, s.repo.sendInstruction(ref, "cmd-2", "texte précieux", DeliveryMode.STANDARD, null, emptyList()))

        core.sendError = null
        s.repo.retryCommand("cmd-2")
        assertEquals(listOf(CommandState.QUEUED), s.repo.commands(ref).first().map { it.state })
        s.repo.deleteCommand(s.repo.commands(ref).first().single().id)
        assertTrue(s.core.calls.any { it.startsWith("delete:") })
    }

    @Test
    fun pairingReportsStepsThenOutcome() = runTest(dispatcher) {
        val s = setup()
        val steps = s.repo.pair(PairingInput.Code("482-cactus-violon-sable")).toList()
        assertTrue("pair:482-cactus-violon-sable" in s.core.calls)
        assertEquals(PairingProgress.InProgress(emptySet(), PairingStep.CODE_READ), steps.first())
        assertEquals(PairingProgress.InProgress(setOf(PairingStep.CODE_READ, PairingStep.MACHINE_FOUND, PairingStep.SECURE_EXCHANGE), PairingStep.REGISTRATION), steps[steps.size - 2])
        assertEquals(PairingProgress.Succeeded(M, "poste"), steps.last())

        s.core.pairResult = """{"outcome":"attempt_failed","code":"482-cactus-violon-sable","remaining":2}"""
        assertEquals(PairingProgress.AttemptFailed("482-cactus-violon-sable", 2), s.repo.pair(PairingInput.QrPayload("teskatl1:abc")).toList().last())

        s.repo.cancelPairing()
        runCurrent()
        assertTrue("cancelPairing" in s.core.calls)
        s.repo.finishPairing(M, "Atelier")
        assertTrue("rename:Atelier" in s.core.calls)
    }

    @Test
    fun approvalsAndInterrupt() = runTest(dispatcher) {
        val s = setup()
        val pending = s.repo.pendingApprovals.first().single()
        assertEquals("ls", pending.summary)
        assertEquals("/home/dev/projet", pending.workingDirectory)
        val r = s.repo.replyApproval(M, "ap-1", ApprovalDecision.ACCEPT)
        assertEquals(ApprovalReplyResult.Applied(ApprovalState.ACCEPTED), r)
        assertTrue("reply:s1:ap-1:accept" in s.core.calls)

        s.core.replyJson = """{"outcome":"failed","failure":{"code":"machine_unreachable"}}"""
        assertEquals(ApprovalReplyResult.Failed(Failure.Known(FailureCode.MACHINE_UNREACHABLE)), s.repo.replyApproval(M, "ap-1", ApprovalDecision.REFUSE))
        assertTrue("reply:s1:ap-1:deny" in s.core.calls)

        assertEquals(InterruptResult.Refused(Failure.Known(FailureCode.TURN_ENDED)), s.repo.interrupt(ref, "t2"))
        s.core.listener.onInterrupting(M, "s1", "t3")
        assertEquals("t3", s.repo.interrupting(ref).first())
        s.core.listener.onInterrupting(M, "s1", "")
        assertNull(s.repo.interrupting(ref).first())
    }

    // Fichiers et révocation : pas encore pris en charge, échec typé.
    @Test
    fun unsupportedFeaturesFailWithTypedReason() = runTest(dispatcher) {
        val dir = kotlin.io.path.createTempDirectory("files").toFile()
        try {
            val s = setup(filesDir = dir)
            assertFalse(s.repo.features.files)
            assertFalse(s.repo.features.revocation)
            val copy = File(outgoingDir(dir), "box/a.txt").apply { parentFile!!.mkdirs(); writeText("a") }
            val t = s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 1, "text/plain"))
            assertEquals(TransferState.FAILED, t.state)
            assertEquals(Failure.Known(FailureCode.NOT_SUPPORTED), t.failure)
            assertFalse(copy.exists())
            assertEquals(listOf(t.id), s.repo.transfers(ref).first().map { it.id })
            s.repo.removeAttachment(t.id)
            assertTrue(s.repo.transfers(ref).first().isEmpty())
            assertNull(s.repo.localFile("x"))

            val rev = s.repo.requestRevocation(M)
            assertEquals(RevocationResult.NotConfirmed(Failure.Known(FailureCode.NOT_SUPPORTED, "révocation")), rev)
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun forgetMachineClearsLocalData() = runTest(dispatcher) {
        val s = setup()
        s.repo.saveDraft(ref, "brouillon")
        s.repo.saveDraft(SessionRef("autre", "s9"), "à garder")
        s.repo.setMachineNotifications(M, false)
        val r = s.repo.forgetMachine(M, requestRevocation = true)
        assertTrue(r is RevocationResult.NotConfirmed)
        assertTrue("forget:$M" in s.core.calls)
        assertEquals("", s.repo.draft(ref).first())
        assertEquals("à garder", s.repo.draft(SessionRef("autre", "s9")).first())
        assertTrue(s.store.state.value.mutedMachines.isEmpty())
        assertTrue(s.repo.machines.first().isEmpty())
    }

    @Test
    fun purgeKeepsQueueAndClearsDrafts() = runTest(dispatcher) {
        val s = setup()
        s.repo.saveDraft(ref, "brouillon")
        s.repo.purgeLocalData()
        assertTrue("purge" in s.core.calls)
        assertEquals("", s.repo.draft(ref).first())
        assertEquals(4096L, s.repo.storage.first().historyBytes)
    }

    @Test
    fun settingsPersistInStore() = runTest(dispatcher) {
        val s = setup()
        s.repo.updateSettings { it.copy(deviceName = "Lou", mutedSessions = setOf(ref)) }
        assertEquals("Lou", s.store.state.value.settings.deviceName)
        assertEquals(setOf(ref), s.repo.settings.first().mutedSessions)
    }

    // Le cœur ne s'ouvre pas : l'application démarre quand même, sans
    // machine, et chaque action rend un échec typé.
    @Test
    fun coreThatFailsToOpen() = runTest(dispatcher) {
        val s = setup(fail = true)
        advanceUntilIdle()
        assertTrue(s.repo.machines.first().isEmpty())
        assertEquals(InterruptResult.Refused(Failure.Known(FailureCode.CLOSED, "cœur indisponible")), s.repo.interrupt(ref, "t1"))
        assertTrue(s.repo.pair(PairingInput.Code("482-cactus-violon-sable")).toList().last() is PairingProgress.Failed)
    }

    // La décision de ce téléphone revient dans le journal avec l'identifiant
    // de sa réponse : elle se lit « ce téléphone ».
    @Test
    fun ownApprovalDecisionIsRecognized() = runTest(dispatcher) {
        val s = setup()
        val got = mutableListOf<SessionEvent>()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect { got += it } }
        runCurrent()
        s.repo.replyApproval(M, "ap-1", ApprovalDecision.ACCEPT)
        assertTrue(s.core.lastReplyId.isNotEmpty())
        s.core.listener.onEvent(M, "s1", record(1, "approval_resolved",
            "\"approval\":{\"id\":\"ap-1\",\"source\":\"policy\",\"resolution\":{\"outcome\":\"accepted\",\"decided_by\":{\"kind\":\"client\",\"client\":\"Pixel\",\"command_id\":\"${s.core.lastReplyId}\"}}}"))
        runCurrent()
        val resolved = got.single() as SessionEvent.ApprovalResolved
        assertEquals(org.teskatl.app.model.Decider.Device("Pixel", thisDevice = true), resolved.decider)
        job.cancel()
    }
}
