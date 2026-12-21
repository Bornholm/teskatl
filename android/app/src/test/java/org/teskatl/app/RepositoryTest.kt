package org.teskatl.app

import java.io.File
import java.nio.file.Files
import java.time.LocalDate
import java.time.ZoneId
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.receivedFile
import org.teskatl.app.model.SessionRef

// Règles du dépôt factice que l'interface promet à l'utilisateur.
class RepositoryTest {
    private val now = LocalDate.of(2026, 12, 21).atTime(14, 46, 24).atZone(ZoneId.of("Europe/Paris")).toInstant()
    private val site = SessionRef(Demo.STATION, "s-site-51be")
    private val backups = SessionRef(Demo.SERVER, "s-backups-08d3")

    private fun TestScope.repo() = FakeTeskatlRepository(backgroundScope, clock = { now }, chunkDelayMs = 10)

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

    @Test
    fun receivedFileStaysInsideItsDirectory() {
        val dir = Files.createTempDirectory("received").toFile()
        try {
            assertEquals(File(dir, "rapport.md").canonicalFile, receivedFile(dir, "rapport.md"))
            // Le nom est réduit à son nom de base, séparateurs compris.
            assertEquals(File(dir, "dossier.txt").canonicalFile, receivedFile(dir, "sous/dossier.txt"))
            assertEquals(File(dir, "dossier.txt").canonicalFile, receivedFile(dir, "sous\\dossier.txt"))
            assertEquals(File(dir, "passwd").canonicalFile, receivedFile(dir, "/etc/passwd"))
            // Une remontée, un nom vide ou spécial, le caractère nul : refus.
            assertNull(receivedFile(dir, "../secret.txt"))
            assertNull(receivedFile(dir, "a/../../secret.txt"))
            assertNull(receivedFile(dir, "..\\secret.txt"))
            assertNull(receivedFile(dir, ".."))
            assertNull(receivedFile(dir, "."))
            assertNull(receivedFile(dir, ""))
            assertNull(receivedFile(dir, "nul\u0000.txt"))
            // Un lien symbolique qui sort du répertoire est refusé.
            val outside = Files.createTempDirectory("outside").toFile()
            Files.createSymbolicLink(File(dir, "lien").toPath(), outside.toPath())
            assertNull(receivedFile(dir, "lien"))
            outside.deleteRecursively()
        } finally {
            dir.deleteRecursively()
        }
    }
}
