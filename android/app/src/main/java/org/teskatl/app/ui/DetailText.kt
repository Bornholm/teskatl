package org.teskatl.app.ui

import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import org.teskatl.app.R
import org.teskatl.app.ui.theme.Radius
import org.teskatl.app.ui.theme.Teskatl

// Lecture des textes longs d'un écran de détail : lignes coupées à la
// largeur de l'écran, ou entières avec défilement horizontal. Le choix est
// un réglage : il vaut pour tous les écrans de détail.
class LineWrap(val on: Boolean = true, val set: (Boolean) -> Unit = {})

// Longueur de ligne à partir de laquelle le choix change quelque chose.
private const val LONG_LINE = 34

// Titre d'une section et ses actions : retour à la ligne si une ligne est
// longue parmi [shown], copie de [text].
@Composable
fun DetailSection(title: String, text: String, wrap: LineWrap, shown: List<String> = listOf(text)) {
    val clipboard = LocalClipboardManager.current
    Row(Modifier.fillMaxWidth().heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
        SectionHeader(title, Modifier.weight(1f))
        if (shown.any { s -> s.lineSequence().any { it.length > LONG_LINE } }) {
            // L'icône et le libellé disent ce que le bouton fera.
            IconBtn(
                if (wrap.on) TkIcons.WholeLines else TkIcons.WrapLines,
                stringResource(if (wrap.on) R.string.lines_whole else R.string.lines_wrap),
                { wrap.set(!wrap.on) }, tint = Teskatl.colors.primary, iconSize = 18.dp,
            )
        }
        TextAction(stringResource(R.string.action_copy), { clipboard.setText(AnnotatedString(text)) }, TkIcons.Copy, small = true)
    }
}

// Carte de texte à chasse fixe, sans titre : la section en tient lieu.
@Composable
private fun DetailCard(wrap: Boolean, content: @Composable (ScrollState) -> Unit) {
    val scroll = rememberScrollState()
    CardBox(Modifier.fillMaxWidth(), border = Teskatl.colors.outlineVariant, radius = Radius.code, padding = PaddingValues(0.dp)) {
        content(scroll)
        if (!wrap) ScrollIndicator(scroll)
    }
}

@Composable
fun DetailText(text: String, wrap: Boolean) = DetailCard(wrap) { scroll ->
    Text(
        text.replace("\t", "    "), style = Teskatl.type.code, color = Teskatl.colors.onSurface, softWrap = wrap,
        modifier = Modifier.fillMaxWidth().then(if (wrap) Modifier else Modifier.horizontalScroll(scroll)).padding(12.dp),
    )
}

// Longueur au-delà de laquelle une valeur passe sous son nom.
private const val INLINE_VALUE = 28

fun fitsBeside(name: String, value: String) = '\n' !in value && name.length + value.length <= INLINE_VALUE

// Arguments d'un appel. Une valeur courte suit son nom ; une longue passe
// dessous et prend toute la largeur.
@Composable
fun ArgumentsCard(args: List<Pair<String, String>>, wrap: Boolean) = DetailCard(wrap) { scroll ->
    val c = Teskatl.colors
    Column(
        Modifier.fillMaxWidth().then(if (wrap) Modifier else Modifier.horizontalScroll(scroll)).padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        for ((name, value) in args) {
            val shown = value.replace("\t", "    ")
            if (fitsBeside(name, value)) {
                Row(Modifier.semantics(mergeDescendants = true) {}, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    if (name.isNotEmpty()) Text(name, style = Teskatl.type.code, color = c.onSurfaceVariant)
                    Text(shown, style = Teskatl.type.code, color = c.onSurface, softWrap = wrap)
                }
            } else {
                Column(Modifier.semantics(mergeDescendants = true) {}, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (name.isNotEmpty()) Text(name, style = Teskatl.type.code, color = c.onSurfaceVariant)
                    Text(shown, style = Teskatl.type.code, color = c.onSurface, softWrap = wrap)
                }
            }
        }
    }
}
