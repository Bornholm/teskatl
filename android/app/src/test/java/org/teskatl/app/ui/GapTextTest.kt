package org.teskatl.app.ui

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.screenshots.Shots
import org.teskatl.app.ui.conversation.GapView
import org.teskatl.app.ui.theme.TeskatlTheme

// Bornes d'un trou d'historique : jour et heure sans préposition, par des
// ressources propres à chaque langue.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class GapTextTest {
    @get:Rule
    val rule = createComposeRule()

    private fun show() {
        Shots.setUp()
        val now = Shots.now
        val zone = Shots.zone
        val day = now.atZone(zone).toLocalDate()
        val from = day.minusDays(1).atTime(22, 10).atZone(zone).toInstant()
        val to = day.atTime(8, 30).atZone(zone).toInstant()
        rule.setContent {
            CompositionLocalProvider(LocalZone provides zone, LocalNow provides now) {
                TeskatlTheme(org.teskatl.app.model.ThemeChoice.DARK) { GapView(TimelineItem.Gap("g", from, to)) }
            }
        }
    }

    @Test
    @Config(qualifiers = "fr")
    fun french() {
        show()
        rule.onNodeWithText("Les événements entre hier 22:10 et aujourd'hui 08:30 ne sont plus conservés par la machine.").assertExists()
    }

    @Test
    @Config(qualifiers = "en")
    fun english() {
        show()
        rule.onNodeWithText("Events between yesterday 22:10 and today 08:30 are no longer kept by the machine.").assertExists()
    }
}
