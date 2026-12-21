package org.teskatl.app.ui

import android.net.Uri
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.ByteArrayInputStream
import java.io.File
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config

// Un contenu partagé ou choisi est copié dans le stockage privé dès
// réception, tant que l'autorisation de lecture est valide : la pièce
// jointe ne dépend plus de l'URI de l'expéditeur.
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AttachmentImportTest {
    @Test
    fun sharedContentIsCopiedToPrivateStorage() {
        val context = ApplicationProvider.getApplicationContext<android.content.Context>()
        val uri = Uri.parse("content://org.example.share/doc/42")
        val bytes = "contenu partagé".toByteArray()
        shadowOf(context.contentResolver).registerInputStream(uri, ByteArrayInputStream(bytes))

        val source = importAttachment(context, uri)!!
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
        val dir = kotlin.io.path.createTempDirectory("outgoing").toFile()
        try {
            val s = copyAttachment(ByteArrayInputStream(byteArrayOf(1, 2, 3)), dir, "../../etc/passwd", "text/plain")
            assertEquals("passwd", s.name)
            assertTrue(File(s.path).canonicalPath.startsWith(dir.canonicalPath + File.separator))
            assertEquals(3L, s.size)
            val odd = copyAttachment(ByteArrayInputStream(byteArrayOf(1)), dir, "..", null)
            assertTrue(File(odd.path).canonicalPath.startsWith(dir.canonicalPath + File.separator))
        } finally {
            dir.deleteRecursively()
        }
    }
}
