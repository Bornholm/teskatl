package org.teskatl.app.ui

import android.os.Bundle
import android.os.Parcel
import androidx.lifecycle.SavedStateHandle
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertSame
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.teskatl.app.MainActivity
import org.teskatl.app.data.Demo
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.SessionRef

// La pile de navigation survit à une rotation (même ViewModel) et à une
// recréation de processus (état enregistré).
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class NavigationStateTest {
    private val site = SessionRef(Demo.STATION, "s-site-51be")

    private val screens = listOf(
        Screen.Machines,
        Screen.Sessions(Demo.STATION),
        Screen.Conversation(site, listOf(AttachmentSource("file:///data/x/a.png", "a.png", 12, "image/png"), AttachmentSource("file:///b", "b", 0, null))),
        Screen.ToolDetail(site, "call_1"),
        Screen.Approval(site, "a-1"),
        Screen.Files(site),
        Screen.Queue,
        Screen.Settings,
        Screen.MachineSettings(Demo.SERVER),
        Screen.Pairing(null),
        Screen.Pairing("tk://pair?x=1"),
        Screen.AccessDenied(Demo.OFFICE),
        Screen.Share(listOf(AttachmentSource("file:///c", "c.txt", 3, "text/plain")), tooLarge = 1, unreadable = 2),
    )

    private fun throughParcel(b: Bundle): Bundle {
        val p = Parcel.obtain()
        try {
            b.writeToParcel(p, 0)
            p.setDataPosition(0)
            return Bundle.CREATOR.createFromParcel(p).also { it.classLoader = javaClass.classLoader }
        } finally {
            p.recycle()
        }
    }

    @Test
    fun everyScreenSurvivesSavedState() {
        val nav = Navigator(screens.first())
        screens.drop(1).forEach(nav::push)
        val back = Navigator.restore(throughParcel(nav.saveState()))!!
        assertEquals(screens, back.stack.map { it.screen })
        assertEquals(nav.stack.map { it.id }, back.stack.map { it.id })
        back.push(Screen.Queue)
        assertEquals(nav.stack.last().id + 1, back.stack.last().id)
    }

    @Test
    fun viewModelRestoresFromSavedStateHandle() {
        val nav = Navigator(Screen.Machines)
        nav.push(Screen.Sessions(Demo.STATION))
        nav.push(Screen.Conversation(site))
        val vm = NavViewModel(androidx.test.core.app.ApplicationProvider.getApplicationContext(), SavedStateHandle(mapOf(NavViewModel.KEY to throughParcel(nav.saveState()))))
        assertEquals(nav.stack.map { it.screen }, vm.nav.stack.map { it.screen })
    }

    @Test
    fun stackSurvivesActivityRecreation() {
        ActivityScenario.launch(MainActivity::class.java).use { s ->
            var before: Navigator? = null
            s.onActivity {
                it.navigator.push(Screen.Sessions(Demo.STATION))
                it.navigator.push(Screen.Conversation(site))
                before = it.navigator
            }
            s.recreate()
            s.onActivity {
                assertSame(before, it.navigator)
                assertEquals(listOf(Screen.Machines, Screen.Sessions(Demo.STATION), Screen.Conversation(site)), it.navigator.stack.map { e -> e.screen })
            }
        }
    }

    // Un partage abandonné libère ses copies ; un partage poursuivi les
    // confie à la conversation, puis au dépôt.
    @Test
    fun abandonedShareDiscardsItsCopies() {
        val a = AttachmentSource("/o/1/a", "a", 1, null)
        val b = AttachmentSource("/o/2/b", "b", 1, null)
        val dropped = mutableListOf<AttachmentSource>()
        val nav = Navigator(Screen.Machines).also { it.onDiscard = { l -> dropped += l } }

        nav.push(Screen.Share(listOf(a)))
        nav.pop()
        assertEquals(listOf(a), dropped)

        dropped.clear()
        nav.push(Screen.Share(listOf(b)))
        nav.openConversation(site, listOf(b))
        assertEquals(emptyList<AttachmentSource>(), dropped)
        // La conversation a joint les fichiers : ils sont au dépôt.
        nav.popToRoot()
        assertEquals(emptyList<AttachmentSource>(), dropped)

        nav.push(Screen.Settings)
        nav.push(Screen.Share(listOf(a, b)))
        nav.popToRoot()
        assertEquals(listOf(a, b), dropped)
    }
}
