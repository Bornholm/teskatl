// Messages du contrat local que ce mod envoie et reçoit (voir proto/doc.go).
// Seuls les champs utiles ici sont décrits.

export interface File {
	id: string;
	name?: string;
	size?: number;
	mime_type?: string;
	sha256?: string;
}

export type Content = { type: "text" | "thought"; text: string } | { type: "file"; file: File };

export interface Origin {
	kind: "local_ui" | "client";
	command_id?: string;
	client?: string;
}

export interface ToolCall {
	id: string;
	name?: string;
	arguments?: unknown;
	status?: "pending" | "in_progress" | "completed" | "failed" | "refused";
	output?: string;
	truncated?: boolean;
}

/** Question de l'agent, avec ses choix. */
export interface Question {
	header?: string;
	text: string;
	multiple?: boolean;
	options?: { label: string; description?: string; preview?: boolean }[];
	free_text?: boolean;
}

/** Réponse à une question ; rangs à partir de 0. */
export interface QuestionAnswer {
	question: number;
	options?: number[];
	text?: string;
	note?: string;
}

export interface QuestionResolution {
	outcome: "answered" | "declined" | "closed";
	answers?: QuestionAnswer[];
	note?: string;
	decided_by: Resolution["decided_by"];
}

export interface Questionnaire {
	id: string;
	turn_id?: string;
	tool_call_id?: string;
	questions: Question[];
	resolution?: QuestionResolution;
}

/** Réglage du raisonnement : les niveaux, du plus faible au plus fort. */
export interface Reasoning {
	level: string;
	levels: readonly string[];
}

export interface ModelInfo {
	id: string;
	images?: boolean;
	reasoning?: boolean;
	current?: boolean;
}

export interface Event {
	kind: string;
	turn_id?: string;
	message_id?: string;
	role?: "user" | "agent";
	part?: "text" | "thought";
	text?: string;
	content?: Content[];
	status?: "complete" | "cancelled" | "error";
	stop_reason?: "end_turn" | "cancelled" | "error" | "refusal";
	error?: string;
	tool_call?: ToolCall;
	local_prompt?: { kind: "confirm" | "select"; title?: string };
	questionnaire?: Questionnaire;
	model?: string;
	reasoning?: Reasoning;
	title?: string;
	key?: string;
	origin?: Origin;
}

export interface Resolution {
	outcome: "accepted" | "denied" | "cancelled";
	decided_by: { kind: "local_ui" | "client" | "cancellation"; client?: string; command_id?: string };
}

export interface Hello {
	type: "hello";
	agent: { name: string; version: string };
	adapter_version?: string;
	capabilities: string[];
	cwd: string;
	agent_session_id: string;
	model?: string;
	reasoning?: Reasoning;
	title?: string;
	link?: { relation: "follows" | "resumes" | "forks"; agent_session_id: string };
}

export type Outgoing =
	| Hello
	| { type: "event"; event: Event }
	| { type: "history"; events: Event[] }
	| { type: "approval_request"; approval: { id: string; turn_id?: string; source: "agent"; tool_call: ToolCall } }
	| { type: "approval_result"; approval_id: string; resolution: Resolution }
	| { type: "command_ack"; command_id: string; status: "accepted" | "rejected"; code?: string; message?: string }
	| FileOffer
	| { type: "models"; id: string; models: ModelInfo[]; total: number }
	| { type: "bye"; reason: "closed" | "new" | "resume" | "fork" };

/** Fichier de l'agent, offert aux clients : le pont le contrôle et donne sa taille. */
export interface FileOffer {
	type: "file_offer";
	offer_id: string;
	/** Chemin absolu. */
	path: string;
	caption?: string;
	/** Remplie par le pont. */
	size: 0;
}

export interface FileOfferResult {
	type: "file_offer_result";
	offer_id: string;
	status: "accepted" | "rejected";
	code?: string;
	message?: string;
	file?: File;
}

export interface Prompt {
	type: "prompt";
	command_id: string;
	/** Le pont a déposé les fichiers : path est leur chemin absolu. */
	content: { type: string; text?: string; file?: File & { path: string } }[];
	delivery?: "standard" | "steer" | "follow_up";
	origin?: { client?: string };
}

export interface Cancel {
	type: "cancel";
	command_id: string;
	turn_id: string;
}

export interface ApprovalReply {
	type: "approval_reply";
	command_id: string;
	approval_id: string;
	decision: "accept" | "deny";
	origin?: { client?: string };
}

/** Réponse d'un client à un questionnaire. Le démon a vérifié qu'elle convient. */
export interface QuestionReply {
	type: "question_reply";
	command_id: string;
	questionnaire_id: string;
	answers?: QuestionAnswer[];
	note?: string;
	decline?: boolean;
	origin?: { client?: string };
}

export interface ListModels {
	type: "list_models";
	id: string;
}

export interface SetModel {
	type: "set_model";
	command_id: string;
	model: string;
	origin?: { client?: string };
}

export interface SetReasoning {
	type: "set_reasoning";
	command_id: string;
	level: string;
	origin?: { client?: string };
}

export interface SetTitle {
	type: "set_title";
	command_id: string;
	title: string;
	origin?: { client?: string };
}

/** État de la connexion, du pont (internal/bridge). */
export interface BridgeStatus {
	type: "bridge";
	state: "connected" | "unreachable" | "held" | "refused";
	message?: string;
}

export type Incoming = Prompt | Cancel | ApprovalReply | QuestionReply | ListModels | SetModel | SetReasoning | SetTitle | FileOfferResult | BridgeStatus | { type: "welcome" } | { type: "error"; code: string; message: string };

export const CAPABILITIES = [
	"streaming",
	"steer",
	"follow_up",
	"cancel",
	"approvals",
	"questions",
	"models",
	"reasoning",
	"model_default",
	"images",
	"history",
	"file_upload",
	"file_offer",
	"tool_details",
	"title",
	"local_ui",
	"session_links",
	"shell",
];
