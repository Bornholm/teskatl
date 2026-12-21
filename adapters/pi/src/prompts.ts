// Injection des instructions venues du démon dans l'agent, et accusés.
//
// Une instruction est acceptée quand l'agent l'a prise en compte : Pi la
// signale par son événement d'entrée (source « extension »). Pi 1.10 émet
// cet événement dès la soumission, avant de mettre l'instruction en file
// pendant un tour (AgentSession.prompt : _preparePrompt puis _queuePrompt) :
// un tour long ne retarde pas la confirmation.
//
// Sans ce signal dans le délai imparti, la commande est rejetée avec
// not_confirmed, qui signifie « résultat inconnu » : Pi a pu la refuser
// sans le dire à l'extension (compaction en cours), ou la différer (une
// instruction soumise pendant agent_settled attend la fin des gestionnaires).
// Une confirmation tardive ne produit pas de second accusé, le démon ayant
// tranché, mais relie le message à sa commande pour que le client
// réconcilie.

import { Codes, type CommandAck, type Prompt } from "./protocol.ts";
import type { Translator } from "./translate.ts";

export type PiDeliverAs = "steer" | "followUp";

export type PiUserContent = string | ({ type: "text"; text: string } | { type: "image"; data: string; mimeType: string })[];

/** Ce que l'adaptateur demande à l'agent. */
export interface AgentControls {
	sendUserMessage(content: PiUserContent, options: { deliverAs: PiDeliverAs }): void;
}

interface Pending {
	commandId: string;
	text: string;
	timer: ReturnType<typeof setTimeout>;
}

/**
 * Mode de livraison pour Pi. Pi exige un mode quand un tour est en cours et
 * l'ignore sinon : une instruction standard est mise à la suite.
 */
export function deliverAs(delivery: Prompt["delivery"]): PiDeliverAs {
	return delivery === "steer" ? "steer" : "followUp";
}

/** Contenu d'une instruction pour Pi ; undefined si elle ne contient rien d'utilisable. */
export function toPiContent(p: Prompt): { content: PiUserContent; text: string } | undefined {
	const parts: Exclude<PiUserContent, string> = [];
	const texts: string[] = [];
	for (const c of p.content ?? []) {
		if (c.type === "text" && typeof c.text === "string") {
			parts.push({ type: "text", text: c.text });
			texts.push(c.text);
		} else if (c.type === "image" && c.data && c.mime_type) {
			parts.push({ type: "image", data: c.data, mimeType: c.mime_type });
		}
	}
	const text = texts.join("\n");
	if (text.trim() === "" && !parts.some((x) => x.type === "image")) return undefined;
	// Pi joint les blocs de texte par un saut de ligne : le texte suffit
	// quand il n'y a pas d'image.
	if (parts.every((x) => x.type === "text")) return { content: text, text };
	return { content: parts, text };
}

export class PromptHandler {
	private pending: Pending[] = [];
	/** Instructions expirées dont une confirmation tardive reste possible. */
	private expired: { commandId: string; text: string }[] = [];
	private readonly sendAck: (ack: CommandAck) => void;
	private readonly agent: AgentControls;
	private readonly translator: Translator;
	private readonly timeoutMs: number;
	private readonly log?: (msg: string) => void;

	constructor(opts: {
		sendAck: (ack: CommandAck) => void;
		agent: AgentControls;
		translator: Translator;
		timeoutMs?: number;
		log?: (msg: string) => void;
	}) {
		this.sendAck = opts.sendAck;
		this.agent = opts.agent;
		this.translator = opts.translator;
		this.timeoutMs = opts.timeoutMs ?? 10_000;
		this.log = opts.log;
	}

	/** Injecte une instruction. Ne lève jamais. */
	handle(p: Prompt): void {
		if (!p || typeof p.command_id !== "string" || p.command_id === "") return;
		const reject = (code: string, message: string) =>
			this.sendAck({ type: "command_ack", command_id: p.command_id, status: "rejected", code, message });
		const prepared = toPiContent(p);
		if (!prepared) {
			reject(Codes.badRequest, "instruction vide");
			return;
		}
		this.translator.expect(p.command_id, prepared.text);
		const timer = setTimeout(() => this.expire(p.command_id), this.timeoutMs);
		timer.unref?.();
		this.pending.push({ commandId: p.command_id, text: prepared.text, timer });
		try {
			this.agent.sendUserMessage(prepared.content, { deliverAs: deliverAs(p.delivery) });
		} catch (err) {
			this.drop(p.command_id);
			reject(Codes.agentRejected, err instanceof Error ? err.message : String(err));
		}
	}

	/** Reçoit une entrée de l'agent ; accepte l'instruction correspondante. */
	onInput(text: string, source: string): void {
		if (source !== "extension") return;
		const i = this.pending.findIndex((x) => x.text === text);
		if (i < 0) {
			const j = this.expired.findIndex((x) => x.text === text);
			if (j < 0) return;
			const [late] = this.expired.splice(j, 1);
			this.log?.(`instruction ${late.commandId} confirmée après l'expiration de son délai`);
			// L'événement d'entrée précède le message : il sera relié.
			this.translator.expect(late.commandId, late.text);
			return;
		}
		const [p] = this.pending.splice(i, 1);
		clearTimeout(p.timer);
		this.sendAck({ type: "command_ack", command_id: p.commandId, status: "accepted" });
	}

	private expire(commandId: string): void {
		const p = this.pending.find((x) => x.commandId === commandId);
		if (!p || !this.drop(commandId)) return;
		this.expired.push({ commandId, text: p.text });
		if (this.expired.length > 100) this.expired.shift();
		this.log?.(`instruction ${commandId} non confirmée par l'agent`);
		this.sendAck({
			type: "command_ack",
			command_id: commandId,
			status: "rejected",
			code: Codes.notConfirmed,
			message: "l'agent n'a pas confirmé la prise en compte de l'instruction à temps : résultat inconnu",
		});
	}

	private drop(commandId: string): boolean {
		const i = this.pending.findIndex((x) => x.commandId === commandId);
		if (i < 0) return false;
		clearTimeout(this.pending[i].timer);
		this.pending.splice(i, 1);
		this.translator.forget(commandId);
		return true;
	}

	/** Abandonne les instructions en attente, sans accusé. */
	dispose(): void {
		for (const p of this.pending) clearTimeout(p.timer);
		this.pending = [];
		this.expired = [];
	}
}
