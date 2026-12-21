package org.teskatl.app

import java.io.ByteArrayInputStream
import java.io.File
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test
import org.teskatl.app.data.Demo
import org.teskatl.app.data.FakeTeskatlRepository
import org.teskatl.app.data.outgoingDir
import org.teskatl.app.model.SessionRef
import org.teskatl.app.ui.Imported
import org.teskatl.app.ui.importContent

// Le dépôt factice est appelé depuis plusieurs fils (écrans, tâches de
// fond) : ses tables internes restent cohérentes sous accès concurrents.
class ConcurrencyTest {
    @Test
    fun concurrentAttachAndRemoveLeaveNoCopy() = runBlocking {
        val files = kotlin.io.path.createTempDirectory("files").toFile()
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        try {
            val r = FakeTeskatlRepository(scope, filesDir = files, chunkDelayMs = 1)
            val refs = listOf(SessionRef(Demo.STATION, "s-site-51be"), SessionRef(Demo.SERVER, "s-backups-08d3"))
            (0 until 20_000).map { i ->
                scope.async {
                    val src = (importContent(outgoingDir(files), "f$i.txt", 1, null) { ByteArrayInputStream(byteArrayOf(1)) } as Imported.Copied).source
                    val t = r.attach(refs[i % 2], src)
                    r.removeAttachment(t.id)
                    // Abonnements concurrents à des journaux encore inconnus.
                    launch { r.events(SessionRef(Demo.LAPTOP, "s-$i"), 0).first() }.cancel()
                }
            }.awaitAll()
            assertEquals(emptyList<File>(), outgoingDir(files).walkTopDown().filter { it.isFile }.toList())
        } finally {
            scope.cancel()
            files.deleteRecursively()
        }
    }
}
