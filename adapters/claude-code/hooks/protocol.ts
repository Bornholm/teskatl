// Messages du contrat local que ce mod envoie et reçoit (voir proto/doc.go).
// Seuls les champs utiles ici sont décrits.

export interface Content {
	type: "text" | "thought";
	text: string;
}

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
	model?: string;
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
	capabilities: string[];
	cwd: string;
	agent_session_id: string;
	model?: string;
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
	| { type: "bye"; reason: "closed" | "new" | "resume" | "fork" };

export interface Prompt {
	type: "prompt";
	command_id: string;
	content: { type: string; text?: string }[];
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

export type Incoming = Prompt | Cancel | ApprovalReply | SetTitle | BridgeStatus | { type: "welcome" } | { type: "error"; code: string; message: string };

export const CAPABILITIES = ["streaming", "steer", "follow_up", "cancel", "approvals", "history", "tool_details", "title", "local_ui", "session_links"];
