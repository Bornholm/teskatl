package org.teskatl.app.updates

import android.content.Context
import android.os.Build
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.filter
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.teskatl.app.background.Background
import org.teskatl.app.data.AppData
import org.teskatl.app.data.AppStore

enum class Check { NONE, RUNNING, UP_TO_DATE, FAILED }

sealed interface Download {
    data object None : Download

    data class Running(val progress: Float) : Download

    data class Ready(val file: File) : Download

    // [invalid] : le fichier reçu n'est pas celui que GitHub annonce.
    data class Failed(val invalid: Boolean) : Download
}

data class UpdateState(
    val available: Release? = null,
    // « Plus tard » : la version n'est plus proposée que dans les réglages.
    val postponed: Boolean = false,
    val check: Check = Check.NONE,
    val download: Download = Download.None,
)

/**
 * Nouvelles versions de l'application : une question à GitHub, au plus une
 * fois par jour, à l'ouverture et si le réglage le demande ; puis le
 * téléchargement et la vérification de l'APK, à la demande. Android contrôle
 * la signature et demande confirmation avant d'installer.
 *
 * Tout vit avec le processus : une rotation n'interrompt pas un
 * téléchargement.
 */
class Updates(
    private val store: AppStore,
    private val scope: CoroutineScope,
    private val foreground: Flow<Boolean>,
    private val dir: File,
    private val currentCode: Int,
    private val source: ReleaseSource = GitHub,
    // Le fichier est-il cette application, en plus récent ?
    private val installable: (File) -> Boolean,
    private val clock: () -> Long = System::currentTimeMillis,
    private val io: CoroutineDispatcher = Dispatchers.IO,
) {
    private data class Local(val check: Check = Check.NONE, val download: Download = Download.None)

    private val local = MutableStateFlow(Local())
    private var downloading: Job? = null

    val state: StateFlow<UpdateState> = combine(store.data, local) { d, l ->
        val release = newer(d)
        UpdateState(release, release != null && d.postponedUpdate == release.version, l.check, l.download)
    }.stateIn(scope, SharingStarted.Eagerly, UpdateState())

    private fun newer(d: AppData) = d.latestRelease?.takeIf { r -> versionCode(r.version)?.let { it > currentCode } == true }

    fun start() {
        scope.launch {
            // Une fois à jour, le fichier d'installation ne sert plus.
            val keep = newer(store.data.first())?.file
            withContext(io) { dir.listFiles()?.filter { it.name != keep }?.forEach { it.delete() } }
            foreground.filter { it }.collect {
                val d = store.data.first()
                if (d.settings.checkUpdates && clock() - d.updateCheckedAt !in 0 until DAY) ask(quiet = true)
            }
        }
    }

    fun check() {
        scope.launch { ask(quiet = false) }
    }

    private suspend fun ask(quiet: Boolean) {
        if (local.value.check == Check.RUNNING) return
        if (!quiet) local.update { it.copy(check = Check.RUNNING) }
        val result = try {
            val release = withContext(io) { source.latest() }
            store.update { it.copy(latestRelease = release, updateCheckedAt = clock()) }
            Check.UP_TO_DATE
        } catch (e: IOException) {
            Background.log("recherche de version", e)
            Check.FAILED
        }
        if (!quiet) local.update { it.copy(check = result) }
    }

    fun postpone() {
        val version = state.value.available?.version ?: return
        scope.launch { store.update { it.copy(postponedUpdate = version) } }
    }

    fun download() {
        val release = state.value.available ?: return
        if (local.value.download is Download.Running) return
        val previous = downloading
        show(Download.Running(0f))
        downloading = scope.launch {
            // Un téléchargement annulé peut encore attendre le réseau : il
            // écrit dans le même fichier.
            previous?.cancelAndJoin()
            val result = try {
                withContext(io) { fetch(release) { p ->
                    ensureActive()
                    // Annulé entre-temps : l'état ne revient pas en arrière.
                    local.update { if (it.download is Download.Running) it.copy(download = Download.Running(p)) else it }
                } }
            } catch (e: IOException) {
                Background.log("téléchargement de la version", e)
                Download.Failed(invalid = false)
            }
            show(result)
        }
    }

    fun cancel() {
        downloading?.cancel()
        show(Download.None)
    }

    private fun show(d: Download) = local.update { it.copy(download = d) }

    private fun fetch(release: Release, step: (Float) -> Unit): Download {
        val out = File(dir, release.file)
        if (out.isFile && out.inputStream().use { matches(it, release, null) {} } && installable(out)) return Download.Ready(out)
        out.delete()
        dir.mkdirs()
        val part = File(dir, "download.part")
        try {
            val whole = source.download(release) { matches(it, release, part, step) }
            if (!whole || !installable(part)) return Download.Failed(invalid = true)
            if (!part.renameTo(out)) throw IOException("fichier non renommé")
            return Download.Ready(out)
        } finally {
            part.delete()
        }
    }

    // Lit [input], le copie dans [to], et compare taille et empreinte à
    // celles de la version. Rien n'est lu au-delà de la taille annoncée.
    private fun matches(input: InputStream, release: Release, to: File?, step: (Float) -> Unit): Boolean {
        val digest = MessageDigest.getInstance("SHA-256")
        val out = to?.outputStream()
        var total = 0L
        var percent = 0L
        out.use {
            val block = ByteArray(64 * 1024)
            while (true) {
                val n = input.read(block)
                if (n < 0) break
                total += n
                if (total > release.size) return false
                digest.update(block, 0, n)
                out?.write(block, 0, n)
                if (total * 100 / release.size != percent) {
                    percent = total * 100 / release.size
                    step(percent / 100f)
                }
            }
        }
        if (total < release.size && to != null) throw IOException("téléchargement coupé à $total sur ${release.size}")
        return total == release.size && digest.digest().joinToString("") { "%02x".format(it) } == release.sha256
    }

    companion object {
        const val DAY = 24 * 3600 * 1000L

        // Vrai si [file] est un APK de cette application, plus récent.
        fun isNewerApk(context: Context, file: File, currentCode: Int): Boolean {
            val info = context.packageManager.getPackageArchiveInfo(file.path, 0) ?: return false
            @Suppress("DEPRECATION")
            val code = if (Build.VERSION.SDK_INT >= 28) info.longVersionCode else info.versionCode.toLong()
            return info.packageName == context.packageName && code > currentCode
        }
    }
}
