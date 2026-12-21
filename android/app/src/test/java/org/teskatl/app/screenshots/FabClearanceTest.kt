package org.teskatl.app.screenshots

import androidx.compose.ui.test.getUnclippedBoundsInRoot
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
        val machines = Shots.world.machines
        Shots.capture(rule, "machines_scrolled_end") {
            MachinesScreen(MachinesUiState(machines, loaded = true), {}, {}, {}, {}, {})
        }
        rule.onNode(hasScrollToIndexAction()).performScrollToIndex(machines.lastIndex)
        rule.waitForIdle()
        val action = rule.onNodeWithText("Appairer à nouveau").getUnclippedBoundsInRoot()
        val fab = rule.onNodeWithText("Ajouter une machine").getUnclippedBoundsInRoot()
        // Bas de la carte (bouton + marge intérieure de 24 dp) au-dessus du
        // bouton flottant, avec au moins 16 dp d'écart.
        assertTrue("action ${action.bottom} / fab ${fab.top}", action.bottom + 24.dp + 16.dp <= fab.top)
    }
}
