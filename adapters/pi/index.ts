// Extension Teskatl pour Pi : premier adaptateur d'agent de Teskatl.
//
// Elle annonce la session Pi au démon Teskatl, relaie les messages, les
// appels d'outils et les fins de tour dans le vocabulaire du modèle commun,
// et injecte dans Pi les instructions venues des clients.
//
// Une panne du démon ne gêne jamais Pi : aucun gestionnaire ne lève
// d'exception ni n'attend le démon, sauf l'envoi du départ à la fermeture,
// borné à une demi-seconde.
//
// Variables d'environnement :
//   TESKATL_SOCKET   chemin du socket du démon
//   TESKATL_BIN      commande du démon, démarré s'il ne répond pas (défaut : teskatl)
//   TESKATL_NO_SPAWN ne jamais démarrer le démon (1)
//   TESKATL_SPAWN    systemd : démarrer le service systemd utilisateur teskatl au lieu
//                    d'un démon détaché (avec l'unité deploy/systemd/teskatl.service)
//   TESKATL_DISABLE  désactiver l'extension (1)
//   TESKATL_HEADLESS suivre aussi les Pi lancés sans terminal, en mode rpc, json ou print (1)
//   TESKATL_PI_LOG   fichier de journal de l'extension
//   TESKATL_APPROVALS          politique d'approbation : never, destructive (défaut), always
//   TESKATL_APPROVAL_TIMEOUT   échéance d'une demande, en secondes (défaut : aucune)
//   TESKATL_DESTRUCTIVE_TOOLS  outils toujours soumis à approbation (liste séparée par des virgules)
//   TESKATL_SAFE_TOOLS         outils jamais soumis à approbation en politique destructive
//   TESKATL_SEND_MAX_SIZE      taille maximale d'un fichier envoyé par send_to_phone, en octets (défaut : 64 Mio)
//   TESKATL_SEND_ANYWHERE      send_to_phone accepte un fichier hors du répertoire de travail (1) ;
//                              un tel envoi demande alors toujours une décision, sauf TESKATL_APPROVALS=never
//
// Fichiers. Un fichier joint par un client est déposé, vérifié, dans
// .teskatl/inbox/ du répertoire de travail (.teskatl reçoit un .gitignore
// qui l'exclut du dépôt) ; l'instruction le cite par son chemin relatif.
// Une image est en outre passée en ligne si le modèle lit les images.
// L'outil send_to_phone offre un fichier du répertoire de travail aux
// clients : l'extension le contrôle (chemin résolu, fichier ordinaire,
// taille), le démon le copie, le vérifie et l'annonce. L'outil est sûr par
// défaut pour la politique (destinataires : les appareils appairés de la
// personne ; chemin confiné au répertoire de travail), voir src/policy.ts.
//
// Approbations. Pi n'a pas de mécanisme d'approbation : l'extension en
// ajoute un selon la politique (voir src/policy.ts). Dans le gestionnaire
// tool_call, elle ouvre le dialogue local (ctx.ui.confirm, en mode tui) et
// envoie la demande au démon ; la première issue l'emporte (voir
// src/approvals.ts). Un refus, une expiration ou une annulation bloquent
// l'appel et arrêtent l'agent après le lot d'outils en cours (terminate),
// pour rendre la main à la personne.
//
// Sans interface locale (modes rpc, json, print), aucun dialogue n'est
// ouvert : la demande n'est tranchée que par un client Teskatl, l'échéance
// ou l'interruption. Si le démon est injoignable au moment de la demande,
// personne ne peut décider : l'appel est refusé aussitôt.

import { appendFileSync, readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { Type } from "typebox";
import { VERSION, type ExtensionAPI, type ExtensionContext, type ToolCallEvent, type ToolCallEventResult } from "@earendil-works/pi-coding-agent";
import { ApprovalManager } from "./src/approvals.ts";
import { DeltaCoalescer } from "./src/coalesce.ts";
import { DaemonLink, defaultDaemonCommand, defaultSocketPath, type LinkStatus } from "./src/connection.ts";
import { DEFAULT_MAX_OFFER, escapesDir, FileError, placeInInbox } from "./src/files.ts";
import { OfferManager, offeredText } from "./src/offers.ts";
import { PromptHandler } from "./src/prompts.ts";
import { followed } from "./src/modes.ts";
import { loadPolicy, needsApproval, SEND_TOOL, type ApprovalPolicy, type CallFacts, type ToolHints } from "./src/policy.ts";
import { Capabilities, Codes, PROTOCOL_VERSIONS, type ByeReason, type Cancel, type Event, type Hello, type Link, type Resolution } from "./src/protocol.ts";
import { EXTRA_KEY, Translator, historyEvents, toolArguments, type PiEntry, type PiMessage, type PiStreamEvent, type PiToolEvent } from "./src/translate.ts";

const AGENT_NAME = "pi";

/** Taille maximale d'un fichier offert, d'après TESKATL_SEND_MAX_SIZE. */
function maxOfferSize(): number {
	const raw = process.env.TESKATL_SEND_MAX_SIZE;
	if (!raw) return DEFAULT_MAX_OFFER;
	const n = Number(raw);
	if (Number.isInteger(n) && n > 0) return n;
	log(`TESKATL_SEND_MAX_SIZE=${raw} invalide : ${DEFAULT_MAX_OFFER} octets`);
	return DEFAULT_MAX_OFFER;
}
const STATUS_KEY = "teskatl";

// Session quittée, gardée d'une instance de l'extension à la suivante (même
// processus) pour lier les sessions entre elles.
const PREVIOUS = Symbol.for("teskatl.pi.previous-session");
type GlobalWithPrevious = typeof globalThis & { [PREVIOUS]?: { file?: string; id: string } };

function log(msg: string): void {
	const file = process.env.TESKATL_PI_LOG;
	if (!file) return;
	try {
		appendFileSync(file, `${new Date().toISOString()} ${msg}\n`);
	} catch {
		// Le journal est facultatif.
	}
}

/** Identifiant d'une session Pi d'après l'en-tête de son fichier. */
function sessionIdFromFile(file: string | undefined): string | undefined {
	if (!file) return undefined;
	const prev = (globalThis as GlobalWithPrevious)[PREVIOUS];
	if (prev && prev.file === file) return prev.id;
	try {
		const head = readFileSync(file, "utf8").split("\n", 1)[0];
		const parsed = JSON.parse(head) as { type?: string; id?: string };
		return parsed.type === "session" ? parsed.id : undefined;
	} catch {
		return undefined;
	}
}

const BYE_REASONS: Record<string, ByeReason> = {
	quit: "closed",
	new: "new",
	resume: "resume",
	fork: "fork",
	reload: "reload",
};

/** Motif d'un appel bloqué, lu par le modèle et affiché par Pi. */
function blockReason(res: Resolution): string {
	switch (res.outcome) {
		case "denied":
			return res.decided_by.kind === "client"
				? `Appel refusé depuis le client Teskatl ${res.decided_by.client ?? ""}`.trim()
				: "Appel refusé par l'utilisateur";
		case "expired":
			return "Appel refusé : la demande d'approbation a expiré sans réponse";
		default:
			return `Appel annulé${res.reason ? ` : ${res.reason}` : ""}`;
	}
}

/** Une instance par session Pi : connexion, traduction, instructions. */
class Runtime {
	readonly translator: Translator;
	readonly prompts: PromptHandler;
	readonly approvals: ApprovalManager;
	readonly offers: OfferManager;
	private readonly policy: ApprovalPolicy;
	/** Décision de la politique prise au début de chaque appel. */
	private readonly gatedCalls = new Map<string, boolean>();
	/** Envois hors du répertoire de travail approuvés, par appel. */
	private readonly outsideApproved = new Set<string>();
	private readonly link: DaemonLink;
	private readonly deltas: DeltaCoalescer;
	private readonly pi: ExtensionAPI;
	private ctx: ExtensionContext;
	private readonly startLink: Link | undefined;

	constructor(pi: ExtensionAPI, ctx: ExtensionContext, reason: string, previousSessionFile: string | undefined) {
		this.pi = pi;
		this.ctx = ctx;
		// Identifiants propres à cette instance : un rechargement rattache la
		// même session Teskatl, sans réutiliser les identifiants précédents.
		this.translator = new Translator(`${Date.now().toString(36)}.`);
		this.startLink = this.linkFor(reason, previousSessionFile);
		const socketPath = defaultSocketPath();
		this.link = new DaemonLink({
			socketPath,
			daemonCommand: process.env.TESKATL_NO_SPAWN === "1" ? null : defaultDaemonCommand(socketPath, process.env, log),
			daemonLog: join(dirname(socketPath), "daemon.log"),
			hello: () => this.hello(),
			onPrompt: (p) => this.prompts.handle(p),
			onApprovalReply: (r) => this.approvals.onReply(r),
			onCancel: (c) => this.cancel(c),
			onFileOfferResult: (r) => this.offers.onResult(r),
			onStatus: (s, detail) => {
				// Une coupure ne fait pas échouer les offres en attente : le
				// démon a pu les traiter. Elles sont renvoyées à la
				// reconnexion, et le démon en rejoue le résultat ; leur
				// délai de réponse borne l'attente.
				if (s === "closed") this.offers?.failAll("connexion au démon Teskatl fermée");
				if (s === "connected") this.offers?.resend();
				this.showStatus(s, detail);
			},
			log,
		});
		this.deltas = new DeltaCoalescer((ev) => this.link.event(ev));
		this.policy = loadPolicy(process.env, log);
		log(`politique d'approbation : ${this.policy.mode}${this.policy.timeoutMs ? `, échéance ${this.policy.timeoutMs} ms` : ""}`);
		this.approvals = new ApprovalManager({
			send: (msg) => {
				// Ce qui précède dans la conversation part d'abord.
				this.deltas.flush();
				this.link.sendNumbered((seq) => ({ ...msg, seq }));
			},
			sendAck: (ack) => this.link.send(ack),
			connected: () => this.link.connected,
			log,
		});
		this.offers = new OfferManager({
			send: (msg) => {
				this.deltas.flush();
				this.link.send(msg);
				return this.link.connected;
			},
			connected: () => this.link.connected,
			allowOutside: process.env.TESKATL_SEND_ANYWHERE === "1",
			maxSize: maxOfferSize(),
		});
		this.prompts = new PromptHandler({
			sendAck: (ack) => this.link.send(ack),
			agent: { sendUserMessage: (content, options) => this.pi.sendUserMessage(content, options) },
			translator: this.translator,
			log,
			files: {
				place: (f) => placeInInbox(this.ctx.cwd, f),
				imagesAllowed: () => this.imagesAllowed(),
				readBase64: async (abs) => (await readFile(abs)).toString("base64"),
				received: (f) => this.emit([{ kind: "file_received", file: f, key: `file-${f.id}` }]),
			},
		});
		// L'historique ouvre le flux : la conversation telle qu'elle est à
		// l'ouverture, avant tout événement relayé en direct (F12-05). Le
		// démon ignore les entrées qu'il connaît déjà, par leur clé (F12-06).
		this.sendHistory();
	}

	private sendHistory(): void {
		try {
			const branch = this.ctx.sessionManager.getBranch() as unknown as PiEntry[];
			const events = historyEvents(branch);
			if (events.length > 0) this.link.history(events);
			log(`historique : ${events.length} événements`);
		} catch (err) {
			log(`historique illisible : ${String(err)}`);
		}
	}

	private linkFor(reason: string, previousSessionFile: string | undefined): Link | undefined {
		switch (reason) {
			case "new": {
				const id = sessionIdFromFile(previousSessionFile);
				return id ? { relation: "follows", agent_session_id: id } : undefined;
			}
			case "fork": {
				const id = sessionIdFromFile(previousSessionFile);
				return id ? { relation: "forks", agent_session_id: id } : undefined;
			}
			case "resume":
				// La conversation reprise a déjà pu être suivie sous le même identifiant.
				return { relation: "resumes", agent_session_id: this.ctx.sessionManager.getSessionId() };
			default:
				return undefined;
		}
	}

	update(ctx: ExtensionContext): void {
		this.ctx = ctx;
	}

	start(): void {
		this.link.start();
	}

	emit(events: Event[]): void {
		for (const ev of events) this.deltas.push(ev);
	}

	/** Ce que les arguments d'un appel changent à la décision. */
	private facts(toolName: string, args: unknown): CallFacts {
		if (toolName !== SEND_TOOL || !this.offers.allowOutside) return {};
		const path = (args as { path?: unknown } | undefined)?.path;
		return { escapesCwd: typeof path === "string" && escapesDir(this.ctx.cwd, path) };
	}

	/**
	 * Dit si un envoi peut sortir du répertoire de travail : sous la
	 * politique never, ou si l'appel a été approuvé. Consommé à l'appel.
	 */
	outsideAllowed(toolCallId: string): boolean {
		const ok = this.policy.mode === "never" || this.outsideApproved.has(toolCallId);
		this.outsideApproved.delete(toolCallId);
		return ok;
	}

	/** Indications que l'outil donne sur lui-même (annotations). */
	private hints(toolName: string): ToolHints | undefined {
		try {
			return this.pi.getAllTools().find((t) => t.name === toolName)?.annotations;
		} catch {
			return undefined;
		}
	}

	/**
	 * Début d'un appel d'outil : la politique est consultée ici, car Pi
	 * annonce l'exécution avant d'appeler tool_call. L'appel soumis
	 * s'annonce en attente d'approbation.
	 */
	toolStart(e: PiToolEvent & { toolName: string }): void {
		const gated = needsApproval(this.policy, e.toolName, this.hints(e.toolName), this.facts(e.toolName, e.args));
		this.gatedCalls.set(e.toolCallId, gated);
		if (this.gatedCalls.size > 1000) this.gatedCalls.delete(this.gatedCalls.keys().next().value as string);
		this.emit(this.translator.toolStart(e, gated));
	}

	/** Gestionnaire tool_call : demande une décision si la politique l'exige. */
	async gate(event: ToolCallEvent, ctx: ExtensionContext): Promise<ToolCallEventResult | undefined> {
		let gated = this.gatedCalls.get(event.toolCallId);
		this.gatedCalls.delete(event.toolCallId);
		const facts = this.facts(event.toolName, event.input);
		// Un envoi hors du répertoire de travail est toujours soumis (sauf
		// politique never), même si le début de l'appel ne l'a pas vu.
		if (gated === undefined || facts.escapesCwd) gated = needsApproval(this.policy, event.toolName, this.hints(event.toolName), facts);
		if (!gated) return undefined;
		const local = ctx.mode === "tui" && ctx.hasUI;
		const res = await this.approvals.request(
			{
				toolCall: { id: event.toolCallId, name: event.toolName, ...toolArguments(event.input) },
				turnId: this.translator.currentTurn,
			},
			{
				confirm: local ? (title, message, signal) => ctx.ui.confirm(title, message, { signal }) : undefined,
				timeoutMs: this.policy.timeoutMs,
				signal: ctx.signal,
			},
		);
		if (res.outcome === "accepted") {
			if (facts.escapesCwd) {
				this.outsideApproved.add(event.toolCallId);
				if (this.outsideApproved.size > 1000) this.outsideApproved.delete(this.outsideApproved.values().next().value as string);
			}
			this.emit(this.translator.toolApproved(event.toolCallId));
			return undefined;
		}
		const reason = blockReason(res);
		this.emit(this.translator.toolRefused(event.toolCallId, reason));
		return { block: true, reason, terminate: true };
	}

	/** Interrompt le tour visé s'il est en cours (F09-07, F09-11). */
	private cancel(c: Cancel): void {
		if (!c || typeof c.command_id !== "string" || c.command_id === "") return;
		const reject = (code: string, message: string) =>
			this.link.send({ type: "command_ack", command_id: c.command_id, status: "rejected", code, message });
		const turn = this.translator.currentTurn;
		if (!turn || turn !== c.turn_id) {
			reject(Codes.turnEnded, turn ? `le tour ${c.turn_id} est terminé, le tour en cours est ${turn}` : `le tour ${c.turn_id} est terminé`);
			return;
		}
		try {
			this.ctx.abort();
		} catch (err) {
			reject(Codes.agentRejected, `interruption impossible : ${err instanceof Error ? err.message : String(err)}`);
			return;
		}
		log(`tour ${turn} interrompu à la demande d'un client`);
		this.link.send({ type: "command_ack", command_id: c.command_id, status: "accepted" });
	}

	/** Le modèle courant lit-il les images ? */
	private imagesAllowed(): boolean {
		try {
			return this.ctx.model?.input?.includes("image") ?? false;
		} catch {
			return false;
		}
	}

	private model(): string | undefined {
		const m = this.ctx.model;
		return m ? `${m.provider}/${m.id}` : undefined;
	}

	private hello(): Hello {
		const caps: string[] = [
			Capabilities.streaming,
			Capabilities.steer,
			Capabilities.followUp,
			Capabilities.images,
			Capabilities.toolDetails,
			Capabilities.sessionLinks,
			Capabilities.history,
			Capabilities.cancel,
			Capabilities.fileUpload,
			Capabilities.fileOffer,
		];
		if (this.policy.mode !== "never") caps.push(Capabilities.approvals);
		if (this.ctx.mode === "tui") caps.push(Capabilities.localUI);
		const sm = this.ctx.sessionManager;
		const hello: Hello = {
			type: "hello",
			versions: PROTOCOL_VERSIONS,
			agent: { name: AGENT_NAME, version: VERSION },
			capabilities: caps,
			cwd: this.ctx.cwd,
			agent_session_id: sm.getSessionId(),
			model: this.model(),
			title: this.pi.getSessionName() || undefined,
			link: this.startLink,
			extra: { [EXTRA_KEY]: { session_file: sm.getSessionFile() ?? null, mode: this.ctx.mode } },
		};
		if (this.translator.busy || !this.ctx.isIdle()) {
			hello.state = "running";
			hello.turn_id = this.translator.currentTurn;
		}
		return hello;
	}

	private showStatus(status: LinkStatus, detail?: string): void {
		log(`connexion : ${status}${detail ? ` (${detail})` : ""}`);
		if (!this.ctx.hasUI || this.ctx.mode !== "tui") return;
		try {
			let text: string | undefined;
			switch (status) {
				case "connected":
					text = "teskatl ✓";
					break;
				case "disconnected":
					text = "teskatl : démon injoignable";
					break;
				case "refused":
					text = `teskatl : refusé${detail ? ` (${detail})` : ""}`;
					break;
				case "closed":
					text = undefined;
					break;
				default:
					return;
			}
			this.ctx.ui.setStatus(STATUS_KEY, text);
		} catch {
			// Un contexte périmé après remplacement de session : sans importance.
		}
	}

	async shutdown(reason: string): Promise<void> {
		this.approvals.cancelAll("session fermée");
		this.offers.failAll("session fermée");
		this.deltas.flush();
		this.prompts.dispose();
		const sm = this.ctx.sessionManager;
		try {
			(globalThis as GlobalWithPrevious)[PREVIOUS] = { file: sm.getSessionFile(), id: sm.getSessionId() };
		} catch {
			// idem
		}
		await this.link.close({ type: "bye", reason: BYE_REASONS[reason] ?? "closed" }, 500);
	}
}

export default function teskatl(pi: ExtensionAPI): void {
	if (process.env.TESKATL_DISABLE === "1") return;
	let runtime: Runtime | undefined;

	// Exécute un gestionnaire : une erreur de l'extension ne remonte jamais
	// dans Pi, et rien n'est renvoyé qui modifierait son comportement.
	function run(name: string, ctx: ExtensionContext, fn: (rt: Runtime) => void): undefined {
		try {
			if (runtime) {
				runtime.update(ctx);
				fn(runtime);
			}
		} catch (err) {
			log(`${name} : ${err instanceof Error ? (err.stack ?? err.message) : String(err)}`);
		}
		return undefined;
	}

	// Outil d'envoi d'un fichier aux clients (téléphone) de la session.
	pi.registerTool({
		name: SEND_TOOL,
		label: "Envoyer au téléphone",
		description:
			"Envoie un fichier du répertoire de travail à la personne, sur son téléphone ou tout client Teskatl de la session. " +
			"Le fichier doit être un fichier ordinaire du répertoire de travail.",
		promptSnippet: "Envoyer un fichier du répertoire de travail au téléphone de la personne",
		promptGuidelines: [
			`Utilise ${SEND_TOOL} quand la personne demande de lui envoyer, transmettre ou partager un fichier (rapport, image, archive).`,
		],
		parameters: Type.Object({
			path: Type.String({ description: "Chemin du fichier, relatif au répertoire de travail" }),
			note: Type.Optional(Type.String({ description: "Courte légende montrée avec le fichier" })),
		}),
		// Pas d'annotation readOnlyHint : l'outil fait sortir un fichier de
		// la machine. Il est sûr par défaut par la liste de la politique
		// (src/policy.ts, qui en donne les raisons), et un chemin hors du
		// répertoire de travail demande une décision.
		annotations: { openWorldHint: true },
		async execute(toolCallId, params, signal, _onUpdate, ctx) {
			const rt = runtime;
			if (!rt) throw new Error("Teskatl inactif dans cette session : fichier non envoyé");
			try {
				const offered = await rt.offers.offer(ctx.cwd, params.path, params.note, signal, rt.outsideAllowed(toolCallId));
				return { content: [{ type: "text", text: offeredText(offered) }], details: { file: offered.file } };
			} catch (err) {
				const reason = err instanceof FileError ? `${err.message} (${err.code})` : err instanceof Error ? err.message : String(err);
				log(`${SEND_TOOL} ${params.path} : ${reason}`);
				throw new Error(`Fichier non envoyé : ${reason}`);
			}
		},
	});

	pi.on("session_start", (event, ctx) => {
		if (!followed(ctx.mode)) {
			runtime = undefined;
			return;
		}
		try {
			runtime = new Runtime(pi, ctx, event.reason, event.previousSessionFile);
			runtime.start();
		} catch (err) {
			log(`session_start : ${String(err)}`);
			runtime = undefined;
		}
	});

	pi.on("session_shutdown", async (event) => {
		const rt = runtime;
		runtime = undefined;
		if (!rt) return;
		try {
			await rt.shutdown(event.reason);
		} catch (err) {
			log(`session_shutdown : ${String(err)}`);
		}
	});

	pi.on("agent_start", (_e, ctx) => run("agent_start", ctx, (rt) => rt.emit(rt.translator.agentStart())));
	pi.on("agent_settled", (e, ctx) => run("agent_settled", ctx, (rt) => rt.emit(rt.translator.agentSettled(e.aborted))));
	pi.on("message_start", (e, ctx) =>
		run("message_start", ctx, (rt) => rt.emit(rt.translator.messageStart(e.message as PiMessage))),
	);
	pi.on("message_update", (e, ctx) =>
		run("message_update", ctx, (rt) =>
			rt.emit(rt.translator.messageUpdate(e.message as PiMessage, e.assistantMessageEvent as PiStreamEvent)),
		),
	);
	pi.on("message_end", (e, ctx) =>
		run("message_end", ctx, (rt) => rt.emit(rt.translator.messageEnd(e.message as PiMessage))),
	);
	pi.on("tool_execution_start", (e, ctx) => run("tool_execution_start", ctx, (rt) => rt.toolStart(e)));
	// Seul gestionnaire qui peut changer le cours de Pi : il bloque un appel
	// refusé. Une erreur après la décision de demander bloque l'appel (sûr
	// par défaut) ; Pi bloque de même un gestionnaire qui lève.
	pi.on("tool_call", async (event, ctx) => {
		const rt = runtime;
		if (!rt) return undefined;
		try {
			rt.update(ctx);
			return await rt.gate(event, ctx);
		} catch (err) {
			log(`tool_call : ${err instanceof Error ? (err.stack ?? err.message) : String(err)}`);
			return { block: true, reason: "Teskatl : demande d'approbation impossible", terminate: true };
		}
	});
	pi.on("tool_execution_update", (e, ctx) =>
		run("tool_execution_update", ctx, (rt) => rt.emit(rt.translator.toolUpdate(e))),
	);
	pi.on("tool_execution_end", (e, ctx) => run("tool_execution_end", ctx, (rt) => rt.emit(rt.translator.toolEnd(e))));
	pi.on("input", (e, ctx) => run("input", ctx, (rt) => rt.prompts.onInput(e.text, e.source)));
	pi.on("model_select", (e, ctx) =>
		run("model_select", ctx, (rt) => rt.emit([{ kind: "session_updated", model: `${e.model.provider}/${e.model.id}` }])),
	);
	pi.on("session_info_changed", (e, ctx) =>
		run("session_info_changed", ctx, (rt) => {
			if (e.name) rt.emit([{ kind: "session_updated", title: e.name }]);
		}),
	);
}
