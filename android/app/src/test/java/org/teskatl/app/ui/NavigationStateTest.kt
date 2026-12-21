package org.teskatl.app.ui

import android.os.Bundle
import org.robolectric.Shadows.shadowOf
import java.io.ByteArrayInputStream
import androidx.test.core.app.ApplicationProvider
import android.os.Looper
import android.net.Uri
import android.content.Intent
import android.content.Context
import android.app.Application
import android.os.Parcel
import androidx.lifecycle.SavedStateHandle
import androidx.test.core.app.ActivityScenario
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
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

    private fun waitFor(what: String, cond: () -> Boolean) {
        val end = System.currentTimeMillis() + 5_000
        while (!cond()) {
            check(System.currentTimeMillis() < end) { "attente : $what" }
            Thread.sleep(10)
            shadowOf(Looper.getMainLooper()).idle()
        }
    }

    private fun shareIntent(uri: Uri) = Intent(ApplicationProvider.getApplicationContext(), MainActivity::class.java)
        .setAction(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_STREAM, uri)

    // Un partage reçu juste avant une rotation aboutit quand même, une fois.
    @Test
    fun shareSurvivesRecreationDuringImport() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val uri = Uri.parse("content://org.example.share/doc/7")
        // La copie attend la rotation : celle-ci survient pendant la copie.
        val rotated = java.util.concurrent.CountDownLatch(1)
        val slow = object : java.io.InputStream() {
            val data = ByteArrayInputStream("partagé".toByteArray())
            override fun read(): Int {
                rotated.await()
                return data.read()
            }
        }
        shadowOf(context.contentResolver).registerInputStream(uri, slow)
        ActivityScenario.launch<MainActivity>(shareIntent(uri)).use { s ->
            s.onActivity { assertTrue(it.navigator.stack.none { e -> e.screen is Screen.Share }) }
            s.recreate()
            rotated.countDown()
            var nav: Navigator? = null
            s.onActivity { nav = it.navigator }
            waitFor("écran de partage") { nav!!.stack.any { it.screen is Screen.Share } }
            val shares = nav!!.stack.map { it.screen }.filterIsInstance<Screen.Share>()
            assertEquals(1, shares.size)
            assertEquals(1, shares.single().sources.size)
        }
    }

    // Le processus meurt pendant la copie : elle reprend à la restauration.
    @Test
    fun pendingShareResumesAfterProcessDeath() {
        val context = ApplicationProvider.getApplicationContext<Application>()
        val uri = Uri.parse("content://org.example.share/doc/8")
        shadowOf(context.contentResolver).registerInputStream(uri, ByteArrayInputStream("repris".toByteArray()))
        val vm = NavViewModel(context, SavedStateHandle(mapOf(NavViewModel.PENDING to arrayListOf(uri.toString()))))
        waitFor("reprise") { vm.nav.top.screen is Screen.Share }
        assertEquals("repris", java.io.File((vm.nav.top.screen as Screen.Share).sources.single().path).readText())
    }

    // L'état enregistré ne porte que des clés relatives au répertoire des
    // copies ; à la restauration, une copie disparue est retirée, et un
    // partage sans plus rien à envoyer est retiré de la pile.
    @Test
    fun savedStateKeepsRelativeKeysAndDropsMissingCopies() {
        val base = kotlin.io.path.createTempDirectory("outgoing").toFile()
        try {
            fun copy(n: String) = java.io.File(base, "box-$n/$n").apply { parentFile!!.mkdirs(); writeText(n) }
                .let { AttachmentSource(it.absolutePath, n, 1, null) }
            val a = copy("a")
            val b = copy("b")
            val c = copy("c")
            val nav = Navigator(Screen.Machines)
            nav.push(Screen.Conversation(site, listOf(a, b)))
            nav.push(Screen.Share(listOf(c)))
            val saved = throughParcel(nav.saveState(base))
            val strings = saved.keySet().flatMap { k -> saved.getStringArrayList(k).orEmpty() }
            assertTrue(strings.none { it.contains(base.absolutePath) })

            java.io.File(b.path).delete()
            java.io.File(c.path).delete()
            val back = Navigator.restore(saved, base)!!
            assertEquals(listOf(Screen.Machines, Screen.Conversation(site, listOf(a))), back.stack.map { it.screen })
        } finally {
            base.deleteRecursively()
        }
    }
}
