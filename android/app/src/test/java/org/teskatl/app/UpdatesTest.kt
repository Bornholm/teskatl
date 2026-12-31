package org.teskatl.app

import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.teskatl.app.data.AppData
import org.teskatl.app.data.AppStore
import org.teskatl.app.data.MemoryStore
import org.teskatl.app.data.StoredSettings
import org.teskatl.app.updates.Check
import org.teskatl.app.updates.Download
import org.teskatl.app.updates.Release
import org.teskatl.app.updates.ReleaseSource
import org.teskatl.app.updates.Updates
import org.teskatl.app.updates.parseRelease
import org.teskatl.app.updates.versionCode

@OptIn(ExperimentalCoroutinesApi::class)
class UpdatesTest {
    @get:Rule
    val tmp = TemporaryFolder()

    private val apk = ByteArray(300_000) { (it % 251).toByte() }
    private val sha = MessageDigest.getInstance("SHA-256").digest(apk).joinToString("") { "%02x".format(it) }
    private val release = Release("0.7.0", apk.size.toLong(), sha)

    private class Source(var release: Release?, var body: ByteArray) : ReleaseSource {
        var asked = 0
        var downloads = 0
        var down = false

        override fun latest(): Release? {
            asked++
            if (down) throw IOException("hors ligne")
            return release
        }

        override fun <T> download(release: Release, read: (InputStream) -> T): T {
            downloads++
            if (down) throw IOException("hors ligne")
            return read(body.inputStream())
        }
    }

    private inner class Setup(scope: TestScope, data: AppData = AppData(), currentCode: Int = 60099) {
        val source = Source(release, apk)
        val store = MemoryStore(data)
        val foreground = MutableStateFlow(true)
        val dir = File(tmp.root, "updates")
        var now = 1_000_000_000_000L
        var installable = true
        val updates = Updates(
            AppStore(store), scope.backgroundScope, foreground, dir, currentCode, source,
            installable = { installable }, clock = { now }, io = StandardTestDispatcher(scope.testScheduler),
        )
        val state get() = updates.state.value
    }

    private fun answer(tag: String, name: String, digest: String? = "sha256:$sha") =
        """{"tag_name":"$tag","html_url":"https://ailleurs.example","assets":[{"name":"SHA256SUMS","size":3},{"name":"$name","size":300000,"digest":${digest?.let { "\"$it\"" }},"browser_download_url":"https://ailleurs.example/x.apk"}]}"""

    @Test
    fun versionCodesFollowTheReleaseScript() {
        assertEquals(1020399, versionCode("1.2.3"))
        assertEquals(60099, versionCode("0.6.0"))
        assertTrue(versionCode("0.10.0")!! > versionCode("0.9.9")!!)
        listOf("", "1.2", "1.2.3-rc.1", "01.2.3", "1.100.0", "2100.0.0", "0.7.0/../x").forEach { assertNull(it, versionCode(it)) }
    }

    @Test
    fun answerGivesAVerifiableApkOnly() {
        val r = parseRelease(answer("v0.7.0", "teskatl_0.7.0_android.apk"))
        assertEquals(release, r)
        assertEquals("https://github.com/Bornholm/teskatl/releases/download/v0.7.0/teskatl_0.7.0_android.apk", r!!.download)
        assertNull(parseRelease(answer("v0.7.0", "teskatl_0.6.0_android.apk")))
        assertNull(parseRelease(answer("v0.7.0", "teskatl_0.7.0_android.apk", digest = null)))
        assertNull(parseRelease(answer("v0.7.0/../x", "teskatl_0.7.0/../x_android.apk")))
    }

    @Test
    fun asksOnceADayWhenOpened() = runTest {
        val s = Setup(this)
        s.updates.start()
        runCurrent()
        assertEquals(1, s.source.asked)
        assertEquals("0.7.0", s.state.available?.version)
        assertEquals(Check.NONE, s.state.check)
        fun reopen() {
            s.foreground.value = false
            runCurrent()
            s.foreground.value = true
            runCurrent()
        }
        reopen()
        assertEquals(1, s.source.asked)
        s.now += Updates.DAY
        // Sans réponse, la question est reposée à l'ouverture suivante.
        s.source.down = true
        reopen()
        s.source.down = false
        reopen()
        assertEquals(3, s.source.asked)
    }

    @Test
    fun asksNothingWhenTurnedOff() = runTest {
        val s = Setup(this, AppData(settings = StoredSettings(checkUpdates = false)))
        s.updates.start()
        runCurrent()
        assertEquals(0, s.source.asked)
        s.source.down = true
        s.updates.check()
        runCurrent()
        assertEquals(Check.FAILED, s.state.check)
        s.source.down = false
        s.updates.check()
        runCurrent()
        assertEquals(Check.UP_TO_DATE, s.state.check)
        assertEquals("0.7.0", s.state.available?.version)
    }

    @Test
    fun installedVersionIsNotOffered() = runTest {
        val s = Setup(this, AppData(latestRelease = release), currentCode = 70099)
        s.dir.mkdirs()
        File(s.dir, release.file).writeBytes(apk)
        s.updates.start()
        runCurrent()
        assertNull(s.state.available)
        assertFalse(File(s.dir, release.file).exists())
    }

    @Test
    fun postponedUntilTheNextVersion() = runTest {
        val s = Setup(this)
        s.updates.start()
        runCurrent()
        s.updates.postpone()
        runCurrent()
        assertTrue(s.state.postponed)
        s.source.release = release.copy(version = "0.7.1")
        s.updates.check()
        runCurrent()
        assertFalse(s.state.postponed)
    }

    @Test
    fun downloadsAndVerifies() = runTest {
        val s = Setup(this)
        s.updates.start()
        runCurrent()
        s.updates.download()
        runCurrent()
        val file = (s.state.download as Download.Ready).file
        assertArrayEquals(apk, file.readBytes())
        assertEquals(listOf(release.file), s.dir.list()!!.toList())
        // Déjà là et entier : rien n'est repris.
        s.updates.download()
        runCurrent()
        assertEquals(1, s.source.downloads)
        file.writeBytes(ByteArray(apk.size))
        s.source.down = true
        s.updates.download()
        runCurrent()
        assertFalse(file.exists())
        s.source.down = false
        file.writeBytes(ByteArray(apk.size))
        s.updates.download()
        runCurrent()
        assertEquals(3, s.source.downloads)
        assertArrayEquals(apk, file.readBytes())
    }

    @Test
    fun badFilesAreDeleted() = runTest {
        val s = Setup(this)
        s.updates.start()
        runCurrent()
        fun attempt(): Download {
            s.updates.download()
            runCurrent()
            assertEquals(0, s.dir.list()!!.size)
            return s.state.download
        }
        s.source.body = ByteArray(apk.size)
        assertEquals(Download.Failed(invalid = true), attempt())
        s.source.body = apk + 1
        assertEquals(Download.Failed(invalid = true), attempt())
        s.source.body = apk.copyOf(1000)
        assertEquals(Download.Failed(invalid = false), attempt())
        s.source.body = apk
        s.installable = false
        assertEquals(Download.Failed(invalid = true), attempt())
    }

    @Test
    fun cancelledDownloadLeavesNothing() = runTest {
        val s = Setup(this)
        s.updates.start()
        runCurrent()
        s.updates.download()
        s.updates.cancel()
        runCurrent()
        assertEquals(Download.None, s.state.download)
        s.updates.download()
        runCurrent()
        assertTrue(s.state.download is Download.Ready)
    }
}
