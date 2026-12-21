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
//   TESKATL_DISABLE  désactiver l'extension (1)
//   TESKATL_PI_LOG   fichier de journal de l'extension

import { appendFileSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { VERSION, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { DeltaCoalescer } from "./src/coalesce.ts";
import { DaemonLink, defaultDaemonCommand, defaultSocketPath, type LinkStatus } from "./src/connection.ts";
import { PromptHandler } from "./src/prompts.ts";
import { Capabilities, PROTOCOL_VERSIONS, type ByeReason, type Event, type Hello, type Link } from "./src/protocol.ts";
import { EXTRA_KEY, Translator, historyEvents, type PiEntry, type PiMessage, type PiStreamEvent } from "./src/translate.ts";

const AGENT_NAME = "pi";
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

/** Une instance par session Pi : connexion, traduction, instructions. */
class Runtime {
	readonly translator: Translator;
	readonly prompts: PromptHandler;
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
			daemonCommand: process.env.TESKATL_NO_SPAWN === "1" ? null : defaultDaemonCommand(socketPath),
			daemonLog: join(dirname(socketPath), "daemon.log"),
			hello: () => this.hello(),
			onPrompt: (p) => this.prompts.handle(p),
			onStatus: (s, detail) => this.showStatus(s, detail),
			log,
		});
		this.deltas = new DeltaCoalescer((ev) => this.link.event(ev));
		this.prompts = new PromptHandler({
			sendAck: (ack) => this.link.send(ack),
			agent: { sendUserMessage: (content, options) => this.pi.sendUserMessage(content, options) },
			translator: this.translator,
			log,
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
		];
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
		if (this.translator.busy || !this.ctx.isIdle()) hello.state = "running";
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

	pi.on("session_start", (event, ctx) => {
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
	pi.on("tool_execution_start", (e, ctx) => run("tool_execution_start", ctx, (rt) => rt.emit(rt.translator.toolStart(e))));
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
