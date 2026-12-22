package org.teskatl.app.ui

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import androidx.compose.runtime.Composable
import androidx.compose.ui.res.pluralStringResource
import androidx.core.content.FileProvider
import java.io.File
import java.io.InputStream
import java.util.UUID
import org.teskatl.app.R
import kotlin.coroutines.cancellation.CancellationException
import org.teskatl.app.data.deleteCopy
import org.teskatl.app.data.outgoingDir
import org.teskatl.app.data.receivedFile
import org.teskatl.app.model.MAX_ATTACHMENT_BYTES
import org.teskatl.app.model.AttachmentSource

// Issue de la copie d'un contenu partagé ou choisi.
sealed interface Imported {
    data class Copied(val source: AttachmentSource) : Imported

    // Plus grand que [MAX_ATTACHMENT_BYTES] : rien n'est gardé.
    data class TooLarge(val name: String) : Imported

    // Contenu illisible (autorisation retirée, flux coupé) : rien n'est gardé.
    data object Unreadable : Imported
}

// Résultat de l'import de plusieurs contenus.
data class ImportOutcome(val sources: List<AttachmentSource>, val tooLarge: Int, val unreadable: Int) {
    val failed get() = tooLarge + unreadable
}

// Copie un contenu partagé ou choisi dans le stockage privé, avec son nom
// et son type. L'autorisation de lecture accordée par l'expéditeur est
// transitoire : la copie se fait dès réception, et la pièce jointe désigne
// ensuite la copie, jamais l'URI (contrat de [AttachmentSource]). La taille
// annoncée est lue avant toute copie. À appeler hors du fil principal.
fun importAttachment(context: Context, uri: Uri, keepGoing: () -> Boolean = { true }): Imported {
    var name: String? = null
    var size: Long? = null
    runCatching {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
            if (c.moveToFirst()) {
                if (!c.isNull(0)) name = c.getString(0)
                if (!c.isNull(1)) size = c.getLong(1)
            }
        }
    }
    val fallback = context.getString(R.string.file_unnamed)
    val mime = runCatching { context.contentResolver.getType(uri) }.getOrNull()
    return importContent(
        outgoingDir(context.filesDir), name ?: uri.lastPathSegment ?: fallback, size, mime,
        fallback = fallback, keepGoing = keepGoing,
    ) { context.contentResolver.openInputStream(uri) }
}

fun importAttachments(context: Context, uris: List<Uri>, keepGoing: () -> Boolean = { true }): ImportOutcome =
    importAll(uris.map { uri -> { importAttachment(context, uri, keepGoing) } }, outgoingDir(context.filesDir))

// Importe chaque contenu à son tour. Une annulation en cours de lot
// supprime aussi les copies déjà terminées : elles n'ont pas encore de
// propriétaire, et personne d'autre ne les retrouverait.
fun importAll(tasks: List<() -> Imported>, outgoing: File): ImportOutcome {
    val results = ArrayList<Imported>(tasks.size)
    try {
        tasks.forEach { results += it() }
    } catch (e: CancellationException) {
        results.filterIsInstance<Imported.Copied>().forEach { deleteCopy(File(it.source.path), outgoing) }
        throw e
    }
    return ImportOutcome(
        results.filterIsInstance<Imported.Copied>().map { it.source },
        results.count { it is Imported.TooLarge },
        results.count { it == Imported.Unreadable },
    )
}

// Copie le flux ouvert par [open] dans un sous-répertoire neuf de [dir].
// Une taille annoncée au-delà de [limit] est refusée sans lecture ; la
// copie elle-même est bornée, car la taille annoncée peut manquer ou
// mentir. Le nom est réduit à son nom de base ; un nom refusé prend
// [fallback]. Une copie qui n'aboutit pas (trop grande, illisible,
// annulée par [keepGoing]) est supprimée avec son répertoire.
fun importContent(
    dir: File,
    name: String,
    announcedSize: Long?,
    mimeType: String?,
    limit: Long = MAX_ATTACHMENT_BYTES,
    fallback: String = "file",
    keepGoing: () -> Boolean = { true },
    open: () -> InputStream?,
): Imported {
    val base = name.split('/', '\\').last()
    if (announcedSize != null && announcedSize > limit) return Imported.TooLarge(base)
    val box = File(dir, UUID.randomUUID().toString())
    try {
        val input = runCatching { open() }.getOrNull() ?: return Imported.Unreadable
        box.mkdirs()
        val f = receivedFile(box, base) ?: File(box, fallback)
        var total = 0L
        input.use { inp ->
            f.outputStream().use { out ->
                val buf = ByteArray(64 * 1024)
                while (true) {
                    if (!keepGoing()) throw CancellationException("import annulé")
                    val n = inp.read(buf)
                    if (n < 0) break
                    total += n
                    if (total > limit) {
                        deleteCopy(f, dir)
                        return Imported.TooLarge(f.name)
                    }
                    out.write(buf, 0, n)
                }
            }
        }
        return Imported.Copied(AttachmentSource(f.absolutePath, f.name, total, mimeType))
    } catch (e: CancellationException) {
        box.deleteRecursively()
        throw e
    } catch (_: Exception) {
        box.deleteRecursively()
        return Imported.Unreadable
    }
}

private fun uriFor(context: Context, file: File): Uri = FileProvider.getUriForFile(context, "org.teskatl.app.files", file)

private fun mimeOf(file: File): String =
    MimeTypeMap.getSingleton().getMimeTypeFromExtension(file.extension.lowercase()) ?: "application/octet-stream"

// Texte d'un import incomplet : fichiers trop grands, fichiers illisibles.
@Composable
fun importFailureText(tooLarge: Int, unreadable: Int): String = listOfNotNull(
    if (tooLarge > 0) pluralStringResource(R.plurals.import_too_large, tooLarge, tooLarge, fileSize(MAX_ATTACHMENT_BYTES)) else null,
    if (unreadable > 0) pluralStringResource(R.plurals.import_unreadable, unreadable, unreadable) else null,
).joinToString(" ")

// Ouvre un fichier reçu dans une application compatible (F15-10). Sans
// application pour ce type, le dit, plutôt que de ne rien faire.
fun openFile(context: Context, file: File): Boolean = try {
    val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uriFor(context, file), mimeOf(file))
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    context.startActivity(intent)
    true
} catch (_: ActivityNotFoundException) {
    android.widget.Toast.makeText(context, R.string.file_no_app, android.widget.Toast.LENGTH_LONG).show()
    false
}

// Partage ou enregistre un fichier reçu (F15-11).
fun shareFile(context: Context, file: File) {
    val intent = Intent(Intent.ACTION_SEND).setType(mimeOf(file)).putExtra(Intent.EXTRA_STREAM, uriFor(context, file))
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    context.startActivity(Intent.createChooser(intent, null).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
}

// Fichier temporaire pour une photo prise depuis la saisie, et son adresse.
fun cameraTarget(context: Context): Pair<File, Uri> {
    val dir = File(context.cacheDir, "camera").apply { mkdirs() }
    val f = File(dir, "photo-${System.currentTimeMillis()}.jpg")
    return f to uriFor(context, f)
}
