package org.teskatl.app.ui

import androidx.compose.runtime.saveable.SaverScope
import androidx.compose.ui.test.assertHeightIsAtLeast
import androidx.compose.ui.test.assertIsFocused
import androidx.compose.ui.test.assertIsNotFocused
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isToggleable
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import com.github.takahirom.roborazzi.captureRoboImage
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.teskatl.app.data.Demo
import org.teskatl.app.model.Agent
import org.teskatl.app.model.LocalPrompt
import org.teskatl.app.model.PromptKind
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionState
import org.teskatl.app.screenshots.Shots
import org.teskatl.app.ui.sessions.Activity
import org.teskatl.app.ui.sessions.SessionFilter
import org.teskatl.app.ui.sessions.SessionsUiState
import org.teskatl.app.ui.sessions.agents
import org.teskatl.app.ui.sessions.matching
import org.teskatl.app.ui.sessions.showsChips

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = Shots.QUALIFIERS)
class SessionFilterTest {
    @get:Rule
    val rule = createAndroidComposeRule<androidx.activity.ComponentActivity>()

    @Before
    fun setUp() = Shots.setUp()

    private fun session(id: String, dir: String, agent: String = "claude-code", state: SessionState = SessionState.IDLE, title: String? = null) =
        Session("m", id, Agent(agent), emptySet(), dir, model = "acme/large-3", title = title, state = state, lastActivity = Instant.EPOCH)

    @Test
    fun textLooksEverywhereWithoutCaseOrAccents() {
        val s = session("s-9d0e", "/home/me/workspace/lightness", title = "Démo du Relais")
        for (t in listOf("demo", "RELAIS démo", "  lightness ", "claude", "large", "9d0e", "", "   ")) assertTrue(t, SessionFilter(t).accepts(s))
        for (t in listOf("chronik", "demo chronik")) assertFalse(t, SessionFilter(t).accepts(s))
        assertFalse(SessionFilter("  ").isActive)
        assertFalse(SessionFilter("").isActive)
    }

    @Test
    fun activityFollowsWhatTheCardSays() {
        val prompt = LocalPrompt(PromptKind.CONFIRM, "?")
        val waits = session("a", "/a", state = SessionState.RUNNING).copy(localPrompt = prompt)
        assertTrue(SessionFilter(activity = Activity.WAITS_FOR_YOU).accepts(waits))
        assertFalse(SessionFilter(activity = Activity.RUNNING).accepts(waits))
        assertTrue(SessionFilter(activity = Activity.WAITS_FOR_YOU).accepts(session("b", "/b", state = SessionState.AWAITING_APPROVAL)))
        assertTrue(SessionFilter(activity = Activity.IDLE).accepts(session("c", "/c")))
        for (st in listOf(SessionState.UNAVAILABLE, SessionState.ENDED)) for (a in Activity.entries) {
            assertFalse(SessionFilter(activity = a).accepts(session("d", "/d", state = st).copy(localPrompt = prompt)))
        }
    }

    @Test
    fun criteriaAddUp() {
        val all = SessionsUiState(
            active = listOf(session("1", "/a"), session("2", "/b", "pi"), session("3", "/a", "pi", SessionState.RUNNING)),
            ended = listOf(session("4", "/a", "pi", SessionState.ENDED)),
        )
        val pi = all.matching(SessionFilter(agent = "pi"))
        assertEquals(listOf("2", "3"), pi.active.map { it.id })
        assertEquals(listOf("4"), pi.ended.map { it.id })
        assertEquals(listOf("3"), all.matching(SessionFilter("/a", "pi", Activity.RUNNING)).active.map { it.id })
    }

    @Test
    fun chipsOnlyWhereTheyHelp() {
        val few = SessionsUiState(active = listOf(session("1", "/a"), session("2", "/b", "pi")))
        assertFalse(few.showsChips(SessionFilter()))
        // Un filtre posé reste visible quand la liste raccourcit ou que son
        // agent n'a plus de session.
        assertTrue(few.showsChips(SessionFilter(agent = "codex")))
        assertEquals(listOf("claude-code", "codex", "pi"), few.agents(SessionFilter(agent = "codex")))
        val one = SessionsUiState(active = List(6) { session("$it", "/$it") })
        assertTrue(one.showsChips(SessionFilter()))
        assertEquals(emptyList<String>(), one.agents(SessionFilter()))
    }

    @Test
    fun filterIsSaved() {
        val scope = SaverScope { true }
        for (f in listOf(SessionFilter(), SessionFilter("", "pi"), SessionFilter("x", null, Activity.RUNNING))) {
            assertEquals(f, SessionFilter.Saver.restore(with(SessionFilter.Saver) { scope.save(f) }!!))
        }
    }

    private fun chip(label: String) = rule.onNode(isToggleable() and hasText(label))

    @Test
    fun filterFromTheList() {
        val r = Shots.repo()
        val nav = Navigator(Screen.Machines).apply { push(Screen.Sessions(Demo.STATION)) }
        Shots.capture(rule, "sessions_filtered") { TeskatlApp(r, nav, fixedNow = Shots.now) }
        val opencode = Shots.world.sessions.first { it.machineId == Demo.STATION && it.workingDirectory.endsWith("console-web") }.agent.name
        chip(opencode).assertHeightIsAtLeast(48.dp).assertIsOff().performClick()
        rule.waitForIdle()
        chip(opencode).assertIsOn()
        rule.onNodeWithText("Actives · 2 sur 4").assertExists()
        rule.onNodeWithText("atlas-api").assertDoesNotExist()
        rule.onNodeWithText("Terminées · 1").assertExists()
        rule.onRoot().captureRoboImage("src/test/screenshots/sessions_filtered.png")

        // Le filtre tient à l'aller et retour vers une conversation.
        rule.onNodeWithText("console-web").performClick()
        rule.waitForIdle()
        rule.runOnIdle { nav.pop() }
        rule.waitForIdle()
        chip(opencode).assertIsOn().performClick()
        rule.onNodeWithText("Actives").assertExists()

        chip("À répondre").performScrollTo().performClick()
        rule.onNodeWithText("Actives · 1 sur 4").assertExists()
        rule.onNodeWithText("atlas-api").assertExists()

        // Quitter la machine rend la liste entière.
        rule.runOnIdle { nav.pop(); nav.push(Screen.Sessions(Demo.STATION)) }
        rule.waitForIdle()
        chip("À répondre").assertIsOff()
        rule.onNodeWithText("Actives").assertExists()
    }

    // Les sessions disparaissent sous un filtre : un seul message.
    @Test
    fun noSessionLeft() {
        val machine = Shots.world.machines.first { it.id == Demo.STATION }
        rule.setContent {
            org.teskatl.app.ui.theme.TeskatlTheme(org.teskatl.app.model.ThemeChoice.DARK) {
                org.teskatl.app.ui.sessions.SessionsScreen(SessionsUiState(machine, loaded = true), {}, {}, {}, {}, filter = SessionFilter(agent = "pi"))
            }
        }
        rule.onNode(hasText("Aucune session sur cette machine", substring = true)).assertExists()
        rule.onNodeWithText("Aucune session active ne correspond.").assertDoesNotExist()
        chip("pi").assertIsOn()
    }

    @Test
    fun searchFromTheList() {
        val r = Shots.repo()
        val nav = Navigator(Screen.Machines).apply { push(Screen.Sessions(Demo.STATION)) }
        Shots.capture(rule, "sessions_search") { TeskatlApp(r, nav, fixedNow = Shots.now) }
        rule.onNodeWithContentDescription("Chercher une session").performClick()
        rule.waitForIdle()
        val field = rule.onNodeWithContentDescription("Chercher une session")
        field.assertIsFocused().performTextInput("console")
        rule.onNodeWithText("Actives · 1 sur 4").assertExists()
        rule.onNodeWithText("atlas-api").assertDoesNotExist()
        rule.onRoot().captureRoboImage("src/test/screenshots/sessions_search.png")

        rule.onNodeWithText("console-web").performClick()
        rule.waitForIdle()
        rule.runOnIdle { nav.pop() }
        rule.waitForIdle()
        rule.onNodeWithContentDescription("Chercher une session").assertIsNotFocused().performTextInput("zzz")
        rule.onNodeWithText("Aucune session active ne correspond.").assertExists()

        // Retour ferme la recherche avant de quitter l'écran.
        rule.runOnUiThread { rule.activity.onBackPressedDispatcher.onBackPressed() }
        rule.waitForIdle()
        assertEquals(Screen.Sessions(Demo.STATION), nav.top.screen)
        rule.onNodeWithText("Actives").assertExists()
        rule.onNodeWithText("atlas-api").assertExists()
    }
}
