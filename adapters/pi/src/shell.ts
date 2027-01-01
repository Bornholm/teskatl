// Commandes de shell d'un client : « !commande », comme au terminal de Pi.
//
// Pi n'exécute pas les siennes à la demande d'une extension : celle-ci les
// lance elle-même, avec le shell de Pi, et met leur sortie dans la
// conversation.

import type { CommandAck, Content, Event, Origin, Prompt } from "./protocol.ts";
import { Codes } from "./protocol.ts";
import { MAX_OUTPUT, type Translator } from "./translate.ts";

/** Type du message qui garde une commande dans la conversation de Pi. */
export const SHELL_TYPE = "teskatl-shell";
/** Durée maximale d'une commande, en secondes. */
const TIMEOUT = 10 * 60;
/** Délai entre deux sorties partielles, en ms. */
const REFRESH = 1000;

export interface ShellCommand {
	command: string;
	/** « !!commande » : l'agent n'en sait rien. */
	hidden: boolean;
}

export function shellOf(text: string): ShellCommand | undefined {
	const m = /^(!!?)\s*([^!\s][\s\S]*)$/.exec(text.trim());
	return m ? { command: m[2], hidden: m[1] === "!!" } : undefined;
}

type Output = { output?: string; truncated?: boolean };

interface Details extends Output {
	id: string;
	command: string;
	content: Content[];
	origin?: Origin;
	/** Absent tant que la commande tourne. */
	ok?: boolean;
}

/** Événements d'une commande, les mêmes en direct et dans l'historique. */
export function shellEvents(details: unknown): Event[] {
	const d = details as Details | undefined;
	if (typeof d?.id !== "string" || typeof d.command !== "string" || !Array.isArray(d.content)) return [];
	const m = { message_id: `${d.id}.m`, role: "user" as const, content: d.content, key: `shell:${d.id}`, ...(d.origin ? { origin: d.origin } : {}) };
	const out: Event[] = [
		{ kind: "message_started", ...m },
		{ kind: "message_ended", ...m, status: "complete" },
		{ kind: "tool_call_started", tool_call: { id: d.id, name: "shell", status: "in_progress", arguments: { command: d.command } }, key: `tool:${d.id}` },
	];
	if (d.ok !== undefined) {
		out.push({ kind: "tool_call_ended", tool_call: { id: d.id, status: d.ok ? "completed" : "failed", ...(d.output ? { output: d.output } : {}), ...(d.truncated ? { truncated: true } : {}) }, key: `tool:${d.id}` });
	}
	return out;
}

/** Fin d'une sortie : dans une sortie trop longue, l'erreur est à la fin. */
export class Tail {
	private readonly decoder = new TextDecoder();
	private s = "";
	private cut = false;
	add(piece: Uint8Array): void {
		this.s += this.decoder.decode(piece, { stream: true });
		if (this.s.length <= 2 * MAX_OUTPUT) return;
		this.s = this.s.slice(-MAX_OUTPUT);
		this.cut = true;
	}
	/** La sortie, puis ce qu'il faut savoir de sa fin. */
	text(end = ""): Output {
		// Couleurs et déplacements du curseur.
		const clean = this.s.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "").replace(/\s+$/, "");
		const room = MAX_OUTPUT - (end ? end.length + 1 : 0);
		const output = [clean.slice(-room), end].filter(Boolean).join("\n");
		return { ...(output ? { output } : {}), ...(this.cut || clean.length > room ? { truncated: true } : {}) };
	}
}

interface Operations {
	exec(command: string, cwd: string, options: { onData: (data: Buffer) => void; signal?: AbortSignal; timeout?: number }): Promise<{ exitCode: number | null }>;
}

export class Shells {
	private readonly running = new Set<AbortController>();
	private closed = false;
	private readonly prefix = `sh${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}.`;
	private n = 0;
	private readonly host: {
		cwd(): string;
		operations(): Operations;
		translator: Translator;
		emit(events: Event[]): void;
		sendAck(ack: CommandAck): void;
		/** Met la commande et sa sortie dans la conversation. */
		tell(message: { customType: string; content: string; display: boolean; details: unknown }): void;
		/** Montre un texte au terminal, sans que l'agent le lise. */
		notify(text: string): void;
		log(msg: string): void;
	};

	constructor(host: Shells["host"]) {
		this.host = host;
	}

	/** Lance une commande dans le répertoire de la session. Ne lève jamais. */
	async run(p: Prompt, { command, hidden }: ShellCommand): Promise<void> {
		const { host } = this;
		const id = `${this.prefix}${++this.n}`;
		const content = (p.content ?? []).filter((c) => c.type === "text");
		const abort = new AbortController();
		const tail = new Tail();
		let timer: ReturnType<typeof setTimeout> | undefined;
		let ok = false;
		let end = "";
		let accepted = false;
		const origin: Origin = { kind: "client", command_id: p.command_id, client: p.origin?.client };
		try {
			const operations = host.operations();
			const cwd = host.cwd();
			this.running.add(abort);
			host.emit(host.translator.shellStart(id, command, origin, content));
			host.sendAck({ type: "command_ack", command_id: p.command_id, status: "accepted" });
			accepted = true;
			try {
				const { exitCode } = await operations.exec(command, cwd, {
					signal: abort.signal,
					timeout: TIMEOUT,
					onData: (data) => {
						tail.add(data);
						timer ??= setTimeout(() => {
							timer = undefined;
							if (!this.closed) host.emit(host.translator.shellUpdate(id, tail.text()));
						}, REFRESH);
					},
				});
				ok = exitCode === 0;
				if (!ok) end = `[code de sortie ${exitCode ?? "inconnu"}]`;
			} catch (err) {
				const why = err instanceof Error ? err.message : String(err);
				end = abort.signal.aborted ? "[interrompue]" : why.startsWith("timeout:") ? "[arrêtée après 10 minutes]" : `[${why}]`;
			}
			clearTimeout(timer);
			this.running.delete(abort);
			if (this.closed) return;
			const output = tail.text(end);
			host.emit(host.translator.shellEnd(id, ok, output, abort.signal.aborted));
			const said = `$ ${command}\n${output.truncated ? "[début omis]\n" : ""}${output.output ?? "[aucune sortie]"}`;
			if (hidden) {
				host.notify(`Teskatl : ${said}`);
				return;
			}
			const details: Details = { id, command, content, origin, ok, ...output };
			host.tell({ customType: SHELL_TYPE, content: `La personne a lancé cette commande elle-même, depuis Teskatl. Sa sortie est donnée pour information : ne la commente que si elle le demande.\n${said}`, display: true, details });
		} catch (err) {
			this.running.delete(abort);
			host.log(`commande de shell : ${String(err)}`);
			if (accepted) return;
			host.sendAck({ type: "command_ack", command_id: p.command_id, status: "rejected", code: Codes.agentRejected, message: err instanceof Error ? err.message : String(err) });
		}
	}

	/** Interrompt les commandes en cours. */
	stop(): void {
		for (const a of this.running) a.abort();
	}

	/** La session se ferme : plus rien n'est relayé. */
	dispose(): void {
		this.closed = true;
		this.stop();
	}
}
