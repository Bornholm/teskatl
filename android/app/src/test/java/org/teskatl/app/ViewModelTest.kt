package org.teskatl.app

import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.PairingInput
import org.teskatl.app.data.TeskatlRepository
import java.time.Instant
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import androidx.lifecycle.ViewModelProvider
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.viewmodel.initializer
import androidx.lifecycle.viewmodel.viewModelFactory
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.ui.ImportOutcome
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.CommandState
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.conversation.ConversationViewModel
import org.teskatl.app.ui.conversation.SendKind
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.ui.conversation.UiMessage
import org.teskatl.app.ui.machines.MachinesViewModel
import org.teskatl.app.ui.pairing.PairingStage
import org.teskatl.app.ui.pairing.PairingViewModel

@OptIn(ExperimentalCoroutinesApi::class)
class ViewModelTest {
    private val dispatcher = StandardTestDispatcher()
    private val zone = ZoneId.of("Europe/Paris")
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(zone).toInstant()
    private val atlas = SessionRef(Demo.STATION, "s-atlas-a3f2")
    private val site = SessionRef(Demo.STATION, "s-site-51be")

    @Before
    fun setUp() = Dispatchers.setMain(dispatcher)

    @After
    fun tearDown() = Dispatchers.resetMain()

    private fun TestScope.repo() = FakeTeskatlRepository(backgroundScope, clock = { now }, chunkDelayMs = 10)

    private fun TestScope.collect(vm: ConversationViewModel) = backgroundScope.launch { vm.state.collect {} }

    @Test
    fun machinesListed() = runTest(dispatcher) {
        val vm = MachinesViewModel(repo())
        backgroundScope.launch { vm.state.collect {} }
        advanceUntilIdle()
        assertTrue(vm.state.value.loaded)
        assertEquals(5, vm.state.value.machines.size)
    }

    // Une session terminée qui a une instruction en file ou un fichier en
    // route est signalée ; les autres se replient. La conversation d'une
    // session qui se termine reste ouverte, en lecture seule.
    @Test
    fun endedSessionWithPendingSendsIsKeptInSight() = runTest(dispatcher) {
        val base = repo()
        val list = kotlinx.coroutines.flow.MutableStateFlow(
            base.sessions(site.machineId).first().map { it.copy(state = org.teskatl.app.model.SessionState.ENDED) },
        )
        val upload = org.teskatl.app.model.Transfer(
            "t", org.teskatl.app.model.TransferDirection.TO_AGENT, site.machineId, site.sessionId, "a.txt", 1, null,
            state = org.teskatl.app.model.TransferState.IN_PROGRESS, createdAt = now,
        )
        val r = object : org.teskatl.app.data.TeskatlRepository by base {
            override fun sessions(machineId: String) = list
            override val outbox = kotlinx.coroutines.flow.flowOf(
                listOf(org.teskatl.app.model.OutgoingCommand("c", site.machineId, site.sessionId, "x", org.teskatl.app.model.DeliveryMode.STANDARD, state = CommandState.QUEUED, createdAt = now)),
            )
            override fun transfers(ref: SessionRef) = kotlinx.coroutines.flow.flowOf(if (ref == site) listOf(upload, upload.copy(state = org.teskatl.app.model.TransferState.VERIFIED)) else emptyList())
        }
        val vm = org.teskatl.app.ui.sessions.SessionsViewModel(r, site.machineId)
        backgroundScope.launch { vm.state.collect {} }
        advanceUntilIdle()
        val s = vm.state.value
        assertEquals(listOf(site.sessionId), s.endedWaiting.map { it.id })
        assertEquals(2, s.outgoing[site.sessionId])
        assertEquals(list.value.size - 1, s.endedQuiet.size)

        val open = object : org.teskatl.app.data.TeskatlRepository by base {
            override fun session(ref: SessionRef) = kotlinx.coroutines.flow.flowOf(list.value.first { it.ref == site })
        }
        val conv = ConversationViewModel(open, site)
        collect(conv)
        advanceUntilIdle()
        assertTrue(conv.state.value.loaded)
        assertEquals(true, conv.state.value.composer?.readOnly)
    }

    @Test
    fun sendIsIdempotentAndProgresses() = runTest(dispatcher) {
        val r = repo()
        var n = 0
        val vm = ConversationViewModel(r, site, newId = { "cmd-${n++}" })
        collect(vm)
        advanceUntilIdle()
        vm.edit("Corrige le décalage.")
        runCurrent()
        assertEquals(SendKind.SEND, vm.state.value.composer?.sendKind)
        vm.send()
        vm.send()
        runCurrent()
        val sent = r.commands(site).first().filter { it.text == "Corrige le décalage." }
        assertEquals(1, sent.size)
        assertEquals("", vm.state.value.text)
        advanceTimeBy(700)
        runCurrent()
        assertEquals(CommandState.RECEIVED_BY_MACHINE, r.commands(site).first().first { it.id == sent[0].id }.state)
        advanceTimeBy(800)
        runCurrent()
        assertEquals(CommandState.ACCEPTED_BY_AGENT, r.commands(site).first().first { it.id == sent[0].id }.state)
        val msg = vm.state.value.timeline.items.filterIsInstance<TimelineItem.UserMessage>().last()
        assertEquals("Corrige le décalage.", msg.text)
    }

    @Test
    fun renamingShowsTheNameOrSaysItWaits() = runTest(dispatcher) {
        val r = repo()
        val vm = ConversationViewModel(r, site)
        collect(vm)
        advanceUntilIdle()
        vm.rename("  ")
        vm.rename(" Refonte du menu ")
        advanceUntilIdle()
        assertEquals("Refonte du menu", vm.state.value.session?.displayName)
        assertNull(vm.state.value.message)
        // Pendant un tour, l'agent accepte puis attend la fin.
        val busy = object : org.teskatl.app.data.TeskatlRepository by r {
            override suspend fun renameSession(ref: SessionRef, title: String) = org.teskatl.app.model.ChangeResult.Applied
        }
        val waiting = ConversationViewModel(busy, site)
        collect(waiting)
        advanceUntilIdle()
        waiting.rename("Autre")
        runCurrent()
        assertEquals(org.teskatl.app.ui.conversation.UiMessage.RenameWaits, waiting.state.value.message)
    }

    @Test
    fun offlineSendIsQueued() = runTest(dispatcher) {
        val r = repo()
        r.setNetwork(NetworkState.OFFLINE)
        val vm = ConversationViewModel(r, site)
        collect(vm)
        advanceUntilIdle()
        vm.edit("Plus tard.")
        runCurrent()
        assertEquals(SendKind.QUEUE, vm.state.value.composer?.sendKind)
        vm.send()
        runCurrent()
        val cmd = r.outbox.first().first { it.text == "Plus tard." }
        assertEquals(CommandState.QUEUED, cmd.state)
        assertEquals(DeliveryMode.STANDARD, cmd.mode)
        r.setNetwork(NetworkState.ONLINE)
        advanceTimeBy(100)
        runCurrent()
    }

    @Test
    fun approvalAcceptedThenLateDecisionReported() = runTest(dispatcher) {
        val r = repo()
        val vm = ConversationViewModel(r, atlas)
        collect(vm)
        advanceTimeBy(100)
        runCurrent()
        val pending = vm.state.value.timeline.pendingApproval
        assertNotNull(pending)
        assertTrue(vm.state.value.composer!!.approvalPending)
        vm.decide(ApprovalDecision.ACCEPT)
        advanceTimeBy(500)
        runCurrent()
        assertNull(vm.state.value.timeline.pendingApproval)
        val late = r.replyApproval(Demo.STATION, pending!!.id, ApprovalDecision.REFUSE)
        assertTrue(late is org.teskatl.app.model.ApprovalReplyResult.Rejected)
        assertEquals(ApprovalState.ACCEPTED, (late as org.teskatl.app.model.ApprovalReplyResult.Rejected).effective)
    }

    @Test
    fun draftRestored() = runTest(dispatcher) {
        val r = repo()
        r.saveDraft(site, "Brouillon")
        val vm = ConversationViewModel(r, site)
        collect(vm)
        advanceUntilIdle()
        assertEquals("Brouillon", vm.state.value.text)
    }

    @Test
    fun pairingWrongCodeKeepsProcedureThenSucceeds() = runTest(dispatcher) {
        val r = repo()
        val vm = PairingViewModel(r, null)
        vm.showCode()
        vm.edit("482-cactus-violon-sabre")
        vm.submitCode()
        advanceUntilIdle()
        val failed = vm.stage.value as PairingStage.Failed
        assertEquals(2, failed.remaining)
        vm.showCode()
        assertEquals("482-cactus-violon-sabre", (vm.stage.value as PairingStage.Code).text)
        vm.edit("482-cactus-violon-sable")
        vm.submitCode()
        advanceUntilIdle()
        val named = vm.stage.value as PairingStage.Name
        assertEquals("atelier-02", named.proposed)
        vm.rename("Atelier")
        assertNotNull(vm.finish())
        advanceUntilIdle()
        assertTrue(r.machines.first().any { it.localName == "Atelier" })
    }

    @Test
    fun pairingInvalidFormatRejectedLocally() = runTest(dispatcher) {
        val vm = PairingViewModel(repo(), null)
        vm.showCode()
        vm.edit("abc")
        vm.submitCode()
        assertTrue((vm.stage.value as PairingStage.Code).invalid)
        assertFalse(vm.stage.value is PairingStage.Progress)
    }

    // Le contenu d'un QR code collé dans le champ du code part tel quel,
    // casse comprise, comme une lecture de QR code.
    @Test
    fun pastedInviteStartsQrPairing() = runTest(dispatcher) {
        val seen = mutableListOf<PairingInput>()
        val r = object : TeskatlRepository by repo() {
            override fun pair(input: PairingInput) = kotlinx.coroutines.flow.flowOf<PairingProgress>(PairingProgress.Cancelled).also { seen += input }
        }
        val vm = PairingViewModel(r, null)
        vm.showCode()
        vm.edit(" teskatl1:ogGkAXg0MTJE ")
        vm.submitCode()
        advanceUntilIdle()
        assertEquals(listOf<PairingInput>(PairingInput.QrPayload("teskatl1:ogGkAXg0MTJE")), seen)
    }

    @Test
    fun copiedMessageClears() = runTest(dispatcher) {
        val vm = ConversationViewModel(repo(), site)
        collect(vm)
        advanceUntilIdle()
        vm.show(UiMessage.Copied)
        runCurrent()
        assertEquals(UiMessage.Copied, vm.state.value.message)
        advanceTimeBy(6000)
        runCurrent()
        assertNull(vm.state.value.message)
    }

    // L'interruption demandée se lit dans le dépôt : une conversation rouverte
    // pendant l'interruption l'affiche encore, jusqu'à la fin du tour.
    @Test
    fun interruptionPendingSurvivesReopening() = runTest(dispatcher) {
        val r = repo()
        val console = SessionRef(Demo.STATION, "s-console-9c41")
        val first = ConversationViewModel(r, console)
        val c1 = collect(first)
        advanceTimeBy(100)
        runCurrent()
        assertEquals("t2", first.state.value.timeline.currentTurn)
        first.interrupt()
        runCurrent()
        assertTrue(first.state.value.interruptPending)
        c1.cancel()

        val reopened = ConversationViewModel(r, console)
        collect(reopened)
        advanceTimeBy(100)
        runCurrent()
        assertTrue(reopened.state.value.interruptPending)
        advanceTimeBy(2_000)
        runCurrent()
        assertNull(reopened.state.value.timeline.currentTurn)
        assertFalse(reopened.state.value.interruptPending)
    }

    private fun source(name: String) = AttachmentSource("/copies/$name", name, 10, "text/plain")

    // L'import choisi depuis la conversation est porté par le ViewModel :
    // les fichiers copiés sont joints, les refus sont annoncés.
    @Test
    fun pickerImportAttachesAndReportsFailures() = runTest(dispatcher) {
        val vm = ConversationViewModel(repo(), site, io = dispatcher)
        collect(vm)
        advanceUntilIdle()
        val discarded = mutableListOf<AttachmentSource>()
        vm.importFiles({ ImportOutcome(listOf(source("a.txt")), tooLarge = 1, unreadable = 0) }, { discarded += it })
        advanceTimeBy(100)
        runCurrent()
        assertEquals(listOf("a.txt"), vm.state.value.attachments.map { it.name })
        assertEquals(UiMessage.ImportFailed(1, 0), vm.state.value.message)
        assertTrue(discarded.isEmpty())
    }

    // L'écran quitté pendant la copie : la copie est priée de s'arrêter et ce
    // qui a été copié sans être confié au dépôt est supprimé.
    @Test
    fun pickerImportAbandonedWithScreenDiscardsCopies() = runTest(dispatcher) {
        val r = repo()
        val store = ViewModelStore()
        val vm = ViewModelProvider.create(store, viewModelFactory { initializer { ConversationViewModel(r, site, io = dispatcher) } })[ConversationViewModel::class]
        advanceUntilIdle()
        val discarded = mutableListOf<AttachmentSource>()
        var stillWanted: Boolean? = null
        vm.importFiles({ keepGoing ->
            store.clear()
            stillWanted = keepGoing()
            ImportOutcome(listOf(source("a.txt"), source("b.txt")), 0, 0)
        }, { discarded += it })
        advanceTimeBy(100)
        runCurrent()
        assertEquals(false, stillWanted)
        assertEquals(listOf("a.txt", "b.txt"), discarded.map { it.name })
        assertTrue(r.transfers(site).first().none { it.name == "a.txt" || it.name == "b.txt" })
    }

    // Écran quitté sans envoi : les pièces jointes de la saisie sont
    // retirées du dépôt.
    @Test
    fun abandonedComposerReleasesAttachments() = runTest(dispatcher) {
        val r = repo()
        val store = ViewModelStore()
        val vm = ViewModelProvider.create(store, viewModelFactory { initializer { ConversationViewModel(r, site, io = dispatcher) } })[ConversationViewModel::class]
        advanceUntilIdle()
        vm.attach(source("brouillon.txt"))
        advanceTimeBy(100)
        runCurrent()
        assertTrue(r.transfers(site).first().any { it.name == "brouillon.txt" })
        store.clear()
        runCurrent()
        assertTrue(r.transfers(site).first().none { it.name == "brouillon.txt" })
    }

    // Une commande au résultat inconnu se relance ou se retire à la main.
    @Test
    fun unknownCommandCanBeRetriedOrDeleted() = runTest(dispatcher) {
        val calls = mutableListOf<String>()
        val r = object : TeskatlRepository by repo() {
            override suspend fun retryCommand(commandId: String) { calls += "retry:$commandId" }
            override suspend fun deleteCommand(commandId: String) { calls += "delete:$commandId" }
        }
        val vm = ConversationViewModel(r, site, io = dispatcher)
        advanceUntilIdle()
        val unknown = OutgoingCommand("c-1", site.machineId, site.sessionId, "x", DeliveryMode.STANDARD, state = CommandState.UNKNOWN, createdAt = Instant.EPOCH)
        vm.retry(unknown)
        vm.deleteCommand(unknown)
        vm.retry(unknown.copy(state = CommandState.ACCEPTED_BY_AGENT))
        runCurrent()
        assertEquals(listOf("retry:c-1", "delete:c-1"), calls)
    }
}
