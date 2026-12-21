package org.teskatl.app.screenshots

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.onRoot
import com.github.takahirom.roborazzi.captureRoboImage
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.Decider
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.ui.conversation.ConversationActions
import org.teskatl.app.ui.conversation.ConversationScreen
import org.teskatl.app.ui.conversation.UiMessage
import org.teskatl.app.ui.LocalNow
import org.teskatl.app.ui.LocalZone
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.ui.theme.TeskatlTheme
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.teskatl.app.ui.machines.MachinesScreen
import org.teskatl.app.ui.machines.MachinesUiState

// Le bouton flottant ne cache jamais le dernier élément : en fin de liste,
// l'action de la dernière carte défile au-dessus, avec une marge.
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = Shots.QUALIFIERS)
class FabClearanceTest {
    @get:Rule
    val rule = createComposeRule()

    @Before
    fun setUp() = Shots.setUp()

    @Test
    fun lastCardScrollsAboveFab() {
        // Les cartes telles que l'application les montre, comptes compris.
        val machines = runBlocking { Shots.repo().machines.first() }
        rule.setContent {
            CompositionLocalProvider(LocalZone provides Shots.zone, LocalNow provides Shots.now) {
                TeskatlTheme(ThemeChoice.DARK) {
                    Box(Modifier.fillMaxSize().background(Teskatl.colors.surface)) {
                        MachinesScreen(MachinesUiState(machines, loaded = true), {}, {}, {}, {}, {})
                    }
                }
            }
        }
        rule.onNode(hasScrollToIndexAction()).performScrollToIndex(machines.lastIndex)
        rule.waitForIdle()
        rule.onRoot().captureRoboImage("src/test/screenshots/machines_scrolled_end.png")
        val action = rule.onNodeWithText("Appairer à nouveau").getUnclippedBoundsInRoot()
        val fab = rule.onNodeWithText("Ajouter une machine").getUnclippedBoundsInRoot()
        // Bas de la carte (bouton + marge intérieure de 24 dp) au-dessus du
        // bouton flottant, avec au moins 16 dp d'écart.
        assertTrue("action ${action.bottom} / fab ${fab.top}", action.bottom + 24.dp + 16.dp <= fab.top)
    }

    @Test
    fun messageDoesNotCoverLatestEvent() {
        val state = Shots.conversation(Shots.SITE).copy(message = UiMessage.LateDecision(ApprovalState.EXPIRED, Decider.Expiry))
        Shots.capture(rule, "conversation_message_clearance") { ConversationScreen(state, 10_000_000, ConversationActions()) }
        val latest = rule.onNodeWithText("La page d'accueil est en place", substring = true).getUnclippedBoundsInRoot()
        val snack = rule.onNodeWithText("Décision non appliquée", substring = true).getUnclippedBoundsInRoot()
        assertTrue("latest ${latest.bottom} / snack ${snack.top}", latest.bottom <= snack.top)
    }
}
