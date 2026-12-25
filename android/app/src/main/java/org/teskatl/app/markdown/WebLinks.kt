package org.teskatl.app.markdown

// Adresses web écrites telles quelles dans un texte.
object WebLinks {
    private val start = Regex("https?://[\\p{L}\\p{N}\\[]", RegexOption.IGNORE_CASE)
    private val openable = Regex("^(https?://|mailto:).+", RegexOption.IGNORE_CASE)

    // Fin de l'adresse qui commence en [from], ou null s'il n'y en a pas. La
    // ponctuation finale et une parenthèse fermée sans avoir été ouverte
    // appartiennent à la phrase.
    fun end(s: String, from: Int, to: Int = s.length): Int? {
        if (s[from] != 'h' && s[from] != 'H') return null
        if (from > 0 && s[from - 1].isLetterOrDigit()) return null
        val m = start.matchAt(s, from)?.takeIf { it.range.last < to } ?: return null
        var end = m.range.last + 1
        while (end < to && !s[end].isWhitespace() && s[end] !in "<>`\"«»“”") end++
        while (end > m.range.last + 1) {
            val last = s[end - 1]
            val open = when (last) { ')' -> '('; ']' -> '['; else -> null }
            val drop = if (open == null) last in "?!.,:;*_~'’…" else {
                val url = s.substring(from, end)
                url.count { it == last } > url.count { it == open }
            }
            if (!drop) break
            end--
        }
        return end
    }

    // Adresse que le téléphone peut ouvrir, ou null : un chemin de la machine
    // n'y mène nulle part. Android ne connaît que les schémas en minuscules.
    fun target(url: String): String? =
        if (openable.matches(url)) url.substringBefore(':').lowercase() + ":" + url.substringAfter(':') else null

    // Texte sans Markdown, découpé en morceaux ordinaires et en liens.
    fun split(text: String): List<Inline> {
        val out = mutableListOf<Inline>()
        var plain = 0
        var i = 0
        while (i < text.length) {
            val end = end(text, i)
            if (end == null) {
                i++
                continue
            }
            if (i > plain) out += Inline.Text(text.substring(plain, i))
            val url = text.substring(i, end)
            out += Inline.Link(url, url)
            i = end
            plain = end
        }
        if (plain < text.length) out += Inline.Text(text.substring(plain))
        return out
    }
}
