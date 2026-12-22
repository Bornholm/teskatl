package org.teskatl.app.data

import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Settings
import org.teskatl.app.model.ThemeChoice

// Les données propres à l'application survivent au redémarrage, et un
// fichier abîmé n'empêche pas de démarrer.
class AppStoreTest {
    private val ref = SessionRef("12D3KooWm", "s1")

    private fun <T> withStore(file: File, block: suspend (AppStore) -> T): T {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
        try {
            return runBlocking { block(AppStore.create(file, scope)) }
        } finally {
            scope.cancel()
            // DataStore n'autorise qu'une instance active par fichier.
            Thread.sleep(50)
        }
    }

    @Test
    fun dataSurvivesRestart() {
        val dir = kotlin.io.path.createTempDirectory("store").toFile()
        try {
            val file = File(dir, "app-data.json")
            withStore(file) { s ->
                s.saveDraft(ref, "brouillon")
                s.updateSettings { it.copy(theme = ThemeChoice.LIGHT, deviceName = "Lou", mutedSessions = setOf(ref)) }
                s.setMachineNotifications("12D3KooWm", false)
            }
            withStore(file) { s ->
                assertEquals("brouillon", s.draft(ref).first())
                val st = s.settings.first()
                assertEquals(ThemeChoice.LIGHT, st.theme)
                assertEquals("Lou", st.deviceName)
                assertEquals(setOf(ref), st.mutedSessions)
                assertEquals(setOf("12D3KooWm"), s.mutedMachines.first())
                s.forgetMachine("12D3KooWm")
                assertEquals("", s.draft(ref).first())
                assertTrue(s.settings.first().mutedSessions.isEmpty())
                assertTrue(s.mutedMachines.first().isEmpty())
            }
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun damagedFileFallsBackToDefaults() {
        val dir = kotlin.io.path.createTempDirectory("store").toFile()
        try {
            val file = File(dir, "app-data.json").apply { writeText("{ pas du json") }
            withStore(file) { s -> assertEquals(Settings(), s.settings.first()) }
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test
    fun sessionKeysRoundTrip() {
        assertEquals(ref, refOf(key(ref)))
        assertEquals(null, refOf("sans-séparateur"))
    }
}
