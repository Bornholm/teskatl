package org.teskatl.app.data.core

import org.teskatl.core.mobile.Core
import org.teskatl.core.mobile.Listener
import org.teskatl.core.mobile.Mobile
import org.teskatl.core.mobile.TransferListener

// CoreApi reprend les méthodes du cœur gomobile (org.teskatl.core.mobile.Core)
// en Kotlin. Le dépôt ne connaît que cette interface : les tests JVM la
// simulent, sans charger la bibliothèque native. Les méthodes qui parlent à
// une machine bloquent ; elles s'appellent hors du fil principal.
//
// Une erreur de la façade arrive en [CoreException], avec son code stable.
interface CoreApi {
    fun close()
    fun status(): String
    fun deviceID(): String
    fun setNetworkAvailable(available: Boolean)
    fun setForeground(foreground: Boolean)
    fun reconnect(machineId: String)
    fun machines(): String
    fun renameMachine(machineId: String, name: String): String
    fun forgetMachine(machineId: String)
    fun requestRevocation(machineId: String)
    fun setDeviceName(name: String)
    fun pair(input: String): String
    fun cancelPairing()
    fun resolveRelay(address: String): String
    fun setRelays(relaysJson: String, rendezvousJson: String)
    fun relays(): String
    fun sessions(machineId: String): String
    fun refreshSessions(machineId: String)
    fun pendingApprovals(): String
    fun follow(machineId: String, sessionId: String)
    fun unfollow(machineId: String, sessionId: String)
    fun history(machineId: String, sessionId: String, afterSeq: Long, limit: Long): String
    fun historyBefore(machineId: String, sessionId: String, beforeSeq: Long, limit: Long): String
    fun historyContext(machineId: String, sessionId: String, beforeSeq: Long): String
    fun sendInstruction(machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String): String
    fun commands(machineId: String, sessionId: String): String
    fun outbox(): String
    fun deleteCommand(commandId: String)
    fun retryCommand(commandId: String, newCommandId: String): String
    fun replyApproval(machineId: String, sessionId: String, approvalId: String, decision: String, commandId: String): String
    fun answerQuestions(machineId: String, sessionId: String, questionnaireId: String, answerJson: String, commandId: String): String
    fun models(machineId: String, sessionId: String, query: String, offset: Long, limit: Long): String
    fun setModel(machineId: String, sessionId: String, modelId: String, commandId: String): String
    fun setReasoning(machineId: String, sessionId: String, level: String, commandId: String): String
    fun setTitle(machineId: String, sessionId: String, title: String, commandId: String): String
    fun interrupt(machineId: String, sessionId: String, turnId: String, commandId: String): String
    fun interrupting(machineId: String, sessionId: String): String
    fun storageUsage(): String
    fun purgeHistory()
    fun sendFile(machineId: String, sessionId: String, path: String, name: String, mimeType: String): String
    fun sendInstructionWithFiles(
        machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String, transferIdsJson: String,
    ): String
    fun downloadFile(machineId: String, transferId: String, dest: String): String
    fun cancelTransfer(transferId: String)
    fun resumeTransfer(transferId: String): String
    fun removeTransfer(transferId: String, deleteLocalFile: Boolean)
    fun transfers(machineId: String, sessionId: String): String
    fun transfer(transferId: String): String
}

// Rappels du cœur, reçus sur un fil Go : ils ne doivent ni bloquer ni lever.
interface CoreListener {
    fun onMachines(machinesJson: String)
    fun onLinkState(machineId: String, state: String, detail: String)
    fun onSessions(machineId: String, sessionsJson: String)
    fun onEvent(machineId: String, sessionId: String, eventJson: String)
    fun onFollowEnded(machineId: String, sessionId: String, failureJson: String)
    fun onCommand(commandJson: String)
    fun onInterrupting(machineId: String, sessionId: String, turnId: String)
    fun onPairingStep(step: String)
    fun onTransfer(transferJson: String)
}

// Erreur rendue par la façade : « [code] message ».
class CoreException(val code: String, message: String?, cause: Throwable? = null) : Exception(message, cause)

private val CODED = Regex("^\\[([a-z_]+)]\\s*(.*)$", RegexOption.DOT_MATCHES_ALL)

// Code d'une erreur de la façade, lu dans son message ; « internal » faute
// de code reconnaissable. Même règle que Mobile.codeOf, sans le cœur natif.
fun coreError(e: Throwable): CoreException {
    if (e is CoreException) return e
    val m = CODED.find(e.message.orEmpty())
    return if (m != null) CoreException(m.groupValues[1], m.groupValues[2], e) else CoreException("internal", e.message, e)
}

// Ouvre le cœur natif. [stateDir] est un répertoire privé de l'application.
fun openCore(stateDir: String, deviceName: String, options: WireOptions, listener: CoreListener): CoreApi {
    val core = try {
        Mobile.open(stateDir, deviceName, WireJson.encodeToString(WireOptions.serializer(), options), ListenerBridge(listener))
    } catch (e: Exception) {
        throw coreError(e)
    }
    core.setTransferListener(TransferBridge(listener))
    return AarCore(core)
}

private class TransferBridge(private val l: CoreListener) : TransferListener {
    override fun onTransfer(transferJSON: String) = l.onTransfer(transferJSON)
}

// Le pont gomobile attend l'interface Java générée.
private class ListenerBridge(private val l: CoreListener) : Listener {
    override fun onCommand(commandJSON: String) = l.onCommand(commandJSON)
    override fun onEvent(machineID: String, sessionID: String, eventJSON: String) = l.onEvent(machineID, sessionID, eventJSON)
    override fun onFollowEnded(machineID: String, sessionID: String, failureJSON: String) = l.onFollowEnded(machineID, sessionID, failureJSON)
    override fun onInterrupting(machineID: String, sessionID: String, turnID: String) = l.onInterrupting(machineID, sessionID, turnID)
    override fun onLinkState(machineID: String, state: String, detail: String) = l.onLinkState(machineID, state, detail)
    override fun onMachines(machinesJSON: String) = l.onMachines(machinesJSON)
    override fun onPairingStep(step: String) = l.onPairingStep(step)
    override fun onSessions(machineID: String, sessionsJSON: String) = l.onSessions(machineID, sessionsJSON)
}

private class AarCore(private val c: Core) : CoreApi {
    private inline fun <T> call(block: () -> T): T = try {
        block()
    } catch (e: Exception) {
        throw coreError(e)
    }

    override fun close() = call { c.close() }
    override fun status(): String = c.status()
    override fun deviceID(): String = c.deviceID()
    override fun setNetworkAvailable(available: Boolean) = c.setNetworkAvailable(available)
    override fun setForeground(foreground: Boolean) = c.setForeground(foreground)
    override fun reconnect(machineId: String) = call { c.reconnect(machineId) }
    override fun machines(): String = call { c.machines() }
    override fun renameMachine(machineId: String, name: String): String = call { c.renameMachine(machineId, name) }
    override fun forgetMachine(machineId: String) = call { c.forgetMachine(machineId) }
    override fun requestRevocation(machineId: String) = call { c.requestRevocation(machineId) }
    override fun setDeviceName(name: String) = call { c.setDeviceName(name) }
    override fun pair(input: String): String = call { c.pair(input) }
    override fun cancelPairing() = c.cancelPairing()
    override fun resolveRelay(address: String): String = call { c.resolveRelay(address) }
    override fun setRelays(relaysJson: String, rendezvousJson: String) = call { c.setRelays(relaysJson, rendezvousJson) }
    override fun relays(): String = call { c.relays() }
    override fun sessions(machineId: String): String = call { c.sessions(machineId) }
    override fun refreshSessions(machineId: String) = call { c.refreshSessions(machineId) }
    override fun pendingApprovals(): String = call { c.pendingApprovals() }
    override fun follow(machineId: String, sessionId: String) = call { c.follow(machineId, sessionId) }
    override fun unfollow(machineId: String, sessionId: String) = call { c.unfollow(machineId, sessionId) }
    override fun historyBefore(machineId: String, sessionId: String, beforeSeq: Long, limit: Long): String =
        call { c.historyBefore(machineId, sessionId, beforeSeq, limit) }
    override fun historyContext(machineId: String, sessionId: String, beforeSeq: Long): String =
        call { c.historyContext(machineId, sessionId, beforeSeq) }
    override fun history(machineId: String, sessionId: String, afterSeq: Long, limit: Long): String =
        call { c.history(machineId, sessionId, afterSeq, limit) }
    override fun sendInstruction(machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String): String =
        call { c.sendInstruction(machineId, sessionId, commandId, text, delivery, targetTurn) }
    override fun commands(machineId: String, sessionId: String): String = call { c.commands(machineId, sessionId) }
    override fun outbox(): String = call { c.outbox() }
    override fun deleteCommand(commandId: String) = call { c.deleteCommand(commandId) }
    override fun retryCommand(commandId: String, newCommandId: String): String = call { c.retryCommand(commandId, newCommandId) }
    override fun replyApproval(machineId: String, sessionId: String, approvalId: String, decision: String, commandId: String): String =
        call { c.replyApproval(machineId, sessionId, approvalId, decision, commandId) }
    override fun models(machineId: String, sessionId: String, query: String, offset: Long, limit: Long): String =
        call { c.models(machineId, sessionId, query, offset, limit) }
    override fun setModel(machineId: String, sessionId: String, modelId: String, commandId: String): String =
        call { c.setModel(machineId, sessionId, modelId, commandId) }
    override fun setReasoning(machineId: String, sessionId: String, level: String, commandId: String): String =
        call { c.setReasoning(machineId, sessionId, level, commandId) }
    override fun setTitle(machineId: String, sessionId: String, title: String, commandId: String): String =
        call { c.setTitle(machineId, sessionId, title, commandId) }
    override fun answerQuestions(machineId: String, sessionId: String, questionnaireId: String, answerJson: String, commandId: String): String =
        call { c.answerQuestions(machineId, sessionId, questionnaireId, answerJson, commandId) }
    override fun interrupt(machineId: String, sessionId: String, turnId: String, commandId: String): String =
        call { c.interrupt(machineId, sessionId, turnId, commandId) }
    override fun interrupting(machineId: String, sessionId: String): String = call { c.interrupting(machineId, sessionId) }
    override fun storageUsage(): String = call { c.storageUsage() }
    override fun purgeHistory() = call { c.purgeHistory() }
    override fun sendFile(machineId: String, sessionId: String, path: String, name: String, mimeType: String): String =
        call { c.sendFile(machineId, sessionId, path, name, mimeType) }
    override fun sendInstructionWithFiles(
        machineId: String, sessionId: String, commandId: String, text: String, delivery: String, targetTurn: String, transferIdsJson: String,
    ): String = call { c.sendInstructionWithFiles(machineId, sessionId, commandId, text, delivery, targetTurn, transferIdsJson) }
    override fun downloadFile(machineId: String, transferId: String, dest: String): String = call { c.downloadFile(machineId, transferId, dest) }
    override fun cancelTransfer(transferId: String) = call { c.cancelTransfer(transferId) }
    override fun resumeTransfer(transferId: String): String = call { c.resumeTransfer(transferId) }
    override fun removeTransfer(transferId: String, deleteLocalFile: Boolean) = call { c.removeTransfer(transferId, deleteLocalFile) }
    override fun transfers(machineId: String, sessionId: String): String = call { c.transfers(machineId, sessionId) }
    override fun transfer(transferId: String): String = call { c.transfer(transferId) }
}
