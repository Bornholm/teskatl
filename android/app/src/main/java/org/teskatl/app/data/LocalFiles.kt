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
