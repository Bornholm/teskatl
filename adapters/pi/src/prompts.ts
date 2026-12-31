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
//
// Les pièces jointes d'une instruction ne sont annoncées qu'à sa
// confirmation. Expirée, elle garde ses pièces le temps d'une confirmation
// tardive ; sans elle, elles quittent la boîte de réception : Pi refuse en
// différé sans le dire à l'extension (son erreur ne lui parvient pas).

// Une commande « / » connue de Pi est exécutée (commands.ts). Une commande
// d'extension ne passe pas par l'événement d'entrée : elle est acceptée dès
// sa remise à Pi, qui garde pour son terminal ce qu'elle affiche et ses
// erreurs.

import { rm } from "node:fs/promises";
import { resolveCommand, type PiCommand, type Resolved } from "./commands.ts";
import { formatSize, inlineImage, type Placed } from "./files.ts";
import { shellOf, type ShellCommand } from "./shell.ts";
import { Codes, type CommandAck, type Content, type FileInfo, type Prompt } from "./protocol.ts";
import type { Translator } from "./translate.ts";

export type PiDeliverAs = "steer" | "followUp";

export type PiUserContent = string | ({ type: "text"; text: string } | { type: "image"; data: string; mimeType: string })[];

/** Ce que l'adaptateur demande à l'agent. */
export interface AgentControls {
	/** Avec expandPromptTemplates, Pi exécute la commande que porte le texte. */
	sendUserMessage(content: PiUserContent, options: { deliverAs: PiDeliverAs; expandPromptTemplates?: boolean }): void;
}

/** Commandes de l'agent qu'un client peut lancer. */
export interface CommandHost {
	list(): readonly PiCommand[];
	/** Montre aux clients une commande sans message dans la conversation. */
	show(commandId: string, content: Content[]): void;
	/** Lance une commande de shell, et accuse la commande. */
	shell(p: Prompt, command: ShellCommand): void;
	/** Recharge l'agent, et accuse la commande. */
	reload(commandId: string, content: Content[]): void;
}

/**
 * Ce que l'adaptateur fait des pièces jointes : les déposer à portée de
 * l'agent, dire si l'agent lit les images, les lire, annoncer le dépôt.
 */
export interface AttachmentHandler {
	place(f: FileInfo): Promise<Placed>;
	/** L'agent lit-il une image passée dans l'instruction ? */
	imagesAllowed(): boolean;
	/** Contenu d'un fichier déposé, en base64. */
	readBase64(abs: string): Promise<string>;
	/** Annonce un fichier déposé (événement file_received). */
	received(f: FileInfo): void;
}

/** Ligne qui cite un fichier déposé dans l'instruction. */
export function attachmentLine(p: Placed, inline: boolean): string {
	const what = inline ? "Image jointe" : "Fichier joint";
	const details = [p.file.mime_type, typeof p.file.size === "number" ? formatSize(p.file.size) : undefined].filter(Boolean).join(", ");
	return `[${what} : ${p.rel}${details ? ` (${details})` : ""}]`;
}

/** Pièces déposées pour une instruction : annoncées à la confirmation. */
interface Attached {
	announce(): void;
	discard(): Promise<void>;
}

/** Commande que Pi remplace par son contenu. */
interface Expanded {
	matches: (message: string) => boolean;
	/** Contenu montré aux clients : la commande, pas son développement. */
	shown: Content[];
}

interface Pending {
	commandId: string;
	text: string;
	timer: ReturnType<typeof setTimeout>;
	attached?: Attached;
	expanded?: Expanded;
}

interface Expired {
	commandId: string;
	text: string;
	attached?: Attached;
	expanded?: Expanded;
	timer?: ReturnType<typeof setTimeout>;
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
	private expired: Expired[] = [];
	private readonly sendAck: (ack: CommandAck) => void;
	private readonly agent: AgentControls;
	private readonly translator: Translator;
	private readonly timeoutMs: number;
	private readonly lateMs: number;
	private readonly log?: (msg: string) => void;
	private readonly files?: AttachmentHandler;
	private readonly commands?: CommandHost;

	constructor(opts: {
		sendAck: (ack: CommandAck) => void;
		agent: AgentControls;
		translator: Translator;
		timeoutMs?: number;
		/** Délai laissé à une confirmation tardive avant de retirer les pièces. */
		lateMs?: number;
		log?: (msg: string) => void;
		files?: AttachmentHandler;
		commands?: CommandHost;
	}) {
		this.sendAck = opts.sendAck;
		this.agent = opts.agent;
		this.translator = opts.translator;
		this.timeoutMs = opts.timeoutMs ?? 10_000;
		this.lateMs = opts.lateMs ?? 10 * 60_000;
		this.log = opts.log;
		this.files = opts.files;
		this.commands = opts.commands;
	}

	private resolve(text: string): Resolved {
		const host = this.commands;
		return host ? resolveCommand(text, () => host.list()) : { kind: "text" };
	}

	/**
	 * Exécute la commande que porte l'instruction, si elle n'en fait pas un
	 * message de l'agent ; false sinon.
	 */
	private runCommand(p: Prompt, cmd: Resolved): boolean {
		const content = p.content ?? [];
		if (!this.commands || cmd.kind === "text" || cmd.kind === "expand") return false;
		if (cmd.kind === "terminal") {
			this.reject(p.command_id, Codes.terminalOnly, `/${cmd.name} n'est disponible que dans le terminal de Pi`);
			return true;
		}
		if (content.some((c) => c.type !== "text")) {
			this.reject(p.command_id, Codes.badRequest, "cette commande ne prend pas de pièce jointe");
			return true;
		}
		if (cmd.kind === "reload") {
			this.commands.reload(p.command_id, content);
			return true;
		}
		try {
			this.agent.sendUserMessage(cmd.text, { deliverAs: deliverAs(p.delivery), expandPromptTemplates: true });
		} catch (err) {
			this.reject(p.command_id, Codes.agentRejected, err instanceof Error ? err.message : String(err));
			return true;
		}
		this.commands.show(p.command_id, content);
		this.sendAck({ type: "command_ack", command_id: p.command_id, status: "accepted" });
		return true;
	}

	/**
	 * Injecte une instruction. Ne lève jamais. Une instruction qui joint des
	 * fichiers n'est injectée qu'une fois tous ses fichiers déposés et
	 * vérifiés (F14-11) : l'injection est alors différée.
	 */
	handle(p: Prompt): void {
		if (!p || typeof p.command_id !== "string" || p.command_id === "") return;
		let cmd: Resolved;
		const said = (p.content ?? []).filter((c) => c.type === "text").map((c) => c.text ?? "").join("\n");
		const shell = this.commands && shellOf(said);
		if (shell) {
			if ((p.content ?? []).some((c) => c.type !== "text")) this.reject(p.command_id, Codes.badRequest, "une commande ne prend pas de pièce jointe");
			else this.commands?.shell(p, shell);
			return;
		}
		try {
			cmd = this.resolve(said);
		} catch (err) {
			// Sans la liste, une commande passerait pour du texte.
			this.log?.(`commandes illisibles : ${String(err)}`);
			this.reject(p.command_id, Codes.agentRejected, "les commandes de Pi sont illisibles");
			return;
		}
		if (this.runCommand(p, cmd)) return;
		if ((p.content ?? []).some((c) => c.type === "file")) {
			void this.handleWithFiles(p);
			return;
		}
		const prepared = toPiContent(p);
		if (!prepared) {
			this.reject(p.command_id, Codes.badRequest, "instruction vide");
			return;
		}
		this.inject(p, prepared, cmd);
	}

	private reject(commandId: string, code: string, message: string): void {
		this.sendAck({ type: "command_ack", command_id: commandId, status: "rejected", code, message });
	}

	/**
	 * Dépose les pièces jointes, puis injecte l'instruction qui les cite.
	 * Une instruction rejetée ne laisse aucune de ses pièces dans la boîte
	 * de réception : celles déjà déposées sont retirées, l'agent ne doit
	 * pas tomber sur des fichiers d'une instruction qu'il n'a jamais reçue.
	 */
	private async handleWithFiles(p: Prompt): Promise<void> {
		const placed: Placed[] = [];
		const discard = async () => {
			await Promise.all(placed.map((got) => rm(got.abs, { force: true }).catch(() => {})));
		};
		try {
			const files = this.files;
			if (!files) {
				this.reject(p.command_id, Codes.agentRejected, "l'adaptateur ne reçoit pas de fichiers");
				return;
			}
			const texts: string[] = [];
			const lines: string[] = [];
			const images: { type: "image"; data: string; mimeType: string }[] = [];
			for (const c of p.content ?? []) {
				if (c.type === "text" && typeof c.text === "string") {
					if (c.text.trim() !== "") texts.push(c.text);
				} else if (c.type === "image" && c.data && c.mime_type) {
					images.push({ type: "image", data: c.data, mimeType: c.mime_type });
				} else if (c.type === "file" && c.file) {
					let got: Placed;
					try {
						got = await files.place(c.file);
					} catch (err) {
						await discard();
						this.reject(p.command_id, Codes.agentRejected, `pièce jointe ${c.file.name ?? c.file.id ?? ""} non déposée : ${err instanceof Error ? err.message : String(err)}`);
						return;
					}
					placed.push(got);
					const inline = inlineImage(got.file) && files.imagesAllowed();
					if (inline) images.push({ type: "image", data: await files.readBase64(got.abs), mimeType: got.file.mime_type as string });
					lines.push(attachmentLine(got, inline));
				}
			}
			const text = [...texts, ...lines].join("\n");
			// Les clients voient l'instruction telle qu'écrite, avec ses
			// pièces jointes, sans les lignes ajoutées pour l'agent.
			let k = 0;
			const shown: Content[] | undefined =
				placed.length > 0
					? (p.content ?? []).flatMap((c): Content[] => {
							if (c.type === "text" && typeof c.text === "string" && c.text.trim() !== "") return [{ type: "text", text: c.text }];
							if (c.type === "image" && c.data && c.mime_type) return [{ type: "image", data: c.data, mime_type: c.mime_type }];
							if (c.type !== "file" || !c.file) return [];
							const f = placed[k++].file;
							return [{ type: "file", file: { id: f.id, name: f.name, size: f.size, mime_type: f.mime_type, sha256: f.sha256 } }];
						})
					: undefined;
			const content: PiUserContent = images.length > 0 ? [{ type: "text", text }, ...images] : text;
			// Les pièces sont annoncées quand l'agent prend l'instruction :
			// une instruction refusée n'annonce rien et ne laisse rien dans
			// la boîte de réception.
			const announce = () => {
				for (const got of placed) {
					try {
						files.received({
							id: got.file.id,
							name: got.file.name,
							size: got.file.size,
							mime_type: got.file.mime_type,
							sha256: got.file.sha256,
							path: got.rel,
						});
					} catch (err) {
						// L'instruction est partie : elle n'est plus rejetée.
						this.log?.(`annonce de ${got.rel} : ${String(err)}`);
					}
				}
			};
			if (!this.inject(p, { content, text, shown }, this.resolve(text), { announce, discard })) {
				await discard();
				return;
			}
		} catch (err) {
			this.log?.(`instruction ${p.command_id} : ${String(err)}`);
			await discard();
			this.reject(p.command_id, Codes.agentRejected, err instanceof Error ? err.message : String(err));
		}
	}

	/** Transmet l'instruction à l'agent ; false si l'agent l'a refusée (déjà rejetée). */
	private inject(p: Prompt, prepared: { content: PiUserContent; text: string; shown?: Content[] }, cmd: Resolved, attached?: Attached): boolean {
		const reject = (code: string, message: string) => this.reject(p.command_id, code, message);
		let { content, text } = prepared;
		let expanded: Expanded | undefined;
		if (cmd.kind === "expand") {
			text = cmd.text;
			content = typeof content === "string" ? text : [{ type: "text", text }, ...content.filter((c) => c.type !== "text")];
			expanded = { matches: cmd.matches, shown: prepared.shown ?? p.content ?? [] };
		}
		this.translator.expect(p.command_id, text, expanded?.shown ?? prepared.shown, expanded?.matches);
		const timer = setTimeout(() => this.expire(p.command_id), this.timeoutMs);
		timer.unref?.();
		this.pending.push({ commandId: p.command_id, text, timer, attached, expanded });
		try {
			this.agent.sendUserMessage(content, { deliverAs: deliverAs(p.delivery), ...(expanded ? { expandPromptTemplates: true } : {}) });
			return true;
		} catch (err) {
			this.drop(p.command_id);
			reject(Codes.agentRejected, err instanceof Error ? err.message : String(err));
			return false;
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
			clearTimeout(late.timer);
			this.log?.(`instruction ${late.commandId} confirmée après l'expiration de son délai`);
			late.attached?.announce();
			// L'événement d'entrée précède le message : il sera relié.
			this.translator.expect(late.commandId, late.text, late.expanded?.shown, late.expanded?.matches);
			return;
		}
		const [p] = this.pending.splice(i, 1);
		clearTimeout(p.timer);
		p.attached?.announce();
		this.sendAck({ type: "command_ack", command_id: p.commandId, status: "accepted" });
	}

	private expire(commandId: string): void {
		const p = this.pending.find((x) => x.commandId === commandId);
		if (!p || !this.drop(commandId)) return;
		const late: Expired = { commandId, text: p.text, attached: p.attached, expanded: p.expanded };
		if (p.attached) {
			late.timer = setTimeout(() => this.abandon(late), this.lateMs);
			late.timer.unref?.();
		}
		this.expired.push(late);
		if (this.expired.length > 100) this.abandon(this.expired[0]);
		this.log?.(`instruction ${commandId} non confirmée par l'agent`);
		this.sendAck({
			type: "command_ack",
			command_id: commandId,
			status: "rejected",
			code: Codes.notConfirmed,
			message: "l'agent n'a pas confirmé la prise en compte de l'instruction à temps : résultat inconnu",
		});
	}

	/** Plus de confirmation tardive attendue : les pièces sont retirées. */
	private abandon(late: Expired): void {
		const i = this.expired.indexOf(late);
		if (i >= 0) this.expired.splice(i, 1);
		clearTimeout(late.timer);
		void late.attached?.discard();
	}

	private drop(commandId: string): boolean {
		const i = this.pending.findIndex((x) => x.commandId === commandId);
		if (i < 0) return false;
		clearTimeout(this.pending[i].timer);
		this.pending.splice(i, 1);
		this.translator.forget(commandId);
		return true;
	}

	/**
	 * Abandonne les instructions en attente, sans accusé. Les pièces des
	 * instructions non confirmées quittent la boîte de réception.
	 */
	dispose(): void {
		for (const p of this.pending) {
			clearTimeout(p.timer);
			void p.attached?.discard();
		}
		for (const e of this.expired) {
			clearTimeout(e.timer);
			void e.attached?.discard();
		}
		this.pending = [];
		this.expired = [];
	}
}
