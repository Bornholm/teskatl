package org.teskatl.app.data.core

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement

// Objets JSON de la façade mobile (mobile/SCHEMA.md, version 1). Ils
// reprennent le schéma tel quel, en chaînes pour les énumérations : une
// valeur inconnue est tolérée et traduite à part (Mapping.kt). Les dates
// restent des chaînes RFC 3339, lues par [instantOf].

// Réglages de lecture imposés par le schéma : champs inconnus ignorés,
// champs absents à leur valeur par défaut.
val WireJson = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
    coerceInputValues = true
}

@Serializable
data class WireFailure(
    @SerialName("code") val code: String = "",
    @SerialName("message") val message: String? = null,
)

@Serializable
data class WireLink(
    @SerialName("state") val state: String = "",
    @SerialName("detail") val detail: String? = null,
    @SerialName("since") val since: String? = null,
)

@Serializable
data class WireMachine(
    @SerialName("id") val id: String,
    @SerialName("name") val name: String = "",
    @SerialName("proposed_name") val proposedName: String = "",
    @SerialName("addrs") val addrs: List<String> = emptyList(),
    @SerialName("relays") val relays: List<String> = emptyList(),
    @SerialName("rendezvous") val rendezvous: List<String> = emptyList(),
    @SerialName("paired_at") val pairedAt: String? = null,
    @SerialName("last_seen") val lastSeen: String? = null,
    @SerialName("last_sync") val lastSync: String? = null,
    @SerialName("link") val link: WireLink = WireLink(),
    @SerialName("known_sessions") val knownSessions: Int = 0,
    @SerialName("active_sessions") val activeSessions: Int = 0,
    @SerialName("pending_approvals") val pendingApprovals: Int = 0,
)

@Serializable
data class WireAgent(
    @SerialName("name") val name: String = "",
    @SerialName("version") val version: String? = null,
)

@Serializable
data class WireSessionLink(
    @SerialName("relation") val relation: String = "",
    @SerialName("agent_session_id") val agentSessionId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
)

@Serializable
data class WireToolCall(
    @SerialName("id") val id: String = "",
    @SerialName("name") val name: String? = null,
    @SerialName("title") val title: String? = null,
    @SerialName("arguments") val arguments: JsonElement? = null,
    @SerialName("status") val status: String? = null,
    @SerialName("output") val output: String? = null,
    @SerialName("truncated") val truncated: Boolean = false,
)

@Serializable
data class WireDecider(
    @SerialName("kind") val kind: String = "",
    @SerialName("client") val client: String? = null,
    @SerialName("command_id") val commandId: String? = null,
)

@Serializable
data class WireResolution(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("decided_by") val decidedBy: WireDecider = WireDecider(),
    @SerialName("reason") val reason: String? = null,
)

@Serializable
data class WireApproval(
    @SerialName("id") val id: String = "",
    @SerialName("turn_id") val turnId: String? = null,
    @SerialName("tool_call") val toolCall: WireToolCall? = null,
    @SerialName("source") val source: String = "",
    @SerialName("deadline") val deadline: String? = null,
    @SerialName("requested_at") val requestedAt: String? = null,
    @SerialName("resolution") val resolution: WireResolution? = null,
    @SerialName("extra") val extra: JsonElement? = null,
)

@Serializable
data class WireSession(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("gone") val gone: Boolean = false,
    @SerialName("id") val id: String,
    @SerialName("agent") val agent: WireAgent = WireAgent(),
    @SerialName("capabilities") val capabilities: List<String> = emptyList(),
    @SerialName("cwd") val cwd: String = "",
    @SerialName("agent_session_id") val agentSessionId: String? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("title") val title: String? = null,
    @SerialName("state") val state: String = "",
    @SerialName("turn_id") val turnId: String? = null,
    @SerialName("link") val link: WireSessionLink? = null,
    @SerialName("end_reason") val endReason: String? = null,
    @SerialName("started_at") val startedAt: String? = null,
    @SerialName("last_activity") val lastActivity: String? = null,
    @SerialName("first_seq") val firstSeq: Long = 0,
    @SerialName("last_seq") val lastSeq: Long = 0,
    @SerialName("approvals") val approvals: List<WireApproval> = emptyList(),
    @SerialName("local_prompt") val localPrompt: WireLocalPrompt? = null,
    @SerialName("questions") val questions: List<WireQuestionnaire> = emptyList(),
    @SerialName("tasks") val tasks: WireTaskList? = null,
    @SerialName("reasoning") val reasoning: WireReasoning? = null,
    @SerialName("outdated") val outdated: Boolean = false,
    @SerialName("extra") val extra: JsonElement? = null,
)

@Serializable
data class WireReasoning(
    @SerialName("level") val level: String = "",
    @SerialName("levels") val levels: List<String> = emptyList(),
)

@Serializable
data class WireModelInfo(
    @SerialName("id") val id: String = "",
    @SerialName("name") val name: String? = null,
    @SerialName("provider") val provider: String? = null,
    @SerialName("images") val images: Boolean = false,
    @SerialName("reasoning") val reasoning: Boolean = false,
    @SerialName("context") val context: Long? = null,
    @SerialName("current") val current: Boolean = false,
    @SerialName("favorite") val favorite: Boolean = false,
)

@Serializable
data class WireModelsPage(
    @SerialName("models") val models: List<WireModelInfo> = emptyList(),
    @SerialName("total") val total: Int = 0,
    @SerialName("offset") val offset: Int = 0,
)

@Serializable
data class WireChangeResult(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WireLocalPrompt(
    @SerialName("kind") val kind: String = "",
    @SerialName("title") val title: String? = null,
    @SerialName("opened_at") val openedAt: String? = null,
)

@Serializable
data class WireQuestionOption(
    @SerialName("label") val label: String = "",
    @SerialName("description") val description: String? = null,
    @SerialName("preview") val preview: Boolean = false,
)

@Serializable
data class WireQuestion(
    @SerialName("header") val header: String? = null,
    @SerialName("text") val text: String = "",
    @SerialName("multiple") val multiple: Boolean = false,
    @SerialName("options") val options: List<WireQuestionOption> = emptyList(),
    @SerialName("free_text") val freeText: Boolean = false,
)

@Serializable
data class WireAnswer(
    @SerialName("question") val question: Int = 0,
    @SerialName("options") val options: List<Int> = emptyList(),
    @SerialName("text") val text: String? = null,
    @SerialName("note") val note: String? = null,
)

@Serializable
data class WireQuestionResolution(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("answers") val answers: List<WireAnswer> = emptyList(),
    @SerialName("note") val note: String? = null,
    @SerialName("decided_by") val decidedBy: WireDecider = WireDecider(),
)

@Serializable
data class WireQuestionnaire(
    @SerialName("id") val id: String = "",
    @SerialName("turn_id") val turnId: String? = null,
    @SerialName("tool_call_id") val toolCallId: String? = null,
    @SerialName("questions") val questions: List<WireQuestion> = emptyList(),
    @SerialName("asked_at") val askedAt: String? = null,
    @SerialName("resolution") val resolution: WireQuestionResolution? = null,
)

// Réponse d'answerQuestions (`question_answer` du schéma).
@Serializable
data class WireQuestionAnswer(
    @SerialName("answers") val answers: List<WireAnswer> = emptyList(),
    @SerialName("note") val note: String? = null,
    @SerialName("decline") val decline: Boolean = false,
)

@Serializable
data class WireQuestionResult(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WireTask(
    @SerialName("id") val id: String = "",
    @SerialName("title") val title: String = "",
    @SerialName("status") val status: String = "",
    @SerialName("activity") val activity: String? = null,
    @SerialName("depends_on") val dependsOn: List<String> = emptyList(),
)

@Serializable
data class WireTaskList(
    @SerialName("items") val items: List<WireTask> = emptyList(),
)

// Fichier décrit dans un événement ou un bloc de contenu (proto.FileInfo).
@Serializable
data class WireFileInfo(
    @SerialName("id") val id: String = "",
    @SerialName("name") val name: String = "",
    @SerialName("size") val size: Long = 0,
    @SerialName("mime_type") val mimeType: String? = null,
    @SerialName("sha256") val sha256: String? = null,
    @SerialName("direction") val direction: String? = null,
    @SerialName("state") val state: String? = null,
    @SerialName("caption") val caption: String? = null,
    @SerialName("path") val path: String? = null,
    @SerialName("code") val code: String? = null,
    @SerialName("error") val error: String? = null,
)

@Serializable
data class WireContent(
    @SerialName("type") val type: String = "",
    @SerialName("text") val text: String? = null,
    @SerialName("mime_type") val mimeType: String? = null,
    @SerialName("file") val file: WireFileInfo? = null,
)

@Serializable
data class WireOrigin(
    @SerialName("kind") val kind: String = "",
    @SerialName("command_id") val commandId: String? = null,
    @SerialName("client") val client: String? = null,
    @SerialName("name") val name: String? = null,
)

// Événement du modèle commun (proto.Event) : seuls les champs utiles à son
// type sont remplis.
@Serializable
data class WireEvent(
    @SerialName("kind") val kind: String = "",
    @SerialName("turn_id") val turnId: String? = null,
    @SerialName("message_id") val messageId: String? = null,
    @SerialName("role") val role: String? = null,
    @SerialName("part") val part: String? = null,
    @SerialName("text") val text: String? = null,
    @SerialName("content") val content: List<WireContent> = emptyList(),
    @SerialName("status") val status: String? = null,
    @SerialName("stop_reason") val stopReason: String? = null,
    @SerialName("error") val error: String? = null,
    @SerialName("tool_call") val toolCall: WireToolCall? = null,
    @SerialName("approval") val approval: WireApproval? = null,
    @SerialName("state") val state: String? = null,
    @SerialName("reason") val reason: String? = null,
    @SerialName("link") val link: WireSessionLink? = null,
    @SerialName("model") val model: String? = null,
    @SerialName("title") val title: String? = null,
    @SerialName("missing") val missing: Long = 0,
    @SerialName("key") val key: String? = null,
    @SerialName("at") val at: String? = null,
    @SerialName("origin") val origin: WireOrigin? = null,
    @SerialName("file") val file: WireFileInfo? = null,
    @SerialName("questionnaire") val questionnaire: WireQuestionnaire? = null,
    @SerialName("tasks") val tasks: WireTaskList? = null,
    @SerialName("reasoning") val reasoning: WireReasoning? = null,
)

@Serializable
data class WireGap(
    @SerialName("from_seq") val fromSeq: Long = 0,
    @SerialName("to_seq") val toSeq: Long = 0,
)

// Événement gardé dans l'historique local (`event` du schéma).
@Serializable
data class WireRecord(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("seq") val seq: Long = 0,
    @SerialName("time") val time: String? = null,
    @SerialName("event") val event: WireEvent = WireEvent(),
    @SerialName("gap") val gap: WireGap? = null,
)

@Serializable
data class WireHistoryPage(
    @SerialName("events") val events: List<WireRecord> = emptyList(),
    @SerialName("more") val more: Boolean = false,
)

@Serializable
data class WireCommand(
    @SerialName("id") val id: String,
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("text") val text: String = "",
    @SerialName("delivery") val delivery: String = "",
    @SerialName("target_turn") val targetTurn: String? = null,
    @SerialName("state") val state: String = "",
    @SerialName("failure") val failure: WireFailure? = null,
    @SerialName("undeliverable") val undeliverable: Boolean = false,
    @SerialName("attempts") val attempts: Int = 0,
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("order") val order: Long = 0,
    @SerialName("attachments") val attachments: List<String> = emptyList(),
    @SerialName("deleted") val deleted: Boolean = false,
)

// Transfert de fichier du téléphone (`transfer` du schéma).
@Serializable
data class WireTransfer(
    @SerialName("id") val id: String,
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("direction") val direction: String = "",
    @SerialName("file_id") val fileId: String? = null,
    @SerialName("name") val name: String = "",
    @SerialName("size") val size: Long = 0,
    @SerialName("mime_type") val mimeType: String? = null,
    @SerialName("sha256") val sha256: String? = null,
    @SerialName("caption") val caption: String? = null,
    @SerialName("state") val state: String = "",
    @SerialName("transferred") val transferred: Long = 0,
    @SerialName("failure") val failure: WireFailure? = null,
    @SerialName("source_path") val sourcePath: String? = null,
    @SerialName("dest_path") val destPath: String? = null,
    @SerialName("local_path") val localPath: String? = null,
    @SerialName("command_id") val commandId: String? = null,
    @SerialName("created_at") val createdAt: String? = null,
    @SerialName("updated_at") val updatedAt: String? = null,
    @SerialName("deleted") val deleted: Boolean = false,
)

// Ce que donne une adresse de relais (objet relay de la façade).
@Serializable
data class WireRelay(
    @SerialName("address") val address: String = "",
    @SerialName("kind") val kind: String = "",
    @SerialName("relays") val relays: List<String> = emptyList(),
    @SerialName("rendezvous") val rendezvous: List<String> = emptyList(),
    @SerialName("fetched_at") val fetchedAt: String? = null,
    @SerialName("checked_at") val checkedAt: String? = null,
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WirePairResult(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("machine") val machine: WireMachine? = null,
    @SerialName("code") val code: String? = null,
    @SerialName("remaining") val remaining: Int? = null,
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WireApprovalResult(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("resolution") val resolution: WireResolution? = null,
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WireInterruptResult(
    @SerialName("outcome") val outcome: String = "",
    @SerialName("failure") val failure: WireFailure? = null,
)

@Serializable
data class WirePendingApproval(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    @SerialName("cwd") val cwd: String? = null,
    @SerialName("approval") val approval: WireApproval = WireApproval(),
    // Date de la demande sur la machine ; absente d'une machine plus ancienne.
    @SerialName("created_at") val createdAt: String? = null,
)

@Serializable
data class WireStorage(
    @SerialName("history_bytes") val historyBytes: Long = 0,
    @SerialName("events") val events: Long = 0,
    @SerialName("database_bytes") val databaseBytes: Long = 0,
    @SerialName("files_bytes") val filesBytes: Long = 0,
)

@Serializable
data class WireStatus(
    @SerialName("schema_version") val schemaVersion: Int = 0,
    @SerialName("version") val version: String = "",
    @SerialName("device_id") val deviceId: String = "",
    @SerialName("device_name") val deviceName: String = "",
    @SerialName("network_available") val networkAvailable: Boolean = false,
    @SerialName("foreground") val foreground: Boolean = false,
    @SerialName("machines") val machines: Int = 0,
)

// Options d'ouverture du cœur (`options`) ; tous les champs sont facultatifs.
@Serializable
data class WireOptions(
    @SerialName("listen_addrs") val listenAddrs: List<String>? = null,
    @SerialName("rendezvous") val rendezvous: List<String>? = null,
    @SerialName("relays") val relays: List<String>? = null,
    @SerialName("mdns") val mdns: Boolean? = null,
    @SerialName("force_relay") val forceRelay: Boolean? = null,
    @SerialName("session_poll_ms") val sessionPollMs: Long? = null,
    @SerialName("command_timeout_ms") val commandTimeoutMs: Long? = null,
    @SerialName("app_version") val appVersion: String? = null,
    @SerialName("log_level") val logLevel: String? = null,
)
