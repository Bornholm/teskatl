package org.teskatl.app.data

import androidx.datastore.core.DataStore
import java.io.File
import java.time.Instant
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
import kotlinx.coroutines.test.advanceTimeBy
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
import org.teskatl.app.model.CoreHealth
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.FollowStatus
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

private fun command(id: String, state: String = "queued", deleted: Boolean = false, order: Long = 1, attachments: String = "[]") =
    """{"id":"$id","machine_id":"$M","session_id":"s1","text":"bonjour","delivery":"standard","state":"$state","created_at":"2026-12-21T09:30:00Z","order":$order,"attachments":$attachments${if (deleted) ",\"deleted\":true" else ""}}"""

private fun opt(name: String, v: Any?) = if (v == null) "" else if (v is String) ",\"$name\":\"$v\"" else ",\"$name\":$v"

fun transferJson(
    id: String, direction: String = "to_agent", state: String = "queued", size: Long = 10, transferred: Long = 0,
    source: String? = null, local: String? = null, fileId: String? = null, failure: String? = null, deleted: Boolean = false,
    name: String = "a.txt",
) = """{"id":"$id","machine_id":"$M","session_id":"s1","direction":"$direction","name":"$name","size":$size,"state":"$state","transferred":$transferred""" +
    opt("source_path", source) + opt("local_path", local) + opt("file_id", fileId) +
    (if (failure != null) ",\"failure\":{\"code\":\"$failure\"}" else "") + (if (deleted) ",\"deleted\":true" else "") +
    ",\"created_at\":\"2026-12-21T09:30:00Z\"}"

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
    val transfers = LinkedHashMap<String, String>()
    var sendFileError: CoreException? = null
    var historyError: CoreException? = null
    var sessionsFailures = 0
    var followError: CoreException? = null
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
    var revocationError: CoreException? = null
    var openFailures = 0
    override fun requestRevocation(machineId: String) {
        revocationError?.let { throw it }
        calls += "revoke:$machineId"
    }
    override fun setDeviceName(name: String) { calls += "device:$name" }
    override fun pair(input: String): String {
        calls += "pair:$input"
        duringPair?.invoke()
        pairSteps.forEach { listener.onPairingStep(it) }
        return pairResult
    }
    var duringPair: (() -> Unit)? = null
    override fun cancelPairing() { calls += "cancelPairing" }
    override fun sessions(machineId: String): String {
        calls += "sessions:$machineId"
        if (sessionsFailures > 0) {
            sessionsFailures--
            throw CoreException("internal", "lecture impossible")
        }
        return sessionsJson
    }
    override fun resolveRelay(address: String): String {
        calls += "resolve:$address"
        return relayJson
    }
    var relayJson = "{}"
    var setRelaysError: CoreException? = null
    override fun setRelays(relaysJson: String, rendezvousJson: String) {
        setRelaysError?.let { throw it }
        if ("mauvaise" in relaysJson + rendezvousJson) throw CoreException("bad_request", "adresse")
        calls += "setRelays:$relaysJson:$rendezvousJson"
    }
    override fun relays() = "[$relayJson]"
    override fun refreshSessions(machineId: String) { calls += "refresh:$machineId" }
    override fun pendingApprovals() = pendingJson
    override fun follow(machineId: String, sessionId: String) {
        calls += "follow:$sessionId"
        followError?.let { throw it }
        onFollow()
    }
    override fun unfollow(machineId: String, sessionId: String) { calls += "unfollow:$sessionId" }
    override fun history(machineId: String, sessionId: String, afterSeq: Long, limit: Long): String {
        calls += "history:$afterSeq"
        historyError?.let { historyError = null; throw it }
        val after = history.filter { seqOf(it) > afterSeq }
        val page = after.take(pageSize)
        return """{"events":[${page.joinToString(",")}],"more":${after.size > page.size}}"""
    }
    override fun historyBefore(machineId: String, sessionId: String, beforeSeq: Long, limit: Long): String {
        calls += "before:$beforeSeq"
        val older = history.filter { beforeSeq == 0L || seqOf(it) < beforeSeq }
        val page = older.takeLast(minOf(limit.toInt(), pageSize))
        return """{"events":[${page.joinToString(",")}],"more":${older.size > page.size}}"""
    }
    override fun historyContext(machineId: String, sessionId: String, beforeSeq: Long): String {
        calls += "context:$beforeSeq"
        return """{"events":[],"more":false}"""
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
    var change: () -> String = { """{"outcome":"applied"}""" }
    override fun models(machineId: String, sessionId: String, query: String, offset: Long, limit: Long): String {
        calls += "models:$query:$offset:$limit"
        return """{"models":[{"id":"acme/large","name":"Large","provider":"acme"}],"total":551,"offset":$offset}"""
    }
    override fun setModel(machineId: String, sessionId: String, modelId: String, commandId: String): String { calls += "model:$modelId"; return change() }
    override fun setTitle(machineId: String, sessionId: String, title: String, commandId: String): String { calls += "title:$title"; return change() }
    override fun setReasoning(machineId: String, sessionId: String, level: String, commandId: String): String { calls += "level:$level"; return change() }
    var answer: () -> String = { """{"outcome":"applied"}""" }
    override fun answerQuestions(machineId: String, sessionId: String, questionnaireId: String, answerJson: String, commandId: String): String {
        calls += "answer:$sessionId:$questionnaireId:$answerJson"
        lastReplyId = commandId
        return answer()
    }
    override fun interrupt(machineId: String, sessionId: String, turnId: String, commandId: String): String {
        calls += "interrupt:$turnId"
        return """{"outcome":"refused","failure":{"code":"turn_ended"}}"""
    }
    override fun interrupting(machineId: String, sessionId: String) = ""
    override fun storageUsage() = """{"history_bytes":10,"database_bytes":4096,"files_bytes":0}"""
    override fun purgeHistory() { calls += "purge" }
    override fun sendFile(machineId: String, sessionId: String, path: String, name: String, mimeType: String): String {
        sendFileError?.let { throw it }
        calls += "sendFile:$name"
        val id = "t-${transfers.size + 1}"
        return transferJson(id, source = path, name = name).also { transfers[id] = it }
    }
    override fun sendInstructionWithFiles(
        machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String, transferIdsJson: String,
    ): String {
        calls += "sendFiles:$commandId:$transferIdsJson"
        return command(commandId, attachments = transferIdsJson)
    }
    override fun downloadFile(machineId: String, transferId: String, dest: String): String {
        calls += "download:$transferId:$dest"
        return transferJson(transferId, "to_client", "queued")
    }
    override fun cancelTransfer(transferId: String) { calls += "cancel:$transferId" }
    override fun resumeTransfer(transferId: String): String { calls += "resume:$transferId"; return transfers[transferId] ?: transferJson(transferId) }
    override fun removeTransfer(transferId: String, deleteLocalFile: Boolean) { calls += "remove:$transferId:$deleteLocalFile" }
    override fun transfers(machineId: String, sessionId: String) = "[" + transfers.values.joinToString(",") + "]"
    override fun transfer(transferId: String) = transfers[transferId] ?: throw CoreException("unknown_transfer", transferId)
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

    private fun TestScope.setup(core: FakeCore = FakeCore(), filesDir: File? = null, fail: Boolean = false, data: AppData = AppData(), failOpens: Int = 0): Setup {
        core.openFailures = if (fail) Int.MAX_VALUE else failOpens
        val store = MemoryStore(data)
        val network = MutableStateFlow(NetworkState.ONLINE)
        val foreground = MutableStateFlow(true)
        val repo = GoTeskatlRepository(
            backgroundScope, AppStore(store), "0.1.0", "Pixel 8", network, foreground,
            filesDir = filesDir, io = dispatcher,
        ) { name, reach, l ->
            if (core.openFailures > 0) {
                core.openFailures--
                core.calls += "open-failed"
                throw CoreException("storage", "historique illisible")
            }
            if ("mauvaise" in reach.toString()) throw CoreException("bad_request", "adresse")
            core.calls += "open:$name"
            if (reach.rendezvous.isNotEmpty()) core.calls += "rendezvous:" + reach.rendezvous.joinToString(",")
            if (reach.relays.isNotEmpty()) core.calls += "relays:" + reach.relays.joinToString(",")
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

    // La fin de l'historique d'abord, puis le direct après le dernier numéro
    // lu : ce qui arrive entre les deux n'est ni perdu ni répété.
    @Test
    fun lastPageThenLiveWithoutLossOrDuplicate() = runTest(dispatcher) {
        val core = FakeCore()
        (1L..9L).forEach { core.history += record(it) }
        val s = setup(core)
        val page = s.repo.eventsBefore(ref, 0, 2)!!
        assertEquals(listOf(8L, 9L), page.events.map { it.seq })
        assertTrue(page.more)
        // Gardé pendant la lecture de la page, puis entre lecture et suivi.
        core.history += record(10)
        core.onFollow = { core.history += record(11) }
        val got = mutableListOf<Long>()
        val job = backgroundScope.launch { s.repo.events(ref, 9).collect { got += it.seq } }
        runCurrent()
        core.listener.onEvent(M, "s1", record(11))
        core.listener.onEvent(M, "s1", record(12))
        runCurrent()
        assertEquals(listOf(10L, 11L, 12L), got)
        assertEquals(listOf(6L, 7L), s.repo.eventsBefore(ref, 8, 2)!!.events.map { it.seq })
        assertEquals(emptyList<SessionEvent>(), s.repo.openBefore(ref, 8))
        job.cancel()
    }

    // Un changement part une fois ; appliqué, le modèle entre dans les récents.
    @Test
    fun modelChangeIsSentOnceAndRemembered() = runTest(dispatcher) {
        val s = setup()
        s.repo.sessions(M).first()
        runCurrent()
        val page = s.repo.models(ref, "acme large", 100).getOrThrow()
        assertEquals(551, page.total)
        assertTrue("models:acme large:100:0" in s.core.calls)
        val agent = s.repo.session(ref).first()!!.agent.name
        val large = page.models.single()
        s.core.change = { """{"outcome":"refused","failure":{"code":"unknown_model"}}""" }
        assertTrue(s.repo.setModel(ref, large) is org.teskatl.app.model.ChangeResult.Refused)
        assertTrue(s.repo.recentModels(M, agent).first().isEmpty())
        s.core.change = { """{"outcome":"applied"}""" }
        (1..6).forEach { s.repo.setModel(ref, large.copy(id = "acme/$it")) }
        s.repo.setModel(ref, large.copy(id = "acme/4"))
        assertEquals(listOf("acme/4", "acme/6", "acme/5", "acme/3", "acme/2"), s.repo.recentModels(M, agent).first().map { it.id })
        assertTrue(s.repo.recentModels(M, "autre").first().isEmpty())
        assertEquals(org.teskatl.app.model.ChangeResult.Applied, s.repo.setReasoning(ref, "high"))
        assertEquals(org.teskatl.app.model.ChangeResult.Applied, s.repo.renameSession(ref, "Menu"))
        assertTrue("title:Menu" in s.core.calls)
        assertEquals(8, s.core.calls.count { it.startsWith("model:") })
        s.repo.forgetMachine(M, requestRevocation = false)
        assertTrue(s.repo.recentModels(M, agent).first().isEmpty())
    }

    // Une réponse part une fois ; ni une coupure ni un refus ne la renvoient.
    @Test
    fun questionAnswersAreSentOnceAndTheirOutcomeIsTyped() = runTest(dispatcher) {
        val s = setup()
        val answers = listOf(
            org.teskatl.app.model.QuestionAnswer(0, listOf(1)),
            org.teskatl.app.model.QuestionAnswer(1, listOf(0, 2), "et la CI", "sans urgence"),
        )
        val applied = org.teskatl.app.model.QuestionReplyResult.Applied
        assertEquals(applied, s.repo.answerQuestions(ref, "q-1", answers, "merci"))
        val sent = s.core.calls.single { it.startsWith("answer:") }
        // Même objet que l'exemple du schéma.
        val golden = javaClass.classLoader!!.getResource("facade/question_answer.json")!!.readText()
        val body = org.teskatl.app.data.core.WireQuestionAnswer.serializer()
        val json = org.teskatl.app.data.core.WireJson
        assertEquals(json.decodeFromString(body, golden), json.decodeFromString(body, sent.removePrefix("answer:s1:q-1:")))
        s.repo.answerQuestions(ref, "q-1", null, null)
        assertTrue(s.core.calls.last { it.startsWith("answer:") }.contains("\"decline\":true"))
        s.core.answer = { """{"outcome":"rejected","failure":{"code":"question_closed"}}""" }
        assertEquals(org.teskatl.app.model.QuestionReplyResult.Rejected, s.repo.answerQuestions(ref, "q-1", answers, null))
        s.core.answer = { """{"outcome":"failed","failure":{"code":"result_unknown"}}""" }
        assertTrue((s.repo.answerQuestions(ref, "q-1", answers, null) as org.teskatl.app.model.QuestionReplyResult.Failed).unknown)
        s.core.answer = { throw CoreException("machine_unreachable", null) }
        assertFalse((s.repo.answerQuestions(ref, "q-1", answers, null) as org.teskatl.app.model.QuestionReplyResult.Failed).unknown)
        assertEquals(5, s.core.calls.count { it.startsWith("answer:") })
    }

    @Test
    fun questionDraftIsKeptThenForgottenWithItsMachine() = runTest(dispatcher) {
        val s = setup()
        val draft = QuestionDraft(mapOf(0 to AnswerDraft(setOf(1), note = "n")), "ensemble")
        s.repo.saveQuestionDraft(ref, "q-1", draft)
        assertEquals(draft, s.repo.questionDraft(ref, "q-1").first())
        assertTrue(s.repo.questionDraft(ref, "q-2").first().isEmpty)
        s.repo.forgetMachine(M, requestRevocation = false)
        assertTrue(s.repo.questionDraft(ref, "q-1").first().isEmpty)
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

    // Révocation demandée par le téléphone : pas encore prise en charge,
    // échec typé.
    @Test
    fun revocationUnreachableKeepsTheMachine() = runTest(dispatcher) {
        val s = setup()
        assertTrue(s.repo.features.files)
        assertTrue(s.repo.features.revocation)
        s.core.revocationError = CoreException("machine_unreachable", "hors ligne")
        val rev = s.repo.requestRevocation(M)
        assertEquals(RevocationResult.NotConfirmed(Failure.Known(FailureCode.MACHINE_UNREACHABLE, "hors ligne")), rev)
        assertEquals(1, s.repo.machines.first().size)
    }

    // Révocation confirmée : le cœur a déjà oublié la machine, le dépôt
    // retire ce qu'il en garde sans lui redemander l'oubli.
    @Test
    fun confirmedRevocationForgetsTheMachine() = runTest(dispatcher) {
        val s = setup()
        s.repo.saveDraft(ref, "brouillon")
        s.repo.setMachineNotifications(M, false)
        assertEquals(RevocationResult.Confirmed, s.repo.forgetMachine(M, requestRevocation = true))
        assertTrue("revoke:$M" in s.core.calls)
        assertFalse("forget:$M" in s.core.calls)
        assertEquals("", s.repo.draft(ref).first())
        assertTrue(s.store.state.value.mutedMachines.isEmpty())
        assertTrue(s.repo.machines.first().isEmpty())
    }

    @Test
    fun forgetMachineClearsLocalData() = runTest(dispatcher) {
        val s = setup()
        s.repo.saveDraft(ref, "brouillon")
        s.repo.saveDraft(SessionRef("autre", "s9"), "à garder")
        s.repo.setMachineNotifications(M, false)
        s.core.revocationError = CoreException("result_unknown", "réponse perdue")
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
        runCurrent()
        assertTrue(s.repo.machines.first().isEmpty())
        assertTrue(s.repo.coreHealth.value is CoreHealth.Unavailable)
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

    // Après un redémarrage de l'application, une décision de ce téléphone
    // relue dans le journal reste « ce téléphone ».
    @Test
    fun ownDecisionSurvivesRestart() = runTest(dispatcher) {
        val first = setup()
        first.repo.replyApproval(M, "ap-1", ApprovalDecision.ACCEPT)
        runCurrent()
        val id = first.core.lastReplyId
        assertEquals(listOf(id), first.store.state.value.ownDecisions)

        val s = setup(data = first.store.state.value)
        val got = mutableListOf<SessionEvent>()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect { got += it } }
        runCurrent()
        s.core.listener.onEvent(M, "s1", record(1, "approval_resolved",
            "\"approval\":{\"id\":\"ap-1\",\"source\":\"policy\",\"resolution\":{\"outcome\":\"accepted\",\"decided_by\":{\"kind\":\"client\",\"client\":\"Pixel\",\"command_id\":\"$id\"}}}"))
        runCurrent()
        val resolved = got.single() as SessionEvent.ApprovalResolved
        assertEquals(org.teskatl.app.model.Decider.Device("Pixel", thisDevice = true), resolved.decider)
        job.cancel()
    }

    // Seules les 200 dernières décisions restent reconnues, en mémoire
    // comme sur disque.
    @Test
    fun ownDecisionsAreBounded() = runTest(dispatcher) {
        val s = setup()
        s.repo.replyApproval(M, "ap-1", ApprovalDecision.ACCEPT)
        val oldest = s.core.lastReplyId
        repeat(200) { s.repo.replyApproval(M, "ap-1", ApprovalDecision.ACCEPT) }
        runCurrent()
        assertFalse(oldest in s.store.state.value.ownDecisions)
        val got = mutableListOf<SessionEvent>()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect { got += it } }
        runCurrent()
        s.core.listener.onEvent(M, "s1", record(1, "approval_resolved",
            "\"approval\":{\"id\":\"ap-1\",\"source\":\"policy\",\"resolution\":{\"outcome\":\"accepted\",\"decided_by\":{\"kind\":\"client\",\"client\":\"Pixel\",\"command_id\":\"$oldest\"}}}"))
        runCurrent()
        assertEquals(org.teskatl.app.model.Decider.Device("Pixel", thisDevice = false), (got.single() as SessionEvent.ApprovalResolved).decider)
        job.cancel()
    }

    private fun tempDir() = kotlin.io.path.createTempDirectory("files").toFile()

    private fun copyIn(dir: File, name: String = "a.txt") =
        File(outgoingDir(dir), "box-$name/$name").apply { parentFile!!.mkdirs(); writeText("contenu") }

    // Une pièce jointe part par sendFile ; sa copie privée reste tant que
    // la machine ne l'a pas vérifiée, puis disparaît.
    @Test
    fun attachmentUploadKeepsCopyUntilVerified() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir)
            val copy = copyIn(dir)
            val t = s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 7, "text/plain"))
            assertEquals("t-1", t.id)
            assertEquals(TransferState.IN_PROGRESS, t.state)
            assertTrue("sendFile:a.txt" in s.core.calls)
            s.core.listener.onTransfer(transferJson("t-1", state = "in_progress", transferred = 5, source = copy.path))
            assertEquals(0.5f, s.repo.transfers(ref).first().single().progress)
            s.core.listener.onTransfer(transferJson("t-1", state = "suspended", transferred = 5, source = copy.path))
            assertEquals(TransferState.SUSPENDED, s.repo.transfers(ref).first().single().state)
            assertTrue(copy.exists())
            s.core.listener.onTransfer(transferJson("t-1", state = "failed", transferred = 5, source = copy.path, failure = "machine_unreachable"))
            val failed = s.repo.transfers(ref).first().single()
            assertEquals(TransferState.FAILED, failed.state)
            assertTrue(failed.resumable)
            // Un envoi en échec garde sa copie, pour être relancé.
            assertTrue(copy.exists())
            s.repo.resumeTransfer("t-1")
            assertTrue("resume:t-1" in s.core.calls)
            s.core.listener.onTransfer(transferJson("t-1", state = "verified", transferred = 10, source = copy.path))
            assertEquals(TransferState.VERIFIED, s.repo.transfers(ref).first().single().state)
            assertFalse(copy.exists())
            assertFalse(copy.parentFile!!.exists())
        } finally {
            dir.deleteRecursively()
        }
    }

    // Retirée de la saisie, ou abandonnée avec l'écran, une pièce jointe
    // est retirée du cœur avec sa copie.
    @Test
    fun removedAndReleasedAttachmentsDropTheirCopies() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir)
            val a = copyIn(dir, "a.txt")
            val b = copyIn(dir, "b.txt")
            val ta = s.repo.attach(ref, AttachmentSource(a.path, "a.txt", 7, null))
            val tb = s.repo.attach(ref, AttachmentSource(b.path, "b.txt", 7, null))
            s.repo.removeAttachment(ta.id)
            assertTrue("remove:${ta.id}:false" in s.core.calls)
            assertFalse(a.exists())
            s.repo.releaseAttachments(listOf(tb.id))
            runCurrent()
            assertTrue("remove:${tb.id}:false" in s.core.calls)
            assertFalse(b.exists())
            assertTrue(s.repo.transfers(ref).first().isEmpty())
            // Un résultat tardif ne fait pas renaître un transfert retiré.
            s.core.listener.onTransfer(transferJson(ta.id, deleted = true))
            assertTrue(s.repo.transfers(ref).first().isEmpty())
        } finally {
            dir.deleteRecursively()
        }
    }

    // Refusée avant le cœur (fichier illisible) : échec typé, copie supprimée.
    @Test
    fun attachmentRefusedByTheCore() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val core = FakeCore().apply { sendFileError = CoreException("source_unavailable", "illisible") }
            val s = setup(core, filesDir = dir)
            val copy = copyIn(dir)
            val t = s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 7, null))
            assertEquals(TransferState.FAILED, t.state)
            assertEquals("source_unavailable", t.failure!!.code)
            assertFalse(copy.exists())
            assertEquals(listOf(t.id), s.repo.transfers(ref).first().map { it.id })
            s.repo.removeAttachment(t.id)
            assertTrue(s.repo.transfers(ref).first().isEmpty())
        } finally {
            dir.deleteRecursively()
        }
    }

    // Une instruction avec pièces jointes passe par sendInstructionWithFiles ;
    // supprimée, elle retire ses pièces jointes.
    @Test
    fun instructionWithAttachments() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir)
            val copy = copyIn(dir)
            val t = s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 7, null))
            val c = s.repo.sendInstruction(ref, "cmd-f", "", DeliveryMode.STANDARD, null, listOf(t.id, "inconnu"))
            assertTrue("sendFiles:cmd-f:[\"t-1\"]" in s.core.calls)
            assertEquals(listOf("a.txt"), c.attachments.map { it.name })
            assertEquals(listOf("a.txt"), s.repo.commands(ref).first().single().attachments.map { it.name })
            s.core.listener.onCommand(command("cmd-f", "unknown", attachments = "[\"t-1\"]"))
            assertEquals(CommandState.UNKNOWN, s.repo.commands(ref).first().single().state)
            s.repo.deleteCommand("cmd-f")
            assertTrue("delete:cmd-f" in s.core.calls)
            assertTrue("remove:t-1:false" in s.core.calls)
            assertFalse(copy.exists())
        } finally {
            dir.deleteRecursively()
        }
    }

    // Fichier offert : récupéré seul sous le seuil, sinon il attend ;
    // vérifié, il s'ouvre depuis le répertoire de sa machine, et nulle part
    // ailleurs.
    @Test
    fun offeredFilesAreDownloadedAndOpenedSafely() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir, data = AppData(settings = StoredSettings(autoDownloadLimit = 100)))
            val received = File(File(dir, "received"), M)
            s.core.listener.onTransfer(transferJson("t-small", "to_client", "offered", size = 50, fileId = "f-1"))
            runCurrent()
            assertTrue("download:t-small:${received.path}" in s.core.calls)
            assertTrue(received.isDirectory)

            s.core.listener.onTransfer(transferJson("t-big", "to_client", "offered", size = 500, fileId = "f-2"))
            runCurrent()
            assertFalse(s.core.calls.any { it.startsWith("download:t-big") })
            val big = s.repo.transfers(ref).first().first { it.id == "t-big" }
            assertTrue(big.awaitingUser)
            assertEquals("f-2", big.fileId)
            s.repo.download("t-big")
            assertTrue(s.core.calls.any { it.startsWith("download:t-big") })

            val file = File(received, "rapport.md").apply { writeText("# rapport") }
            s.core.listener.onTransfer(transferJson("t-small", "to_client", "verified", size = 50, local = file.path, fileId = "f-1"))
            assertEquals(file.canonicalFile, s.repo.localFile("t-small"))
            val outside = File(dir, "ailleurs.md").apply { writeText("x") }
            s.core.listener.onTransfer(transferJson("t-big", "to_client", "verified", size = 500, local = outside.path, fileId = "f-2"))
            assertNull(s.repo.localFile("t-big"))

            // Annulée, une récupération redevient proposée ; relancée, elle reprend.
            s.core.listener.onTransfer(transferJson("t-big", "to_client", "cancelled", size = 500, fileId = "f-2"))
            assertEquals(TransferState.PROPOSED, s.repo.transfers(ref).first().first { it.id == "t-big" }.state)
            s.repo.download("t-big")
            assertTrue("resume:t-big" in s.core.calls)

            val downloads = { s.core.calls.count { it.startsWith("download:t-small:") } }
            val before = downloads()
            s.repo.deleteReceivedFile("t-small")
            assertTrue("remove:t-small:true" in s.core.calls)
            // Le cœur garde l'enregistrement en `deleted_locally` : le fichier
            // est marqué supprimé, se récupère de nouveau et ne part pas seul.
            s.core.listener.onTransfer(transferJson("t-small", "to_client", "deleted_locally", size = 10, fileId = "f-1"))
            runCurrent()
            val gone = s.repo.transfers(ref).first().single { it.id == "t-small" }
            assertTrue(gone.removed)
            assertEquals(TransferState.PROPOSED, gone.state)
            assertFalse(gone.awaitingUser)
            assertEquals(before, downloads())
            s.repo.download("t-small")
            assertEquals(before + 1, downloads())
            val back = s.repo.transfers(ref).first().single { it.id == "t-small" }
            assertFalse(back.removed)
            assertEquals(TransferState.IN_PROGRESS, back.state)
        } finally {
            dir.deleteRecursively()
        }
    }

    // La purge retire envois et fichiers reçus, avec copies et répertoires ;
    // un fichier seulement proposé reste proposé.
    @Test
    fun purgeRemovesTransfersAndCopies() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir)
            val copy = copyIn(dir)
            s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 7, null))
            s.core.listener.onTransfer(transferJson("t-r", "to_client", "verified", local = File(dir, "received/$M/r.md").path))
            s.core.listener.onTransfer(transferJson("t-o", "to_client", "offered", size = Long.MAX_VALUE))
            s.repo.purgeLocalData()
            assertTrue("cancel:t-1" in s.core.calls)
            assertTrue("remove:t-1:false" in s.core.calls)
            assertTrue("remove:t-r:true" in s.core.calls)
            assertTrue("remove:t-r:false" in s.core.calls)
            assertFalse(s.core.calls.any { it.startsWith("remove:t-o") })
            assertFalse(outgoingDir(dir).exists())
            assertEquals(listOf("t-o"), s.repo.transfers(ref).first().map { it.id })
        } finally {
            dir.deleteRecursively()
        }
    }

    // L'oubli d'une machine supprime les copies de ses pièces jointes.
    @Test
    fun forgetMachineDropsAttachmentCopies() = runTest(dispatcher) {
        val dir = tempDir()
        try {
            val s = setup(filesDir = dir)
            val copy = copyIn(dir)
            s.repo.attach(ref, AttachmentSource(copy.path, "a.txt", 7, null))
            File(dir, "received/$M").mkdirs()
            s.repo.forgetMachine(M, requestRevocation = false)
            assertFalse(copy.exists())
            assertFalse(File(dir, "received/$M").exists())
            assertTrue(s.repo.transfers(ref).first().isEmpty())
        } finally {
            dir.deleteRecursively()
        }
    }

    // Historique inutilisable : le cœur est fermé puis rouvert, une fois.
    @Test
    fun storageErrorReopensTheCore() = runTest(dispatcher) {
        val core = FakeCore().apply { historyError = CoreException("storage", "compaction ratée") }
        val s = setup(core)
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect {} }
        runCurrent()
        assertEquals(2, core.calls.count { it == "open:Pixel 8" })
        assertEquals(1, core.calls.count { it == "close" })
        // Le suivi ouvert reprend sur le cœur rouvert.
        assertTrue(core.calls.lastIndexOf("follow:s1") > core.calls.lastIndexOf("open:Pixel 8"))
        assertEquals("Bureau", s.repo.machines.first().single().localName)
        job.cancel()
    }

    // Une ouverture ratée est retentée à délai croissant, et l'utilisateur
    // peut devancer la reprise ; le cœur rouvert sert de nouveau.
    @Test
    fun failedOpenIsRetried() = runTest(dispatcher) {
        val s = setup(failOpens = 2)
        assertEquals(1, (s.repo.coreHealth.value as CoreHealth.Unavailable).attempts)
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(2, (s.repo.coreHealth.value as CoreHealth.Unavailable).attempts)
        // Prochaine reprise dans 4 s : l'utilisateur la devance.
        s.repo.retryCore()
        runCurrent()
        assertEquals(CoreHealth.Ready, s.repo.coreHealth.value)
        assertEquals("Bureau", s.repo.machines.first().single().localName)
        assertEquals(2, s.core.calls.count { it == "open-failed" })
        // La reprise programmée a été annulée : pas de troisième ouverture.
        advanceTimeBy(10_000)
        runCurrent()
        assertEquals(1, s.core.calls.count { it == "open:Pixel 8" })
    }

    // Une réouverture après une erreur de stockage qui échoue ne consomme
    // pas la limite d'une par minute : une fois le cœur rouvert par la
    // reprise, une nouvelle erreur le rouvre encore.
    @Test
    fun failedStorageReopenDoesNotUseTheLimit() = runTest(dispatcher) {
        val core = FakeCore()
        val s = setup(core)
        core.historyError = CoreException("storage", "compaction ratée")
        core.openFailures = 1
        val j1 = backgroundScope.launch { s.repo.events(ref, 0).collect {} }
        runCurrent()
        assertTrue(s.repo.coreHealth.value is CoreHealth.Unavailable)
        advanceTimeBy(2_001)
        runCurrent()
        assertEquals(CoreHealth.Ready, s.repo.coreHealth.value)
        val before = core.calls.count { it == "open:Pixel 8" }
        core.historyError = CoreException("storage", "compaction ratée")
        val j2 = backgroundScope.launch { s.repo.events(SessionRef(M, "s2"), 0).collect {} }
        runCurrent()
        assertTrue(core.calls.count { it == "open:Pixel 8" } > before)
        j1.cancel()
        j2.cancel()
    }

    // Les relais changent à chaud, sans rouvrir le cœur ni couper le lien.
    @Test
    fun relaysChangeWithoutReopening() = runTest(dispatcher) {
        val s = setup()
        s.repo.updateSettings { it.copy(relays = listOf(" https://relay.example.org "), rendezvous = listOf("https://relay.example.org", "/ip4/10.0.2.2/tcp/4801/p2p/12D3KooWrdv")) }
        runCurrent()
        assertFalse("close" in s.core.calls)
        assertTrue(s.core.calls.toString(), "setRelays:[\"https://relay.example.org\"]:[\"https://relay.example.org\",\"/ip4/10.0.2.2/tcp/4801/p2p/12D3KooWrdv\"]" in s.core.calls)
    }

    // Une adresse gardée que le cœur refuse n'empêche pas l'ouverture : les
    // autres servent. [resolveRelay] la trouverait bonne : seul le refus de
    // la liste compte.
    @Test
    fun refusedStoredRelayDoesNotLockTheApp() = runTest(dispatcher) {
        val good = "/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWrel"
        val bad = "/mauvaise/p2p/12D3KooWrdv"
        val s = setup(data = AppData(settings = StoredSettings(rendezvous = listOf(bad, good), relays = listOf(good))))
        assertEquals(CoreHealth.Ready, s.repo.coreHealth.value)
        assertEquals("setRelays:[\"$good\"]:[\"$good\"]", s.core.calls.last { it.startsWith("setRelays") })
        assertEquals(setOf(bad), s.repo.unusedRelays.value)
        assertEquals(listOf(bad, good), s.repo.settings.first().rendezvous)
        assertFalse("close" in s.core.calls)
        assertTrue("pas de réseau à l'ouverture", s.core.calls.none { it.startsWith("resolve") })

        // Retirée des réglages, elle n'est plus signalée.
        s.repo.updateSettings { it.copy(rendezvous = listOf(good)) }
        runCurrent()
        assertTrue(s.repo.unusedRelays.value.isEmpty())
    }

    // Même si le cœur refuse tout changement de relais, il reste ouvert.
    @Test
    fun coreStaysOpenWhateverHappensToRelays() = runTest(dispatcher) {
        val all = listOf("/mauvaise/p2p/12D3KooWrdv", "https://relay.example.org")
        for (code in listOf("bad_request", "internal")) {
            val core = FakeCore()
            core.setRelaysError = CoreException(code, "panne")
            val s = setup(core, data = AppData(settings = StoredSettings(rendezvous = all, relays = all)))
            assertEquals(CoreHealth.Ready, s.repo.coreHealth.value)
            assertFalse("close" in s.core.calls)
            assertEquals(1, s.core.calls.count { it.startsWith("open:") })
            assertEquals(all.toSet(), s.repo.unusedRelays.value)
            // La cause disparue, le changement suivant remet tout en ordre.
            core.setRelaysError = null
            s.repo.updateSettings { it.copy(relays = all.drop(1)) }
            runCurrent()
            assertEquals(setOf(all[0]), s.repo.unusedRelays.value)
        }
    }

    // Les réglages changent ensuite : l'adresse refusée, toujours là,
    // n'arrête pas les autres.
    @Test
    fun refusedStoredRelayDoesNotStopLaterChanges() = runTest(dispatcher) {
        val good = "/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWrel"
        val site = "https://relay.example.org"
        val s = setup(data = AppData(settings = StoredSettings(rendezvous = listOf("/mauvaise/p2p/12D3KooWrdv"), relays = listOf(good))))
        s.repo.updateSettings { it.copy(relays = it.relays + site, rendezvous = it.rendezvous + site) }
        runCurrent()
        assertEquals("setRelays:[\"$good\",\"$site\"]:[\"$site\"]", s.core.calls.last { it.startsWith("setRelays") })
        s.repo.updateSettings { it.copy(relays = emptyList(), rendezvous = it.rendezvous - site) }
        runCurrent()
        assertEquals("setRelays:[]:[]", s.core.calls.last { it.startsWith("setRelays") })
        assertEquals(listOf("/mauvaise/p2p/12D3KooWrdv"), s.repo.settings.first().rendezvous)
        assertFalse("close" in s.core.calls)

        // Le refus connu ne se cherche plus : la liste entière, puis sans lui.
        val before = s.core.calls.count { it.startsWith("setRelays") }
        s.repo.updateSettings { it.copy(relays = listOf(good, site)) }
        runCurrent()
        assertEquals(before + 1, s.core.calls.count { it.startsWith("setRelays") })
    }

    // Cœur indisponible : l'adresse n'est pas vérifiée, et rien n'est affirmé
    // sur elle.
    @Test
    fun relayIsUncheckedWithoutTheCore() = runTest(dispatcher) {
        val s = setup(fail = true)
        val r = s.repo.resolveRelay("relay.example.org")
        assertFalse(r.checked)
        assertTrue(r.site)
        assertFalse(r.malformed)
        assertFalse(s.repo.resolveRelay("/ip4/203.0.113.5/tcp/4001/p2p/12D3KooWrel").site)
    }

    @Test
    fun relayAddressSaysWhatItGives() = runTest(dispatcher) {
        fun golden(name: String) = javaClass.classLoader!!.getResource("facade/$name")!!.readText()
        val s = setup()
        s.core.relayJson = golden("relay_resolved.json")
        val r = s.repo.resolveRelay("relay.example.org")
        assertTrue("resolve:relay.example.org" in s.core.calls)
        assertEquals("https://relay.example.org", r.address)
        assertTrue(r.site)
        assertEquals(2 to 1, r.relays.size to r.rendezvous.size)
        assertEquals(Instant.parse("2026-12-21T09:30:00Z"), r.fetchedAt)
        assertEquals(null, r.failure)
        assertEquals(listOf(r), s.repo.relays())
        s.core.relayJson = golden("relay_failed.json")
        val failed = s.repo.resolveRelay("https://relay.example.org")
        assertEquals(org.teskatl.app.model.FailureCode.RELAY_CERTIFICATE, (failed.failure as org.teskatl.app.model.Failure.Known).kind)
        assertEquals(null, failed.fetchedAt)
        assertFalse(failed.malformed)
    }

    // Le nom du téléphone change à chaud, sans rouvrir le cœur.
    @Test
    fun deviceNameChangesWithoutReopening() = runTest(dispatcher) {
        val s = setup()
        s.repo.updateSettings { it.copy(deviceName = "Téléphone de poche") }
        runCurrent()
        assertTrue("device:Téléphone de poche" in s.core.calls)
        assertFalse("close" in s.core.calls)
    }

    // Une demande datée par la machine garde sa date.
    @Test
    fun pendingApprovalUsesTheMachineDate() = runTest(dispatcher) {
        val core = FakeCore()
        core.pendingJson = core.pendingJson.replace("\"cwd\"", "\"created_at\":\"2026-12-21T09:30:00Z\",\"cwd\"")
        val s = setup(core)
        assertEquals(Instant.parse("2026-12-21T09:30:00Z"), s.repo.pendingApprovals.first().single().requestedAt)
    }

    // Suivi arrêté par la machine : l'état le dit, et le suivi reprend seul
    // quand la machine est connectée, après un délai.
    @Test
    fun followEndedIsShownAndRetried() = runTest(dispatcher) {
        val s = setup()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect {} }
        runCurrent()
        s.core.listener.onFollowEnded(M, "s1", """{"code":"session_unavailable","message":"coupure"}""")
        val stopped = s.repo.followStatus(ref).first() as FollowStatus.Stopped
        assertEquals("session_unavailable", stopped.reason.code)
        assertTrue(stopped.retrying)
        advanceTimeBy(2_100)
        runCurrent()
        assertEquals(2, s.core.calls.count { it == "follow:s1" })
        assertEquals(FollowStatus.Live, s.repo.followStatus(ref).first())

        // Session inconnue : pas de reprise seule, mais à la demande.
        s.core.listener.onFollowEnded(M, "s1", """{"code":"unknown_session"}""")
        assertFalse((s.repo.followStatus(ref).first() as FollowStatus.Stopped).retrying)
        advanceTimeBy(120_000)
        assertEquals(2, s.core.calls.count { it == "follow:s1" })
        s.repo.retryFollow(ref)
        assertEquals(3, s.core.calls.count { it == "follow:s1" })
        assertEquals(FollowStatus.Live, s.repo.followStatus(ref).first())
        job.cancel()
    }

    // Une machine oubliée n'a plus de reprise de suivi en attente : appairée
    // de nouveau, elle ne voit pas revenir un suivi de l'ancienne relation.
    @Test
    fun forgetCancelsFollowRetries() = runTest(dispatcher) {
        val s = setup()
        val job = backgroundScope.launch { s.repo.events(ref, 0).collect {} }
        runCurrent()
        s.core.listener.onFollowEnded(M, "s1", """{"code":"session_unavailable","message":"coupure"}""")
        runCurrent()
        s.repo.forgetMachine(M, requestRevocation = false)
        runCurrent()
        s.core.listener.onMachines(s.core.machinesJson)
        advanceTimeBy(120_000)
        runCurrent()
        assertEquals(1, s.core.calls.count { it == "follow:s1" })
        job.cancel()
    }

    // Une lecture de la liste des sessions qui échoue est réessayée.
    @Test
    fun sessionsReadRetriedAfterFailure() = runTest(dispatcher) {
        val core = FakeCore().apply { sessionsFailures = 2 }
        val s = setup(core)
        val job = backgroundScope.launch { s.repo.sessions(M).collect {} }
        runCurrent()
        assertTrue(s.repo.sessions(M).first().isEmpty())
        advanceTimeBy(3_100)
        runCurrent()
        assertEquals(listOf("s1"), s.repo.sessions(M).first().map { it.id })
        assertEquals(3, core.calls.count { it == "sessions:$M" })
        job.cancel()
    }

    // Le code saisi part sous sa forme canonique ; un résultat illisible
    // est un échec, pas une exception.
    @Test
    fun pairingCodeNormalizedAndBadResultIsAFailure() = runTest(dispatcher) {
        val s = setup()
        s.repo.pair(PairingInput.Code(" 482 Cactus.violon--sable ")).toList()
        assertTrue("pair:482-cactus-violon-sable" in s.core.calls)
        s.core.pairResult = "pas du json"
        assertTrue(s.repo.pair(PairingInput.Code("482-cactus-violon-sable")).toList().last() is PairingProgress.Failed)
    }

    // Un seul appairage à la fois : le second est refusé tout de suite, et
    // le premier garde le suivi de ses étapes.
    @Test
    fun secondPairingIsRefusedWhileOneRuns() = runTest(dispatcher) {
        val s = setup()
        var second: List<PairingProgress>? = null
        s.core.duringPair = {
            s.core.duringPair = null
            second = kotlinx.coroutines.runBlocking {
                kotlinx.coroutines.withTimeoutOrNull(2_000) { s.repo.pair(PairingInput.Code("111-autre-code-ici")).toList() }
            }
        }
        val first = s.repo.pair(PairingInput.Code("482-cactus-violon-sable")).toList()
        assertEquals(Failure.Known(FailureCode.PAIRING_IN_PROGRESS), (second?.last() as? PairingProgress.Failed)?.reason)
        assertEquals(1, s.core.calls.count { it.startsWith("pair:") })
        assertEquals(PairingStep.REGISTRATION, (first.filterIsInstance<PairingProgress.InProgress>().last()).current)
        assertTrue(first.last() is PairingProgress.Succeeded)
    }
}
