package org.teskatl.app.markdown

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.CollectionInfo
import androidx.compose.ui.semantics.CollectionItemInfo
import androidx.compose.ui.semantics.collectionInfo
import androidx.compose.ui.semantics.collectionItemInfo
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.em
import androidx.compose.ui.unit.sp
import org.teskatl.app.R
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.CodeCard
import org.teskatl.app.ui.ScrollIndicator
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Radius
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.ui.theme.TeskatlColors

private const val CURSOR = "cursor"

// Affiche un texte Markdown. Pendant la génération, un curseur suit le
// dernier caractère reçu.
@Composable
fun MarkdownView(text: String, streaming: Boolean, modifier: Modifier = Modifier) {
    val blocks = remember(text) { Markdown.parse(text) }
    val c = Teskatl.colors
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(10.dp)) {
        if (blocks.isEmpty() && streaming) StreamingCursorOnly()
        blocks.forEachIndexed { index, block ->
            val last = streaming && index == blocks.lastIndex
            when (block) {
                is Block.Paragraph -> Prose(block.inlines, Teskatl.type.message, last)
                is Block.Heading -> Prose(
                    block.inlines,
                    Teskatl.type.message.copy(
                        fontWeight = FontWeight.Bold,
                        fontSize = when (block.level) { 1 -> 20.sp; 2 -> 18.sp; else -> 17.sp },
                        lineHeight = when (block.level) { 1 -> 28.sp; else -> 24.sp },
                    ),
                    last,
                    // Un titre tient à ce qui le suit.
                    Modifier.padding(top = if (index > 0) 8.dp else 0.dp),
                )
                is Block.ListBlock -> Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    block.items.forEachIndexed { i, item ->
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(
                                if (block.ordered) "${block.start + i}." else "•",
                                style = Teskatl.type.message, color = c.onSurfaceVariant,
                                modifier = Modifier.width(if (block.ordered) 22.dp else 12.dp),
                            )
                            Prose(item, Teskatl.type.message, last && i == block.items.lastIndex, Modifier.weight(1f))
                        }
                    }
                }
                is Block.Quote -> Row(Modifier.fillMaxWidth()) {
                    Box(Modifier.width(3.dp).height(22.dp).background(c.outlineVariant))
                    Prose(block.inlines, Teskatl.type.message.copy(color = c.onSurfaceVariant), last, Modifier.padding(start = 10.dp))
                }
                is Block.Code -> if (block.language.equals("diff", ignoreCase = true) || block.language.equals("patch", ignoreCase = true)) {
                    DiffCard(DiffParser.parse(block.text))
                } else {
                    CodeCard(languageLabel(block.language), block.text)
                }
                is Block.Table -> TableCard(block, last)
                Block.Rule -> Box(Modifier.fillMaxWidth().height(1.dp).background(c.outlineVariant))
            }
        }
    }
}

private val MIN_COLUMN = 48.dp
private val MAX_COLUMN = 220.dp

// Tableau en grille. Une colonne prend la largeur de son contenu, bornée à
// [MAX_COLUMN] si la place manque ; un tableau plus large que l'écran défile.
@Composable
private fun TableCard(table: Block.Table, cursor: Boolean) {
    val c = Teskatl.colors
    val scroll = rememberScrollState()
    val rows = remember(table) { listOf(table.header) + table.rows }
    val columns = table.aligns.size
    CardBox(Modifier.fillMaxWidth(), border = c.outlineVariant, radius = Radius.code, padding = PaddingValues(0.dp)) {
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val viewport = constraints.maxWidth
            Layout(
                modifier = Modifier.horizontalScroll(scroll).semantics { collectionInfo = CollectionInfo(rows.size, columns) },
                content = {
                    rows.forEachIndexed { r, row ->
                        row.forEachIndexed { i, cell ->
                            val style = Teskatl.type.body.copy(
                                fontWeight = if (r == 0) FontWeight.Bold else null,
                                textAlign = when (table.aligns[i]) {
                                    Align.START -> TextAlign.Start
                                    Align.CENTER -> TextAlign.Center
                                    Align.END -> TextAlign.End
                                },
                            )
                            Prose(
                                cell, style, cursor && r == rows.lastIndex && i == columns - 1,
                                Modifier.padding(horizontal = 12.dp, vertical = 8.dp).semantics { collectionItemInfo = CollectionItemInfo(r, 1, i, 1) },
                                // L'en-tête a déjà le fond habituel du code.
                                codeBackground = if (r == 0) c.surfaceContainer else c.surfaceContainerHigh,
                            )
                        }
                    }
                    // Fond de l'en-tête, puis un trait au-dessus de chaque ligne.
                    Box(Modifier.background(c.surfaceContainerHigh))
                    repeat(rows.size - 1) { Box(Modifier.background(c.outlineVariant)) }
                },
            ) { measurables, _ ->
                val cells = measurables.take(rows.size * columns).chunked(columns)
                val natural = List(columns) { i -> maxOf(MIN_COLUMN.roundToPx(), cells.maxOf { it[i].maxIntrinsicWidth(Constraints.Infinity) }) }
                val widths = natural.map { minOf(it, MAX_COLUMN.roundToPx()) }.toIntArray()
                // La place libre va aux colonnes bornées, puis à la dernière.
                var free = maxOf(0, viewport - widths.sum())
                for (i in widths.indices) {
                    val more = minOf(free, natural[i] - widths[i])
                    widths[i] += more
                    free -= more
                }
                widths[columns - 1] += free
                val width = widths.sum()
                val placed = cells.map { row -> row.mapIndexed { i, m -> m.measure(Constraints.fixedWidth(widths[i])) } }
                val heights = placed.map { row -> row.maxOf { it.height } }
                val header = measurables[rows.size * columns].measure(Constraints.fixed(width, heights[0]))
                val lines = measurables.drop(rows.size * columns + 1).map { it.measure(Constraints.fixed(width, 1.dp.roundToPx())) }
                layout(width, heights.sum()) {
                    header.place(0, 0)
                    var y = 0
                    placed.forEachIndexed { r, row ->
                        if (r > 0) lines[r - 1].place(0, y)
                        var x = 0
                        row.forEachIndexed { i, p ->
                            p.place(x, y)
                            x += widths[i]
                        }
                        y += heights[r]
                    }
                }
            }
        }
        if (scroll.maxValue > 0) Spacer(Modifier.height(8.dp))
        ScrollIndicator(scroll)
    }
}

@Composable
private fun StreamingCursorOnly() {
    Box(Modifier.size(width = 8.dp, height = 16.dp).background(Teskatl.colors.primary))
}

@Composable
private fun Prose(
    inlines: List<Inline>, style: TextStyle, cursor: Boolean, modifier: Modifier = Modifier,
    codeBackground: Color = Teskatl.colors.surfaceContainerHigh,
) {
    val c = Teskatl.colors
    val text = remember(inlines, cursor, c) {
        buildAnnotatedString {
            appendInlines(inlines, c)
            if (cursor) {
                append(' ')
                appendInlineContent(CURSOR, "▍")
            }
        }
    }
    val inline = if (cursor) {
        mapOf(
            CURSOR to InlineTextContent(Placeholder(0.55.em, 1.1.em, PlaceholderVerticalAlign.TextCenter)) {
                Box(Modifier.fillMaxWidth().height(16.dp).background(Teskatl.colors.primary))
            },
        )
    } else emptyMap()
    var layout by remember { mutableStateOf<TextLayoutResult?>(null) }
    Text(
        text, style = style, color = style.color.takeOrElse(c.onSurface), inlineContent = inline, onTextLayout = { layout = it },
        modifier = modifier.drawBehind { layout?.let { drawInlineCode(it, codeBackground) } },
    )
}

private const val CODE_TAG = "code"

// Fond du code en ligne, à la hauteur des caractères : celui d'un style de
// texte prend toute la hauteur de ligne, et deux lignes voisines se
// touchent.
private fun DrawScope.drawInlineCode(layout: TextLayoutResult, color: Color) {
    val text = layout.layoutInput.text
    val radius = CornerRadius(4.dp.toPx())
    val above = 13.sp.toPx()
    val below = 4.sp.toPx()
    for (range in text.getStringAnnotations(CODE_TAG, 0, text.length)) {
        for (line in layout.getLineForOffset(range.start)..layout.getLineForOffset(range.end - 1)) {
            val start = maxOf(range.start, layout.getLineStart(line))
            val end = minOf(range.end, layout.getLineEnd(line, visibleEnd = true))
            if (end <= start) continue
            val left = layout.getBoundingBox(start).left
            val right = layout.getBoundingBox(end - 1).right
            val base = layout.getLineBaseline(line)
            drawRoundRect(color, Offset(left, base - above), Size(right - left, above + below), radius)
        }
    }
}

private fun androidx.compose.ui.graphics.Color.takeOrElse(other: androidx.compose.ui.graphics.Color) =
    if (this == androidx.compose.ui.graphics.Color.Unspecified) other else this

private fun AnnotatedString.Builder.appendInlines(inlines: List<Inline>, c: TeskatlColors) {
    for (i in inlines) {
        when (i) {
            is Inline.Text -> append(i.text)
            is Inline.Code -> {
                pushStringAnnotation(CODE_TAG, "")
                withStyle(SpanStyle(fontFamily = Mono, fontSize = 13.sp)) {
                    append('\u2009')
                    append(i.text)
                    append('\u2009')
                }
                pop()
            }
            is Inline.Strong -> withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { appendInlines(i.children, c) }
            is Inline.Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { appendInlines(i.children, c) }
            is Inline.Link -> appendLink(i, c.primary)
        }
    }
}

private fun AnnotatedString.Builder.appendLink(link: Inline.Link, color: Color) {
    val url = WebLinks.target(link.url) ?: return append(link.text)
    withLink(LinkAnnotation.Url(url, TextLinkStyles(SpanStyle(color = color, textDecoration = TextDecoration.Underline)))) { append(link.text) }
}

// Texte sans Markdown dont les adresses web s'ouvrent au toucher.
@Composable
fun LinkedText(text: String, style: TextStyle, color: Color, modifier: Modifier = Modifier, maxLines: Int = Int.MAX_VALUE) {
    val linked = remember(text, color) {
        buildAnnotatedString {
            for (part in WebLinks.split(text)) if (part is Inline.Link) appendLink(part, color) else append((part as Inline.Text).text)
        }
    }
    Text(linked, modifier, style = style, color = color, maxLines = maxLines, overflow = TextOverflow.Ellipsis)
}

// Nom lisible d'un langage de bloc de code.
fun languageLabel(lang: String?): String = when (lang?.lowercase()) {
    null, "" -> "Code"
    "go", "golang" -> "Go"
    "ts", "typescript" -> "TypeScript"
    "js", "javascript" -> "JavaScript"
    "kt", "kotlin" -> "Kotlin"
    "sh", "bash", "shell", "zsh", "console" -> "Shell"
    "text", "txt", "plain" -> "Texte"
    "json" -> "JSON"
    "yaml", "yml" -> "YAML"
    "py", "python" -> "Python"
    "rs", "rust" -> "Rust"
    "sql" -> "SQL"
    "md", "markdown" -> "Markdown"
    else -> lang.replaceFirstChar { it.uppercase() }
}

// Différence de code : fichier, compte des ajouts et suppressions, deux
// colonnes de numéros s'ils sont connus, signe + ou − en plus du fond (jamais
// la couleur seule). [limit] borne les lignes montrées, [indent] ôte autant de
// caractères au début de chacune ; les comptes et la copie portent sur tout.
@Composable
fun DiffCard(diff: Diff, modifier: Modifier = Modifier, wrap: Boolean = false, limit: Int = Int.MAX_VALUE, indent: Int = 0) {
    val numbered = diff.lines.any { it.oldNo != null || it.newNo != null }
    val c = Teskatl.colors
    val scroll = rememberScrollState()
    val clipboard = LocalClipboardManager.current
    val summary = stringResource(R.string.cd_diff_summary, diff.file ?: "", diff.added, diff.removed)
    CardBox(modifier.fillMaxWidth(), border = c.outlineVariant, radius = Radius.code, padding = PaddingValues(0.dp)) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 40.dp).padding(start = 12.dp).semantics(mergeDescendants = true) { contentDescription = summary },
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(diff.file ?: stringResource(R.string.diff_untitled), style = Teskatl.type.codeMeta, color = c.onSurface, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
            Count("+${diff.added}", c.addedBg, c.addedText)
            Count("−${diff.removed}", c.removedBg, c.removedText)
            Box(Modifier.weight(1f, fill = true))
            TextAction(
                stringResource(R.string.action_copy),
                { clipboard.setText(AnnotatedString(diff.lines.joinToString("\n") { sign(it.kind) + it.text })) },
                TkIcons.Copy, small = true,
            )
        }
        BoxWithConstraints(Modifier.fillMaxWidth()) {
        val viewport = maxWidth
        val lines = if (wrap) Modifier.fillMaxWidth().padding(vertical = 8.dp)
        else Modifier.horizontalScroll(scroll).padding(vertical = 8.dp).width(androidx.compose.foundation.layout.IntrinsicSize.Max).widthIn(min = viewport)
        Column(lines) {
            for (l in diff.lines.take(limit)) {
                val (bg, fg) = when (l.kind) {
                    DiffKind.ADDED -> c.addedBg to c.addedText
                    DiffKind.REMOVED -> c.removedBg to c.removedText
                    DiffKind.HUNK -> c.surfaceContainerHigh to c.onSurfaceVariant
                    DiffKind.CONTEXT -> androidx.compose.ui.graphics.Color.Transparent to c.onSurface
                }
                Row(Modifier.fillMaxWidth().background(bg).padding(end = 12.dp)) {
                    if (numbered) {
                        Num(l.oldNo)
                        Num(l.newNo)
                    }
                    Text(sign(l.kind), style = Teskatl.type.code.copy(fontWeight = FontWeight.Bold), color = fg, modifier = Modifier.width(24.dp).padding(start = 8.dp))
                    Text(
                        shownText(l.text, indent), style = Teskatl.type.code, color = fg, softWrap = wrap,
                        modifier = if (wrap) Modifier.weight(1f) else Modifier,
                    )
                }
            }
        }
        }
        if (!wrap) ScrollIndicator(scroll)
    }
}

// Ligne d'un diff telle qu'affichée.
fun shownText(text: String, indent: Int) = text.drop(indent).replace("\t", "    ")

private fun sign(k: DiffKind) = when (k) {
    DiffKind.ADDED -> "+"
    DiffKind.REMOVED -> "−"
    else -> " "
}

@Composable
private fun Num(n: Int?) {
    Text(
        n?.toString() ?: "", style = Teskatl.type.code, color = Teskatl.colors.onSurfaceVariant,
        modifier = Modifier.width(36.dp).padding(start = 8.dp),
    )
}

@Composable
private fun Count(text: String, bg: androidx.compose.ui.graphics.Color, fg: androidx.compose.ui.graphics.Color) {
    Text(
        text, style = Teskatl.type.codeMeta.copy(fontWeight = FontWeight.Bold), color = fg,
        modifier = Modifier.clip(RoundedCornerShape(4.dp)).background(bg).padding(horizontal = 6.dp, vertical = 2.dp),
    )
}
