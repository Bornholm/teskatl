package org.teskatl.app.markdown

import androidx.compose.foundation.background
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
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
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextOverflow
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
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        if (blocks.isEmpty() && streaming) StreamingCursorOnly()
        blocks.forEachIndexed { index, block ->
            val last = streaming && index == blocks.lastIndex
            when (block) {
                is Block.Paragraph -> Prose(block.inlines, Teskatl.type.message, last)
                is Block.Heading -> Prose(
                    block.inlines,
                    Teskatl.type.message.copy(
                        fontWeight = if (block.level <= 2) FontWeight.Medium else FontWeight.Medium,
                        fontSize = when (block.level) { 1 -> 18.sp; 2 -> 16.sp; else -> 15.sp },
                        lineHeight = 24.sp,
                    ),
                    last,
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
                Block.Rule -> Box(Modifier.fillMaxWidth().height(1.dp).background(c.outlineVariant))
            }
        }
    }
}

@Composable
private fun StreamingCursorOnly() {
    Box(Modifier.size(width = 8.dp, height = 16.dp).background(Teskatl.colors.primary))
}

@Composable
private fun Prose(inlines: List<Inline>, style: TextStyle, cursor: Boolean, modifier: Modifier = Modifier) {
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
    Text(text, style = style, color = style.color.takeOrElse(c.onSurface), inlineContent = inline, modifier = modifier)
}

private fun androidx.compose.ui.graphics.Color.takeOrElse(other: androidx.compose.ui.graphics.Color) =
    if (this == androidx.compose.ui.graphics.Color.Unspecified) other else this

private fun AnnotatedString.Builder.appendInlines(inlines: List<Inline>, c: TeskatlColors) {
    for (i in inlines) {
        when (i) {
            is Inline.Text -> append(i.text)
            is Inline.Code -> withStyle(SpanStyle(fontFamily = Mono, fontSize = 13.sp, background = c.surfaceContainerHigh)) {
                append('\u2009')
                append(i.text)
                append('\u2009')
            }
            is Inline.Strong -> withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { appendInlines(i.children, c) }
            is Inline.Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { appendInlines(i.children, c) }
            is Inline.Link -> withLink(
                LinkAnnotation.Url(i.url, TextLinkStyles(SpanStyle(color = c.primary, textDecoration = TextDecoration.Underline))),
            ) { append(i.text) }
        }
    }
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
// colonnes de numéros, signe + ou − en plus du fond (jamais la couleur seule).
@Composable
fun DiffCard(diff: Diff, modifier: Modifier = Modifier) {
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
        androidx.compose.foundation.layout.BoxWithConstraints(Modifier.fillMaxWidth()) {
        val viewport = maxWidth
        Column(Modifier.horizontalScroll(scroll).padding(vertical = 8.dp).width(androidx.compose.foundation.layout.IntrinsicSize.Max).widthIn(min = viewport)) {
            for (l in diff.lines) {
                val (bg, fg) = when (l.kind) {
                    DiffKind.ADDED -> c.addedBg to c.addedText
                    DiffKind.REMOVED -> c.removedBg to c.removedText
                    DiffKind.HUNK -> c.surfaceContainerHigh to c.onSurfaceVariant
                    DiffKind.CONTEXT -> androidx.compose.ui.graphics.Color.Transparent to c.onSurface
                }
                Row(Modifier.fillMaxWidth().background(bg).padding(end = 12.dp)) {
                    Num(l.oldNo)
                    Num(l.newNo)
                    Text(sign(l.kind), style = Teskatl.type.code.copy(fontWeight = FontWeight.Bold), color = fg, modifier = Modifier.width(24.dp).padding(start = 8.dp))
                    Text(l.text.replace("\t", "    "), style = Teskatl.type.code, color = fg, softWrap = false)
                }
            }
        }
        }
        ScrollIndicator(scroll)
    }
}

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
