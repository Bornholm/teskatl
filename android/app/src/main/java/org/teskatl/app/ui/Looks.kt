package org.teskatl.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import org.teskatl.app.R
import org.teskatl.app.model.Agent
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.SessionState

// Puce d'état d'une session : icône et libellé, jamais la couleur seule.
@Composable
fun sessionStateChip(state: SessionState) = when (state) {
    SessionState.IDLE -> StatusChip(stringResource(R.string.state_idle), TkIcons.Dots, ChipTone.OUTLINE)
    SessionState.RUNNING -> StatusChip(stringResource(R.string.state_running), TkIcons.Spinner, ChipTone.PRIMARY)
    SessionState.AWAITING_APPROVAL -> StatusChip(stringResource(R.string.state_approval), TkIcons.Warning, ChipTone.ATTENTION)
    SessionState.UNAVAILABLE -> StatusChip(stringResource(R.string.state_unavailable), TkIcons.Unplugged, ChipTone.OUTLINE)
    SessionState.ENDED -> StatusChip(stringResource(R.string.state_ended), TkIcons.Stop, ChipTone.OUTLINE)
}

// Puce de connexion de l'en-tête de conversation.
@Composable
fun connectionChip(state: ConnectionState, network: NetworkState) = when {
    network == NetworkState.OFFLINE -> StatusChip(stringResource(R.string.link_offline), TkIcons.Offline, ChipTone.OUTLINE)
    state == ConnectionState.CONNECTED_DIRECT -> StatusChip(stringResource(R.string.link_direct), TkIcons.Direct, ChipTone.OUTLINE)
    state == ConnectionState.CONNECTED_RELAYED -> StatusChip(stringResource(R.string.link_relayed), TkIcons.Relay, ChipTone.OUTLINE)
    state == ConnectionState.RECONNECTING -> StatusChip(stringResource(R.string.connection_reconnecting), TkIcons.Retry, ChipTone.OUTLINE)
    state == ConnectionState.UNREACHABLE -> StatusChip(stringResource(R.string.connection_unreachable), TkIcons.Offline, ChipTone.OUTLINE)
    else -> StatusChip(stringResource(R.string.connection_denied), TkIcons.Lock, ChipTone.OUTLINE)
}

// Nom de l'agent tel que la session le déclare (PF-09) : aucune valeur fixe.
fun agentDisplay(agent: Agent): String = agent.name
