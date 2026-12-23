package org.teskatl.app.conversation

import org.teskatl.app.model.ToolCall
import org.teskatl.app.model.ToolStatus

// Lignes affichées d'un fil : les éléments, avec les appels d'outils
// terminés repliés en groupes. Calculées sans Compose pour être testées.
sealed interface TimelineRow {
    val key: String

    // Élément de l'agent qui ouvre une suite : son nom le précède.
    val labeled: Boolean
    val space: Space

    // Élément seul, dont un appel d'outil isolé ou à surveiller.
    data class Single(val item: TimelineItem, override val labeled: Boolean, override val space: Space) : TimelineRow {
        override val key get() = item.key
    }

    // Appels consécutifs terminés avec succès. La clé est celle du premier
    // appel : un groupe qui s'allonge en direct, ou qui naît d'un appel
    // isolé, garde sa place.
    data class Group(val calls: List<TimelineItem.Tool>, val expanded: Boolean, override val labeled: Boolean, override val space: Space) : TimelineRow {
        override val key get() = calls.first().key
        val ids get() = calls.map { it.call.id }
    }

    // Appel d'un groupe déplié.
    data class Member(val item: TimelineItem.Tool) : TimelineRow {
        override val key get() = "member-${item.key}"
        override val labeled get() = false
        override val space get() = Space.NONE
    }
}

// Espace au-dessus d'une ligne : plus grand entre deux tours qu'à
// l'intérieur d'un tour.
enum class Space { NONE, ITEM, TURN }

// Un message d'extension n'est pas de l'agent : il a son propre nom, et ce qui
// le suit reprend celui de l'agent.
private fun TimelineItem.byAgent() = (this is TimelineItem.AgentMessage && extension == null) || this is TimelineItem.Asked || this is TimelineItem.Tool ||
    this is TimelineItem.ApprovalDecided || this is TimelineItem.File

// Construit les lignes. [expanded] porte les identifiants d'appels des
// groupes dépliés : un groupe est déplié si l'un de ses appels y est, ce qui
// tient quand il s'allonge ou que deux groupes se rejoignent.
fun timelineRows(all: List<TimelineItem>, expanded: Set<String> = emptySet()): List<TimelineRow> {
    // Un lien vers une autre session ne s'affiche pas : il ne coupe rien.
    val items = all.filterNot { it is TimelineItem.Linked }
    val rows = ArrayList<TimelineRow>(items.size)
    var previous: TimelineItem? = null
    var i = 0
    while (i < items.size) {
        val item = items[i]
        val before = previous
        val labeled = item.byAgent() && before?.byAgent() != true
        val space = when {
            before == null -> Space.NONE
            item is TimelineItem.UserMessage && before !is TimelineItem.UserMessage -> Space.TURN
            item is TimelineItem.Tool && before is TimelineItem.Tool -> Space.NONE
            else -> Space.ITEM
        }
        var end = i + 1
        if (item is TimelineItem.Tool && item.call.status == ToolStatus.SUCCEEDED) {
            while (end < items.size && (items[end] as? TimelineItem.Tool)?.call?.status == ToolStatus.SUCCEEDED) end++
        }
        if (end - i > 1) {
            val calls = items.subList(i, end).map { it as TimelineItem.Tool }
            val open = calls.any { it.call.id in expanded }
            rows += TimelineRow.Group(calls, open, labeled, space)
            if (open) calls.mapTo(rows) { TimelineRow.Member(it) }
        } else {
            rows += TimelineRow.Single(item, labeled, space)
        }
        previous = items[end - 1]
        i = end
    }
    return rows
}

// Noms des outils d'un groupe, du plus au moins utilisé : « bash ×9, read ×3 ».
fun toolNames(calls: List<ToolCall>): String =
    calls.groupingBy { it.name }.eachCount().entries.sortedByDescending { it.value }
        .joinToString(", ") { (name, n) -> if (n > 1) "$name ×$n" else name }

// Longueur d'une sortie qui se lit en entier sous l'appel.
private const val REASON_MAX = 240

// Longueur d'une raison dans le détail d'un appel.
const val DETAIL_REASON_MAX = 2000

// Motif d'un appel en échec ou bloqué, lisible sans ouvrir son détail : sa
// sortie si elle est courte (le motif d'un blocage), sinon la dernière
// ligne, où une commande dit d'ordinaire ce qui a échoué.
// Au-delà de [max] caractères, elle est coupée entre deux mots.
fun failureReason(call: ToolCall, max: Int = REASON_MAX): String? {
    if (call.status != ToolStatus.FAILED && call.status != ToolStatus.REFUSED) return null
    val output = call.output?.trim().orEmpty()
    // Sortie tronquée : sa fin manque, sa dernière ligne ne dit rien.
    if (!isWholeReason(output) && (call.truncated || (call.totalLines ?: 0) > output.lines().size)) return null
    val reason = if (isWholeReason(output)) output else output.lineSequence().last { it.isNotBlank() }
    return cut(BLANKS.replace(reason, " ").trim(), max).ifEmpty { null }
}

private fun cut(s: String, max: Int): String {
    if (s.length <= max) return s
    val head = s.take(max - 1)
    val space = head.lastIndexOf(' ')
    return (if (space > max / 2) head.take(space) else head).trimEnd() + "…"
}

// La sortie d'un appel en échec tient-elle lieu de raison, en entier ?
fun isWholeReason(output: String) = output.trim().length <= REASON_MAX

// De même dans le détail, où une ligne unique plus longue se lit aussi en
// entier.
fun isWholeDetailReason(output: String) =
    isWholeReason(output) || output.trim().let { '\n' !in it && it.length <= DETAIL_REASON_MAX }

// Changement de répertoire en tête d'une commande : « cd <répertoire> && ».
private val LEADING_CD = Regex("""^\s*cd\s+("[^"]*"|'[^']*'|[^\s;&|]+)\s*(&&|;|\n)\s*""")
private val BLANKS = Regex("""\s+""")

// Partie utile de l'argument principal d'un appel, pour une seule ligne : le
// répertoire de la session et le « cd » de tête sont retirés. À l'affichage
// du fil seulement ; le détail de l'appel et une demande d'approbation
// montrent la commande entière.
fun shortArgument(argument: String, workingDirectory: String): String {
    var s = argument
    while (true) {
        val rest = LEADING_CD.replaceFirst(s, "")
        if (rest == s || rest.isBlank()) break
        s = rest
    }
    val dir = workingDirectory.trimEnd('/')
    if (dir.length > 1) {
        // En début de mot seulement : « /a/projet-2 » n'est pas sous « /a/projet ».
        val d = Regex.escape(dir)
        s = Regex("""(?<![\w./~-])$d/+(?=[^\s"'/])""").replace(s, "")
        s = Regex("""(?<![\w./~-])$d/?(?![\w./-])""").replace(s, ".")
    }
    return BLANKS.replace(s, " ").trim()
}

// Chemin raccourci par le début, aux séparateurs : « …/workspace/xolo ». Rend
// la plus longue forme que [fits] accepte, à défaut le dernier élément.
fun shortenPath(path: String, fits: (String) -> Boolean): String {
    if (fits(path)) return path
    val parts = path.trimEnd('/').split('/').filter { it.isNotEmpty() }
    for (n in parts.size - 1 downTo 1) {
        val s = "…/" + parts.takeLast(n).joinToString("/")
        if (n == 1 || fits(s)) return s
    }
    return path
}
