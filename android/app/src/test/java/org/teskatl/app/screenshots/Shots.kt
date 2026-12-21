package org.teskatl.app.screenshots

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.junit4.ComposeContentTestRule
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.util.Locale
import java.util.TimeZone
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import org.teskatl.app.conversation.TimelineBuilder
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.model.Machine
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.model.Transfer
import org.teskatl.app.ui.LocalNow
import org.teskatl.app.ui.LocalZone
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.TeskatlApp
import org.teskatl.app.ui.conversation.ConversationUiState
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.ui.theme.TeskatlTheme

// Contexte commun des captures : 14:46:24, heure de Paris, comme les
// maquettes, et les données de démonstration.
object Shots {
    val zone: ZoneId = ZoneId.of("Europe/Paris")
    val now: Instant = LocalDate.now(zone).atTime(14, 46, 24).atZone(zone).toInstant()

    const val QUALIFIERS = "fr-w390dp-h844dp-xxhdpi"

    fun setUp() {
        TimeZone.setDefault(TimeZone.getTimeZone(zone))
        Locale.setDefault(Locale.FRANCE)
    }

    val world by lazy { Demo.world(now) }

    fun ref(machine: String, session: String) = SessionRef(machine, session)

    val ATLAS = SessionRef(Demo.STATION, "s-atlas-a3f2")
    val CONSOLE = SessionRef(Demo.STATION, "s-console-9c41")
    val SITE = SessionRef(Demo.STATION, "s-site-51be")
    val OUTILS = SessionRef(Demo.STATION, "s-outils-e07a")
    val MIGRATION = SessionRef(Demo.STATION, "s-migration-2d18")
    val BACKUPS = SessionRef(Demo.SERVER, "s-backups-08d3")

    fun repo() = FakeTeskatlRepository(CoroutineScope(SupervisorJob() + Dispatchers.Main), clock = { now })

    // État de conversation construit à partir du journal de démonstration.
    fun conversation(
        ref: SessionRef,
        session: (Session) -> Session = { it },
        machine: (Machine) -> Machine = { it },
        network: NetworkState = NetworkState.ONLINE,
        text: String = "",
        attachments: List<Transfer> = emptyList(),
        queued: Int = 0,
        upTo: Int = Int.MAX_VALUE,
    ): ConversationUiState {
        val w = world
        val b = TimelineBuilder()
        w.journals.getValue(ref).take(upTo).forEach(b::apply)
        val tl = b.build(w.commands.filter { it.ref == ref }, w.transfers.filter { it.machineId == ref.machineId && it.sessionId == ref.sessionId })
        return ConversationUiState(
            loaded = true,
            session = session(w.sessions.first { it.ref == ref }),
            machine = machine(w.machines.first { it.id == ref.machineId }),
            network = network,
            timeline = tl,
            text = text,
            attachments = attachments,
            queued = queued,
        )
    }

    fun capture(rule: ComposeContentTestRule, name: String, theme: ThemeChoice = ThemeChoice.DARK, content: @Composable () -> Unit) {
        rule.setContent {
            CompositionLocalProvider(LocalZone provides zone, LocalNow provides now) {
                TeskatlTheme(theme) {
                    Box(Modifier.fillMaxSize().background(Teskatl.colors.surface)) { content() }
                }
            }
        }
        rule.waitForIdle()
        rule.onRoot().captureRoboImage("src/test/screenshots/$name.png")
    }

    fun app(rule: ComposeContentTestRule, name: String, vararg screens: Screen, theme: ThemeChoice = ThemeChoice.DARK) {
        val r = repo()
        val nav = Navigator(screens.first())
        screens.drop(1).forEach(nav::push)
        capture(rule, name, theme) { TeskatlApp(r, nav, fixedNow = now) }
    }
}
