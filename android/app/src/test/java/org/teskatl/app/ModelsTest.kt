package org.teskatl.app

import java.time.Instant
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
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
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.core.CoreException
import org.teskatl.app.model.Agent
import org.teskatl.app.model.Capability
import org.teskatl.app.model.ChangeResult
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.Machine
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.ModelPage
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Origin
import org.teskatl.app.model.Reasoning
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.ui.conversation.ConversationUiState
import org.teskatl.app.ui.models.Change
import org.teskatl.app.ui.models.ModelList
import org.teskatl.app.ui.models.ModelSection.Kind
import org.teskatl.app.ui.models.ModelsViewModel
import org.teskatl.app.ui.models.modelSections
import org.teskatl.app.ui.shortTokens

@OptIn(ExperimentalCoroutinesApi::class)
class ModelsTest {
    private val t0 = Instant.parse("2026-12-21T10:00:00Z")
    private val ref = SessionRef("m1", "s1")
    private val main = StandardTestDispatcher()

    @Before
    fun setUp() = Dispatchers.setMain(main)

    @After
    fun tearDown() = Dispatchers.resetMain()

    // 551 modèles, servis par pages de 100.
    private val all = (1..551).map { ModelInfo("p${it / 200}/m$it", "M$it", "p${it / 200}", favorite = it in 2..3, current = it == 1) }

    private inner class Repo(base: TeskatlRepository) : TeskatlRepository by base {
        val sessionState = MutableStateFlow<Session?>(
            Session(
                "m1", "s1", Agent("essai"), setOf(Capability.MODELS, Capability.REASONING, Capability.IMAGES), "/w", model = "p0/m1",
                state = SessionState.IDLE, lastActivity = t0, reasoning = Reasoning("low", listOf("off", "low", "high")),
            ),
        )
        val net = MutableStateFlow(NetworkState.ONLINE)
        val asked = mutableListOf<String>()
        val sent = mutableListOf<String>()
        var gate: CompletableDeferred<Unit>? = null
        var failure: String? = null
        // Modèles entrés en tête de la liste depuis la première page.
        var shift = 0
        var result: ChangeResult = ChangeResult.Applied
        var refreshed = true
        override fun session(ref: SessionRef): Flow<Session?> = sessionState
        override fun machine(id: String): Flow<Machine?> = flowOf(Machine("m1", "Poste", "poste", pairedAt = t0, connection = ConnectionState.CONNECTED_DIRECT, lastSync = t0))
        override val network: Flow<NetworkState> = net
        override fun recentModels(machineId: String, agent: String) = flowOf(listOf(ModelInfo("p2/m500", "M500", "p2"), ModelInfo("p0/m2")))
        override suspend fun models(ref: SessionRef, query: String, offset: Int): Result<ModelPage> {
            asked += "$query:$offset"
            gate?.await()
            failure?.let { return Result.failure(CoreException(it, null)) }
            val found = all.filter { query.lowercase() in it.name.lowercase() }
            return Result.success(ModelPage(found.drop(if (offset == 0) 0 else offset - shift).take(100), found.size))
        }
        override suspend fun setModel(ref: SessionRef, model: ModelInfo): ChangeResult {
            sent += model.id
            gate?.await()
            if (result == ChangeResult.Applied) sessionState.value = sessionState.value!!.copy(model = model.id)
            return result
        }
        override suspend fun setReasoning(ref: SessionRef, level: String): ChangeResult {
            sent += level
            return result
        }
        var refreshGate: CompletableDeferred<Unit>? = null
        var refreshes = 0
        override suspend fun refreshSession(ref: SessionRef): Boolean {
            refreshes++
            refreshGate?.await()
            return refreshed
        }
    }

    private fun TestScope.repo() = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
    private fun TestScope.settle(ms: Long = 1) {
        advanceTimeBy(ms)
        runCurrent()
    }

    @Test
    fun listIsReadPageByPageToItsEnd() = runTest(main) {
        val r = repo()
        val vm = ModelsViewModel(r, ref)
        settle()
        assertEquals(100, vm.state.value.list.models.size)
        assertEquals(551, vm.state.value.list.total)
        repeat(10) {
            vm.more()
            vm.more()
            settle()
        }
        assertEquals(551, vm.state.value.list.models.size)
        assertEquals(listOf(":0", ":100", ":200", ":300", ":400", ":500"), r.asked)
        assertFalse(vm.state.value.list.more)
    }

    // La liste de la machine change entre deux pages : un modèle répété ne
    // décale pas la page suivante.
    @Test
    fun serverOffsetIsNotTheNumberOfModelsShown() = runTest(main) {
        val r = repo()
        r.shift = 10
        val vm = ModelsViewModel(r, ref)
        settle()
        vm.more()
        settle()
        assertEquals(190, vm.state.value.list.models.size)
        r.shift = 0
        vm.more()
        settle()
        assertEquals(listOf(":0", ":100", ":200"), r.asked)
    }

    // Changement appliqué : l'écran n'attend pas la relève, et la relève a
    // lieu même si l'écran est quitté.
    @Test
    fun refreshNeitherBlocksNorIsLost() = runTest(main) {
        val r = repo()
        val vm = ModelsViewModel(r, ref)
        settle()
        r.refreshGate = CompletableDeferred()
        vm.setModel(all[4])
        settle()
        assertEquals(Change.Applied(level = false), vm.state.value.change)
        assertTrue(vm.state.value.canModel)
        r.refreshGate = null
        r.gate = CompletableDeferred()
        val before = r.refreshes
        vm.setModel(all[5])
        settle()
        androidx.lifecycle.ViewModelStore().apply { put("vm", vm) }.clear()
        r.gate!!.complete(Unit)
        settle()
        assertEquals(before + 1, r.refreshes)
    }

    // La machine cherche : seule la dernière saisie lui est demandée, et une
    // réponse en retard à une autre recherche ne la remplace pas.
    @Test
    fun searchAsksOnceAndIgnoresLateAnswers() = runTest(main) {
        val r = repo()
        val vm = ModelsViewModel(r, ref)
        settle()
        for (t in listOf("m", "m5", "m55", "m55 ")) {
            vm.search(t)
            settle(50)
        }
        settle(400)
        assertEquals(listOf(":0", "m55:0"), r.asked)
        assertEquals(listOf("M55", "M550", "M551"), vm.state.value.list.models.map { it.name })
        r.gate = CompletableDeferred()
        vm.search("m1")
        settle(400)
        val late = r.gate!!
        r.gate = null
        vm.search("m2")
        settle(400)
        late.complete(Unit)
        settle()
        assertTrue(vm.state.value.list.models.all { "M2" in it.name })
    }

    // Un démon ancien ne répond pas : l'attente se dit, puis l'échec, et la
    // liste peut être redemandée.
    @Test
    fun silentMachineIsSaidThenFails() = runTest(main) {
        val r = repo()
        r.gate = CompletableDeferred()
        r.failure = "result_unknown"
        val vm = ModelsViewModel(r, ref)
        settle()
        assertTrue(vm.state.value.list.loading)
        assertFalse(vm.state.value.list.slow)
        settle(5_000)
        assertTrue(vm.state.value.list.slow)
        r.gate!!.complete(Unit)
        settle()
        val l = vm.state.value.list
        assertFalse(l.loading)
        assertEquals(FailureCode.RESULT_UNKNOWN, (l.failure as Failure.Known).kind)
        r.gate = null
        r.failure = null
        vm.retry()
        settle()
        assertEquals(100, vm.state.value.list.models.size)
        // Une page qui échoue garde celles d'avant et ne tourne pas en boucle.
        r.failure = "result_unknown"
        vm.more()
        settle()
        vm.more()
        settle()
        assertEquals(100, vm.state.value.list.models.size)
        assertEquals(3, r.asked.size)
        // La reprise repart de la page en échec, sans perdre les autres.
        r.failure = null
        vm.retry()
        settle()
        assertEquals(":100", r.asked.last())
        assertEquals(200, vm.state.value.list.models.size)
    }

    @Test
    fun changeIsSentOnceAndItsRefusalIsTyped() = runTest(main) {
        val r = repo()
        val vm = ModelsViewModel(r, ref)
        settle()
        vm.setModel(all[0])
        settle()
        assertTrue("le modèle courant ne se redemande pas", r.sent.isEmpty())
        r.gate = CompletableDeferred()
        vm.setModel(all[4])
        vm.setModel(all[5])
        settle()
        vm.setLevel("high")
        settle()
        assertEquals(listOf("p0/m5"), r.sent)
        assertEquals(Change.InFlight("p0/m5"), vm.state.value.change)
        r.gate!!.complete(Unit)
        r.gate = null
        settle()
        assertEquals(Change.Applied(level = false), vm.state.value.change)
        for (code in listOf(FailureCode.UNKNOWN_MODEL, FailureCode.MODEL_UNAVAILABLE, FailureCode.UNKNOWN_LEVEL)) {
            r.result = ChangeResult.Refused(Failure.Known(code))
            vm.setLevel("high")
            settle()
            assertEquals(Change.Refused(Failure.Known(code)), vm.state.value.change)
        }
        // Issue inconnue : la machine redit l'état, rien ne repart.
        r.result = ChangeResult.Refused(Failure.Known(FailureCode.RESULT_UNKNOWN))
        r.refreshed = false
        val before = r.sent.size
        vm.setModel(all[6])
        settle()
        assertEquals(Change.Unsure(checked = false), vm.state.value.change)
        assertEquals(before + 1, r.sent.size)
    }

    @Test
    fun offlineOrWithoutTheCapabilityNothingIsAsked() = runTest(main) {
        val r = repo()
        r.net.value = NetworkState.OFFLINE
        val vm = ModelsViewModel(r, ref)
        settle()
        vm.setModel(all[4])
        vm.setLevel("high")
        settle()
        assertTrue(r.asked.isEmpty() && r.sent.isEmpty())
        assertFalse(vm.state.value.list.loading)
        // De retour, la liste arrive seule.
        r.net.value = NetworkState.ONLINE
        settle()
        assertEquals(100, vm.state.value.list.models.size)
        r.sessionState.value = r.sessionState.value!!.copy(capabilities = setOf(Capability.REASONING))
        settle()
        assertFalse(vm.state.value.canModel)
        assertTrue(vm.state.value.canReason)
    }

    // Machine encombrée : la liste est redemandée seule, puis l'échec se dit.
    @Test
    fun busyMachineIsAskedAgainAFewTimes() = runTest(main) {
        val r = repo()
        r.failure = "busy"
        val vm = ModelsViewModel(r, ref)
        settle(1_500)
        assertTrue(vm.state.value.list.loading)
        assertEquals(2, r.asked.size)
        r.failure = null
        settle(2_000)
        assertEquals(100, vm.state.value.list.models.size)
        r.failure = "busy"
        vm.more()
        settle(10_000)
        assertEquals(FailureCode.BUSY, (vm.state.value.list.failure as Failure.Known).kind)
        assertEquals(100, vm.state.value.list.models.size)
        assertEquals(3 + 4, r.asked.size)
    }

    @Test
    fun contextSizeIsShort() {
        val want = mapOf(
            512L to "512", 8_192L to "8k", 128_000L to "128k", 131_072L to "131k", 200_000L to "200k", 262_144L to "262k", 999_499L to "999k", 999_500L to "1M",
            1_000_000L to "1M", 1_048_576L to "1M", 1_500_000L to "1.5M", 2_097_152L to "2.1M", 999_949_999L to "999.9M", 999_950_000L to "1B", 1_000_000_000L to "1B",
        )
        assertEquals(want, want.mapValues { shortTokens(it.key) })
    }

    // --- Présentation -----------------------------------------------------

    @Test
    fun sectionsShowEachModelOnce() {
        val recent = listOf(ModelInfo("p2/m500", "M500", "p2"), ModelInfo("p0/m2"), ModelInfo("p0/m1"))
        val one = modelSections(ModelList(models = all.take(100), total = 551, loading = false), recent, "p0/m1")
        assertEquals(listOf(Kind.CURRENT, Kind.RECENT, Kind.FAVORITES, Kind.PROVIDER), one.map { it.kind })
        assertEquals(listOf("p2/m500", "p0/m2"), one[1].models.map { it.id })
        assertEquals("M2", one[1].models[1].name)
        assertEquals(listOf("p0/m3"), one[2].models.map { it.id })
        val full = modelSections(ModelList(models = all, total = 551, loading = false), recent, "p0/m1")
        assertEquals(551, full.flatMap { it.models }.map { it.id }.toSet().size)
        assertEquals(551, full.sumOf { it.models.size })
        assertEquals(listOf("p0", "p1", "p2"), full.filter { it.kind == Kind.PROVIDER }.map { it.provider })
        // Le modèle courant se montre même absent de la page.
        assertEquals("x/y", modelSections(ModelList(), emptyList(), "x/y").single().models.single().id)
        val found = modelSections(ModelList(query = "m1", models = all.take(3), total = 3), recent, "p0/m1").single()
        assertEquals(Kind.RESULTS to 3, found.kind to found.models.size)
    }

    @Test
    fun timelineSaysWhatChanged() {
        val b = TimelineBuilder()
        b.apply(SessionEvent.ModelChanged(1, t0, "acme/large", "medium", Origin.LocalUi))
        b.apply(SessionEvent.ModelChanged(2, t0, "acme/large", "high", Origin.Device("Pixel", true)))
        b.apply(SessionEvent.ModelChanged(3, t0, "acme/large", null, Origin.LocalUi))
        val items = b.build(emptyList(), emptyList()).items.map { it as TimelineItem.ModelChanged }
        assertEquals(listOf("acme/large" to "medium", null to "high"), items.map { it.model to it.level })
    }

    @Test
    fun attachedImageIsFlaggedWhenTheModelStopsReadingImages() {
        val image = Transfer("t", TransferDirection.TO_AGENT, "m1", "s1", "a.png", 1, "image/png", state = TransferState.VERIFIED, createdAt = t0)
        val s = Session("m1", "s1", Agent("a"), setOf(Capability.MODELS, Capability.IMAGES), "/w", state = SessionState.IDLE, lastActivity = t0)
        fun ignored(session: Session, vararg l: Transfer) = ConversationUiState(session = session, attachments = l.toList()).imageIgnored
        val blind = s.copy(capabilities = setOf(Capability.MODELS))
        assertFalse(ignored(s, image))
        assertTrue(ignored(blind, image))
        assertFalse(ignored(blind, image.copy(mimeType = "text/plain")))
        assertFalse(ignored(s.copy(capabilities = emptySet()), image))
    }
}
