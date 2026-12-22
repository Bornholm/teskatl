package org.teskatl.app.ui.files

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import org.teskatl.app.R
import org.teskatl.app.ui.Destination
import org.teskatl.app.data.TeskatlRepository
import org.teskatl.app.model.SessionRef
import org.teskatl.app.model.Transfer
import org.teskatl.app.model.TransferDirection
import org.teskatl.app.model.TransferState
import org.teskatl.app.ui.Navigator
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.TopBar
import org.teskatl.app.ui.conversation.FileEntry
import org.teskatl.app.ui.eventTimeAt
import org.teskatl.app.ui.openFile
import org.teskatl.app.ui.shareFile
import org.teskatl.app.ui.theme.Teskatl

class FileActions(
    val open: (Transfer) -> Unit = {},
    val share: (Transfer) -> Unit = {},
    val download: (Transfer) -> Unit = {},
    val cancel: (Transfer) -> Unit = {},
    val delete: (Transfer) -> Unit = {},
)

@Composable
fun FilesRoute(repo: TeskatlRepository, nav: Navigator, ref: SessionRef) {
    val files by remember(repo, ref) { repo.transfers(ref).map { l -> l.filter { it.direction == TransferDirection.TO_DEVICE && !it.removed } } }
        .collectAsStateWithLifecycle(emptyList())
    val machine by repo.machine(ref.machineId).collectAsStateWithLifecycle(null)
    val session by repo.session(ref).collectAsStateWithLifecycle(null)
    val settings by repo.settings.collectAsStateWithLifecycle(null)
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    FilesScreen(
        machine?.localName ?: "", session?.displayName ?: "", files.sortedByDescending { it.createdAt }, settings?.autoDownloadLimit ?: 0,
        onBack = { nav.pop() },
        actions = FileActions(
            open = { t -> scope.launch { repo.localFile(t.id)?.let { openFile(context, it) } } },
            share = { t -> scope.launch { repo.localFile(t.id)?.let { shareFile(context, it) } } },
            download = { t -> scope.launch { repo.download(t.id) } },
            cancel = { t -> scope.launch { repo.cancelTransfer(t.id) } },
            delete = { t -> scope.launch { repo.deleteReceivedFile(t.id) } },
        ),
    )
}

@Composable
private fun <T> remember(a: Any, b: Any, f: () -> T): T = androidx.compose.runtime.remember(a, b, f)

@Composable
fun FilesScreen(machine: String, session: String, files: List<Transfer>, autoLimit: Long, onBack: () -> Unit, actions: FileActions) {
    val c = Teskatl.colors
    Column(Modifier.fillMaxSize()) {
        TopBar(stringResource(R.string.files_title), TkIcons.Back, stringResource(R.string.back_to_conversation), onBack, subtitle = {
            Destination(machine, session)
        })
        if (files.isEmpty()) {
            Text(stringResource(R.string.files_empty), style = Teskatl.type.body, color = c.onSurfaceVariant, modifier = Modifier.padding(16.dp))
        }
        LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(bottom = 16.dp)) {
            itemsIndexed(files, key = { _, t -> t.id }) { i, t ->
                if (i > 0) Box(Modifier.padding(start = 16.dp).fillMaxWidth().height(1.dp).background(c.outlineVariant))
                val label = when (t.state) {
                    TransferState.VERIFIED -> stringResource(R.string.file_received_at, eventTimeAt(t.createdAt))
                    else -> stringResource(R.string.file_proposed_at, eventTimeAt(t.createdAt))
                }
                FileEntry(
                    t, autoLimit, inCard = false, timeLabel = label,
                    onOpen = { actions.open(t) }, onShare = { actions.share(t) }, onDownload = { actions.download(t) },
                    onCancel = { actions.cancel(t) }, onDelete = { actions.delete(t) },
                )
            }
        }
    }
}
