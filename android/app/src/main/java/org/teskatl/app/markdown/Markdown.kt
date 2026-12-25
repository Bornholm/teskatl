package org.teskatl.app.markdown

// Analyse Markdown réduite aux besoins d'une conversation : titres,
// paragraphes, listes, citations, séparateurs, tableaux, blocs de code et
// différences.
//
// Elle tolère un texte incomplet, coupé à n'importe quel caractère pendant
// la génération (F07-16) : un bloc de code non fermé court jusqu'à la fin,
// un marqueur en ligne non fermé reste du texte. Elle ne lève jamais
// d'exception.

sealed interface Block {
    data class Heading(val level: Int, val inlines: List<Inline>) : Block
    data class Paragraph(val inlines: List<Inline>) : Block
    data class ListBlock(val ordered: Boolean, val start: Int, val items: List<List<Inline>>) : Block
    data class Quote(val inlines: List<Inline>) : Block
    data class Code(val language: String?, val text: String, val closed: Boolean) : Block
    data object Rule : Block

    // Chaque ligne a autant de cellules que [header], et [aligns] aussi.
    data class Table(val header: List<List<Inline>>, val aligns: List<Align>, val rows: List<List<List<Inline>>>) : Block
}

enum class Align { START, CENTER, END }

sealed interface Inline {
    data class Text(val text: String) : Inline
    data class Code(val text: String) : Inline
    data class Strong(val children: List<Inline>) : Inline
    data class Emphasis(val children: List<Inline>) : Inline
    data class Link(val text: String, val url: String) : Inline
}

object Markdown {

    private val heading = Regex("^(#{1,6})\\s+(.*)$")
    private val bullet = Regex("^\\s{0,3}[-*+]\\s+(.*)$")
    private val ordered = Regex("^\\s{0,3}(\\d{1,9})[.)]\\s+(.*)$")
    private val fence = Regex("^\\s{0,3}(```+|~~~+)\\s*([^`\\s]*)\\s*$")
    private val rule = Regex("^\\s{0,3}([-*_])(\\s*\\1){2,}\\s*$")

    private val delimiterCell = Regex("^:?-+:?$")
    private val codeOrBreak = Regex("(`+).*?\\1|<br\\s*/?>", RegexOption.IGNORE_CASE)

    // « <br> » coupe la ligne d'une cellule, sauf dans du code.
    private fun breakLines(cell: String) = codeOrBreak.replace(cell) { if (it.value[0] == '<') "\n" else it.value }

    // Cellules d'une ligne de tableau. « \| » est une barre, même dans du code
    // (GFM). Au-delà de [limit], le reste va dans la dernière cellule : GFM le
    // jette, mais un modèle oublie souvent d'échapper une barre.
    private fun cells(line: String, limit: Int = Int.MAX_VALUE): List<String> {
        val s = line.trim().removePrefix("|").let { if (it.endsWith("|") && !it.endsWith("\\|")) it.dropLast(1) else it }
        val out = mutableListOf<String>()
        val cell = StringBuilder()
        var i = 0
        while (i < s.length) {
            when {
                s.startsWith("\\|", i) -> {
                    cell.append('|')
                    i++
                }
                s[i] == '|' && out.size + 1 < limit -> {
                    out += cell.toString().trim()
                    cell.clear()
                }
                else -> cell.append(s[i])
            }
            i++
        }
        out += cell.toString().trim()
        return out
    }

    // Alignements lus dans la ligne de tirets, ou null si [header] et
    // [delimiter] n'ouvrent pas un tableau.
    private fun aligns(header: String, delimiter: String?): List<Align>? {
        if (delimiter == null || '|' !in header || '|' !in delimiter) return null
        val marks = cells(delimiter)
        if (!marks.all(delimiterCell::matches) || marks.size != cells(header).size) return null
        return marks.map {
            when {
                !it.endsWith(":") -> Align.START
                it.startsWith(":") -> Align.CENTER
                else -> Align.END
            }
        }
    }

    private fun startsBlock(line: String) = fence.matches(line) || heading.matches(line) || rule.matches(line) ||
        bullet.matches(line) || ordered.matches(line) || line.trimStart().startsWith(">")

    fun parse(source: String): List<Block> {
        val lines = source.replace("\r\n", "\n").split('\n')
        val blocks = mutableListOf<Block>()
        val para = mutableListOf<String>()
        var i = 0

        fun flushPara() {
            if (para.isNotEmpty()) {
                blocks += Block.Paragraph(inlines(para.joinToString("\n")))
                para.clear()
            }
        }

        while (i < lines.size) {
            val line = lines[i]
            val f = fence.matchEntire(line)
            if (f != null) {
                flushPara()
                val marker = f.groupValues[1]
                val lang = f.groupValues[2].ifBlank { null }
                val body = mutableListOf<String>()
                i++
                var closed = false
                while (i < lines.size) {
                    val l = lines[i]
                    if (l.trim().startsWith(marker.take(3)) && l.trim().trimStart(marker[0]).isBlank()) {
                        closed = true
                        i++
                        break
                    }
                    body += l
                    i++
                }
                blocks += Block.Code(lang, body.joinToString("\n"), closed)
                continue
            }
            when {
                line.isBlank() -> flushPara()
                rule.matches(line) && para.isEmpty() -> blocks += Block.Rule
                heading.matches(line) -> {
                    flushPara()
                    val m = heading.matchEntire(line)!!
                    blocks += Block.Heading(m.groupValues[1].length, inlines(m.groupValues[2].trimEnd('#', ' ')))
                }
                bullet.matches(line) || ordered.matches(line) -> {
                    flushPara()
                    val isOrdered = ordered.matches(line)
                    val start = ordered.matchEntire(line)?.groupValues?.get(1)?.toIntOrNull() ?: 1
                    val items = mutableListOf<String>()
                    while (i < lines.size) {
                        val l = lines[i]
                        val b = if (isOrdered) ordered.matchEntire(l)?.groupValues?.get(2) else bullet.matchEntire(l)?.groupValues?.get(1)
                        when {
                            b != null -> items += b
                            l.isNotBlank() && items.isNotEmpty() && l.startsWith("  ") -> items[items.lastIndex] = items.last() + " " + l.trim()
                            else -> break
                        }
                        i++
                    }
                    blocks += Block.ListBlock(isOrdered, start, items.map { inlines(it) })
                    continue
                }
                line.trimStart().startsWith(">") -> {
                    flushPara()
                    val quoted = mutableListOf<String>()
                    while (i < lines.size && lines[i].trimStart().startsWith(">")) {
                        quoted += lines[i].trimStart().removePrefix(">").removePrefix(" ")
                        i++
                    }
                    blocks += Block.Quote(inlines(quoted.joinToString("\n")))
                    continue
                }
                aligns(line, lines.getOrNull(i + 1)) != null -> {
                    flushPara()
                    val aligns = aligns(line, lines[i + 1])!!
                    fun row(l: String) = cells(l, aligns.size).let { r -> List(aligns.size) { inlines(breakLines(r.getOrElse(it) { "" })) } }
                    val rows = mutableListOf<List<List<Inline>>>()
                    i += 2
                    // Une ligne sans barre est la suite du texte. Sans celle du bord
                    // quand l'en-tête l'a, il lui faut le bon nombre de cellules.
                    val edge = line.trimStart().startsWith("|")
                    fun continues(l: String) = '|' in l && !startsBlock(l) &&
                        (!edge || l.trimStart().startsWith("|") || cells(l).size == aligns.size)
                    while (i < lines.size && continues(lines[i])) rows += row(lines[i++])
                    blocks += Block.Table(row(line), aligns, rows)
                    continue
                }
                // Les espaces en tête de ligne d'un paragraphe ne comptent pas
                // (CommonMark) : certains modèles commencent leur réponse par un.
                else -> para += line.trimStart()
            }
            i++
        }
        flushPara()
        return blocks
    }

    // Analyse en ligne : `code`, **gras**, *italique* ou _italique_, liens et
    // adresses web écrites telles quelles.
    fun inlines(text: String): List<Inline> = InlineParser(text).parse(0, text.length)

    private class InlineParser(val s: String) {
        fun parse(from: Int, to: Int): List<Inline> {
            val out = mutableListOf<Inline>()
            val buf = StringBuilder()
            fun flush() {
                if (buf.isNotEmpty()) {
                    out += Inline.Text(buf.toString())
                    buf.clear()
                }
            }
            var i = from
            while (i < to) {
                val c = s[i]
                val web = WebLinks.end(s, i, to)
                if (web != null) {
                    flush()
                    val url = s.substring(i, web)
                    out += Inline.Link(url, url)
                    i = web
                    continue
                }
                when {
                    c == '\\' && i + 1 < to && s[i + 1] in "\\`*_[]()#+-.!>" -> {
                        buf.append(s[i + 1])
                        i += 2
                        continue
                    }
                    c == '`' -> {
                        var ticks = 1
                        while (i + ticks < to && s[i + ticks] == '`') ticks++
                        val marker = "`".repeat(ticks)
                        val end = s.indexOf(marker, i + ticks).takeIf { it in 0 until to }
                        if (end != null) {
                            flush()
                            out += Inline.Code(s.substring(i + ticks, end).trim())
                            i = end + ticks
                            continue
                        }
                    }
                    (c == '*' || c == '_') && i + 1 < to && s[i + 1] == c -> {
                        val marker = "$c$c"
                        val end = s.indexOf(marker, i + 2).takeIf { it in (i + 3) until to }
                        if (end != null && !s[i + 2].isWhitespace()) {
                            flush()
                            out += Inline.Strong(parse(i + 2, end))
                            i = end + 2
                            continue
                        }
                    }
                    c == '*' || (c == '_' && (i == from || !s[i - 1].isLetterOrDigit())) -> {
                        var end = s.indexOf(c, i + 1)
                        while (end in (i + 1) until to - 1 && s[end + 1] == c) end = s.indexOf(c, end + 2)
                        val ok = end in (i + 2) until to && !s[i + 1].isWhitespace() && !s[end - 1].isWhitespace() &&
                            (c == '*' || end + 1 >= to || !s[end + 1].isLetterOrDigit())
                        if (ok) {
                            flush()
                            out += Inline.Emphasis(parse(i + 1, end))
                            i = end + 1
                            continue
                        }
                    }
                    // <https://…> : les chevrons ne se montrent pas.
                    c == '<' && i + 1 < to -> {
                        val end = s.indexOf('>', i + 1).takeIf { it in 0 until to }
                        if (end != null && WebLinks.end(s, i + 1, end) == end) {
                            i++
                            flush()
                            out += Inline.Link(s.substring(i, end), s.substring(i, end))
                            i = end + 1
                            continue
                        }
                    }
                    c == '[' -> {
                        val close = s.indexOf(']', i + 1).takeIf { it in 0 until to }
                        if (close != null && close + 1 < to && s[close + 1] == '(') {
                            val paren = closingParen(close + 2, to)
                            if (paren != null) {
                                flush()
                                out += Inline.Link(s.substring(i + 1, close), destination(s.substring(close + 2, paren)))
                                i = paren + 1
                                continue
                            }
                        }
                    }
                }
                buf.append(c)
                i++
            }
            flush()
            return out
        }

        // Parenthèse qui ferme la cible d'un lien : une adresse peut en
        // contenir des paires.
        private fun closingParen(from: Int, to: Int): Int? {
            var depth = 0
            for (i in from until to) when (s[i]) {
                '(' -> depth++
                ')' -> if (depth-- == 0) return i
            }
            return s.indexOf(')', from).takeIf { it in 0 until to }
        }

        // Cible sans ses chevrons ni le titre qui peut la suivre.
        private fun destination(raw: String): String = raw.trim().let {
            if (it.startsWith("<") && '>' in it) it.substring(1, it.indexOf('>')) else it.split(' ', '\n', limit = 2)[0]
        }
    }
}

// --- Différences unifiées -------------------------------------------------

enum class DiffKind { CONTEXT, ADDED, REMOVED, HUNK }

data class DiffLine(val kind: DiffKind, val oldNo: Int?, val newNo: Int?, val text: String)

data class Diff(val file: String?, val lines: List<DiffLine>) {
    val added get() = lines.count { it.kind == DiffKind.ADDED }
    val removed get() = lines.count { it.kind == DiffKind.REMOVED }
}

object DiffParser {
    private val hunk = Regex("^@@ -(\\d+)(?:,\\d+)? \\+(\\d+)(?:,\\d+)? @@(.*)$")

    // Lit une différence unifiée. Les numéros de ligne viennent des en-têtes
    // de bloc ; sans en-tête, ils partent de 1.
    fun parse(text: String): Diff {
        var file: String? = null
        var oldNo = 1
        var newNo = 1
        val out = mutableListOf<DiffLine>()
        var firstHunk = true
        for (raw in text.trimEnd('\n').split('\n')) {
            when {
                raw.startsWith("+++ ") -> file = raw.removePrefix("+++ ").removePrefix("b/").trim().takeIf { it != "/dev/null" } ?: file
                raw.startsWith("--- ") -> if (file == null) file = raw.removePrefix("--- ").removePrefix("a/").trim().takeIf { it != "/dev/null" }
                raw.startsWith("diff ") || raw.startsWith("index ") -> Unit
                raw.startsWith("@@") -> {
                    val m = hunk.matchEntire(raw)
                    if (m != null) {
                        oldNo = m.groupValues[1].toInt()
                        newNo = m.groupValues[2].toInt()
                    }
                    if (!firstHunk) out += DiffLine(DiffKind.HUNK, null, null, raw)
                    firstHunk = false
                }
                raw.startsWith("+") -> out += DiffLine(DiffKind.ADDED, null, newNo++, raw.substring(1))
                raw.startsWith("-") -> out += DiffLine(DiffKind.REMOVED, oldNo++, null, raw.substring(1))
                raw.startsWith("\\") -> Unit
                else -> out += DiffLine(DiffKind.CONTEXT, oldNo++, newNo++, raw.removePrefix(" "))
            }
        }
        return Diff(file, out)
    }
}
