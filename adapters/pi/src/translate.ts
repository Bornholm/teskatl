// Traduction des événements de Pi vers le modèle commun de Teskatl.
//
// Ce module ne dépend pas de Pi à l'exécution : il reçoit des objets dont il
// lit les champs documentés, ce qui permet de le tester sans Pi. Les noms et
// les états de Pi s'arrêtent ici ; seul le modèle commun en sort.

import { noteEvents } from "./notes.ts";
import type { Content, Event, ToolCall } from "./protocol.ts";

/** Taille maximale d'une sortie d'outil relayée. */
export const MAX_OUTPUT = 16 << 10;
/** Taille maximale des arguments d'un outil relayés. */
export const MAX_ARGUMENTS = 64 << 10;
/** Nom de la clé d'extension propre à Pi (CE-07). */
export const EXTRA_KEY = "pi";

// Formes minimales des objets de Pi lus ici (voir @earendil-works/pi-ai).
interface PiTextPart {
	type: "text";
	text: string;
}
interface PiImagePart {
	type: "image";
	data: string;
	mimeType: string;
}
interface PiThinkingPart {
	type: "thinking";
	thinking: string;
	redacted?: boolean;
}
interface PiToolCallPart {
	type: "toolCall";
	id: string;
	name: string;
	arguments?: unknown;
}
type PiPart = PiTextPart | PiImagePart | PiThinkingPart | PiToolCallPart | { type: string };

export interface PiMessage {
	role: string;
	content?: string | PiPart[];
	stopReason?: string;
	errorMessage?: string;
	/** Heure de création, en millisecondes : stable du début du message à son enregistrement. */
	timestamp?: number;
	/** Message de résultat d'outil. */
	toolCallId?: string;
	toolName?: string;
	isError?: boolean;
}

/** Entrée de session de Pi, telle que la rend sessionManager.getBranch(). */
export interface PiEntry {
	type: string;
	id: string;
	/** Date d'enregistrement de l'entrée (ISO 8601) : celle de la fin du message. */
	timestamp?: string;
	message?: PiMessage;
	/** Entrée custom_message : message mis par une extension. */
	customType?: string;
	content?: string | PiPart[];
	display?: boolean;
}

export interface PiStreamEvent {
	type: string;
	delta?: string;
}

export interface PiToolEvent {
	toolCallId: string;
	toolName?: string;
	args?: unknown;
	partialResult?: unknown;
	result?: unknown;
	isError?: boolean;
	parentToolCallId?: string;
}

interface Expected {
	commandId: string;
	text: string;
	/**
	 * Contenu à montrer aux clients à la place de celui de Pi : le texte de
	 * l'utilisateur et ses pièces jointes, sans les lignes que l'adaptateur
	 * ajoute pour l'agent.
	 */
	shown?: Content[];
}

/** Contenu d'un message de Pi, en blocs du modèle commun. */
export function toContent(content: string | PiPart[] | undefined, withThoughts = true): Content[] {
	if (content === undefined) return [];
	if (typeof content === "string") return [{ type: "text", text: content }];
	const out: Content[] = [];
	for (const part of content) {
		switch (part.type) {
			case "text":
				out.push({ type: "text", text: (part as PiTextPart).text });
				break;
			case "image": {
				const p = part as PiImagePart;
				out.push({ type: "image", data: p.data, mime_type: p.mimeType });
				break;
			}
			case "thinking": {
				const p = part as PiThinkingPart;
				if (withThoughts && !p.redacted && p.thinking) out.push({ type: "thought", text: p.thinking });
				break;
			}
			default:
			// Appels d'outils et blocs inconnus : les appels ont leurs propres événements.
		}
	}
	return out;
}

function textOf(content: Content[]): string {
	return content
		.filter((c) => c.type === "text")
		.map((c) => c.text ?? "")
		.join("\n");
}

/**
 * Clé stable d'un message de Pi, la même en direct et dans l'historique :
 * rôle et heure de création. Pi garde l'heure du message du premier
 * événement jusqu'à son enregistrement dans le fichier de session.
 */
export function messageKey(m: PiMessage): string | undefined {
	return typeof m.timestamp === "number" ? `${m.role}:${m.timestamp}` : undefined;
}

/** Clé stable d'un appel d'outil. */
export function toolKey(id: string): string {
	return `tool:${id}`;
}

/** État final d'un message de l'agent d'après son motif d'arrêt chez Pi. */
function agentEnd(ev: Event, message: PiMessage): void {
	if (message.stopReason === "aborted") {
		ev.status = "cancelled";
	} else if (message.stopReason === "error") {
		ev.status = "error";
		ev.error = message.errorMessage || "erreur de l'agent";
	} else if (message.stopReason === "length") {
		ev.extra = { [EXTRA_KEY]: { stop_reason: "length" } };
	}
}

/** Date RFC 3339 d'un instant de Pi (millisecondes ou texte ISO), si elle est lisible. */
function dateOf(t: number | string | undefined): string | undefined {
	if (t === undefined) return undefined;
	const d = new Date(t);
	return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

/**
 * Traduit la branche courante d'une session de Pi en historique du modèle
 * commun : messages de l'utilisateur et de l'agent, appels d'outils et leurs
 * résultats, messages d'extension affichés, chacun avec sa clé stable et sa
 * date d'origine. Un message commence à sa création et finit à son
 * enregistrement ; un appel d'outil commence à la fin du message qui le
 * demande et finit à la création de son résultat. Les autres entrées
 * (réglages, résumés, données d'extension) n'ont pas d'équivalent et sont
 * omises.
 */
export function historyEvents(entries: PiEntry[]): Event[] {
	const out: Event[] = [];
	for (const entry of entries) {
		if (entry.type === "custom_message") {
			const at = dateOf(entry.timestamp);
			out.push(...noteEvents(entry, `h.${entry.id}`, toContent(entry.content)).map((e) => (at ? { ...e, at } : e)));
			continue;
		}
		if (entry.type !== "message" || !entry.message) continue;
		const m = entry.message;
		const id = `h.${entry.id}`;
		const key = messageKey(m) ?? `entry:${entry.id}`;
		const recorded = dateOf(entry.timestamp);
		const created = dateOf(m.timestamp) ?? recorded;
		const start = created ? { at: created } : {};
		const finish = recorded ? { at: recorded } : {};
		switch (m.role) {
			case "user": {
				const content = toContent(m.content);
				out.push({ kind: "message_started", message_id: id, role: "user", content, key, ...start });
				out.push({ kind: "message_ended", message_id: id, role: "user", content, status: "complete", key, ...start });
				break;
			}
			case "assistant": {
				out.push({ kind: "message_started", message_id: id, role: "agent", key, ...start });
				const end: Event = { kind: "message_ended", message_id: id, role: "agent", content: toContent(m.content), status: "complete", key, ...finish };
				agentEnd(end, m);
				out.push(end);
				if (Array.isArray(m.content)) {
					for (const part of m.content) {
						if (part.type !== "toolCall") continue;
						const call = part as PiToolCallPart;
						out.push({
							kind: "tool_call_started",
							tool_call: { id: call.id, name: call.name ?? "?", status: "in_progress", ...toolArguments(call.arguments) },
							key: toolKey(call.id),
							...finish,
						});
					}
				}
				break;
			}
			case "toolResult": {
				if (!m.toolCallId) break;
				out.push({
					kind: "tool_call_ended",
					tool_call: { id: m.toolCallId, status: m.isError ? "failed" : "completed", ...toolOutput(typeof m.content === "string" ? m.content : { content: m.content }) },
					key: toolKey(m.toolCallId),
					...start,
				});
				break;
			}
			default:
			// Messages système, d'extension ou de commande : sans équivalent.
		}
	}
	return out;
}

/** Texte d'un résultat d'outil de Pi, tronqué. */
export function toolOutput(result: unknown): { output?: string; truncated?: boolean } {
	if (result === undefined || result === null) return {};
	let text: string;
	const r = result as { content?: unknown };
	if (Array.isArray(r.content)) {
		text = r.content
			.map((p: { type?: string; text?: string; mimeType?: string }) =>
				p?.type === "text" ? (p.text ?? "") : p?.type === "image" ? `[image ${p.mimeType ?? ""}]` : "",
			)
			.filter((s: string) => s !== "")
			.join("\n");
	} else if (typeof result === "string") {
		text = result;
	} else {
		try {
			text = JSON.stringify(result);
		} catch {
			text = String(result);
		}
	}
	if (text.length > MAX_OUTPUT) return { output: text.slice(0, MAX_OUTPUT), truncated: true };
	return { output: text };
}

export function toolArguments(args: unknown): { arguments?: unknown; truncated?: boolean } {
	if (args === undefined) return {};
	try {
		const json = JSON.stringify(args);
		if (json === undefined) return {};
		if (json.length > MAX_ARGUMENTS) return { truncated: true };
		return { arguments: args };
	} catch {
		return {};
	}
}

/**
 * Translator suit l'état nécessaire à la traduction : tour en cours,
 * identifiants de messages, instructions injectées attendues.
 */
export class Translator {
	private turnN = 0;
	private msgN = 0;
	private turnId: string | undefined;
	private lastError: string | undefined;
	private ids = new WeakMap<object, string>();
	/** Clé de chaque message en cours, par identifiant. */
	private keys = new Map<string, string>();
	private currentAgentMessage: string | undefined;
	private currentUserMessage: string | undefined;
	private expected: Expected[] = [];
	/** Contenu montré des messages d'utilisateur en cours, par identifiant. */
	private shown = new Map<string, Content[]>();
	/** Appels annoncés en attente d'approbation, puis refusés. */
	private awaiting = new Set<string>();
	/** Appels refusés dont la fin est déjà émise. */
	private refused = new Set<string>();
	private readonly prefix: string;

	/** prefix distingue les identifiants de deux instances pour une même session. */
	constructor(prefix = "") {
		this.prefix = prefix;
	}

	/** Un tour est en cours. */
	get busy(): boolean {
		return this.turnId !== undefined;
	}

	/** Le tour en cours, s'il y en a un. */
	get currentTurn(): string | undefined {
		return this.turnId;
	}

	/** Annonce une instruction injectée, pour relier son message à sa commande. */
	expect(commandId: string, text: string, shown?: Content[]): void {
		this.expected.push({ commandId, text, shown });
		if (this.expected.length > 100) this.expected.shift();
	}

	/** Oublie une instruction attendue (rejetée ou non confirmée). */
	forget(commandId: string): void {
		this.expected = this.expected.filter((e) => e.commandId !== commandId);
	}

	private startTurn(out: Event[]): void {
		if (this.turnId) return;
		this.turnId = `${this.prefix}t${++this.turnN}`;
		this.lastError = undefined;
		out.push({ kind: "turn_started", turn_id: this.turnId });
	}

	private idFor(message: object): string {
		let id = this.ids.get(message);
		if (!id) {
			id = `${this.prefix}m${++this.msgN}`;
			this.ids.set(message, id);
		}
		return id;
	}

	/** Pi commence une exécution : début de tour s'il n'y en a pas. */
	agentStart(): Event[] {
		const out: Event[] = [];
		this.startTurn(out);
		return out;
	}

	/** Pi est stable : fin du tour. */
	agentSettled(aborted: boolean): Event[] {
		if (!this.turnId) return [];
		const ev: Event = { kind: "turn_ended", turn_id: this.turnId, stop_reason: "end_turn" };
		if (aborted) {
			ev.stop_reason = "cancelled";
		} else if (this.lastError) {
			ev.stop_reason = "error";
			ev.error = this.lastError;
		}
		this.turnId = undefined;
		this.currentAgentMessage = undefined;
		this.currentUserMessage = undefined;
		this.awaiting.clear();
		this.refused.clear();
		// Message utilisateur dont la fin n'est jamais venue (interruption) :
		// son contenu montré ne servira plus.
		this.shown.clear();
		return [ev];
	}

	messageStart(message: PiMessage): Event[] {
		const out: Event[] = [];
		if (message.role === "user") {
			this.startTurn(out);
			const id = this.idFor(message);
			this.currentUserMessage = id;
			const { origin, shown } = this.originOf(textOf(toContent(message.content)));
			if (shown) this.shown.set(id, shown);
			const ev: Event = {
				kind: "message_started",
				turn_id: this.turnId,
				message_id: id,
				role: "user",
				content: shown ?? toContent(message.content),
				origin,
			};
			this.keyed(ev, id, message);
			out.push(ev);
		} else if (message.role === "assistant") {
			this.startTurn(out);
			const id = this.idFor(message);
			this.currentAgentMessage = id;
			const ev: Event = { kind: "message_started", turn_id: this.turnId, message_id: id, role: "agent" };
			this.keyed(ev, id, message);
			out.push(ev);
		}
		return out;
	}

	/** Pose la clé du message : celle de son début, ou celle du message de Pi. */
	private keyed(ev: Event, id: string, message: PiMessage): void {
		const key = this.keys.get(id) ?? messageKey(message);
		if (!key) return;
		ev.key = key;
		this.keys.set(id, key);
		if (this.keys.size > 1000) this.keys.delete(this.keys.keys().next().value as string);
	}

	private originOf(text: string): { origin: Event["origin"]; shown?: Content[] } {
		const i = this.expected.findIndex((e) => e.text === text);
		if (i >= 0) {
			const [e] = this.expected.splice(i, 1);
			return { origin: { kind: "client", command_id: e.commandId }, shown: e.shown };
		}
		return { origin: { kind: "local_ui" } };
	}

	messageUpdate(message: PiMessage, stream: PiStreamEvent | undefined): Event[] {
		if (message.role !== "assistant" || !stream) return [];
		let part: "text" | "thought";
		if (stream.type === "text_delta") part = "text";
		else if (stream.type === "thinking_delta") part = "thought";
		else return [];
		if (!stream.delta) return [];
		const out: Event[] = [];
		let id = this.ids.get(message);
		if (!id) {
			// Mise à jour sans début connu : le message courant, ou un nouveau.
			id = this.currentAgentMessage;
			if (!id) {
				out.push(...this.messageStart(message));
				id = this.idFor(message);
			} else {
				this.ids.set(message, id);
			}
		}
		out.push({ kind: "message_delta", turn_id: this.turnId, message_id: id, part, text: stream.delta });
		return out;
	}

	messageEnd(message: PiMessage): Event[] {
		if (message.role !== "user" && message.role !== "assistant") return [];
		const out: Event[] = [];
		// Pi peut passer un autre objet à la fin qu'au début : le message
		// courant du même rôle sert alors de référence.
		let id = this.ids.get(message) ?? (message.role === "assistant" ? this.currentAgentMessage : this.currentUserMessage);
		if (!id) {
			out.push(...this.messageStart(message));
			id = this.idFor(message);
		}
		const ev: Event = {
			kind: "message_ended",
			turn_id: this.turnId,
			message_id: id,
			role: message.role === "user" ? "user" : "agent",
			content: this.shown.get(id) ?? toContent(message.content),
			status: "complete",
		};
		this.shown.delete(id);
		this.keyed(ev, id, message);
		this.keys.delete(id);
		if (message.role === "user") {
			this.currentUserMessage = undefined;
		} else {
			this.currentAgentMessage = undefined;
			agentEnd(ev, message);
			if (ev.status === "error") this.lastError = ev.error;
		}
		out.push(ev);
		return out;
	}

	/**
	 * Début d'un appel d'outil. Pi annonce l'exécution avant de consulter
	 * les gestionnaires qui peuvent la bloquer : un appel soumis à
	 * approbation (awaitingApproval) s'annonce donc « en attente », puis
	 * passe « en cours » (toolApproved) ou « refusé » (toolRefused), et
	 * jamais « en cours » avant la décision (13.6).
	 */
	toolStart(e: PiToolEvent, awaitingApproval = false): Event[] {
		const out: Event[] = [];
		this.startTurn(out);
		if (awaitingApproval) this.awaiting.add(e.toolCallId);
		const status = awaitingApproval ? "pending" : "in_progress";
		const call: ToolCall = { id: e.toolCallId, name: e.toolName ?? "?", status, ...toolArguments(e.args) };
		const ev: Event = { kind: "tool_call_started", turn_id: this.turnId, tool_call: call, key: toolKey(e.toolCallId) };
		if (e.parentToolCallId) ev.extra = { [EXTRA_KEY]: { parent_tool_call_id: e.parentToolCallId } };
		out.push(ev);
		return out;
	}

	/** L'appel en attente est autorisé : il passe en cours. */
	toolApproved(toolCallId: string): Event[] {
		if (!this.awaiting.delete(toolCallId)) return [];
		return [{ kind: "tool_call_updated", turn_id: this.turnId, tool_call: { id: toolCallId, status: "in_progress" } }];
	}

	/**
	 * L'appel en attente est refusé : sa fin « refusé » part aussitôt, avec
	 * le motif, sans dépendre de l'événement de fin que l'agent émettrait
	 * pour l'appel bloqué ; cette fin-là, si elle vient, est ignorée.
	 */
	toolRefused(toolCallId: string, reason?: string): Event[] {
		if (!this.awaiting.delete(toolCallId)) return [];
		this.refused.add(toolCallId);
		const call: ToolCall = { id: toolCallId, status: "refused" };
		if (reason) call.output = reason;
		return [{ kind: "tool_call_ended", turn_id: this.turnId, tool_call: call, key: toolKey(toolCallId) }];
	}

	toolUpdate(e: PiToolEvent): Event[] {
		const output = toolOutput(e.partialResult);
		// Une mise à jour sans sortie n'apprend rien au client.
		if (!output.output) return [];
		return [{ kind: "tool_call_updated", turn_id: this.turnId, tool_call: { id: e.toolCallId, ...output } }];
	}

	toolEnd(e: PiToolEvent): Event[] {
		// Appel refusé : sa fin est déjà partie (toolRefused).
		if (this.refused.delete(e.toolCallId)) return [];
		let status: ToolCall["status"] = e.isError ? "failed" : "completed";
		// Abandonné avant la décision.
		if (this.awaiting.delete(e.toolCallId)) status = "refused";
		return [
			{
				kind: "tool_call_ended",
				turn_id: this.turnId,
				tool_call: { id: e.toolCallId, status, ...toolOutput(e.result) },
				key: toolKey(e.toolCallId),
			},
		];
	}
}
