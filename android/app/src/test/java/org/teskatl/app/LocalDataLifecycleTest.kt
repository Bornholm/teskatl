package org.teskatl.app

import java.io.ByteArrayInputStream
import java.io.File
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.first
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
}
