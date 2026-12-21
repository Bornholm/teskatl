package org.teskatl.app.screenshots

import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.ui.conversation.ConversationActions
import org.teskatl.app.ui.conversation.ConversationScreen
import org.teskatl.app.ui.conversation.UiMessage
import org.teskatl.app.ui.share.ShareScreen
import org.teskatl.app.ui.share.ShareUiState

// Un import qui échoue se dit : dans l'écran de partage, et dans la
// conversation quand le fichier vient du sélecteur.
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = Shots.QUALIFIERS)
class ImportFailureTest {
    @get:Rule
    val rule = createComposeRule()

    @Before
    fun setUp() = Shots.setUp()

    @Test
    fun shareScreenReportsFailedImports() {
        val ok = AttachmentSource("/x/outgoing/1/a.png", "a.png", 12, "image/png")
        Shots.capture(rule, "share_import_failed") {
            ShareScreen(ShareUiState(emptyList(), true), listOf(ok), tooLarge = 1, unreadable = 2, onCancel = {}, onContinue = {})
        }
        rule.onNodeWithText("1 fichier dépasse la taille maximale (25 Mo) et n'a pas été joint.", substring = true).assertExists()
        rule.onNodeWithText("2 fichiers n'ont pas pu être lus.", substring = true).assertExists()
    }

    @Test
    @Config(qualifiers = "en-w390dp-h844dp-xxhdpi")
    fun conversationReportsFailedImportsInEnglish() {
        val state = Shots.conversation(Shots.SITE).copy(message = UiMessage.ImportFailed(tooLarge = 0, unreadable = 1))
        Shots.capture(rule, "conversation_import_failed_en") { ConversationScreen(state, 10_000_000, ConversationActions()) }
        rule.onNodeWithText("1 file could not be read.", substring = true).assertExists()
    }
}
