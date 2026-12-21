package org.teskatl.app.data

import java.io.File

// Fichier local d'un nom reçu d'une machine, sous [dir], ou null. Le nom
// vient de l'agent : il n'est pas sûr. Il est réduit à son nom de base ; une
// remontée (« .. »), un nom vide ou spécial, le caractère nul sont refusés,
// et le chemin canonique doit rester sous [dir], liens symboliques résolus.
fun receivedFile(dir: File, name: String): File? {
    if (name.isEmpty() || '\u0000' in name) return null
    val parts = name.split('/', '\\')
    if (parts.any { it == ".." }) return null
    val base = parts.last()
    if (base.isEmpty() || base == "." || base == "..") return null
    val root = dir.canonicalFile
    val f = File(root, base).canonicalFile
    return if (f.parentFile == root) f else null
}

// Répertoire des copies privées des pièces jointes à envoyer.
fun outgoingDir(filesDir: File) = File(filesDir, "outgoing")

// Supprime la copie privée [file] d'une pièce jointe, et son répertoire si
// c'est une boîte propre à la copie, directement sous [outgoing]. Seul moyen
// de supprimer une copie, quelle que soit l'issue : transfert vérifié,
// refusé ou retiré, partage abandonné, import interrompu. Ne touche à rien
// hors de [outgoing].
fun deleteCopy(file: File, outgoing: File) {
    val root = outgoing.canonicalFile
    val f = file.canonicalFile
    val box = f.parentFile ?: return
    if (box.parentFile != root) return
    f.delete()
    if (box.list().isNullOrEmpty()) box.delete()
}
