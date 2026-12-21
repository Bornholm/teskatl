package org.teskatl.app.ui

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import java.io.File
import java.io.InputStream
import java.util.UUID
import org.teskatl.app.R
import org.teskatl.app.data.receivedFile
import org.teskatl.app.model.AttachmentSource

// Copie un contenu partagé ou choisi dans le stockage privé, avec son nom
// et son type. L'autorisation de lecture accordée par l'expéditeur est
// transitoire : la copie se fait dès réception, et la pièce jointe désigne
// ensuite la copie, jamais l'URI (contrat de [AttachmentSource]). À appeler
// hors du fil principal.
fun importAttachment(context: Context, uri: Uri): AttachmentSource? = runCatching {
    var name: String? = null
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
        if (c.moveToFirst() && !c.isNull(0)) name = c.getString(0)
    }
    val fallback = context.getString(R.string.file_unnamed)
    val input = context.contentResolver.openInputStream(uri) ?: return null
    input.use { copyAttachment(it, outgoingDir(context), name ?: uri.lastPathSegment ?: fallback, context.contentResolver.getType(uri), fallback) }
}.getOrNull()

// Répertoire des copies de pièces jointes, dans le stockage de l'application.
fun outgoingDir(context: Context) = File(context.filesDir, "outgoing")

// Copie [input] dans un sous-répertoire neuf de [dir]. Le nom est réduit à
// son nom de base ; un nom refusé prend [fallback].
fun copyAttachment(input: InputStream, dir: File, name: String, mimeType: String?, fallback: String = "file"): AttachmentSource {
    val box = File(dir, UUID.randomUUID().toString()).apply { mkdirs() }
    val f = receivedFile(box, name.split('/', '\\').last()) ?: File(box, fallback)
    val size = f.outputStream().use { input.copyTo(it) }
    return AttachmentSource(f.absolutePath, f.name, size, mimeType)
}

private fun uriFor(context: Context, file: File): Uri = FileProvider.getUriForFile(context, "org.teskatl.app.files", file)

private fun mimeOf(file: File): String =
    MimeTypeMap.getSingleton().getMimeTypeFromExtension(file.extension.lowercase()) ?: "application/octet-stream"

// Ouvre un fichier reçu dans une application compatible (F15-10).
fun openFile(context: Context, file: File): Boolean = try {
    val intent = Intent(Intent.ACTION_VIEW).setDataAndType(uriFor(context, file), mimeOf(file))
        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
    context.startActivity(intent)
    true
} catch (_: ActivityNotFoundException) {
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
