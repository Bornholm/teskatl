package org.teskatl.app.ui.updates

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import org.teskatl.app.R
import org.teskatl.app.TeskatlApplication
import org.teskatl.app.ui.BtnKind
import org.teskatl.app.ui.PillButton
import org.teskatl.app.ui.TextAction
import org.teskatl.app.ui.TkIcons
import org.teskatl.app.ui.fileSize
import org.teskatl.app.ui.openFile
import org.teskatl.app.ui.theme.Teskatl
import org.teskatl.app.updates.Check
import org.teskatl.app.updates.Download
import org.teskatl.app.updates.Release
import org.teskatl.app.updates.UpdateState

class UpdateUi(val state: UpdateState, val open: () -> Unit = {}, val check: () -> Unit = {})

// Mises à jour pour un écran, avec la boîte de dialogue qu'ouvre
// [UpdateUi.open] ; null pour une construction locale.
@Composable
fun rememberUpdate(): UpdateUi? {
    val context = LocalContext.current
    val updates = TeskatlApplication.from(context).updates ?: return null
    val state by updates.state.collectAsStateWithLifecycle()
    var shown by rememberSaveable { mutableStateOf(false) }
    // Téléchargement lancé d'ici : l'installation s'ouvre dès qu'il est prêt.
    var wanted by rememberSaveable { mutableStateOf(false) }
    val release = state.available
    if (shown && release != null) {
        LaunchedEffect(state.download, wanted) {
            val d = state.download
            if (wanted && d is Download.Ready && d.file.isFile) {
                wanted = false
                openFile(context, d.file)
            }
        }
        UpdateDialog(
            release, state.download,
            onInstall = {
                // Android peut avoir vidé le cache : le fichier est alors
                // téléchargé de nouveau.
                val ready = (state.download as? Download.Ready)?.file?.takeIf { it.isFile }
                if (ready != null) {
                    openFile(context, ready)
                } else {
                    wanted = true
                    updates.download()
                }
            },
            onCancel = {
                wanted = false
                updates.cancel()
            },
            onLater = {
                shown = false
                updates.postpone()
            },
            onClose = { shown = false },
        )
    }
    return UpdateUi(state, { shown = true }, updates::check)
}

@Composable
fun UpdateDialog(release: Release, download: Download, onInstall: () -> Unit, onCancel: () -> Unit, onLater: () -> Unit, onClose: () -> Unit) {
    val c = Teskatl.colors
    val uri = LocalUriHandler.current
    val running = download as? Download.Running
    AlertDialog(
        // Un doigt à côté ne doit pas faire perdre un téléchargement.
        onDismissRequest = { if (running == null) onClose() },
        containerColor = c.surfaceContainerHigh,
        title = { Text(stringResource(R.string.update_available, release.version), style = Teskatl.type.screenTitle, color = c.onSurface) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(
                    when (download) {
                        Download.None -> stringResource(R.string.update_about, fileSize(release.size))
                        is Download.Running -> stringResource(R.string.update_downloading, Math.round(download.progress * 100))
                        is Download.Ready -> stringResource(R.string.update_ready)
                        is Download.Failed -> stringResource(if (download.invalid) R.string.update_invalid else R.string.update_failed)
                    },
                    style = Teskatl.type.body, color = c.onSurfaceVariant,
                )
                if (running != null) {
                    LinearProgressIndicator({ running.progress }, Modifier.fillMaxWidth(), color = c.primary, trackColor = c.surfaceContainer)
                } else {
                    TextAction(stringResource(R.string.update_notes), { runCatching { uri.openUri(release.page) } }, TkIcons.ArrowRight)
                }
            }
        },
        dismissButton = {
            if (running == null) PillButton(stringResource(R.string.update_later), onLater, kind = BtnKind.TEXT)
        },
        confirmButton = {
            if (running != null) PillButton(stringResource(R.string.action_cancel), onCancel, kind = BtnKind.TEXT)
            else PillButton(stringResource(if (download is Download.Failed) R.string.action_retry else R.string.update_install), onInstall, kind = BtnKind.TEXT)
        },
    )
}

// Bandeau de la liste des machines.
@Composable
fun UpdateStrip(release: Release, onOpen: () -> Unit) {
    val c = Teskatl.colors
    Row(
        Modifier.fillMaxWidth().heightIn(min = 48.dp).background(c.surfaceContainer).padding(start = 16.dp, end = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(TkIcons.Download, null, Modifier.size(18.dp), tint = c.primary)
        Text(stringResource(R.string.update_available, release.version), Modifier.weight(1f), style = Teskatl.type.label, color = c.onSurface)
        TextAction(stringResource(R.string.update_install), onOpen)
    }
}

@Composable
fun checkText(check: Check): String? = when (check) {
    Check.NONE -> null
    Check.RUNNING -> stringResource(R.string.update_checking)
    Check.UP_TO_DATE -> stringResource(R.string.update_none)
    Check.FAILED -> stringResource(R.string.update_check_failed)
}
