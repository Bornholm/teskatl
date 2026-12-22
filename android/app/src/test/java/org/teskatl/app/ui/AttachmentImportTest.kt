package org.teskatl.app.ui

import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.ByteArrayInputStream
import java.io.File
import java.io.IOException
import java.io.InputStream
import kotlin.coroutines.cancellation.CancellationException
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

// Un contenu partagé ou choisi est copié dans le stockage privé dès
// réception, tant que l'autorisation de lecture est valide : la pièce
// jointe ne dépend plus de l'URI de l'expéditeur. La copie est bornée, et
// une copie qui n'aboutit pas ne laisse rien.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AttachmentImportTest {
    private lateinit var dir: File

    @Before
    fun setUp() {
        dir = kotlin.io.path.createTempDirectory("outgoing").toFile()
    }

    @After
    fun tearDown() {
        dir.deleteRecursively()
    }

    private fun left() = dir.listFiles().orEmpty().toList()

    // Flux de [size] octets, qui échoue si on le lit au-delà de [failAfter].
    private fun stream(size: Long, failAfter: Long = Long.MAX_VALUE) = object : InputStream() {
        var read = 0L
        override fun read(): Int {
            if (read >= failAfter) throw IOException("coupure")
            if (read >= size) return -1
            read++
            return 7
        }
    }

    @Test
    fun sharedContentIsCopiedToPrivateStorage() {
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val uri = Uri.parse("content://org.example.share/doc/42")
        val bytes = "contenu partagé".toByteArray()
        shadowOf(context.contentResolver).registerInputStream(uri, ByteArrayInputStream(bytes))

        val source = (importAttachment(context, uri) as Imported.Copied).source
        val copy = File(source.path)
        val outgoing = File(context.filesDir, "outgoing").canonicalFile
        assertTrue(copy.canonicalPath.startsWith(outgoing.path + File.separator))
        assertArrayEquals(bytes, copy.readBytes())
        assertEquals(bytes.size.toLong(), source.size)

        // L'expéditeur retire son autorisation : la copie reste lisible.
        shadowOf(context.contentResolver).registerInputStream(uri, null)
        assertArrayEquals(bytes, File(source.path).readBytes())
    }

    @Test
    fun unsafeNameIsReducedToItsBase() {
        val s = (importContent(dir, "../../etc/passwd", 3, "text/plain", limit = 10) { ByteArrayInputStream(byteArrayOf(1, 2, 3)) } as Imported.Copied).source
        assertEquals("passwd", s.name)
        assertTrue(File(s.path).canonicalPath.startsWith(dir.canonicalPath + File.separator))
        assertEquals(3L, s.size)
        val odd = (importContent(dir, "..", null, null, limit = 10) { ByteArrayInputStream(byteArrayOf(1)) } as Imported.Copied).source
        assertTrue(File(odd.path).canonicalPath.startsWith(dir.canonicalPath + File.separator))
    }

    @Test
    fun announcedSizeAboveLimitIsRefusedWithoutReading() {
        val r = importContent(dir, "gros.zip", announcedSize = 11, mimeType = null, limit = 10) {
            fail("le contenu ne doit pas être lu")
            null
        }
        assertEquals(Imported.TooLarge("gros.zip"), r)
        assertEquals(emptyList<File>(), left())
    }

    @Test
    fun copyIsBoundedWhenSizeLiesOrIsMissing() {
        for (announced in listOf(5L, null)) {
            val r = importContent(dir, "menteur.bin", announced, null, limit = 10) { stream(1_000) }
            assertEquals(Imported.TooLarge("menteur.bin"), r)
            assertEquals(emptyList<File>(), left())
        }
        // Exactement à la limite : accepté.
        val ok = importContent(dir, "juste.bin", null, null, limit = 10) { stream(10) }
        assertEquals(10L, (ok as Imported.Copied).source.size)
    }

    @Test
    fun failedOrCancelledCopyLeavesNothing() {
        assertEquals(Imported.Unreadable, importContent(dir, "coupe.bin", 100, null, limit = 1_000) { stream(100, failAfter = 50) })
        assertEquals(emptyList<File>(), left())
        assertEquals(Imported.Unreadable, importContent(dir, "absent.bin", null, null, limit = 1_000) { null })
        assertEquals(emptyList<File>(), left())
        var n = 0
        try {
            importContent(dir, "annule.bin", 100_000, null, limit = 1_000_000, keepGoing = { n++ < 2 }) { stream(100_000) }
            fail("annulation attendue")
        } catch (_: CancellationException) {
        }
        assertEquals(emptyList<File>(), left())
    }

    // Annulé en plein lot, l'import supprime aussi les copies déjà finies :
    // elles n'ont encore aucun propriétaire.
    @Test
    fun cancelledBatchDropsFinishedCopies() {
        val tasks = listOf(
            { importContent(dir, "a.txt", null, "text/plain") { ByteArrayInputStream("a".toByteArray()) } },
            { importContent(dir, "b.txt", null, "text/plain") { ByteArrayInputStream("b".toByteArray()) } },
            { throw CancellationException("écran quitté") },
        )
        try {
            importAll(tasks, dir)
            fail("annulation attendue")
        } catch (_: CancellationException) {
        }
        assertEquals(emptyList<File>(), left())
    }
}
