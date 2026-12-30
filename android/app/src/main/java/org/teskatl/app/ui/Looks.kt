package org.teskatl.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.ui.res.stringResource
import org.teskatl.app.R
import org.teskatl.app.model.Agent
import org.teskatl.app.model.ConnectionState
import org.teskatl.app.model.Failure
import org.teskatl.app.model.FailureCode
import org.teskatl.app.model.NetworkState
import org.teskatl.app.model.Session
import org.teskatl.app.model.SessionState

// Texte d'un motif d'échec, dans la langue de l'interface. Un code inconnu
// s'affiche avec le message brut de la machine, pour le diagnostic.
@Composable
fun failureText(f: Failure): String = failureText(f) { id, args -> stringResource(id, *args) }

// La même, hors de Compose : [string] lit la ressource.
inline fun failureText(f: Failure, string: (Int, Array<String>) -> String): String = when (f) {
    // Seul l'agent sait pourquoi il refuse : son motif suit.
    is Failure.Known -> f.message?.takeIf { f.kind == FailureCode.AGENT_REJECTED && it.isNotBlank() }
        ?.let { string(R.string.failure_agent_rejected_reason, arrayOf(it)) } ?: string(failureRes(f.kind), emptyArray())
    is Failure.Other -> string(R.string.failure_other, arrayOf(f.code, f.message ?: "")).trim()
}

fun failureRes(code: FailureCode): Int = when (code) {
        FailureCode.BAD_REQUEST -> R.string.failure_bad_request
        FailureCode.UNSUPPORTED_VERSION -> R.string.failure_unsupported_version
        FailureCode.UNKNOWN_SESSION -> R.string.failure_unknown_session
        FailureCode.AMBIGUOUS_SESSION -> R.string.failure_ambiguous_session
        FailureCode.SESSION_ENDED -> R.string.failure_session_ended
        FailureCode.SESSION_UNAVAILABLE -> R.string.failure_session_unavailable
        FailureCode.CAPABILITY_MISSING -> R.string.failure_capability_missing
        FailureCode.AGENT_REJECTED -> R.string.failure_agent_rejected
        FailureCode.NOT_CONFIRMED -> R.string.failure_not_confirmed
        FailureCode.LAGGING -> R.string.failure_lagging
        FailureCode.COMMAND_TIMEOUT -> R.string.failure_command_timeout
        FailureCode.INTERNAL -> R.string.failure_internal
        FailureCode.MACHINE_UNREACHABLE -> R.string.failure_machine_unreachable
        FailureCode.UNKNOWN_APPROVAL -> R.string.failure_unknown_approval
        FailureCode.TURN_ENDED -> R.string.failure_turn_ended
        FailureCode.FILE_TOO_LARGE -> R.string.failure_file_too_large
        FailureCode.UNAUTHORIZED -> R.string.failure_unauthorized
        FailureCode.APPROVAL_RESOLVED -> R.string.failure_approval_resolved
        FailureCode.UNKNOWN_QUESTION -> R.string.failure_unknown_question
        FailureCode.UNKNOWN_MODEL -> R.string.failure_unknown_model
        FailureCode.MODEL_UNAVAILABLE -> R.string.failure_model_unavailable
        FailureCode.UNKNOWN_LEVEL -> R.string.failure_unknown_level
        FailureCode.TERMINAL_ONLY -> R.string.failure_terminal_only
        FailureCode.TERMINAL_INPUT -> R.string.failure_terminal_input_required
        FailureCode.AGENT_BUSY -> R.string.failure_agent_busy
        FailureCode.QUESTION_CLOSED -> R.string.failure_question_closed
        FailureCode.CURSOR_EXPIRED -> R.string.failure_cursor_expired
        FailureCode.BUSY -> R.string.failure_busy
        FailureCode.PAIRING_BUSY -> R.string.failure_pairing_busy
        FailureCode.RESULT_UNKNOWN -> R.string.failure_result_unknown
        FailureCode.UNKNOWN_MACHINE -> R.string.failure_unknown_machine
        FailureCode.NOT_SUPPORTED -> R.string.failure_not_supported
        FailureCode.CLOSED -> R.string.failure_closed
        FailureCode.PAIRING_IN_PROGRESS -> R.string.failure_pairing_in_progress
        FailureCode.UNKNOWN_COMMAND -> R.string.failure_unknown_command
        FailureCode.COMMAND_IN_FLIGHT -> R.string.failure_command_in_flight
        FailureCode.STORAGE -> R.string.failure_storage
        FailureCode.BAD_CODE -> R.string.failure_bad_code
        FailureCode.MACHINE_NOT_FOUND -> R.string.failure_machine_not_found
        FailureCode.PAIRING_REFUSED -> R.string.failure_pairing_refused
        FailureCode.RELAY_BAD_ADDRESS -> R.string.failure_relay_bad_address
        FailureCode.RELAY_NAME_NOT_FOUND -> R.string.failure_relay_name_not_found
        FailureCode.RELAY_NO_ANSWER -> R.string.failure_relay_no_answer
        FailureCode.RELAY_CERTIFICATE -> R.string.failure_relay_certificate
        FailureCode.RELAY_NO_DOCUMENT -> R.string.failure_relay_no_document
        FailureCode.RELAY_INVALID_DOCUMENT -> R.string.failure_relay_invalid_document
        FailureCode.PAIRING_FAILED -> R.string.failure_pairing_failed
}

// Puce d'état d'une session : icône et libellé, jamais la couleur seule.
@Composable
fun sessionStateChip(session: Session) = when {
    // Une demande d'approbation prime : elle se règle d'ici.
    session.state == SessionState.AWAITING_APPROVAL -> sessionStateChip(session.state)
    session.awaitsAnswer -> StatusChip(stringResource(R.string.state_question), TkIcons.Help, ChipTone.ATTENTION)
    session.awaitsTerminal -> StatusChip(stringResource(R.string.state_terminal), TkIcons.Lock, ChipTone.ATTENTION)
    else -> sessionStateChip(session.state)
}

@Composable
private fun sessionStateChip(state: SessionState) = when (state) {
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
