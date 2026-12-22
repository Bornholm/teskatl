package org.teskatl.app.ui.models

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import java.text.NumberFormat
import org.teskatl.app.R
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.Capability
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.ModelInfo
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.shortModel
import org.teskatl.app.ui.CardBox
import org.teskatl.app.ui.Destination
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.RadioMark
import org.teskatl.app.ui.SectionHeader
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.conversation.VisibleSession
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.plural
import org.teskatl.app.ui.shortTokens
import org.teskatl.app.ui.theme.Teskatl

class ModelsActions(
    val back: () -> Unit = {},
    val search: (String) -> Unit = {},
    val model: (ModelInfo) -> Unit = {},
    val level: (String) -> Unit = {},
    val more: () -> Unit = {},
    val retry: () -> Unit = {},
)

@Composable
fun ModelsRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef) {
    val vm = viewModel { ModelsViewModel(repo, ref) }
    val state by vm.state.collectAsStateWithLifecycle()
    VisibleSession(repo, ref)
    if (state.session == null) return
    ModelsScreen(state, ModelsActions({ nav.pop() }, vm::search, vm::setModel, vm::setLevel, vm::more, vm::retry))
}

// Reste à parcourir quand la page suivante est demandée.
private const val AHEAD = 15

// Choix du modèle de la session et de son niveau de raisonnement.
@Composable
fun ModelsScreen(state: ModelsUiState, actions: ModelsActions) {
    val c = Teskatl.colors
    val session = state.session ?: return
    val focus = LocalFocusManager.current
    val list = rememberLazyListState()
    val sections = remember(state.list, state.recent, session.model) { modelSections(state.list, state.recent, session.model) }
    val nearEnd by remember { derivedStateOf { list.layoutInfo.run { (visibleItemsInfo.lastOrNull()?.index ?: 0) >= totalItemsCount - AHEAD } } }
    LaunchedEffect(nearEnd, state.list.models.size, state.list.loading) { if (nearEnd && state.list.models.isNotEmpty()) actions.more() }
    LaunchedEffect(state.list.query) { list.scrollToItem(0) }
    Column(Modifier.fillMaxSize().imePadding()) {
        TopBar(
            stringResource(R.string.models_title), TkIcons.Back, stringResource(R.string.back_to_conversation), actions.back,
            subtitle = { Destination(state.machine?.localName ?: "", session.displayName) },
        )
        if (session.can(Capability.MODELS)) SearchField(state.text, actions.search)
        // L'issue d'un changement se voit où que soit la liste.
        if (state.change != Change.Idle && state.change !is Change.InFlight) Box(Modifier.padding(horizontal = 16.dp, vertical = 4.dp)) { Status(state) }
        LazyColumn(
            Modifier.weight(1f).fillMaxWidth(), state = list,
            contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 8.dp, bottom = 24.dp), verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            // Une recherche va droit aux résultats.
            if (state.text.isBlank()) {
                if (state.change == Change.Idle) item(key = "status") { Status(state) }
                session.reasoning?.let { r -> item(key = "reasoning") { Levels(r.level, r.levels, state, actions.level) } }
            }
            for (s in sections) {
                item(key = "head-${s.kind}-${s.provider}-${s.models.first().id}") {
                    SectionHeader(
                        when (s.kind) {
                            ModelSection.Kind.CURRENT -> stringResource(R.string.models_current)
                            ModelSection.Kind.RECENT -> stringResource(R.string.models_recent)
                            ModelSection.Kind.FAVORITES -> stringResource(R.string.models_favorites)
                            ModelSection.Kind.PROVIDER -> s.provider.ifEmpty { stringResource(R.string.models_other_provider) }
                            ModelSection.Kind.RESULTS -> plural(R.plurals.models_total, state.list.total)
                        },
                        Modifier.padding(top = 12.dp),
                    )
                }
                items(s.models, key = { it.id }) { m ->
                    ModelLine(
                        m, selected = m.id == session.model, busy = (state.change as? Change.InFlight)?.target == m.id,
                        // Le fournisseur se lit déjà dans son titre.
                        provider = s.kind != ModelSection.Kind.PROVIDER, enabled = state.canModel,
                    ) {
                        // Le clavier cacherait l'issue et la suite.
                        focus.clearFocus()
                        actions.model(m)
                    }
                }
            }
            val l = state.list
            when {
                l.failure != null -> item(key = "failed") { ListFailed(l.failure, actions.retry) }
                l.loading && session.can(Capability.MODELS) -> item(key = "loading") { Loading(l.slow) }
                l.query.isNotEmpty() && l.models.isEmpty() -> item(key = "none") {
                    Text(stringResource(R.string.models_none), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(vertical = 16.dp))
                }
            }
        }
    }
}

@Composable
private fun SearchField(text: String, onSearch: (String) -> Unit) {
    val c = Teskatl.colors
    val label = stringResource(R.string.models_search)
    val focus = LocalFocusManager.current
    Row(
        Modifier.padding(horizontal = 16.dp, vertical = 4.dp).fillMaxWidth().heightIn(min = 48.dp).clip(RoundedCornerShape(24.dp)).background(c.surfaceContainerHigh).padding(start = 16.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Search, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
        BasicTextField(
            text, onSearch, singleLine = true, textStyle = Teskatl.type.message.copy(color = c.onSurface), cursorBrush = SolidColor(c.primary),
            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search, autoCorrectEnabled = false),
            keyboardActions = KeyboardActions(onSearch = { focus.clearFocus() }),
            modifier = Modifier.weight(1f).padding(vertical = 13.dp).semantics { contentDescription = label },
            decorationBox = { inner ->
                Box {
                    if (text.isEmpty()) Text(label, style = Teskatl.type.message, color = c.onSurfaceVariant)
                    inner()
                }
            },
        )
        if (text.isNotEmpty()) IconBtn(TkIcons.Close, stringResource(R.string.models_search_clear), { onSearch("") }, tint = c.onSurfaceVariant, iconSize = 18.dp)
    }
}

// Issue du dernier changement, ou ce qu'il faut savoir avant.
@Composable
private fun Status(state: ModelsUiState) {
    val c = Teskatl.colors
    val editable = state.canModel || state.canReason || state.change is Change.InFlight
    when (val ch = state.change) {
        is Change.Refused -> Notice(TkIcons.Warning, c.error, stringResource(R.string.models_refused), failureText(ch.reason))
        is Change.Unsure -> Notice(
            TkIcons.Help, c.attention, stringResource(R.string.models_unsure),
            when (ch.checked) {
                null -> stringResource(R.string.question_checking)
                true -> stringResource(R.string.models_unsure_help, shortModel(state.session?.model.orEmpty()))
                false -> stringResource(R.string.models_unsure_offline)
            },
        )
        is Change.Applied -> Notice(TkIcons.Check, c.primary, stringResource(if (ch.level) R.string.models_level_changed else R.string.models_changed), if (state.turnActive) stringResource(R.string.models_turn) else null)
        else -> when {
            !editable -> Notice(TkIcons.Lock, c.onSurfaceVariant, stringResource(R.string.models_readonly), null)
            state.turnActive -> Notice(TkIcons.Clock, c.onSurfaceVariant, stringResource(R.string.models_turn), null)
        }
    }
}

@Composable
private fun Notice(icon: ImageVector, color: Color, title: String, body: String?) {
    val c = Teskatl.colors
    CardBox(Modifier.fillMaxWidth().semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite }, border = color, radius = 12.dp, padding = PaddingValues(12.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(icon, null, Modifier.size(20.dp), tint = color)
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(title, style = Teskatl.type.body, color = c.onSurface)
                if (body != null) Text(body, style = Teskatl.type.body, color = c.onSurfaceVariant)
            }
        }
    }
}

// Niveaux nommés par l'agent, du plus bas au plus haut.
@Composable
private fun Levels(level: String, levels: List<String>, state: ModelsUiState, onPick: (String) -> Unit) {
    val c = Teskatl.colors
    val busy = (state.change as? Change.InFlight)?.target
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        SectionHeader(stringResource(R.string.models_reasoning), Modifier.padding(top = 4.dp))
        FlowRow(Modifier.selectableGroup(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            for (l in levels) {
                val selected = l == level
                val shape = RoundedCornerShape(24.dp)
                Row(
                    Modifier
                        .alpha(if (state.canReason || state.change is Change.InFlight || selected) 1f else 0.6f)
                        .heightIn(min = 48.dp)
                        .clip(shape)
                        .background(if (selected) c.primaryContainer else Color.Transparent)
                        .border(1.dp, if (selected) c.primary else c.outline, shape)
                        .selectable(selected, state.canReason, Role.RadioButton) { onPick(l) }
                        .padding(horizontal = 16.dp),
                    verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (selected) Icon(TkIcons.Check, null, Modifier.size(16.dp), tint = c.onPrimaryContainer)
                    else if (busy == l) Icon(TkIcons.Spinner, stringResource(R.string.models_changing), Modifier.size(16.dp), tint = c.primary)
                    Text(l, style = Teskatl.type.button, color = if (selected) c.onPrimaryContainer else c.onSurface)
                }
            }
        }
    }
}

@Composable
private fun ModelLine(m: ModelInfo, selected: Boolean, busy: Boolean, provider: Boolean, enabled: Boolean, onPick: () -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(12.dp)
    Row(
        Modifier
            .fillMaxWidth()
            .alpha(if (enabled || selected || busy) 1f else 0.6f)
            .heightIn(min = 56.dp)
            .clip(shape)
            .background(if (selected) c.surfaceContainerHigh else c.surfaceContainer)
            .border(1.dp, if (selected) c.primary else c.outlineVariant, shape)
            .selectable(selected, enabled, Role.RadioButton, onClick = onPick)
            .padding(horizontal = 12.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (busy) Icon(TkIcons.Spinner, stringResource(R.string.models_changing), Modifier.size(20.dp), tint = c.primary) else RadioMark(selected)
        Column(Modifier.weight(1f)) {
            Text(m.name, style = Teskatl.type.button, color = c.onSurface)
            val images = stringResource(R.string.model_images)
            val reasoning = stringResource(R.string.model_reasoning)
            fun detail(context: String?) = listOfNotNull(
                m.provider.takeIf { provider && it.isNotEmpty() }, context, images.takeIf { m.images }, reasoning.takeIf { m.reasoning },
            ).joinToString(" · ")
            val shown = detail(m.context?.let { stringResource(R.string.model_context, shortTokens(it)) })
            // La valeur exacte se lit par l'accessibilité.
            val spoken = detail(m.context?.let { stringResource(R.string.model_context, NumberFormat.getIntegerInstance().format(it)) })
            if (shown.isNotEmpty()) {
                Text(shown, style = Teskatl.type.label, color = c.onSurfaceVariant, modifier = Modifier.semantics { contentDescription = spoken })
            }
        }
    }
}

@Composable
private fun Loading(slow: Boolean) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().padding(vertical = 16.dp).semantics(mergeDescendants = true) { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Spinner, null, Modifier.size(16.dp), tint = c.onSurfaceVariant)
        Text(stringResource(if (slow) R.string.models_slow else R.string.models_loading), style = Teskatl.type.body, color = c.onSurfaceVariant)
    }
}

// Un démon qui ne connaît pas la demande ne répond pas : l'échec vient au
// bout du délai, et le dit.
@Composable
private fun ListFailed(f: Failure, onRetry: () -> Unit) {
    val timeout = (f as? Failure.Known)?.kind.let { it == FailureCode.RESULT_UNKNOWN || it == FailureCode.COMMAND_TIMEOUT }
    Column(Modifier.padding(vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Notice(TkIcons.Warning, Teskatl.colors.attention, stringResource(R.string.models_failed), if (timeout) stringResource(R.string.models_timeout) else failureText(f))
        TextAction(stringResource(R.string.action_retry), onRetry, TkIcons.Retry)
    }
}
