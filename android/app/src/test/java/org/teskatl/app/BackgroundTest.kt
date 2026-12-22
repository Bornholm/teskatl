package org.teskatl.app

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.time.Instant
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.teskatl.app.background.Background
import org.teskatl.app.background.ServiceCommand
import org.teskatl.app.background.StopReason
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Machine
import org.teskatl.app.model.Settings

// Démarrage et arrêt du service d'arrière-plan d'après les réglages, les
// machines appairées et les arrêts imposés.
@OptIn(ExperimentalCoroutinesApi::class)
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class BackgroundTest {
    private val t0 = Instant.parse("2026-12-22T09:00:00Z")

    private class Repo(base: TeskatlRepository) : TeskatlRepository by base {
        val machineList = MutableStateFlow<List<Machine>>(emptyList())
        val settingsState = MutableStateFlow(Settings())
        override val machines: Flow<List<Machine>> = machineList
        override val settings: Flow<Settings> = settingsState
    }

    @Test
    fun startsInForegroundAndStaysStoppedUntilTheNextOpening() = runTest {
        val repo = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
        val foreground = MutableStateFlow(true)
        val running = MutableStateFlow(false)
        val commands = mutableListOf<ServiceCommand>()
        val bg = Background(ApplicationProvider.getApplicationContext<Context>(), repo, backgroundScope, foreground, running) { c ->
            commands += c
            running.value = c == ServiceCommand.START
        }
        bg.start()
        runCurrent()
        // Rien à suivre : rien ne démarre.
        assertEquals(emptyList<ServiceCommand>(), commands)

        repo.machineList.value = listOf(Machine("m1", "Poste", "poste", pairedAt = t0, connection = ConnectionState.CONNECTED_DIRECT))
        runCurrent()
        assertEquals(listOf(ServiceCommand.START), commands)

        // Échéance imposée par Android : arrêt, sans reprise en arrière-plan.
        foreground.value = false
        bg.stoppedBy(StopReason.TIMEOUT)
        runCurrent()
        assertEquals(listOf(ServiceCommand.START, ServiceCommand.STOP), commands)
        assertEquals(StopReason.TIMEOUT, bg.stopped.value)

        // Prochaine ouverture : le suivi reprend.
        foreground.value = true
        runCurrent()
        assertEquals(listOf(ServiceCommand.START, ServiceCommand.STOP, ServiceCommand.START), commands)
        assertEquals(null, bg.stopped.value)

        // Réglage coupé : arrêt.
        repo.settingsState.value = Settings(keepInBackground = false)
        runCurrent()
        assertEquals(ServiceCommand.STOP, commands.last())
    }

    // Démarrage refusé par Android : rien ne change dans les entrées, il est
    // retenté à la demande (autorisation de notifier accordée).
    @Test
    fun refusedStartIsRetried() = runTest {
        val repo = Repo(FakeTeskatlRepository(backgroundScope, clock = { t0 }))
        val running = MutableStateFlow(false)
        val commands = mutableListOf<ServiceCommand>()
        // Le service ne démarre jamais : running reste faux.
        val bg = Background(ApplicationProvider.getApplicationContext<Context>(), repo, backgroundScope, MutableStateFlow(true), running) { commands += it }
        bg.start()
        repo.machineList.value = listOf(Machine("m1", "Poste", "poste", pairedAt = t0, connection = ConnectionState.CONNECTED_DIRECT))
        runCurrent()
        assertEquals(listOf(ServiceCommand.START), commands)
        bg.retry()
        runCurrent()
        assertEquals(listOf(ServiceCommand.START, ServiceCommand.START), commands)
        // Le service tourne : une relance ne le redémarre pas.
        running.value = true
        runCurrent()
        bg.retry()
        runCurrent()
        assertEquals(2, commands.size)
    }
}
