package org.teskatl.app.ui

import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import java.io.File
import org.teskatl.app.model.AttachmentSource

// Lit le nom, la taille et le type d'un contenu partagé ou choisi.
fun attachmentSource(context: Context, uri: Uri): AttachmentSource? = runCatching {
    var name = uri.lastPathSegment ?: context.getString(org.teskatl.app.R.string.file_unnamed)
    var size = 0L
    context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE), null, null, null)?.use { c ->
        if (c.moveToFirst()) {
            c.getString(0)?.let { name = it }
            if (!c.isNull(1)) size = c.getLong(1)
        }
    }
    AttachmentSource(uri.toString(), name, size, context.contentResolver.getType(uri))
}.getOrNull()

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
