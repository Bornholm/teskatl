package org.teskatl.app.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.UriHandler
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performFirstLinkClick
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.markdown.LinkedText
import org.teskatl.app.markdown.MarkdownView
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.ui.theme.TeskatlTheme

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "fr")
class LinksTest {
    @get:Rule
    val rule = createComposeRule()

    @Test
    fun rawAddressesOpen() {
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
                        MarkdownView("https://example.org/pull/412", streaming = false)
                        LinkedText("Relis http://example.org/b.", Teskatl.type.message, Teskatl.colors.onSurface)
                    }
                }
            }
        }
        rule.onNodeWithText("https://example.org/pull/412").performClick()
        rule.onNodeWithText("Relis", substring = true).performFirstLinkClick()
        assertEquals(listOf("https://example.org/pull/412", "http://example.org/b"), opened)
    }
}
