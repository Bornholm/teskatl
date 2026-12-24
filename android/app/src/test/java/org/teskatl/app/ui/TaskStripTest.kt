package org.teskatl.app.ui

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.teskatl.app.model.Task
import org.teskatl.app.model.TaskStatus
import org.teskatl.app.model.ThemeChoice
import org.teskatl.app.ui.conversation.TaskStrip
import org.teskatl.app.ui.theme.TeskatlTheme

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "fr")
class TaskStripTest {
    @get:Rule
    val rule = createComposeRule()

    // Une tâche reste : la ligne est là. Tout est fait : elle disparaît, et
    // revient si l'agent ajoute une tâche.
    @Test
    fun finishedListLeavesTheScreen() {
        val lire = Task("1", "Lire", TaskStatus.COMPLETED)
        var tasks by mutableStateOf(listOf(lire, Task("2", "Écrire", TaskStatus.PENDING)))
        rule.setContent { TeskatlTheme(ThemeChoice.DARK) { TaskStrip(tasks) } }
        rule.onNodeWithText("Tâches 1/2").assertExists()
        tasks = tasks.map { it.copy(status = TaskStatus.COMPLETED) }
        rule.waitForIdle()
        rule.onNodeWithText("Tâches", substring = true).assertDoesNotExist()
        tasks = tasks + Task("3", "Relire", TaskStatus.PENDING)
        rule.waitForIdle()
        rule.onNodeWithText("Tâches 2/3").assertExists()
    }
}
