package org.teskatl.app.ui.conversation

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import org.teskatl.app.R
import org.teskatl.app.conversation.commonIndent
import org.teskatl.app.conversation.editArguments
import org.teskatl.app.markdown.Diff
import org.teskatl.app.markdown.DiffCard
import org.teskatl.app.markdown.shownText
import org.teskatl.app.ui.ArgumentsCard
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.DetailSection
import org.teskatl.app.ui.LineWrap
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TkIcons

// Arguments d'un appel : les modifications de texte en diff, le reste par
// nom et valeur. La copie de la section donne toujours les arguments bruts.
@Composable
fun ArgumentsSection(args: List<Pair<String, String>>, wrap: LineWrap) {
    val edit = remember(args) { editArguments(args) }
    if (edit == null) {
        Column {
            DetailSection(stringResource(R.string.section_arguments), formatArguments(args), wrap, args.map { it.second })
            ArgumentsCard(args, wrap.on)
        }
        return
    }
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        // La plus longue ligne montrée suffit à dire si le retour à la ligne
        // change quelque chose.
        val longest = remember(edit) {
            edit.diffs.mapNotNull { d -> d.lines.maxByOrNull { shownLength(it.text) }?.let { shownText(it.text, d.commonIndent().length) } }
        }
        DetailSection(stringResource(R.string.section_arguments), formatArguments(args), wrap, edit.others.map { it.second } + longest)
        if (edit.others.isNotEmpty()) ArgumentsCard(edit.others, wrap.on)
        edit.diffs.forEachIndexed { i, d ->
            key(i) {
                EditCard(d, if (edit.diffs.size > 1) stringResource(R.string.edit_of, i + 1, edit.diffs.size) else null, wrap.on)
            }
        }
    }
}

@Composable
private fun EditCard(diff: Diff, title: String?, wrap: Boolean) {
    var limit by rememberSaveable(diff) { mutableIntStateOf(EDIT_PAGE) }
    val indent = remember(diff) { diff.commonIndent().length }
    DiffCard(diff.copy(file = title), wrap = wrap, limit = limit, indent = indent)
    if (limit < diff.lines.size) {
        PillButton(stringResource(R.string.edit_more, diff.lines.size - limit), { limit += EDIT_PAGE }, kind = BtnKind.TONAL, icon = TkIcons.ChevronDown)
    }
}

private fun shownLength(text: String) = text.length + 3 * text.count { it == '\t' }

private const val EDIT_PAGE = 100
