package org.teskatl.app.conversation

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import org.teskatl.app.markdown.Diff
import org.teskatl.app.markdown.DiffKind
import org.teskatl.app.markdown.DiffLine

// Modifications de texte portées par les arguments d'un appel, à montrer en
// diff. [others] garde les arguments que les diffs ne montrent pas.
data class EditArguments(val diffs: List<Diff>, val others: List<Pair<String, String>>)

// Noms de l'ancien et du nouveau texte. Aucun nom d'agent ni d'outil
// n'intervient : la forme des arguments suffit.
private val TEXT_KEYS = listOf("oldText" to "newText", "old_string" to "new_string", "old_str" to "new_str")

// Reconnaît une modification (ancien et nouveau texte) ou une liste
// « edits » de modifications. Rend null au moindre écart : les arguments
// bruts s'affichent alors, et rien n'est caché.
fun editArguments(args: List<Pair<String, String>>): EditArguments? {
    for ((old, new) in TEXT_KEYS) {
        val o = args.singleOrNull { it.first == old }?.second ?: continue
        val n = args.singleOrNull { it.first == new }?.second ?: continue
        return EditArguments(listOf(textDiff(o, n)), args.filter { it.first != old && it.first != new })
    }
    val raw = args.singleOrNull { it.first == "edits" }?.second ?: return null
    val list = runCatching { Json.parseToJsonElement(raw) }.getOrNull() as? JsonArray ?: return null
    if (list.isEmpty()) return null
    val diffs = list.map { textEdit(it) ?: return null }
    return EditArguments(diffs, args.filter { it.first != "edits" })
}

private fun textEdit(e: JsonElement): Diff? {
    val o = e as? JsonObject ?: return null
    val (old, new) = TEXT_KEYS.firstOrNull { (old, new) -> o.keys == setOf(old, new) } ?: return null
    return textDiff(o.text(old) ?: return null, o.text(new) ?: return null)
}

private fun JsonObject.text(key: String): String? = (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.content

// Au-delà, le milieu est donné entier : retiré, puis ajouté.
private const val MAX_CELLS = 250_000

// Diff par lignes de deux textes. La place du texte dans le fichier est
// inconnue : pas de numéros de ligne.
fun textDiff(old: String, new: String): Diff {
    // Si les deux textes finissent par un saut de ligne, il clôt la dernière
    // ligne. Sinon il fait une différence, montrée par une ligne vide.
    val closed = listOf(old, new).all { it.isEmpty() || it.endsWith('\n') }
    fun lines(s: String) = if (s.isEmpty()) emptyList() else (if (closed) s.dropLast(1) else s).split('\n')
    val a = lines(old)
    val b = lines(new)
    var start = 0
    while (start < a.size && start < b.size && a[start] == b[start]) start++
    var end = 0
    while (end < a.size - start && end < b.size - start && a[a.size - 1 - end] == b[b.size - 1 - end]) end++
    val out = mutableListOf<DiffLine>()
    fun add(kind: DiffKind, text: String) { out += DiffLine(kind, null, null, text) }
    for (i in 0 until start) add(DiffKind.CONTEXT, a[i])
    val x = a.subList(start, a.size - end)
    val y = b.subList(start, b.size - end)
    if ((x.size + 1L) * (y.size + 1L) > MAX_CELLS) {
        x.forEach { add(DiffKind.REMOVED, it) }
        y.forEach { add(DiffKind.ADDED, it) }
    } else {
        // Plus longue suite commune des fins de x et de y.
        val w = y.size + 1
        val lcs = IntArray((x.size + 1) * w)
        for (i in x.indices.reversed()) for (j in y.indices.reversed()) {
            lcs[i * w + j] = if (x[i] == y[j]) lcs[(i + 1) * w + j + 1] + 1 else maxOf(lcs[(i + 1) * w + j], lcs[i * w + j + 1])
        }
        var i = 0
        var j = 0
        while (i < x.size || j < y.size) {
            when {
                i < x.size && j < y.size && x[i] == y[j] -> { add(DiffKind.CONTEXT, x[i]); i++; j++ }
                i < x.size && (j == y.size || lcs[(i + 1) * w + j] >= lcs[i * w + j + 1]) -> add(DiffKind.REMOVED, x[i++])
                else -> add(DiffKind.ADDED, y[j++])
            }
        }
    }
    for (k in a.size - end until a.size) add(DiffKind.CONTEXT, a[k])
    return Diff(null, out)
}

// Indentation commune à toutes les lignes non vides, à ôter de l'affichage.
fun Diff.commonIndent(): String = lines.map { it.text }.filter { it.isNotBlank() }
    .map { t -> t.takeWhile { it == ' ' || it == '\t' } }
    .reduceOrNull { p, q -> p.commonPrefixWith(q) }.orEmpty()
