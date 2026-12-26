package org.teskatl.app.ui

import android.content.ClipboardManager
import android.content.Context
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.test.click
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performTouchInput
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.model.MessageStatus
import org.teskatl.app.model.Origin
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.ui.conversation.AgentMessageView
import org.teskatl.app.ui.conversation.UserMessageView
import org.teskatl.app.ui.theme.TeskatlTheme
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "fr")
class CopyMessageTest {
    @get:Rule
    val rule = createComposeRule()

    private val clipboard = ApplicationProvider.getApplicationContext<Context>().getSystemService(ClipboardManager::class.java)

    private fun user(text: String) = TimelineItem.UserMessage(text, text, emptyList(), Origin.LocalUi, null, null)

    @Test
    fun longPressCopiesTheWholeMessage() {
        var copied = 0
        val opened = mutableListOf<String>()
        val handler = object : UriHandler {
            override fun openUri(uri: String) {
                opened += uri
            }
        }
        rule.setContent {
            CompositionLocalProvider(LocalUriHandler provides handler) {
                TeskatlTheme(ThemeChoice.DARK) {
                    Column {
                        UserMessageView(user("Vérifie AGENTS.md\net le reste"), false, {}, {}, onCopied = { copied++ })
                        UserMessageView(user("https://example.org/pull/412"), false, {}, {}, onCopied = { copied++ })
                        AgentMessageView(TimelineItem.AgentMessage("a", "C'est **fait**.", MessageStatus.COMPLETE, Instant.EPOCH, null)) { copied++ }
                    }
                }
            }
        }
        fun copy(shown: String): String {
            rule.onNodeWithText(shown, substring = true).performTouchInput { longClick() }
            rule.waitForIdle()
            return clipboard.primaryClip!!.getItemAt(0).text.toString()
        }
        assertEquals("Vérifie AGENTS.md\net le reste", copy("Vérifie"))
        assertEquals("C'est **fait**.", copy("C'est"))
        assertEquals("https://example.org/pull/412", copy("example.org"))
        assertEquals(3, copied)
        assertEquals(emptyList<String>(), opened)

        // Un toucher ouvre toujours le lien ; un glissement ne copie rien.
        rule.onNodeWithText("example.org", substring = true).performTouchInput { click() }
        rule.onNodeWithText("Vérifie", substring = true).performTouchInput {
            down(center)
            moveBy(Offset(0f, 4 * viewConfiguration.touchSlop))
            advanceEventTime(2 * viewConfiguration.longPressTimeoutMillis)
            up()
        }
        rule.waitForIdle()
        assertEquals(listOf("https://example.org/pull/412"), opened)
        assertEquals(3, copied)
    }
}
