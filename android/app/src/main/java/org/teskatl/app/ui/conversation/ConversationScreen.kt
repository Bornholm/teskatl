package org.teskatl.app.ui.conversation

import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import java.io.File
import java.time.Duration
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.conversation.Space
import org.teskatl.app.conversation.TimelineItem
import org.teskatl.app.conversation.TimelineRow
import org.teskatl.app.conversation.timelineRows
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.data.deleteCopy
import org.teskatl.app.data.outgoingDir
import org.teskatl.app.model.ApprovalDecision
import org.teskatl.app.model.ApprovalRequest
import org.teskatl.app.model.ApprovalState
import org.teskatl.app.model.AttachmentSource
import org.teskatl.app.model.Capability
import org.teskatl.app.model.DeliveryMode
import org.teskatl.app.model.FollowStatus
import org.teskatl.app.model.OutgoingCommand
import org.teskatl.app.model.Session
import org.teskatl.app.model.shellPrefix
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.SessionState
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferState
import org.teskatl.app.model.shortModel
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.IconBtn
import org.teskatl.app.ui.LocalNow
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.PathLine
import org.teskatl.app.ui.LabeledField
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.Screen
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.agentDisplay
import org.teskatl.app.ui.connectionChip
import org.teskatl.app.ui.countdown
import org.teskatl.app.ui.failureText
import org.teskatl.app.ui.fileSize
import org.teskatl.app.ui.importAttachments
import org.teskatl.app.ui.openFile
import org.teskatl.app.ui.relativeTime
import org.teskatl.app.ui.sessionStateChip
import org.teskatl.app.ui.shareFile
import org.teskatl.app.ui.theme.Mono
import org.teskatl.app.ui.theme.Teskatl

// Actions de l'écran de conversation, regroupées pour les aperçus.
class ConversationActions(
    val back: () -> Unit = {},
    val files: () -> Unit = {},
    val machineSettings: () -> Unit = {},
    val queue: () -> Unit = {},
    val edit: (String) -> Unit = {},
    val choose: (DeliveryMode) -> Unit = {},
    val send: () -> Unit = {},
    val interrupt: () -> Unit = {},
    val attach: () -> Unit = {},
    val removeAttachment: (String) -> Unit = {},
    val decide: (ApprovalDecision) -> Unit = {},
    val approvalDetail: (ApprovalRequest) -> Unit = {},
    val toolDetail: (String) -> Unit = {},
    val editFailed: (OutgoingCommand) -> Unit = {},
    val retry: (OutgoingCommand) -> Unit = {},
    val deleteCommand: (OutgoingCommand) -> Unit = {},
    val retryAttachment: (String) -> Unit = {},
    val retryFollow: () -> Unit = {},
    val openFile: (Transfer) -> Unit = {},
    val shareFile: (Transfer) -> Unit = {},
    val download: (Transfer) -> Unit = {},
    val cancelTransfer: (Transfer) -> Unit = {},
    val toggleNotifications: () -> Unit = {},
    val copied: () -> Unit = {},
    val dismiss: () -> Unit = {},
    val loadOlder: () -> Unit = {},
    val questions: (String) -> Unit = {},
    val models: () -> Unit = {},
    val rename: (String) -> Unit = {},
)

@Composable
fun ConversationRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef, attachments: List<AttachmentSource>) {
    val vm = viewModel(key = "${ref.machineId}/${ref.sessionId}") { ConversationViewModel(repo, ref, attachments) }
    val state by vm.state.collectAsStateWithLifecycle()
    VisibleSession(repo, ref)
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val settings by repo.settings.collectAsStateWithLifecycle(null)
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { uris: List<Uri> ->
        // Copie immédiate, pendant que l'autorisation du sélecteur vaut ;
        // l'import est porté par le ViewModel, qui survit à la rotation.
        val app = context.applicationContext
        val outgoing = outgoingDir(app.filesDir)
        vm.importFiles(
            copy = { keepGoing -> importAttachments(app, uris, keepGoing) },
            discard = { deleteCopy(File(it.path), outgoing) },
        )
    }
    if (!state.loaded) return
    ConversationScreen(
        state,
        autoLimit = settings?.autoDownloadLimit ?: 0,
        actions = ConversationActions(
            back = { nav.pop() },
            files = { nav.push(Screen.Files(ref)) },
            machineSettings = { nav.push(Screen.MachineSettings(ref.machineId)) },
            queue = { nav.push(Screen.Queue) },
            edit = vm::edit,
            choose = vm::choose,
            send = vm::send,
            interrupt = vm::interrupt,
            attach = { picker.launch(arrayOf("*/*")) },
            removeAttachment = vm::removeAttachment,
            decide = vm::decide,
            approvalDetail = { nav.push(Screen.Approval(ref, it.id)) },
            toolDetail = { nav.push(Screen.ToolDetail(ref, it)) },
            editFailed = vm::editFailed,
            retry = vm::retry,
            deleteCommand = vm::deleteCommand,
            retryAttachment = vm::retryAttachment,
            retryFollow = vm::retryFollow,
            openFile = { t -> scope.launch { repo.localFile(t.id)?.let { openFile(context, it) } } },
            shareFile = { t -> scope.launch { repo.localFile(t.id)?.let { shareFile(context, it) } } },
            download = { t -> scope.launch { repo.download(t.id) } },
            cancelTransfer = { t -> scope.launch { repo.cancelTransfer(t.id) } },
            toggleNotifications = vm::toggleNotifications,
            copied = { vm.show(UiMessage.Copied) },
            dismiss = vm::dismissMessage,
            loadOlder = vm::loadOlder,
            questions = { nav.push(Screen.Questions(ref, it)) },
            models = { nav.push(Screen.Models(ref)) },
            rename = vm::rename,
        ),
    )
}

@Composable
fun ConversationScreen(state: ConversationUiState, autoLimit: Long, actions: ConversationActions) {
    val c = Teskatl.colors
    val session = state.session ?: return
    val composer = state.composer ?: return
    val machineName = state.machine?.localName ?: ""
    val agent = agentDisplay(session.agent)
    Column(Modifier.fillMaxSize().imePadding()) {
        ConversationHeader(state, machineName, agent, actions)
        when (composer.link) {
            Link.OFFLINE -> OfflineBanner(state, actions.queue)
            Link.RECONNECTING -> LinearProgressIndicator(
                modifier = Modifier.fillMaxWidth().height(4.dp), color = c.primary, trackColor = c.primaryContainer, gapSize = 0.dp,
            )
            else -> Unit
        }
        if (session.outdated && composer.link == Link.OK) OutdatedBanner(session.agent.name)
        if (!composer.readOnly) TaskStrip(state.tasks)
        (state.follow as? FollowStatus.Stopped)?.let { FollowBanner(it, actions.retryFollow) }
        Box(Modifier.weight(1f).fillMaxWidth()) {
            TimelineList(state, composer, agent, autoLimit, actions)
        }
        // Sous le fil, pas par-dessus : le dernier événement reste visible.
        state.message?.let { Snack(it, actions.dismiss, Modifier) }
        val approval = state.timeline.pendingApproval
        if (approval != null && composer.approvalPending) {
            ApprovalBanner(approval, state.deciding, actions)
        }
        val waiting = state.waiting
        if (waiting.isNotEmpty()) {
            QuestionBanner(waiting, composer.link == Link.OK && session.can(Capability.QUESTIONS)) { actions.questions(it.id) }
        } else if (session.isActive && session.state != SessionState.UNAVAILABLE) {
            session.localPrompt?.let { LocalPromptBanner(it) }
        }
        if (composer.link == Link.UNAVAILABLE) UnavailableStrip()
        if (composer.readOnly) {
            ReadOnlyFooter(composer.link)
        } else {
            Composer(state, composer, machineName, actions)
        }
    }
}

@Composable
private fun ConversationHeader(state: ConversationUiState, machineName: String, agent: String, actions: ConversationActions) {
    val c = Teskatl.colors
    val session = state.session ?: return
    var menu by remember { mutableStateOf(false) }
    var renaming by rememberSaveable { mutableStateOf(false) }
    val clipboard = LocalClipboardManager.current
    if (renaming) {
        RenameDialog(session.title.orEmpty(), { renaming = false }) {
            renaming = false
            actions.rename(it)
        }
    }
    Column {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(start = 4.dp, end = 4.dp, top = 8.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            IconBtn(TkIcons.Back, stringResource(R.string.back_to_sessions), actions.back)
            Column(Modifier.weight(1f).semantics(mergeDescendants = true) {}) {
                Text(session.displayName, style = Teskatl.type.conversationTitle, color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
                PathLine(session.workingDirectory, prefix = if (machineName.isEmpty()) "" else "$machineName · ", style = Teskatl.type.label)
            }
            if (state.filesSupported) IconBtn(TkIcons.File, stringResource(R.string.session_files), actions.files)
            Box {
                IconBtn(TkIcons.More, stringResource(R.string.action_more_actions), { menu = true })
                DropdownMenu(menu, { menu = false }, containerColor = c.surfaceContainerHigh) {
                    DropdownMenuItem(
                        { Text(stringResource(if (state.notificationsMuted) R.string.session_unmute else R.string.session_mute)) },
                        { menu = false; actions.toggleNotifications() },
                    )
                    if (session.can(Capability.TITLE) && state.composer?.link == Link.OK) {
                        DropdownMenuItem({ Text(stringResource(R.string.session_rename)) }, { menu = false; renaming = true })
                    }
                    DropdownMenuItem({ Text(stringResource(R.string.session_copy_id)) }, {
                        menu = false
                        clipboard.setText(AnnotatedString(session.id))
                        actions.copied()
                    })
                    DropdownMenuItem({ Text(stringResource(R.string.machine_settings_title)) }, { menu = false; actions.machineSettings() })
                }
            }
        }
        FlowRow(
            Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, top = 6.dp, bottom = 10.dp),
            horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            org.teskatl.app.ui.AgentChip(agent)
            sessionStateChip(session)
            state.machine?.let { connectionChip(it.connection, state.network) }
        }
    }
}

// Longueur que le contrat accepte (proto.MaxTitle).
private const val MAX_TITLE = 200

@Composable
private fun RenameDialog(current: String, onDismiss: () -> Unit, onSave: (String) -> Unit) {
    val c = Teskatl.colors
    var name by rememberSaveable { mutableStateOf(current) }
    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = c.surfaceContainerHigh,
        title = { Text(stringResource(R.string.session_rename_title), style = Teskatl.type.screenTitle, color = c.onSurface) },
        text = {
            LabeledField(
                stringResource(R.string.session_name), name, { name = it.take(MAX_TITLE) },
                supporting = stringResource(R.string.session_rename_help), onDone = { if (name.isNotBlank()) onSave(name) },
            )
        },
        dismissButton = { PillButton(stringResource(R.string.action_cancel), onDismiss, kind = BtnKind.TEXT) },
        confirmButton = { PillButton(stringResource(R.string.session_rename), { onSave(name) }, kind = BtnKind.TEXT, enabled = name.isNotBlank()) },
    )
}

@Composable
private fun OfflineBanner(state: ConversationUiState, onQueue: () -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Offline, null, Modifier.size(18.dp), tint = c.onSurfaceVariant)
        val sync = state.machine?.lastSync
        Text(
            if (sync != null) stringResource(R.string.conv_offline_synced, relativeTime(sync)) else stringResource(R.string.conv_offline),
            style = Teskatl.type.label, color = c.onSurface, modifier = Modifier.weight(1f).padding(vertical = 8.dp),
        )
        TextAction(stringResource(R.string.queue_button, state.queued), onQueue)
    }
}

// Suivi arrêté par la machine : le fil ne se met plus à jour. La reprise
// se fait seule quand c'est possible ; le bouton la demande tout de suite.
@Composable
private fun FollowBanner(f: FollowStatus.Stopped, onRetry: () -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Warning, null, Modifier.size(18.dp), tint = c.attention)
        Column(Modifier.weight(1f).padding(vertical = 8.dp).semantics(mergeDescendants = true) {}) {
            Text(stringResource(R.string.follow_stopped), style = Teskatl.type.labelStrong, color = c.onSurface)
            Text(
                failureText(f.reason) + " " + stringResource(if (f.retrying) R.string.follow_retrying else R.string.follow_manual),
                style = Teskatl.type.label, color = c.onSurfaceVariant,
            )
        }
        TextAction(stringResource(R.string.action_retry), onRetry, TkIcons.Retry)
    }
}

// La session n'a pas les fonctions de la version installée, tant que son agent
// n'a pas rechargé l'adaptateur.
@Composable
private fun OutdatedBanner(agent: String) {
    val c = Teskatl.colors
    val command = when (agent) {
        "claude-code" -> "/reload-plugins"
        "pi" -> "/reload"
        else -> null
    }
    Row(
        Modifier.fillMaxWidth().background(c.surfaceContainer).padding(horizontal = 16.dp, vertical = 8.dp).semantics(mergeDescendants = true) {},
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Warning, null, Modifier.size(18.dp), tint = c.attention)
        Column(Modifier.weight(1f)) {
            Text(stringResource(R.string.outdated_title), style = Teskatl.type.labelStrong, color = c.onSurface)
            Text(
                if (command != null) stringResource(R.string.outdated_command, command) else stringResource(R.string.outdated_restart),
                style = Teskatl.type.label, color = c.onSurfaceVariant,
            )
        }
    }
}

@Composable
private fun UnavailableStrip() {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().background(c.surfaceContainer).padding(horizontal = 16.dp, vertical = 12.dp).semantics(mergeDescendants = true) {},
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Icon(TkIcons.Unplugged, null, Modifier.size(20.dp), tint = c.onSurface)
        Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(stringResource(R.string.unavailable_title), style = Teskatl.type.button, color = c.onSurface)
            Text(stringResource(R.string.unavailable_body), style = Teskatl.type.label, color = c.onSurface)
        }
    }
}

@Composable
private fun ReadOnlyFooter(link: Link) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().background(c.surfaceContainer).padding(16.dp).semantics(mergeDescendants = true) {},
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // Même cadenas dans les deux cas, comme les maquettes : le texte dit
        // pourquoi la saisie est fermée.
        Icon(TkIcons.Lock, null, Modifier.size(20.dp), tint = c.onSurfaceVariant)
        Text(
            stringResource(if (link == Link.DENIED) R.string.readonly_denied else R.string.readonly_ended),
            style = Teskatl.type.body, color = c.onSurfaceVariant,
        )
    }
}

// Nombre d'éléments récents retenus pour compter les nouveaux.
private const val SEEN_KEYS = 20

// Reste à parcourir vers le haut quand la page précédente est demandée.
private const val OLDER_AHEAD = 10

// Le fil, ancré en bas : il suit les nouveaux événements tant que
// l'utilisateur n'a pas remonté l'historique (F07-07, F07-08). Les plus
// anciens se chargent en remontant ; ils s'ajoutent au-dessus, la position
// de lecture ne bouge pas (F07-12).
@Composable
private fun TimelineList(state: ConversationUiState, composer: ComposerModel, agent: String, autoLimit: Long, actions: ConversationActions) {
    val session = state.session ?: return
    val list = rememberLazyListState()
    val scope = rememberCoroutineScope()
    val items = state.timeline.items
    // Groupes dépliés, par identifiants d'appels : l'état survit à un groupe
    // qui s'allonge, au détail d'un appel et à une rotation.
    var expanded by rememberSaveable(stateSaver = listSaver<Set<String>, String>({ it.toList() }, { it.toSet() })) { mutableStateOf(emptySet()) }
    val rows = remember(items, expanded) { timelineRows(items, expanded) }
    val atBottom by remember { derivedStateOf { list.firstVisibleItemIndex == 0 && list.firstVisibleItemScrollOffset < 48 } }
    // Derniers éléments vus : ceux qui les suivent sont nouveaux. Un nombre
    // d'éléments ne suffit pas, le fil s'allonge aussi par le haut.
    var seen by remember { mutableStateOf(items.takeLast(SEEN_KEYS).map { it.key }.toSet()) }
    // Suivre le bas est l'intention de l'utilisateur, relevée quand le fil
    // défile, et non la position après coup : un élément ajouté en bas (fin
    // de tour) décale le fil, qui garde son ancre, sans qu'il ait remonté.
    var stick by remember { mutableStateOf(true) }
    LaunchedEffect(list) {
        snapshotFlow { list.isScrollInProgress to atBottom }.collect { (scrolling, bottom) -> if (scrolling) stick = bottom }
    }
    LaunchedEffect(state.timeline.lastSeq, items.lastOrNull()?.key, stick) {
        if (stick) {
            seen = items.takeLast(SEEN_KEYS).map { it.key }.toSet()
            list.scrollToItem(0)
        }
    }
    LaunchedEffect(atBottom) {
        if (atBottom) seen = items.takeLast(SEEN_KEYS).map { it.key }.toSet()
    }
    val nearTop by remember { derivedStateOf { list.layoutInfo.run { (visibleItemsInfo.lastOrNull()?.index ?: 0) >= totalItemsCount - OLDER_AHEAD } } }
    LaunchedEffect(nearTop, state.older, rows.size) {
        if (nearTop && state.older == Older.AVAILABLE) actions.loadOlder()
    }
    val details = session.can(Capability.TOOL_DETAILS)
    val stale = composer.link == Link.RECONNECTING || composer.link == Link.OFFLINE || composer.link == Link.UNREACHABLE
    val offline = composer.link != Link.OK
    val staleAt = state.timeline.lastEventAt?.takeIf { composer.link == Link.RECONNECTING }
    // Déplie ou replie un groupe sans le déplacer : sa ligne reste sous le
    // doigt, les appels apparaissent dessous.
    fun toggle(group: TimelineRow.Group) {
        val at = list.layoutInfo.visibleItemsInfo.firstOrNull { it.key == group.key }
        expanded = if (group.expanded) expanded - group.ids.toSet() else expanded + group.ids
        if (at == null) return
        val after = timelineRows(items, expanded).asReversed().indexOfFirst { it.key == group.key }
        stick = false
        list.requestScrollToItem(after + (if (staleAt != null) 1 else 0), -at.offset)
    }
    Box(Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize(), state = list, reverseLayout = true,
            contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.Bottom,
        ) {
            if (staleAt != null) {
                item(key = "stale") { Box(Modifier.padding(top = 12.dp)) { StaleView(staleAt) } }
            }
            items(rows.asReversed(), key = { it.key }, contentType = { it::class }) { row ->
                Column(
                    Modifier.fillMaxWidth().padding(
                        top = when (row.space) {
                            Space.NONE -> 0.dp
                            Space.ITEM -> 12.dp
                            Space.TURN -> 32.dp
                        },
                    ),
                ) {
                    if (row.labeled) AgentLabel(agent)
                    TimelineRowView(row, session.workingDirectory, details, stale, offline, autoLimit, actions, ::toggle)
                }
            }
            when {
                state.older == Older.LOADING -> item(key = "older") { OlderLoadingView() }
                state.older == Older.FAILED -> item(key = "older-failed") { OlderFailedView(actions.loadOlder) }
                // Une page est à demander : rien ne charge encore, et le
                // journal ne commence pas ici.
                state.older == Older.AVAILABLE -> Unit
                // Le journal commence ici : au début de la session si
                // l'agent transmet son historique, sinon au raccordement.
                items.isNotEmpty() -> item(key = "history-start") {
                    Box(Modifier.padding(bottom = 16.dp)) {
                        HistoryStartView(whole = session.can(Capability.HISTORY) && items.first() !is TimelineItem.Gap)
                    }
                }
            }
        }
        val fresh = remember(items, seen) { items.size - 1 - items.indexOfLast { it.key in seen } }
        if (!atBottom && fresh > 0) {
            NewEventsPill(fresh, Modifier.align(Alignment.BottomCenter).padding(bottom = 12.dp)) {
                scope.launch { list.animateScrollToItem(0) }
            }
        } else if (!atBottom) {
            IconBtn(
                TkIcons.ArrowDown, stringResource(R.string.jump_to_latest), { scope.launch { list.animateScrollToItem(0) } },
                Modifier.align(Alignment.BottomEnd).padding(12.dp), container = Teskatl.colors.surfaceContainerHigh,
            )
        }
    }
}

@Composable
private fun TimelineRowView(
    row: TimelineRow, workingDirectory: String, details: Boolean, stale: Boolean, offline: Boolean, autoLimit: Long,
    actions: ConversationActions, onToggle: (TimelineRow.Group) -> Unit,
) {
    val tool: @Composable (TimelineItem.Tool) -> Unit = { item ->
        ToolCallLine(item, workingDirectory, details, stale && item.call.endedAt == null) { actions.toolDetail(item.call.id) }
    }
    when (row) {
        is TimelineRow.Group -> ToolGroupLine(row) { onToggle(row) }
        is TimelineRow.Member -> Box(Modifier.padding(start = 16.dp)) { tool(row.item) }
        is TimelineRow.Single -> when (val item = row.item) {
            is TimelineItem.UserMessage -> UserMessageView(item, offline, actions.editFailed, actions.retry, actions.deleteCommand, actions.copied)
            is TimelineItem.AgentMessage -> AgentMessageView(item, actions.copied)
            is TimelineItem.Asked -> AskedCard(item) { actions.questions(item.questionnaire.id) }
            is TimelineItem.Tool -> tool(item)
            is TimelineItem.ApprovalDecided -> ApprovalDecidedCard(item.request)
            is TimelineItem.File -> FileEntry(
                item.transfer, autoLimit, inCard = true, timeLabel = null,
                onOpen = { actions.openFile(item.transfer) }, onShare = { actions.shareFile(item.transfer) },
                onDownload = { actions.download(item.transfer) }, onCancel = { actions.cancelTransfer(item.transfer) }, onDelete = null,
            )
            is TimelineItem.TurnEnd -> TurnEndView(item)
            is TimelineItem.ModelChanged -> ModelChangedView(item)
            is TimelineItem.Gap -> GapView(item)
            is TimelineItem.AgentDisconnected -> AgentDisconnectedView(item)
            is TimelineItem.SessionEnded -> SessionEndedView(item)
            is TimelineItem.Linked -> Unit
        }
    }
}

@Composable
private fun NewEventsPill(count: Int, modifier: Modifier, onClick: () -> Unit) {
    val c = Teskatl.colors
    Row(
        modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(24.dp))
            .background(c.primaryContainer)
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp)
            .semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.ArrowDown, null, Modifier.size(18.dp), tint = c.onPrimaryContainer)
        Text(org.teskatl.app.ui.plural(R.plurals.new_events, count), style = Teskatl.type.button, color = c.onPrimaryContainer)
    }
}

@Composable
private fun Snack(m: UiMessage, onDismiss: () -> Unit, modifier: Modifier) {
    val c = Teskatl.colors
    val text = when (m) {
        UiMessage.Copied -> stringResource(R.string.copied)
        UiMessage.RenameWaits -> stringResource(R.string.session_rename_waits)
        is UiMessage.Error -> failureText(m.reason)
        is UiMessage.ImportFailed -> org.teskatl.app.ui.importFailureText(m.tooLarge, m.unreadable)
        is UiMessage.LateDecision -> stringResource(R.string.late_decision, lateReason(m.effective, m.decider))
    }
    Row(
        modifier
            .padding(12.dp)
            .fillMaxWidth()
            .clip(RoundedCornerShape(8.dp))
            .background(c.inverseSurface)
            .padding(start = 16.dp, end = 4.dp)
            .heightIn(min = 48.dp)
            .semantics { liveRegion = LiveRegionMode.Polite },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(text, style = Teskatl.type.body, color = c.inverseOnSurface, modifier = Modifier.weight(1f).padding(vertical = 12.dp))
        TextAction(stringResource(R.string.action_ok), onDismiss, color = c.primaryContainer)
    }
}

@Composable
fun lateReason(state: ApprovalState, decider: org.teskatl.app.model.Decider?): String {
    val who = deciderText(decider)
    return when (state) {
        ApprovalState.ACCEPTED -> stringResource(R.string.late_accepted, who)
        ApprovalState.REFUSED -> stringResource(R.string.late_refused, who)
        ApprovalState.EXPIRED -> stringResource(R.string.late_expired)
        else -> stringResource(R.string.late_cancelled)
    }
}

// Bandeau épinglé d'une demande d'approbation (F11-03).
@Composable
fun ApprovalBanner(r: ApprovalRequest, deciding: Boolean, actions: ConversationActions) {
    val c = Teskatl.colors
    val shape = RoundedCornerShape(16.dp)
    Column(
        Modifier
            .padding(horizontal = 12.dp, vertical = 4.dp)
            .fillMaxWidth()
            .clip(shape)
            .background(c.attentionContainer)
            .border(1.dp, c.attention, shape)
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Row(Modifier.semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(TkIcons.Warning, null, Modifier.size(20.dp), tint = c.onAttentionContainer)
            Text(
                stringResource(R.string.state_approval), style = Teskatl.type.body.copy(fontWeight = FontWeight.Bold),
                color = c.onAttentionContainer, modifier = Modifier.weight(1f),
            )
            r.deadline?.let { d ->
                val left = Duration.between(LocalNow.current, d).coerceAtLeast(Duration.ZERO)
                Icon(TkIcons.Clock, null, Modifier.size(14.dp), tint = c.onAttentionContainer)
                Text(stringResource(R.string.expires_in, countdown(left)), style = Teskatl.type.label, color = c.onAttentionContainer)
            }
        }
        Text(
            buildAnnotatedString {
                append(stringResource(R.string.approval_tool_prefix) + " ")
                withStyle(SpanStyle(fontFamily = Mono, fontWeight = FontWeight.Bold)) { append(r.toolName) }
                r.workingDirectory?.let {
                    append(", " + stringResource(R.string.approval_tool_in) + " ")
                    withStyle(SpanStyle(fontFamily = Mono)) { append(it) }
                }
            },
            style = Teskatl.type.label, color = c.onAttentionContainer,
        )
        // La commande entière, telle quelle : c'est elle qu'on autorise. Au
        // delà de la hauteur offerte, elle défile.
        val scroll = rememberScrollState()
        val tallest = (LocalConfiguration.current.screenHeightDp * 0.3f).dp
        Column(Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(c.surface)) {
            Text(
                r.summary, style = Teskatl.type.code, color = c.onSurface,
                modifier = Modifier.fillMaxWidth().heightIn(max = tallest).verticalScroll(scroll).padding(horizontal = 12.dp, vertical = 10.dp),
            )
            if (scroll.maxValue > 0 && scroll.maxValue != Int.MAX_VALUE) {
                Text(
                    stringResource(if (scroll.canScrollForward) R.string.approval_scroll_more else R.string.approval_scroll_end),
                    style = Teskatl.type.label, color = c.onSurfaceVariant,
                    modifier = Modifier.fillMaxWidth().background(c.surfaceContainerHigh).padding(horizontal = 12.dp, vertical = 4.dp),
                )
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            PillButton(
                stringResource(R.string.action_refuse), { actions.decide(ApprovalDecision.REFUSE) }, Modifier.weight(1f),
                BtnKind.ON_ATTENTION_OUTLINED, TkIcons.Close, enabled = !deciding,
            )
            PillButton(
                stringResource(R.string.action_accept), { actions.decide(ApprovalDecision.ACCEPT) }, Modifier.weight(1f),
                icon = TkIcons.Check, enabled = !deciding,
            )
        }
        TextAction(stringResource(R.string.approval_all_args), { actions.approvalDetail(r) }, TkIcons.ChevronRight, color = c.onAttentionContainer)
    }
}

// --- Saisie ---------------------------------------------------------------

@Composable
private fun Composer(state: ConversationUiState, m: ComposerModel, machineName: String, actions: ConversationActions) {
    val c = Teskatl.colors
    val session = state.session ?: return
    val shell = if (session.can(Capability.SHELL)) shellPrefix(state.text) else null
    Column(
        Modifier.fillMaxWidth().background(c.surface).padding(start = 12.dp, end = 12.dp, top = 8.dp, bottom = 12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        // Destination et modèle sur la même ligne, ou sur deux si la place
        // manque.
        FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, itemVerticalAlignment = Alignment.CenterVertically) {
            DestinationLine(machineName, session.displayName)
            session.model?.let { ModelButton(session, enabled = m.link == Link.OK, actions.models) }
        }
        if (state.imageIgnored) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(TkIcons.Warning, null, Modifier.size(16.dp), tint = c.attention)
                Text(stringResource(R.string.model_no_images, shortModel(session.model.orEmpty())), style = Teskatl.type.label, color = c.onSurface)
            }
        }
        if (shell != null) {
            // Elle part tout de suite, tour en cours ou non.
            Hint(stringResource(if (shell == "!") R.string.shell_help else R.string.shell_hidden_help, machineName))
        } else if (m.showModeSelector) {
            ModeSelector(m.modes, m.mode, actions.choose)
            Hint(stringResource(if (m.mode == DeliveryMode.STEER) R.string.mode_steer_help else R.string.mode_follow_up_help))
        } else if (m.singleMode != null) {
            val title = stringResource(if (m.singleMode == DeliveryMode.STEER) R.string.mode_steer_only else R.string.mode_follow_up_only)
            val body = stringResource(if (m.singleMode == DeliveryMode.STEER) R.string.mode_steer_only_help else R.string.mode_follow_up_only_help)
            Text(
                buildAnnotatedString {
                    withStyle(SpanStyle(fontWeight = FontWeight.Medium, color = c.onSurface)) { append(title) }
                    append(" $body")
                },
                style = Teskatl.type.label, color = c.onSurfaceVariant, modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
        when (m.link) {
            Link.OFFLINE -> Hint(stringResource(R.string.hint_offline))
            Link.RECONNECTING -> Hint(stringResource(R.string.hint_reconnecting))
            Link.UNREACHABLE -> Hint(stringResource(R.string.hint_unreachable))
            Link.UNAVAILABLE -> Hint(stringResource(R.string.hint_unavailable))
            else -> Unit
        }
        if (m.noTurnInstruction) Hint(stringResource(if (m.showInterrupt) R.string.hint_no_turn_instruction else R.string.hint_no_turn_instruction_wait))
        if (state.attachments.isNotEmpty()) {
            if (state.attachments.any { it.state != TransferState.VERIFIED && it.state != TransferState.FAILED }) {
                Hint(stringResource(R.string.hint_attachments))
            }
            state.attachments.forEach { AttachmentRow(it, actions.removeAttachment, actions.retryAttachment) }
        }
        Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (m.canAttach) IconBtn(TkIcons.Attach, stringResource(R.string.attach_file), actions.attach, tint = c.onSurfaceVariant)
            val placeholder = stringResource(if (m.approvalPending) R.string.input_placeholder_pending else R.string.input_placeholder)
            BasicTextField(
                state.text, actions.edit,
                textStyle = Teskatl.type.message.copy(color = c.onSurface, fontFamily = if (shell != null) Mono else Teskatl.type.message.fontFamily),
                cursorBrush = SolidColor(c.primary),
                maxLines = 6,
                modifier = Modifier
                    .weight(1f)
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(24.dp))
                    .background(c.surfaceContainerHigh)
                    .padding(horizontal = 16.dp, vertical = 13.dp)
                    .semantics { contentDescription = placeholder },
                decorationBox = { inner ->
                    Box {
                        if (state.text.isEmpty()) Text(placeholder, style = Teskatl.type.message, color = c.onSurfaceVariant)
                        inner()
                    }
                },
            )
            if (m.showInterrupt) {
                if (state.interruptPending) {
                    Box(Modifier.size(48.dp), contentAlignment = Alignment.Center) {
                        Icon(TkIcons.Spinner, stringResource(R.string.interrupt_pending), Modifier.size(22.dp), tint = c.error)
                    }
                } else {
                    IconBtn(TkIcons.Stop, stringResource(R.string.interrupt_turn), actions.interrupt, tint = c.error, border = c.error)
                }
            }
            if (m.showSend) {
                val (icon, label) = if (shell != null && m.sendKind != SendKind.QUEUE) TkIcons.Send to stringResource(R.string.shell_run) else when (m.sendKind) {
                    SendKind.QUEUE -> TkIcons.Queue to stringResource(R.string.send_queue)
                    SendKind.STEER -> TkIcons.Steer to stringResource(R.string.mode_steer)
                    SendKind.FOLLOW_UP -> TkIcons.Send to stringResource(R.string.mode_follow_up)
                    SendKind.SEND -> TkIcons.Send to stringResource(R.string.send)
                }
                IconBtn(
                    icon, label, actions.send, tint = c.onPrimary,
                    container = if (m.canSend) c.primary else c.primary.copy(alpha = 0.38f), enabled = m.canSend,
                )
            }
        }
    }
}

@Composable
private fun Hint(text: String) {
    Text(text, style = Teskatl.type.label, color = Teskatl.colors.onSurfaceVariant, modifier = Modifier.padding(horizontal = 4.dp))
}

// Modèle courant et son niveau de raisonnement. Un appui ouvre le choix ;
// hors ligne, ou si la session ne permet pas d'en changer, il se lit seulement.
@Composable
private fun ModelButton(session: Session, enabled: Boolean, onOpen: () -> Unit) {
    val c = Teskatl.colors
    val text = listOfNotNull(shortModel(session.model.orEmpty()), session.reasoning?.level).joinToString(" · ")
    val can = enabled && (session.can(Capability.MODELS) || (session.can(Capability.REASONING) && session.reasoning != null))
    val desc = stringResource(R.string.cd_model, text)
    Row(
        Modifier
            .then(if (can) Modifier.heightIn(min = 48.dp).clip(RoundedCornerShape(24.dp)).clickable(role = Role.Button, onClickLabel = stringResource(R.string.model_change), onClick = onOpen) else Modifier)
            .semantics(mergeDescendants = true) { contentDescription = desc }
            .padding(horizontal = 4.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Icon(TkIcons.Agent, null, Modifier.size(14.dp), tint = if (can) c.primary else c.onSurfaceVariant)
        Text(
            text, style = Teskatl.type.labelStrong, color = if (can) c.primary else c.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = 200.dp),
        )
        if (can) Icon(TkIcons.ChevronDown, null, Modifier.size(14.dp), tint = c.primary)
    }
}

// « Vers Station de travail › atlas-api », visible avant tout envoi (F08-02).
@Composable
fun DestinationLine(machine: String, session: String) {
    val c = Teskatl.colors
    val desc = stringResource(R.string.cd_destination, machine, session)
    Row(
        Modifier.padding(horizontal = 4.dp).semantics(mergeDescendants = true) { contentDescription = desc },
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Icon(TkIcons.ArrowRight, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
        Text(stringResource(R.string.destination_to), style = Teskatl.type.label, color = c.onSurfaceVariant)
        Text(
            machine, style = Teskatl.type.labelStrong, color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
        )
        Icon(TkIcons.ChevronRight, null, Modifier.size(14.dp), tint = c.onSurfaceVariant)
        Text(session, style = Teskatl.type.label.copy(fontFamily = Mono), color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable
private fun ModeSelector(modes: List<DeliveryMode>, selected: DeliveryMode, onSelect: (DeliveryMode) -> Unit) {
    val labels = mapOf(DeliveryMode.STEER to stringResource(R.string.mode_steer), DeliveryMode.FOLLOW_UP to stringResource(R.string.mode_follow_up))
    org.teskatl.app.ui.Segmented(modes.map { it to labels.getValue(it) }, selected, onSelect)
}

@Composable
private fun AttachmentRow(t: Transfer, onRemove: (String) -> Unit, onRetry: (String) -> Unit) {
    val c = Teskatl.colors
    val failed = t.state == TransferState.FAILED
    Row(
        Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(c.surfaceContainer)
            .then(if (failed) Modifier.border(1.dp, c.error, RoundedCornerShape(12.dp)) else Modifier)
            .padding(start = 12.dp),
        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Icon(transferIcon(t), null, Modifier.size(20.dp), tint = if (failed) c.error else c.onSurfaceVariant)
        Column(Modifier.weight(1f).padding(vertical = 6.dp).semantics(mergeDescendants = true) {}) {
            Text(
                buildAnnotatedString {
                    append(t.name)
                    withStyle(SpanStyle(color = c.onSurfaceVariant)) { append(" · ${fileSize(t.size)}") }
                },
                style = Teskatl.type.code, color = c.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis,
            )
            val (icon, label, color) = when (t.state) {
                TransferState.VERIFIED -> Triple(TkIcons.Check, stringResource(R.string.attachment_verified), c.primary)
                TransferState.FAILED -> Triple(TkIcons.Warning, t.failure?.let { failureText(it) } ?: stringResource(R.string.file_failed), c.error)
                else -> Triple(TkIcons.Spinner, stringResource(R.string.attachment_sending, (t.progress * 100).toInt()), c.onSurfaceVariant)
            }
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                Icon(icon, null, Modifier.size(14.dp), tint = color)
                Text(label, style = Teskatl.type.label, color = color)
            }
            if (t.state == TransferState.IN_PROGRESS) ProgressBar(t.progress, Modifier.padding(top = 4.dp))
        }
        if (t.resumable) IconBtn(TkIcons.Retry, stringResource(R.string.attachment_retry, t.name), { onRetry(t.id) }, tint = c.onSurfaceVariant)
        IconBtn(TkIcons.Close, stringResource(R.string.attachment_remove, t.name), { onRemove(t.id) }, tint = c.onSurfaceVariant)
    }
}
