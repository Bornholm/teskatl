// Types du contrat local de Teskatl, côté adaptateur. Ils reprennent ceux du
// paquet Go proto ; les fichiers de référence de proto/testdata font foi.
// Aucun type de Pi ici : ce module décrit le modèle commun.

export const PROTOCOL_VERSIONS = [1];

export interface Agent {
	name: string;
	version?: string;
}

export interface Content {
	type: "text" | "image" | "thought" | (string & {});
	text?: string;
	data?: string;
	mime_type?: string;
}

export interface Origin {
	kind: "local_ui" | "client" | "agent" | "daemon" | (string & {});
	command_id?: string;
	client?: string;
}

export interface Link {
	relation: "follows" | "resumes" | "forks" | (string & {});
	agent_session_id?: string;
	session_id?: string;
}

export interface ToolCall {
	id: string;
	name?: string;
	title?: string;
	arguments?: unknown;
	/** pending : en attente d'approbation ; refused : non exécuté faute d'approbation. */
	status?: "pending" | "in_progress" | "completed" | "failed" | "refused";
	output?: string;
	truncated?: boolean;
}

export type Extra = Record<string, unknown>;

/** Qui a tranché une demande d'approbation. */
export interface Decider {
	kind: "local_ui" | "client" | "expiry" | "cancellation";
	client?: string;
	command_id?: string;
}

/** Issue d'une demande d'approbation : définitive. */
export interface Resolution {
	outcome: "accepted" | "denied" | "expired" | "cancelled";
	decided_by: Decider;
	reason?: string;
}

/** Demande d'approbation d'un appel d'outil. */
export interface Approval {
	id: string;
	turn_id?: string;
	tool_call?: ToolCall;
	/** agent : mécanisme de l'agent ; policy : politique de l'adaptateur. */
	source: "agent" | "policy";
	/** Échéance, en RFC 3339. */
	deadline?: string;
	resolution?: Resolution;
	extra?: Extra;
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
	stop_reason?: "end_turn" | "cancelled" | "error" | "max_tokens" | "refusal";
	error?: string;
	tool_call?: ToolCall;
	model?: string;
	title?: string;
	missing?: number;
	/** Clé stable de l'entrée de conversation décrite (message, appel d'outil). */
	key?: string;
	origin?: Origin;
	extra?: Extra;
}

// Capacités du modèle commun (voir F-20).
export const Capabilities = {
	streaming: "streaming",
	steer: "steer",
	followUp: "follow_up",
	cancel: "cancel",
	approvals: "approvals",
	images: "images",
	fileUpload: "file_upload",
	fileOffer: "file_offer",
	history: "history",
	toolDetails: "tool_details",
	localUI: "local_ui",
	sessionLinks: "session_links",
} as const;

// Messages de l'adaptateur vers le démon.

export interface Hello {
	type: "hello";
	versions: number[];
	agent: Agent;
	capabilities: string[];
	cwd: string;
	agent_session_id: string;
	model?: string;
	title?: string;
	state?: "running";
	/** Tour en cours, quand state vaut running. */
	turn_id?: string;
	link?: Link;
	/** Flux des messages numérotés de cette instance (reprise, ERR-01). */
	stream?: string;
	extra?: Extra;
}

export interface EventMsg {
	type: "event";
	/** Numéro dans le flux de l'adaptateur, à partir de 1. */
	seq?: number;
	event: Event;
}

/** Entrées de la conversation antérieures au raccordement. */
export interface History {
	type: "history";
	seq?: number;
	events: Event[];
}

export interface CommandAck {
	type: "command_ack";
	command_id: string;
	status: "accepted" | "rejected";
	code?: string;
	message?: string;
	/** Issue effective d'une demande visée par une décision rejetée. */
	resolution?: Resolution;
}

/** Demande d'approbation, numérotée dans le flux. */
export interface ApprovalRequest {
	type: "approval_request";
	seq?: number;
	approval: Approval;
}

/** Issue appliquée d'une demande, numérotée dans le flux. */
export interface ApprovalResult {
	type: "approval_result";
	seq?: number;
	approval_id: string;
	resolution: Resolution;
}

export type ByeReason = "closed" | "new" | "resume" | "fork" | "reload";

/** Fin de session : le motif seul. Le lien voyage dans le hello suivant. */
export interface Bye {
	type: "bye";
	reason: ByeReason;
}

export type Outgoing = Hello | EventMsg | History | CommandAck | Bye | ApprovalRequest | ApprovalResult;

// Messages du démon vers l'adaptateur.

export interface Welcome {
	type: "welcome";
	version: number;
	session_id?: string;
	resumed?: boolean;
	/** Dernier numéro du flux annoncé que le démon a journalisé. */
	received?: number;
}

export interface Refused {
	type: "refused";
	code: string;
	message: string;
	versions?: number[];
}

export interface Prompt {
	type: "prompt";
	command_id: string;
	content: Content[];
	delivery?: "standard" | "steer" | "follow_up";
	origin?: Origin;
	extra?: Extra;
}

/** Décision d'un client sur une demande d'approbation. */
export interface ApprovalReply {
	type: "approval_reply";
	command_id: string;
	approval_id: string;
	decision: "accept" | "deny";
	origin?: Origin;
}

/** Interruption d'un tour précis. */
export interface Cancel {
	type: "cancel";
	command_id: string;
	turn_id: string;
	origin?: Origin;
}

export interface DaemonError {
	type: "error";
	code: string;
	message: string;
}

export type Incoming = Welcome | Refused | Prompt | ApprovalReply | Cancel | DaemonError | { type: string };

// Codes de rejet utilisés par l'adaptateur.
export const Codes = {
	badRequest: "bad_request",
	agentRejected: "agent_rejected",
	notConfirmed: "not_confirmed",
	unsupportedVersion: "unsupported_version",
	approvalResolved: "approval_resolved",
	unknownApproval: "unknown_approval",
	turnEnded: "turn_ended",
} as const;

/** Texte d'un contenu, blocs de texte seuls. */
export function contentText(content: Content[] | undefined): string {
	if (!content) return "";
	return content
		.filter((c) => c.type === "text" && typeof c.text === "string")
		.map((c) => c.text as string)
		.join("\n");
}
