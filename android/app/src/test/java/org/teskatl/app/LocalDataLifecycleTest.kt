package org.teskatl.app

import java.io.ByteArrayInputStream
import java.io.File
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.toList
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.outgoingDir
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.PairingInput
import org.teskatl.app.model.PairingProgress
import org.teskatl.app.model.StorageUsage
import org.teskatl.app.model.SessionEvent
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.ui.Imported
import org.teskatl.app.ui.importContent

// Cycle de vie de chaque donnée locale face à la purge, à l'oubli d'une
// machine, à la révocation et à l'abandon. Un test par donnée.
@OptIn(ExperimentalCoroutinesApi::class)
class LocalDataLifecycleTest {
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(ZoneId.of("Europe/Paris")).toInstant()
    private val site = SessionRef(Demo.STATION, "s-site-51be")
    private val backups = SessionRef(Demo.SERVER, "s-backups-08d3")
    private lateinit var files: File

    @Before
    fun setUp() {
        files = kotlin.io.path.createTempDirectory("files").toFile()
    }

    @After
    fun tearDown() {
        files.deleteRecursively()
    }

    private fun TestScope.repo() = FakeTeskatlRepository(backgroundScope, clock = { now }, filesDir = files, chunkDelayMs = 10)

    private fun TestScope.settle() {
        advanceTimeBy(120_000)
        runCurrent()
    }

    private fun copy(name: String, size: Int = 3): AttachmentSource =
        (importContent(outgoingDir(files), name, size.toLong(), null) { ByteArrayInputStream(ByteArray(size)) } as Imported.Copied).source

    private fun outgoing() = outgoingDir(files).walkTopDown().filter { it != outgoingDir(files) }.toList()

    // --- Brouillons ---------------------------------------------------------

    @Test
    fun purgeRemovesDrafts() = runTest {
        val r = repo()
        r.saveDraft(site, "Brouillon sensible")
        r.saveDraft(backups, "Autre brouillon")
        r.purgeLocalData()
        assertEquals("", r.draft(site).first())
        assertEquals("", r.draft(backups).first())
    }

    @Test
    fun forgetMachineRemovesItsDraftsOnly() = runTest {
        val r = repo()
        r.saveDraft(site, "Brouillon de la station")
        r.saveDraft(backups, "Brouillon du serveur")
        r.forgetMachine(Demo.STATION, requestRevocation = false)
        assertEquals("", r.draft(site).first())
        assertEquals("Brouillon du serveur", r.draft(backups).first())
    }

    // --- Copies sortantes ---------------------------------------------------

    @Test
    fun outgoingCopiesFollowEveryOutcome() = runTest {
        val r = repo()
        // Vérifiée, retirée, refusée : la copie et sa boîte disparaissent.
        val verified = r.attach(site, copy("a.txt"))
        settle()
        val removed = r.attach(site, copy("b.txt"))
        r.removeAttachment(removed.id)
        r.attach(site, copy("gros.bin").copy(size = FakeTeskatlRepository.MAX_UPLOAD + 1))
        assertTrue(r.transfers(site).first().any { it.id == verified.id })
        assertEquals(emptyList<File>(), outgoing())
    }

    @Test
    fun purgeRemovesOutgoingCopies() = runTest {
        val r = repo()
        r.attach(site, copy("en-cours.txt"))
        copy("partage-en-attente.txt")
        r.purgeLocalData()
        assertEquals(emptyList<File>(), outgoing())
        assertTrue(r.transfers(site).first().none { it.direction == TransferDirection.TO_AGENT && it.name == "en-cours.txt" })
        settle()
    }

    @Test
    fun forgetMachineRemovesItsOutgoingCopiesOnly() = runTest {
        val r = repo()
        r.attach(site, copy("station.txt"))
        val kept = r.attach(backups, copy("serveur.txt"))
        r.forgetMachine(Demo.STATION, requestRevocation = false)
        assertEquals(listOf("serveur.txt"), outgoing().filter { it.isFile }.map { it.name })
        assertTrue(r.transfers(backups).first().any { it.id == kept.id })
    }

    // --- Journaux, simulations, interruption ---------------------------------

    @Test
    fun forgetMachineRemovesJournalsSimulationsAndInterruptions() = runTest {
        val r = repo()
        val console = SessionRef(Demo.STATION, "s-console-9c41")
        assertTrue(r.pendingApprovals.first().any { it.machineId == Demo.STATION })
        r.sendInstruction(site, "cmd-1", "Va.", DeliveryMode.STANDARD, null, emptyList())
        advanceTimeBy(2_000)
        runCurrent()
        r.interrupt(console, "t2")
        assertEquals("t2", r.interrupting(console).first())

        r.forgetMachine(Demo.STATION, requestRevocation = false)
        assertTrue(r.pendingApprovals.first().none { it.machineId == Demo.STATION })
        assertEquals(null, r.interrupting(console).first())
        settle()
        // Plus rien n'écrit dans les journaux de la machine oubliée.
        for (ref in listOf(site, console)) assertEquals(emptyList<SessionEvent>(), snapshot(r, ref))
        // L'autre machine garde les siens.
        assertTrue(snapshot(r, backups).isNotEmpty())
    }

    private fun TestScope.snapshot(r: FakeTeskatlRepository, ref: SessionRef): List<SessionEvent> {
        val seen = mutableListOf<SessionEvent>()
        val job = backgroundScope.launch { r.events(ref, 0).collect { seen += it } }
        runCurrent()
        job.cancel()
        return seen
    }

    // --- Fichiers reçus -------------------------------------------------------

    private fun received() = File(files, "received").walkTopDown().filter { it.isFile }.map { it.name }.toSet()

    @Test
    fun receivedFilesFollowDeletionPurgeAndForget() = runTest {
        val r = repo()
        val report = r.localFile("f-rapport")!!
        val capture = r.localFile("f-capture-liste")!!
        assertTrue(report.exists() && capture.exists())
        // Suppression d'un fichier reçu : le fichier disparaît du téléphone.
        r.deleteReceivedFile("f-rapport")
        assertFalse(report.exists())
        // Oubli : les fichiers de la machine oubliée, pas ceux des autres.
        val other = File(files, "received/${Demo.SERVER}/serveur.txt").apply { parentFile!!.mkdirs(); writeText("x") }
        r.forgetMachine(Demo.STATION, requestRevocation = false)
        assertEquals(setOf("serveur.txt"), received())
        // Purge : tout.
        r.purgeLocalData()
        assertFalse(other.exists())
        assertEquals(emptySet<String>(), received())
    }

    // --- Historique en cache ----------------------------------------------------

    @Test
    fun purgeDropsCachedHistoryOfUnreachableMachines() = runTest {
        val r = repo()
        val nightly = SessionRef(Demo.BUILD, "s-nightly-4b02")
        assertTrue(snapshot(r, nightly).isNotEmpty())
        r.purgeLocalData()
        // Machine injoignable : son historique n'existait qu'en cache.
        assertEquals(emptyList<SessionEvent>(), snapshot(r, nightly))
        // Machine connectée : l'historique est aussitôt resynchronisé.
        assertTrue(snapshot(r, site).isNotEmpty())
        assertEquals(StorageUsage(0, 0), r.storage.first())
    }

    // --- File d'envoi -------------------------------------------------------------

    @Test
    fun outboxIsKeptByPurgeAndDroppedPerForgottenMachine() = runTest {
        val r = repo()
        r.setNetwork(NetworkState.OFFLINE)
        r.sendInstruction(site, "q-station", "Plus tard.", DeliveryMode.STANDARD, null, emptyList())
        r.sendInstruction(backups, "q-serveur", "Plus tard aussi.", DeliveryMode.STANDARD, null, emptyList())
        r.purgeLocalData()
        assertTrue(r.outbox.first().map { it.id }.containsAll(listOf("q-station", "q-serveur")))
        r.forgetMachine(Demo.STATION, requestRevocation = false)
        val left = r.outbox.first().map { it.id }
        assertFalse("q-station" in left)
        assertTrue("q-serveur" in left)
    }

    // --- Révocation seule -----------------------------------------------------------

    @Test
    fun revocationAloneKeepsLocalData() = runTest {
        val r = repo()
        r.saveDraft(site, "Brouillon")
        r.setNetwork(NetworkState.OFFLINE)
        r.sendInstruction(site, "q-1", "Plus tard.", DeliveryMode.STANDARD, null, emptyList())
        val report = r.localFile("f-rapport")!!
        val before = snapshot(r, site)
        // La révocation demande à la machine de retirer l'autorisation ; la
        // machine reste dans la liste et ses données locales restent lisibles.
        r.requestRevocation(Demo.STATION)
        assertEquals("Brouillon", r.draft(site).first())
        assertTrue(r.outbox.first().any { it.id == "q-1" })
        assertTrue(report.exists())
        assertEquals(before, snapshot(r, site))
    }

    // --- Compteurs ------------------------------------------------------------------

    // Les essais d'appairage comptent par procédure : ni la purge ni l'oubli
    // d'une machine ne rendent d'essais.
    @Test
    fun pairingAttemptsSurvivePurgeAndForget() = runTest {
        val r = repo()
        suspend fun wrong(code: String) = r.pair(PairingInput.Code(code)).toList().last()
        assertEquals(PairingProgress.AttemptFailed("482-cactus-violon-sabre", 2), wrong("482-cactus-violon-sabre"))
        r.purgeLocalData()
        assertEquals(PairingProgress.AttemptFailed("482-cactus-violon-sabot", 1), wrong("482-cactus-violon-sabot"))
        r.forgetMachine(Demo.OFFICE, requestRevocation = false)
        assertEquals(PairingProgress.Exhausted("482-cactus-violon-sapin"), wrong("482-cactus-violon-sapin"))
    }
}
