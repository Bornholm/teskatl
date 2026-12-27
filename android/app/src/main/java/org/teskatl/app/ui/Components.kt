package org.teskatl.app.ui

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Icon
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import org.teskatl.app.R
import org.teskatl.app.conversation.shortenPath
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Radius
import org.teskatl.app.ui.theme.Size
import org.teskatl.app.ui.theme.Space
import org.teskatl.app.ui.theme.Teskatl

// Composants partagés, d'après les maquettes. Toutes les cibles tactiles
// font au moins 48 dp ; tout état porte une icône et un libellé.

// --- Barres d'application -------------------------------------------------

@Composable
fun TopBar(
    title: String,
    navIcon: ImageVector? = null,
    navLabel: String? = null,
    onNav: (() -> Unit)? = null,
    subtitle: (@Composable RowScope.() -> Unit)? = null,
    actions: @Composable RowScope.() -> Unit = {},
) {
    Row(
        Modifier.fillMaxWidth().heightIn(min = Size.appBar).padding(horizontal = 4.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (navIcon != null && onNav != null) IconBtn(navIcon, navLabel ?: "", onNav) else Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(
                title, style = Teskatl.type.screenTitle, color = Teskatl.colors.onSurface, maxLines = 1,
                overflow = TextOverflow.Ellipsis, modifier = Modifier.semantics { heading() },
            )
            if (subtitle != null) {
                CompositionLocalProvider(LocalContentColor provides Teskatl.colors.onSurfaceVariant) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) { subtitle() }
                }
            }
        }
        actions()
    }
}

// Sous-titre « machine › session ».
@Composable
fun RowScope.Destination(machine: String, session: String, style: TextStyle = Teskatl.type.label, color: Color = Teskatl.colors.onSurfaceVariant) {
    Text(machine, style = style, color = color, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f, fill = false))
    Icon(TkIcons.ChevronRight, null, Modifier.size(14.dp), tint = color)
    Text(session, style = style.copy(fontFamily = Mono), color = color, maxLines = 1, overflow = TextOverflow.Ellipsis)
}

// --- Boutons --------------------------------------------------------------

@Composable
fun IconBtn(
    icon: ImageVector,
    label: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    tint: Color = Teskatl.colors.onSurface,
    container: Color = Color.Transparent,
    border: Color? = null,
    enabled: Boolean = true,
    iconSize: Dp = 24.dp,
) {
    Box(
        modifier
            .size(Size.touch)
            .clip(CircleShape)
            .background(container)
            .then(if (border != null) Modifier.border(1.dp, border, CircleShape) else Modifier)
            .clickable(enabled = enabled, role = Role.Button, onClickLabel = label, onClick = onClick)
            .semantics { contentDescription = label },
        contentAlignment = Alignment.Center,
    ) {
        Icon(icon, null, Modifier.size(iconSize), tint = tint)
    }
}

enum class BtnKind { FILLED, OUTLINED, TEXT, TONAL, DANGER_OUTLINED, ON_ATTENTION_OUTLINED }

@Composable
fun PillButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    kind: BtnKind = BtnKind.FILLED,
    icon: ImageVector? = null,
    enabled: Boolean = true,
) {
    val c = Teskatl.colors
    val (bg, fg, border) = when (kind) {
        BtnKind.FILLED -> Triple(c.primary, c.onPrimary, null)
        BtnKind.OUTLINED -> Triple(Color.Transparent, c.primary, c.outline)
        BtnKind.TEXT -> Triple(Color.Transparent, c.primary, null)
        BtnKind.TONAL -> Triple(c.surfaceContainerHigh, c.onSurface, null)
        BtnKind.DANGER_OUTLINED -> Triple(Color.Transparent, c.error, c.error)
        BtnKind.ON_ATTENTION_OUTLINED -> Triple(c.surface, c.onSurface, c.onSurface)
    }
    Row(
        modifier
            .heightIn(min = Size.touch)
            .clip(RoundedCornerShape(24.dp))
            .background(if (enabled) bg else bg.copy(alpha = 0.38f))
            .then(if (border != null) Modifier.border(1.dp, border, RoundedCornerShape(24.dp)) else Modifier)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .padding(horizontal = 20.dp),
        horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.CenterHorizontally),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        val tint = if (enabled) fg else fg.copy(alpha = 0.5f)
        if (icon != null) Icon(icon, null, Modifier.size(18.dp), tint = tint)
        Text(text, style = Teskatl.type.button, color = tint, textAlign = TextAlign.Center)
    }
}

// Bouton texte compact des cartes : « Copier », « Ouvrir », « Réessayer ».
@Composable
fun TextAction(
    text: String,
    onClick: () -> Unit,
    icon: ImageVector? = null,
    color: Color = Teskatl.colors.primary,
    small: Boolean = false,
    modifier: Modifier = Modifier,
    contentDescription: String? = null,
) {
    Row(
        modifier
            .heightIn(min = Size.touch)
            .clip(RoundedCornerShape(24.dp))
            .clickable(role = Role.Button, onClick = onClick)
            .then(if (contentDescription != null) Modifier.semantics { this.contentDescription = contentDescription } else Modifier)
            .padding(horizontal = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (icon != null) Icon(icon, null, Modifier.size(if (small) 16.dp else 18.dp), tint = color)
        Text(text, style = if (small) Teskatl.type.labelStrong else Teskatl.type.button, color = color)
    }
}

// Bouton flottant étendu.
val FAB_HEIGHT = 56.dp

@Composable
fun ExtendedFab(text: String, icon: ImageVector, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val c = Teskatl.colors
    Row(
        modifier
            .height(FAB_HEIGHT)
            .clip(RoundedCornerShape(Radius.card))
            .background(c.primaryContainer)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(start = 16.dp, end = 20.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Icon(icon, null, tint = c.onPrimaryContainer)
        Text(text, style = Teskatl.type.button, color = c.onPrimaryContainer)
    }
}

// --- Recherche ------------------------------------------------------------

// Champ de recherche d'une liste. [field] s'applique à la saisie, par
// exemple pour lui donner le focus.
@Composable
fun SearchField(text: String, label: String, onSearch: (String) -> Unit, field: Modifier = Modifier) {
    val c = Teskatl.colors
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
            modifier = field.weight(1f).padding(vertical = 13.dp).semantics { contentDescription = label },
            decorationBox = { inner ->
                Box {
                    if (text.isEmpty()) Text(label, style = Teskatl.type.message, color = c.onSurfaceVariant)
                    inner()
                }
            },
        )
        if (text.isNotEmpty()) IconBtn(TkIcons.Close, stringResource(R.string.search_clear), { onSearch("") }, tint = c.onSurfaceVariant, iconSize = 18.dp)
    }
}

// --- Puces ----------------------------------------------------------------

enum class ChipTone { NEUTRAL, PRIMARY, ATTENTION, OUTLINE, ERROR }

@Composable
fun StatusChip(label: String, icon: ImageVector? = null, tone: ChipTone = ChipTone.NEUTRAL, modifier: Modifier = Modifier) {
    val c = Teskatl.colors
    val (bg, fg) = when (tone) {
        ChipTone.NEUTRAL -> c.surfaceContainerHigh to c.onSurface
        ChipTone.PRIMARY -> c.primaryContainer to c.onPrimaryContainer
        ChipTone.ATTENTION -> c.attentionContainer to c.onAttentionContainer
        ChipTone.OUTLINE -> Color.Transparent to c.onSurfaceVariant
        ChipTone.ERROR -> c.errorContainer to c.onErrorContainer
    }
    Row(
        modifier
            .height(Size.chip)
            .clip(RoundedCornerShape(Radius.chip))
            .background(bg)
            .then(if (tone == ChipTone.OUTLINE) Modifier.border(1.dp, c.outlineVariant, RoundedCornerShape(Radius.chip)) else Modifier)
            .padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        if (icon != null) Icon(icon, null, Modifier.size(14.dp), tint = fg)
        Text(label, style = Teskatl.type.labelStrong, color = fg, maxLines = 1)
    }
}

// Puce de l'agent d'une session : son nom est une donnée.
@Composable
fun AgentChip(name: String) {
    val label = stringResource(R.string.cd_agent, name)
    StatusChip(name, TkIcons.Agent, ChipTone.NEUTRAL, Modifier.semantics(mergeDescendants = true) { contentDescription = label })
}

// Puce qui filtre une liste : un appui la choisit, un autre la retire.
@Composable
fun FilterChip(label: String, selected: Boolean, icon: ImageVector? = null, onChange: (Boolean) -> Unit) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(Radius.chip)
    val fg = if (selected) c.onPrimaryContainer else c.onSurface
    // La puce est plus basse que la zone qui répond au doigt.
    Box(Modifier.heightIn(min = Size.touch).toggleable(selected, role = Role.Checkbox, onValueChange = onChange), contentAlignment = Alignment.Center) {
        Row(
            Modifier
                .heightIn(min = 34.dp)
                .clip(shape)
                .background(if (selected) c.primaryContainer else Color.Transparent)
                .border(1.dp, if (selected) c.primary else c.outline, shape)
                .padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            val shown = if (selected) TkIcons.Check else icon
            if (shown != null) Icon(shown, null, Modifier.size(16.dp), tint = fg)
            Text(label, style = Teskatl.type.button, color = fg, maxLines = 1)
        }
    }
}

// --- Surfaces -------------------------------------------------------------

@Composable
fun SectionHeader(text: String, modifier: Modifier = Modifier) {
    Text(
        text, style = Teskatl.type.button, color = Teskatl.colors.primary,
        modifier = modifier.semantics { heading() },
    )
}

@Composable
fun CardBox(
    modifier: Modifier = Modifier,
    border: Color? = null,
    borderWidth: Dp = 1.dp,
    radius: Dp = Radius.card,
    color: Color = Teskatl.colors.surfaceContainer,
    padding: PaddingValues = PaddingValues(16.dp),
    content: @Composable ColumnScope.() -> Unit,
) {
    val shape = RoundedCornerShape(radius)
    Column(
        modifier
            .clip(shape)
            .background(color)
            .then(if (border != null) Modifier.border(borderWidth, border, shape) else Modifier)
            .padding(padding),
        content = content,
    )
}

// Répertoire sur une ligne, coupé par le début : la fin distingue deux
// sessions. [suffix] suit le chemin et reste toujours visible.
@Composable
fun PathLine(path: String, prefix: String = "", suffix: String = "", style: TextStyle = Teskatl.type.codeMeta, spoken: String? = null) {
    val measurer = rememberTextMeasurer()
    BoxWithConstraints(Modifier.fillMaxWidth()) {
        val width = constraints.maxWidth
        fun line(p: String) = buildAnnotatedString {
            append(prefix)
            withStyle(SpanStyle(fontFamily = Mono)) { append(p) }
            append(suffix)
        }
        val shown = remember(path, prefix, suffix, width, style) {
            shortenPath(path) { measurer.measure(line(it), style, maxLines = 1, softWrap = false).size.width <= width }
        }
        Text(
            line(shown), style = style, color = Teskatl.colors.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.semantics { contentDescription = spoken ?: (prefix + path + suffix) },
        )
    }
}

// Séparateur avec libellé : « Tour terminé à 14:31 ».
@Composable
fun LabeledDivider(text: String, icon: ImageVector? = null) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().semantics(mergeDescendants = true) {},
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Box(Modifier.weight(1f).height(1.dp).background(c.outlineVariant))
        Row(
            Modifier.widthIn(max = 300.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (icon != null) Icon(icon, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
            Text(text, style = Teskatl.type.label, color = c.onSurfaceVariant, textAlign = TextAlign.Center)
        }
        Box(Modifier.weight(1f).height(1.dp).background(c.outlineVariant))
    }
}

// Ligne « libellé : valeur » des écrans de détail.
@Composable
fun KeyValue(label: String, mono: Boolean = false, value: @Composable () -> Unit) {
    Row(Modifier.fillMaxWidth().padding(vertical = 6.dp).semantics(mergeDescendants = true) {}, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Text(label, style = Teskatl.type.body, color = Teskatl.colors.onSurfaceVariant, modifier = Modifier.width(96.dp))
        Box(Modifier.weight(1f)) { value() }
    }
}

@Composable
fun KeyValueText(label: String, value: String, mono: Boolean = false) = KeyValue(label) {
    Text(value, style = if (mono) Teskatl.type.code else Teskatl.type.body, color = Teskatl.colors.onSurface)
}

// Code en ligne dans un texte courant.
@Composable
fun InlineCode(text: String) {
    Text(
        text, style = Teskatl.type.code, color = Teskatl.colors.onSurface,
        modifier = Modifier.clip(RoundedCornerShape(Radius.inlineCode)).background(Teskatl.colors.surfaceContainerHigh).padding(horizontal = 4.dp, vertical = 1.dp),
    )
}

// Barre fine qui signale le défilement horizontal d'un bloc (maquettes).
@Composable
fun ScrollIndicator(state: ScrollState, modifier: Modifier = Modifier) {
    if (state.maxValue <= 0) return
    val c = Teskatl.colors
    BoxWithConstraints(modifier.fillMaxWidth().padding(horizontal = 12.dp).padding(bottom = 8.dp)) {
        val total = maxWidth
        val viewport = state.viewportSize.toFloat().coerceAtLeast(1f)
        val content = viewport + state.maxValue
        val thumb = total * (viewport / content)
        val offset = (total - thumb) * (state.value.toFloat() / state.maxValue)
        Box(Modifier.fillMaxWidth().height(3.dp).clip(RoundedCornerShape(2.dp)).background(c.outlineVariant))
        Box(Modifier.offset(x = offset).width(thumb).height(3.dp).clip(RoundedCornerShape(2.dp)).background(c.onSurfaceVariant))
    }
}

// Bloc de texte à chasse fixe, défilant horizontalement, avec en-tête.
@Composable
fun CodeCard(
    header: String,
    text: String,
    modifier: Modifier = Modifier,
    copyLabel: String = stringResource(R.string.action_copy),
) {
    val c = Teskatl.colors
    val clipboard = LocalClipboardManager.current
    val scroll = rememberScrollState()
    CardBox(modifier.fillMaxWidth(), border = c.outlineVariant, radius = Radius.code, padding = PaddingValues(0.dp)) {
        Row(Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(start = 12.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(header, style = Teskatl.type.labelStrong, color = c.onSurfaceVariant, modifier = Modifier.weight(1f))
            TextAction(copyLabel, { clipboard.setText(AnnotatedString(text)) }, TkIcons.Copy, small = true)
        }
        Text(
            text.replace("\t", "    "),
            style = Teskatl.type.code, color = c.onSurface, softWrap = false,
            modifier = Modifier.horizontalScroll(scroll).padding(start = 12.dp, end = 12.dp, bottom = 12.dp),
        )
        ScrollIndicator(scroll)
    }
}

// --- Champs ---------------------------------------------------------------

// Champ à contour des maquettes, avec libellé et aide.
@Composable
fun LabeledField(
    label: String,
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    supporting: String? = null,
    mono: Boolean = false,
    error: Boolean = false,
    imeAction: ImeAction = ImeAction.Done,
    onDone: () -> Unit = {},
    keyboard: KeyboardOptions = KeyboardOptions.Default,
    // Plusieurs lignes : une saisie par ligne, sans action de clavier.
    singleLine: Boolean = true,
) {
    val c = Teskatl.colors
    val accent = if (error) c.error else c.primary
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = Teskatl.type.labelStrong, color = accent, modifier = Modifier.padding(horizontal = 16.dp))
        BasicTextField(
            value, onValueChange,
            singleLine = singleLine,
            minLines = if (singleLine) 1 else 3,
            textStyle = (if (mono) Teskatl.type.code else Teskatl.type.listBody).copy(color = c.onSurface, fontSize = Teskatl.type.listBody.fontSize),
            cursorBrush = SolidColor(c.primary),
            keyboardOptions = keyboard.copy(imeAction = if (singleLine) imeAction else ImeAction.Default),
            keyboardActions = KeyboardActions(onDone = { onDone() }, onGo = { onDone() }),
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 56.dp)
                .border(2.dp, accent, RoundedCornerShape(Radius.code))
                .padding(horizontal = 16.dp, vertical = 15.dp)
                .semantics { contentDescription = label },
        )
        if (supporting != null) {
            Text(supporting, style = Teskatl.type.label, color = if (error) c.error else c.onSurfaceVariant, modifier = Modifier.padding(horizontal = 16.dp))
        }
    }
}

// --- Choix ----------------------------------------------------------------

// Boutons segmentés à contour, le choix courant coché.
@Composable
fun <T> Segmented(options: List<Pair<T, String>>, selected: T, onSelect: (T) -> Unit, modifier: Modifier = Modifier) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(24.dp)
    Row(
        modifier.fillMaxWidth().height(IntrinsicSize.Min).clip(shape).border(1.dp, c.outline, shape).selectableGroup(),
    ) {
        options.forEachIndexed { i, (value, label) ->
            val on = value == selected
            if (i > 0) Box(Modifier.width(1.dp).fillMaxHeight().background(c.outline))
            Row(
                Modifier
                    .weight(1f)
                    .heightIn(min = Size.touch)
                    .background(if (on) c.primaryContainer else Color.Transparent)
                    .selectable(on, role = Role.RadioButton) { onSelect(value) }
                    .padding(horizontal = 8.dp),
                horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                if (on) Icon(TkIcons.Check, null, Modifier.size(18.dp), tint = c.onPrimaryContainer)
                Text(label, style = Teskatl.type.button, color = if (on) c.onPrimaryContainer else c.onSurface, maxLines = 1)
            }
        }
    }
}

@Composable
fun TkSwitch(checked: Boolean, onChange: (Boolean) -> Unit, label: String) {
    val c = Teskatl.colors
    Box(Modifier.size(width = 52.dp, height = 48.dp), contentAlignment = Alignment.Center) {
        Switch(
            checked = checked, onCheckedChange = onChange,
            modifier = Modifier.semantics { contentDescription = label },
            thumbContent = if (checked) {
                { Icon(TkIcons.Check, null, Modifier.size(16.dp), tint = c.primary) }
            } else null,
            colors = SwitchDefaults.colors(
                checkedTrackColor = c.primary, checkedThumbColor = c.onPrimary, checkedIconColor = c.primary,
                uncheckedTrackColor = c.surfaceContainerHigh, uncheckedThumbColor = c.outline, uncheckedBorderColor = c.outline,
            ),
        )
    }
}

// Ligne de réglage avec icône, titre, sous-titre et élément de fin.
@Composable
fun SettingRow(
    icon: ImageVector?,
    title: String,
    subtitle: String? = null,
    subtitleMono: Boolean = false,
    onClick: (() -> Unit)? = null,
    toggle: Pair<Boolean, (Boolean) -> Unit>? = null,
    trailing: @Composable (() -> Unit)? = null,
) {
    val c = Teskatl.colors
    val base = Modifier.fillMaxWidth().heightIn(min = Size.listRow)
    val m = when {
        toggle != null -> base.toggleable(toggle.first, role = Role.Switch) { toggle.second(it) }
        onClick != null -> base.clickable(role = Role.Button, onClick = onClick)
        else -> base.semantics(mergeDescendants = true) {}
    }
    Row(m.padding(horizontal = 16.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(16.dp)) {
        if (icon != null) Icon(icon, null, tint = c.onSurfaceVariant)
        Column(Modifier.weight(1f)) {
            Text(title, style = Teskatl.type.listBody, color = c.onSurface)
            if (subtitle != null) Text(subtitle, style = if (subtitleMono) Teskatl.type.codeMeta else Teskatl.type.label, color = c.onSurfaceVariant)
        }
        if (toggle != null) {
            TkSwitchVisual(toggle.first)
        }
        trailing?.invoke()
        if (onClick != null && trailing == null && toggle == null) Icon(TkIcons.ChevronRight, null, Modifier.size(20.dp), tint = c.onSurfaceVariant)
    }
}

// Interrupteur sans clic propre, pour une ligne entièrement cliquable.
@Composable
fun TkSwitchVisual(checked: Boolean) {
    val c = Teskatl.colors
    Box(Modifier.size(width = 52.dp, height = 32.dp)) {
        Switch(
            checked = checked, onCheckedChange = null,
            thumbContent = if (checked) {
                { Icon(TkIcons.Check, null, Modifier.size(16.dp), tint = c.primary) }
            } else null,
            colors = SwitchDefaults.colors(
                checkedTrackColor = c.primary, checkedThumbColor = c.onPrimary, checkedIconColor = c.primary,
                uncheckedTrackColor = c.surfaceContainerHigh, uncheckedThumbColor = c.outline, uncheckedBorderColor = c.outline,
            ),
        )
    }
}

// Case à cocher des maquettes : carré plein avec coche.
@Composable
fun TkCheckbox(checked: Boolean, label: String, onChange: (Boolean) -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = Size.touch).toggleable(checked, role = Role.Checkbox) { onChange(it) },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(
            Modifier.size(20.dp).clip(RoundedCornerShape(4.dp))
                .background(if (checked) c.primary else Color.Transparent)
                .then(if (checked) Modifier else Modifier.border(2.dp, c.outline, RoundedCornerShape(4.dp))),
            contentAlignment = Alignment.Center,
        ) {
            if (checked) Icon(TkIcons.Check, null, Modifier.size(16.dp), tint = c.onPrimary)
        }
        Text(label, style = Teskatl.type.body, color = c.onSurface)
    }
}

// Bouton radio rond des listes de choix.
@Composable
fun RadioMark(selected: Boolean) {
    val c = Teskatl.colors
    Box(
        Modifier.size(20.dp).border(2.dp, if (selected) c.primary else c.outline, CircleShape),
        contentAlignment = Alignment.Center,
    ) {
        if (selected) Box(Modifier.size(10.dp).clip(CircleShape).background(c.primary))
    }
}

// --- Marque ---------------------------------------------------------------

// Disque sombre cerclé de jade, avec un reflet : « miroir ».
@Composable
fun BrandMark(size: Dp = 112.dp, modifier: Modifier = Modifier) {
    val c = Teskatl.colors
    val label = stringResource(R.string.app_name)
    Canvas(modifier.size(size).semantics { contentDescription = label }) {
        val s = this.size.minDimension / 48f
        drawCircle(c.deep, radius = 21f * s)
        drawCircle(c.primary, radius = 21f * s, style = Stroke(width = 3f * s))
        // Reflet : arc de cercle de rayon 12 entre (12.5, 21) et (22, 12).
        drawArc(
            color = c.onSurface,
            startAngle = 193.5f, sweepAngle = 66f, useCenter = false,
            topLeft = Offset(12.17f * s, 11.8f * s),
            size = androidx.compose.ui.geometry.Size(24f * s, 24f * s),
            style = Stroke(width = 3f * s, cap = StrokeCap.Round),
        )
    }
}

// Icône ronde de 72 dp, en tête des écrans de résultat.
@Composable
fun ResultIcon(icon: ImageVector, tint: Color) {
    Box(Modifier.size(72.dp).clip(CircleShape).background(Teskatl.colors.surfaceContainer), contentAlignment = Alignment.Center) {
        Icon(icon, null, Modifier.size(36.dp), tint = tint)
    }
}

// Pied d'écran avec les boutons d'action empilés.
@Composable
fun BottomActions(content: @Composable ColumnScope.() -> Unit) {
    Column(
        Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 12.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
        content = content,
    )
}

