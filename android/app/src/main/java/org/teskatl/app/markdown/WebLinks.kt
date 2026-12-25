package org.teskatl.app.markdown

// Adresses web écrites telles quelles dans un texte.
object WebLinks {
    private val start = Regex("https?://[\\p{L}\\p{N}\\[]", RegexOption.IGNORE_CASE)
    private val openable = Regex("^(https?://|mailto:|tel:|sms:|geo:|market://).+", RegexOption.IGNORE_CASE)

    // Fin de l'adresse qui commence en [from], ou null s'il n'y en a pas. La
    // ponctuation finale appartient à la phrase, comme une parenthèse fermée sans
    // avoir été ouverte et tout ce qui la suit.
    fun end(s: String, from: Int, to: Int = s.length): Int? {
        if (s[from] != 'h' && s[from] != 'H') return null
        if (from > 0 && s[from - 1].isLetterOrDigit()) return null
        val m = start.matchAt(s, from)?.takeIf { it.range.last < to } ?: return null
        var end = m.range.last
        var round = 0
        var square = 0
        while (end < to && !s[end].isWhitespace() && s[end] !in "<>`\"«»“”") {
            when (s[end]) {
                '(' -> round++
                ')' -> if (round-- == 0) break
                '[' -> square++
                ']' -> if (square-- == 0) break
                // Adresses énumérées sans espace.
                ',', ';' -> if (start.matchesAt(s, end + 1)) break
            }
            end++
        }
        while (end > m.range.last + 1 && s[end - 1] in "?!.,:;*_~'’…") end--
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
