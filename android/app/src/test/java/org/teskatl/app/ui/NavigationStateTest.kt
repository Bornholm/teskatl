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
        Screen.Relays,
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
        val vm = NavViewModel(context, SavedStateHandle(mapOf(NavViewModel.PENDING to Bundle().apply { putStringArrayList("lot", arrayListOf(uri.toString())) })))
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

    // Une entrée illisible est seule écartée ; la liste des machines reste
    // en bas de la pile.
    @Test
    fun restoreDropsOnlyDamagedEntries() {
        val nav = Navigator(Screen.Machines)
        nav.push(Screen.Sessions(Demo.STATION))
        nav.push(Screen.Conversation(site))
        nav.push(Screen.Files(site))
        val saved = throughParcel(nav.saveState())
        saved.putStringArrayList("s2", arrayListOf("Inconnu", "x"))
        assertEquals(listOf(Screen.Machines, Screen.Sessions(Demo.STATION), Screen.Files(site)), Navigator.restore(saved)!!.stack.map { it.screen })

        saved.putStringArrayList("s0", arrayListOf("Conversation"))
        val back = Navigator.restore(saved)!!
        assertEquals(listOf(Screen.Machines, Screen.Sessions(Demo.STATION), Screen.Files(site)), back.stack.map { it.screen })
        assertEquals(back.stack.size, back.stack.map { it.id }.toSet().size)
    }

    // Deux partages rapprochés : la fin de l'un ne fait pas oublier l'autre,
    // encore en cours, et chacun ouvre son écran de partage.
    @Test
    fun closeSharesKeepTheirOwnPendingBatch() {
        val context = ApplicationProvider.getApplicationContext<Application>()
        val slowUri = Uri.parse("content://org.example.share/doc/20")
        val fastUri = Uri.parse("content://org.example.share/doc/21")
        val release = java.util.concurrent.CountDownLatch(1)
        shadowOf(context.contentResolver).registerInputStream(slowUri, object : java.io.InputStream() {
            val data = ByteArrayInputStream("lent".toByteArray())
            override fun read(): Int {
                release.await()
                return data.read()
            }
        })
        shadowOf(context.contentResolver).registerInputStream(fastUri, ByteArrayInputStream("rapide".toByteArray()))
        val handle = SavedStateHandle()
        val vm = NavViewModel(context, handle)
        vm.importShared(listOf(slowUri))
        vm.importShared(listOf(fastUri))
        waitFor("partage rapide") { vm.nav.stack.any { it.screen is Screen.Share } }
        val left = handle.get<Bundle>(NavViewModel.PENDING)!!
        assertEquals(listOf(listOf(slowUri.toString())), left.keySet().map { left.getStringArrayList(it) })
        release.countDown()
        waitFor("partage lent") { vm.nav.stack.count { it.screen is Screen.Share } == 2 }
        assertTrue(handle.get<Bundle>(NavViewModel.PENDING)!!.isEmpty)
    }

    // L'intent de lancement, rendu de nouveau à l'activité recréée, n'est
    // importé qu'une fois ; un autre partage l'est.
    @Test
    fun launchShareImportedOnce() {
        val context = ApplicationProvider.getApplicationContext<Application>()
        val a = Uri.parse("content://org.example.share/doc/30")
        val b = Uri.parse("content://org.example.share/doc/31")
        shadowOf(context.contentResolver).registerInputStream(a, ByteArrayInputStream("a".toByteArray()))
        shadowOf(context.contentResolver).registerInputStream(b, ByteArrayInputStream("b".toByteArray()))
        val vm = NavViewModel(context, SavedStateHandle())
        vm.importShared(listOf(a))
        waitFor("premier partage") { vm.nav.stack.count { it.screen is Screen.Share } == 1 }
        vm.importShared(listOf(a), redelivered = true)
        vm.importShared(listOf(b))
        waitFor("second partage") { vm.nav.stack.count { it.screen is Screen.Share } == 2 }
        Thread.sleep(100)
        shadowOf(Looper.getMainLooper()).idle()
        assertEquals(2, vm.nav.stack.count { it.screen is Screen.Share })
    }

    // Recréée après un partage abouti, l'activité ne le réimporte pas.
    @Test
    fun recreatedActivityDoesNotImportLaunchShareAgain() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val uri = Uri.parse("content://org.example.share/doc/32")
        shadowOf(context.contentResolver).registerInputStream(uri, ByteArrayInputStream("une fois".toByteArray()))
        ActivityScenario.launch<MainActivity>(shareIntent(uri)).use { s ->
            var nav: Navigator? = null
            s.onActivity { nav = it.navigator }
            waitFor("écran de partage") { nav!!.stack.any { it.screen is Screen.Share } }
            s.recreate()
            s.onActivity { nav = it.navigator }
            Thread.sleep(100)
            shadowOf(Looper.getMainLooper()).idle()
            assertEquals(1, nav!!.stack.count { it.screen is Screen.Share })
        }
    }

    // Un nouveau partage du même contenu, après celui du lancement, est
    // importé : seule la redélivrance de l'intent d'origine est écartée.
    @Test
    fun sameContentSharedAgainIsImported() {
        val context = ApplicationProvider.getApplicationContext<Application>()
        val a = Uri.parse("content://org.example.share/doc/33")
        shadowOf(context.contentResolver).registerInputStream(a, ByteArrayInputStream("a".toByteArray()))
        val vm = NavViewModel(context, SavedStateHandle())
        vm.importShared(listOf(a))
        waitFor("premier partage") { vm.nav.stack.count { it.screen is Screen.Share } == 1 }
        shadowOf(context.contentResolver).registerInputStream(a, ByteArrayInputStream("a".toByteArray()))
        vm.importShared(listOf(a))
        waitFor("second partage") { vm.nav.stack.count { it.screen is Screen.Share } == 2 }
    }
}
