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
//                    d'un démon détaché (avec l'unité deploy/systemd/teskatl.service).
//                    Sans ce réglage, l'extension ne démarre rien si ce service est
//                    activé : il appartient à systemd (src/service.ts)
//   TESKATL_DISABLE  désactiver l'extension (1)
//   TESKATL_HEADLESS suivre aussi les Pi lancés sans terminal, en mode rpc, json ou print (1)
//   TESKATL_PI_LOG   fichier de journal de l'extension
//   TESKATL_SEND_MAX_SIZE      taille maximale d'un fichier envoyé par send_to_phone, en octets (défaut : 64 Mio)
//   TESKATL_SEND_CWD_ONLY      limiter send_to_phone aux fichiers du répertoire de travail (1)
//
// Fichiers. Un fichier joint par un client est déposé, vérifié, dans
// .teskatl/inbox/ du répertoire de travail (.teskatl reçoit un .gitignore
// qui l'exclut du dépôt) ; l'instruction le cite par son chemin relatif.
// Une image est en outre passée en ligne si le modèle lit les images.
// L'outil send_to_phone offre aux clients tout fichier que l'utilisateur peut
// lire : l'extension le contrôle (chemin résolu, fichier ordinaire, taille),
// le démon le copie, le vérifie et l'annonce. Le chemin réel est dans les
// arguments de l'appel, où une extension de contrôle peut en juger.
//
// Aucun contrôle des appels d'outils. L'extension observe : elle n'écoute
// pas tool_call, ne bloque ni ne retarde aucun appel et n'ouvre aucun
// dialogue. Ce contrôle revient à une extension spécialisée ; un appel
// qu'elle bloque finit en échec avec sa raison (tool_execution_end), et un
// dialogue qu'elle ouvre est signalé aux clients (ui_prompt_start et
// ui_prompt_end, src/localprompt.ts), qui ne peuvent pas y répondre.
//
// Autres extensions. Les questions de rpiv-ask-user-question sont relayées,
// et un client peut y répondre (src/questions.ts) ; la liste de rpiv-todo
// est publiée à chaque changement (src/tasks.ts) ; un message qu'une
// extension affiche dans la conversation y paraît aussi chez les clients
// (src/notes.ts).

import { randomUUID } from "node:crypto";
import { appendFileSync, readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { dirname, join } from "node:path";
import { getSupportedThinkingLevels } from "@earendil-works/pi-ai";
import { Type } from "typebox";
import { createLocalBashOperations, VERSION, type ExtensionAPI, type ExtensionContext } from "@earendil-works/pi-coding-agent";
import { RELOAD_COMMAND } from "./src/commands.ts";
import { DeltaCoalescer } from "./src/coalesce.ts";
import { DaemonLink, defaultDaemonCommand, defaultSocketPath, type LinkStatus } from "./src/connection.ts";
import { DEFAULT_MAX_OFFER, FileError, placeInInbox } from "./src/files.ts";
import { localPrompt, PromptSpan } from "./src/localprompt.ts";
import { obsoleteWarning } from "./src/obsolete.ts";
import { listModels, modelId, readsImages, reasoningOf, type PiModel } from "./src/models.ts";
import { noteEvents, NoteTracker, type ExtensionNote } from "./src/notes.ts";
import { Shells } from "./src/shell.ts";
import { OfferManager, offeredText } from "./src/offers.ts";
import { PromptHandler } from "./src/prompts.ts";
import { followed } from "./src/modes.ts";
import { ASK_TOOL, Channels, QuestionManager } from "./src/questions.ts";
import { checksService, serviceHold } from "./src/service.ts";
import { Serial } from "./src/serial.ts";
import { parseTasks, tasksOf, TODO_TOOL } from "./src/tasks.ts";
import { Capabilities, Codes, PROTOCOL_VERSIONS, type ByeReason, type Cancel, type Content, type Event, type Hello, type Link, type ListModels, type ModelInfo, type Origin, type Reasoning, type SetModel, type SetReasoning, type SetTitle, type TaskList } from "./src/protocol.ts";
import { EXTRA_KEY, Translator, historyEvents, toContent, type PiEntry, type PiMessage, type PiStreamEvent, type PiToolEvent } from "./src/translate.ts";

const AGENT_NAME = "pi";

/**
 * Version de cette extension, lue à son chargement : une mise à jour remplace
 * le fichier pendant que la session garde l'ancien code.
 */
const ADAPTER_VERSION = ((): string | undefined => {
	try {
		return JSON.parse(readFileSync(new URL("./package.json", import.meta.url), "utf8")).version;
	} catch {
		return undefined;
	}
})();

/** Outil de l'extension qui offre un fichier aux clients de la session. */
const SEND_TOOL = "send_to_phone";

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

/** Attente du début d'un rechargement, en ms. */
const RELOAD_TIMEOUT = 10_000;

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

interface Settings {
	model?: string;
	reasoning?: Reasoning;
	capabilities: string[];
	title?: string;
}

/** Niveau de Pi du nom demandé, si le modèle l'accepte. */
function getSupportedLevel(model: ExtensionContext["model"], level: string) {
	return model ? getSupportedThinkingLevels(model).find((l) => l === level) : undefined;
}

/** Une instance par session Pi : connexion, traduction, instructions. */
class Runtime {
	readonly translator: Translator;
	readonly prompts: PromptHandler;
	readonly shells: Shells;
	readonly offers: OfferManager;
	readonly questions: QuestionManager;
	private readonly unsubscribe: (() => void)[] = [];
	private tasks: TaskList | undefined;
	private noteN = 0;
	/** Pourquoi le démon n'est pas démarré par l'extension. */
	private held: string | undefined;
	/** Modèle, raisonnement et capacités déjà publiés. */
	private published: Settings;
	/** Origine du changement en cours, demandé par un appareil. */
	private changing: Origin | undefined;
	private readonly changes = new Serial((err) => log(`changement de réglage : ${String(err)}`));
	private readonly notes = new NoteTracker();
	/** Dialogue ouvert dans le terminal. */
	private readonly prompted = new PromptSpan();
	/** Rechargement demandé par un client, pas encore commencé. */
	private reloading: { commandId: string; content: Content[]; timer: ReturnType<typeof setTimeout> } | undefined;
	private readonly link: DaemonLink;
	private readonly deltas: DeltaCoalescer;
	private readonly pi: ExtensionAPI;
	private readonly instance: string;
	private ctx: ExtensionContext;
	private readonly startLink: Link | undefined;

	constructor(pi: ExtensionAPI, ctx: ExtensionContext, reason: string, previousSessionFile: string | undefined) {
		this.pi = pi;
		this.ctx = ctx;
		// Identifiants propres à cette instance : un rechargement rattache la
		// même session Teskatl, sans réutiliser les identifiants précédents.
		this.instance = `${Date.now().toString(36)}.`;
		this.translator = new Translator(this.instance);
		this.startLink = this.linkFor(reason, previousSessionFile);
		const socketPath = defaultSocketPath();
		this.link = new DaemonLink({
			socketPath,
			daemonCommand: process.env.TESKATL_NO_SPAWN === "1" ? null : defaultDaemonCommand(socketPath, process.env, log),
			hold: checksService(socketPath) ? () => serviceHold() : undefined,
			daemonLog: join(dirname(socketPath), "daemon.log"),
			hello: () => this.hello(),
			onPrompt: (p) => this.prompts.handle(p),
			onCancel: (c) => this.cancel(c),
			onQuestionReply: (r) => this.questions.onReply(r),
			onListModels: (m) => this.listModels(m),
			onSetModel: (m) => this.setModel(m),
			onSetReasoning: (m) => this.setReasoning(m),
			onSetTitle: (m) => this.setTitle(m),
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
		this.offers = new OfferManager({
			send: (msg) => {
				this.deltas.flush();
				this.link.send(msg);
				return this.link.connected;
			},
			connected: () => this.link.connected,
			cwdOnly: process.env.TESKATL_SEND_CWD_ONLY === "1",
			maxSize: maxOfferSize(),
		});
		this.questions = new QuestionManager({
			emit: (channel, data) => this.pi.events.emit(channel, data),
			publish: (ev) => this.emit([ev]),
			sendAck: (ack) => this.link.send(ack),
			currentTurn: () => this.translator.currentTurn,
			newId: randomUUID,
			log,
		});
		this.listen(Channels.prompt, (data) => {
			// Sans terminal, l'extension pose ses questions par les
			// dialogues de l'hôte et refuse une réponse extérieure.
			if (this.ctx.mode !== "tui") return;
			// L'outil a pu venir après la connexion : la capacité part avant
			// la question, sinon le démon refuserait les réponses.
			this.publishSettings();
			this.questions.onPrompt(data);
		});
		this.listen(Channels.blocked, (data) => this.questions.onBlocked(data));
		this.listen(Channels.answerResult, (data) => this.questions.onAnswerResult(data));
		this.shells = new Shells({
			cwd: () => this.ctx.cwd,
			operations: () => createLocalBashOperations(),
			translator: this.translator,
			emit: (events) => this.emit(events),
			sendAck: (ack) => this.link.send(ack),
			// Sans option : pendant un tour, l'agent la lit à l'étape suivante ;
			// sinon, à la prochaine instruction.
			tell: (message) => this.pi.sendMessage(message),
			notify: (text) => this.notify(text),
			log,
		});
		this.prompts = new PromptHandler({
			sendAck: (ack) => this.link.send(ack),
			agent: { sendUserMessage: (content, options) => this.pi.sendUserMessage(content, options) },
			translator: this.translator,
			log,
			commands: {
				list: () => this.pi.getCommands(),
				shell: (p, command) => void this.shells.run(p, command),
				show: (id, content) => this.emit(this.translator.command(id, content)),
				reload: (id, content) => this.reload(id, content),
			},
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
		this.tasks = this.branchTasks();
		this.published = this.settings();
	}

	/** Écoute un canal du bus des extensions jusqu'à la fin de la session. */
	private listen(channel: string, handler: (data: unknown) => void): void {
		this.unsubscribe.push(
			this.pi.events.on(channel, (data) => {
				try {
					handler(data);
				} catch (err) {
					log(`${channel} : ${String(err)}`);
				}
			}),
		);
	}

	private branchTasks(): TaskList | undefined {
		try {
			return tasksOf(this.ctx.sessionManager.getBranch());
		} catch (err) {
			log(`tâches illisibles : ${String(err)}`);
			return undefined;
		}
	}

	/** Retient une liste de tâches et la publie si elle a changé. */
	private setTasks(tasks: TaskList | undefined): void {
		if (!tasks || JSON.stringify(tasks) === JSON.stringify(this.tasks)) return;
		this.tasks = tasks;
		this.emit([{ kind: "tasks_updated", turn_id: this.translator.currentTurn, tasks }]);
	}

	/**
	 * Relit les tâches de la conversation : après un changement de branche,
	 * ou un appel fait par un autre outil. La liste d'une branche qui n'en a
	 * pas est vide.
	 */
	refreshTasks(): void {
		if (this.tasks || this.hasTool(TODO_TOOL)) this.setTasks(this.branchTasks() ?? (this.tasks ? { items: [] } : undefined));
	}

	private hasTool(name: string): boolean {
		try {
			return this.pi.getAllTools().some((t) => t.name === name);
		} catch {
			return false;
		}
	}

	/** Fin d'un appel : son résultat peut clore des questions ou changer les tâches. */
	toolDetails(toolName: string, toolCallId: string, result: unknown): void {
		const details = (result as { details?: unknown } | undefined)?.details;
		this.questions.onToolEnd(toolCallId, details);
		if (toolName === TODO_TOOL) this.setTasks(parseTasks(details));
	}

	/** Transmet les messages d'extension que Pi n'a pas annoncés. */
	missedNotes(): void {
		for (const e of this.notes.missed(this.ctx.sessionManager.getBranch())) this.emitNote(e);
	}

	/** Message mis dans la conversation par une extension. */
	note(message: ExtensionNote): void {
		if (message.display === true) this.notes.sent(message);
		this.emitNote(message);
	}

	private emitNote(message: ExtensionNote): void {
		this.emit(noteEvents(message, `${this.instance}x${++this.noteN}`, toContent(message.content as PiMessage["content"]), this.translator.currentTurn));
	}

	private sendHistory(): void {
		try {
			const branch = this.ctx.sessionManager.getBranch() as unknown as PiEntry[];
			const events = historyEvents(branch);
			// Ceux de l'historique sont transmis avec lui.
			this.notes.missed(branch);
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

	/** Un dialogue du terminal s'ouvre. */
	promptStart(kind: string, title?: string): void {
		// L'écran qui montre des questions est déjà signalé par elles.
		const shown = kind === "custom" && this.questions.pending.length > 0;
		if (this.prompted.start(shown ? undefined : localPrompt(kind, title))) {
			this.emit([{ kind: "local_prompt_opened", turn_id: this.translator.currentTurn, local_prompt: this.prompted.current }]);
		}
	}

	promptEnd(): void {
		if (this.prompted.end()) this.emit([{ kind: "local_prompt_closed", turn_id: this.translator.currentTurn }]);
	}

	/**
	 * Recharge Pi à la demande d'un client. L'accusé part quand Pi commence,
	 * en fermant cette instance (shutdown) : la suivante n'en sait rien.
	 */
	private reload(commandId: string, content: Content[]): void {
		if (this.reloading || this.translator.busy || !this.ctx.isIdle()) {
			this.link.send({ type: "command_ack", command_id: commandId, status: "rejected", code: Codes.agentBusy, message: "Pi ne se recharge pas pendant un tour ou un compactage" });
			return;
		}
		const timer = setTimeout(() => this.reloadFailed(Codes.notConfirmed, "Pi n'a pas commencé à se recharger"), RELOAD_TIMEOUT);
		timer.unref?.();
		this.reloading = { commandId, content, timer };
		try {
			this.pi.sendUserMessage(`/${RELOAD_COMMAND}`, { expandPromptTemplates: true });
		} catch (err) {
			this.reloadFailed(Codes.agentRejected, `rechargement impossible : ${String(err)}`);
		}
	}

	/** Pi ne s'est pas rechargé. */
	reloadFailed(code: string, message: string): void {
		const r = this.reloading;
		if (!r) return;
		this.reloading = undefined;
		clearTimeout(r.timer);
		this.link.send({ type: "command_ack", command_id: r.commandId, status: "rejected", code, message });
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
		this.shells.stop();
		try {
			if (this.translator.busy) this.ctx.abort();
		} catch (err) {
			reject(Codes.agentRejected, `interruption impossible : ${err instanceof Error ? err.message : String(err)}`);
			return;
		}
		this.questions.dismiss();
		log(`tour ${turn} interrompu à la demande d'un client`);
		this.link.send({ type: "command_ack", command_id: c.command_id, status: "accepted" });
	}

	/** Le modèle courant lit-il les images ? */
	private imagesAllowed(): boolean {
		return readsImages(this.piModel());
	}

	private piModel(): PiModel | undefined {
		try {
			return this.ctx.model;
		} catch {
			return undefined;
		}
	}

	/** Modèle, raisonnement, capacités et titre à cet instant. */
	private settings(): Settings {
		const m = this.piModel();
		const real = this.ctx.model;
		return {
			model: m ? modelId(m) : undefined,
			reasoning: real ? reasoningOf(m, this.pi.getThinkingLevel(), getSupportedThinkingLevels(real)) : undefined,
			capabilities: this.capabilities(),
			title: this.pi.getSessionName() || undefined,
		};
	}

	/**
	 * Publie ce qui a changé du modèle, du raisonnement, des capacités et du
	 * titre. Un changement en cours à la demande d'un appareil prend son origine.
	 */
	publishSettings(): void {
		const was = this.published;
		const now = this.settings();
		// Un titre ne s'efface pas : les clients gardent le dernier.
		now.title ??= was.title;
		this.published = now;
		const ev: Event = { kind: "session_updated" };
		if (now.model && now.model !== was.model) ev.model = now.model;
		if (JSON.stringify(now.reasoning) !== JSON.stringify(was.reasoning)) ev.reasoning = now.reasoning ?? { level: "", levels: [] };
		if (now.capabilities.join() !== was.capabilities.join()) ev.capabilities = now.capabilities;
		if (now.title && now.title !== was.title) ev.title = now.title;
		if (Object.keys(ev).length === 1) return;
		ev.origin = this.changing ?? { kind: "local_ui" };
		this.emit([ev]);
	}

	private listModels(m: ListModels): void {
		let models: ModelInfo[] = [];
		try {
			models = listModels(this.ctx.modelRegistry.getAvailable(), this.ctx.scopedModels.map((s) => s.model), this.ctx.model, getSupportedThinkingLevels);
		} catch (err) {
			log(`modèles illisibles : ${String(err)}`);
		}
		this.link.send({ type: "models", id: m.id, models, total: models.length });
	}

	private setModel(m: SetModel): void {
		this.change(m.command_id, m.origin, async () => {
			const same = (x: PiModel) => modelId(x) === m.model;
			const registry = this.ctx.modelRegistry;
			const model = registry.getAvailable().find(same);
			if (!model) {
				if (registry.getAll().some(same)) return [Codes.modelUnavailable, "ce modèle n'a pas d'authentification configurée dans Pi"];
				return [Codes.unknownModel, "Pi ne connaît pas ce modèle"];
			}
			const current = this.piModel();
			if (current && same(current)) return undefined;
			// Pour la session seule : Pi n'écrit pas son modèle par défaut.
			if (!(await this.pi.setModel(model))) return [Codes.modelUnavailable, "ce modèle n'a pas d'authentification configurée dans Pi"];
			this.notify(`Teskatl : modèle ${m.model}, depuis l'appareil ${m.origin?.client ?? "?"}`);
			return undefined;
		});
	}

	private setReasoning(m: SetReasoning): void {
		this.change(m.command_id, m.origin, async () => {
			const level = getSupportedLevel(this.ctx.model, m.level);
			if (!level || !this.settings().reasoning) return [Codes.unknownLevel, "le modèle courant n'accepte pas ce niveau de raisonnement"];
			this.pi.setThinkingLevel(level);
			this.notify(`Teskatl : raisonnement ${level}, depuis l'appareil ${m.origin?.client ?? "?"}`);
			return undefined;
		});
	}

	private setTitle(m: SetTitle): void {
		this.change(m.command_id, m.origin, async () => {
			this.pi.setSessionName(m.title);
			this.notify(`Teskatl : session renommée « ${m.title} », depuis l'appareil ${m.origin?.client ?? "?"}`);
			return undefined;
		});
	}

	/**
	 * Applique un changement demandé par un appareil, l'un après l'autre :
	 * il est publié avec son origine, puis accusé. L'erreur de Pi reste au
	 * journal local : elle peut citer un fournisseur.
	 */
	private change(commandId: string, origin: Origin | undefined, apply: () => Promise<[code: string, message: string] | undefined>): void {
		if (typeof commandId !== "string" || commandId === "") return;
		void this.changes.run(async () => {
			let refused: [string, string] | undefined;
			this.changing = { kind: "client", client: origin?.client, command_id: commandId };
			try {
				refused = await apply();
				this.publishSettings();
			} catch (err) {
				log(`réglage : ${String(err)}`);
				refused = [Codes.agentRejected, "Pi a refusé le changement"];
			} finally {
				this.changing = undefined;
			}
			if (refused) this.link.send({ type: "command_ack", command_id: commandId, status: "rejected", code: refused[0], message: refused[1] });
			else this.link.send({ type: "command_ack", command_id: commandId, status: "accepted" });
		});
	}

	private notify(text: string): void {
		try {
			if (this.ctx.hasUI) this.ctx.ui.notify(text, "info");
		} catch {
			// Un contexte périmé après remplacement de session : sans importance.
		}
	}

	private capabilities(): string[] {
		const caps: string[] = [
			Capabilities.streaming,
			Capabilities.steer,
			Capabilities.followUp,
			Capabilities.toolDetails,
			Capabilities.sessionLinks,
			Capabilities.history,
			Capabilities.cancel,
			Capabilities.fileUpload,
			Capabilities.fileOffer,
			Capabilities.models,
			Capabilities.reasoning,
			Capabilities.title,
			Capabilities.shell,
		];
		if (this.imagesAllowed()) caps.push(Capabilities.images);
		if (this.ctx.mode === "tui" && this.hasTool(ASK_TOOL)) caps.push(Capabilities.questions);
		if (this.ctx.mode === "tui") caps.push(Capabilities.localUI);
		return caps;
	}

	private hello(): Hello {
		const { model, reasoning, capabilities, title } = this.settings();
		const sm = this.ctx.sessionManager;
		const hello: Hello = {
			type: "hello",
			versions: PROTOCOL_VERSIONS,
			agent: { name: AGENT_NAME, version: VERSION },
			adapter_version: ADAPTER_VERSION,
			capabilities,
			cwd: this.ctx.cwd,
			agent_session_id: sm.getSessionId(),
			model,
			reasoning,
			title,
			link: this.startLink,
			local_prompt: this.prompted.current,
			questions: this.questions.pending,
			tasks: this.tasks,
			extra: { [EXTRA_KEY]: { session_file: sm.getSessionFile() ?? null, mode: this.ctx.mode } },
		};
		if (this.translator.currentTurn || !this.ctx.isIdle()) {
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
					this.held = undefined;
					text = "teskatl ✓";
					break;
				case "held":
					this.held = detail;
					text = `teskatl : ${detail}`;
					break;
				case "disconnected":
					text = `teskatl : ${this.held ?? "démon injoignable"}`;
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
		const r = this.reloading;
		if (r && reason === "reload") {
			this.reloading = undefined;
			clearTimeout(r.timer);
			this.emit(this.translator.command(r.commandId, r.content));
			this.deltas.flush();
			this.link.send({ type: "command_ack", command_id: r.commandId, status: "accepted" });
		}
		this.reloadFailed(Codes.agentRejected, "session fermée");
		this.offers.failAll("session fermée");
		for (const off of this.unsubscribe) off();
		this.questions.shutdown();
		this.deltas.flush();
		this.prompts.dispose();
		this.shells.dispose();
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

	// Outil d'envoi d'un fichier aux clients (téléphone) de la session. Il
	// n'est proposé au modèle que dans une session suivie : ailleurs, il ne
	// pourrait qu'échouer.
	let sendTool = false;
	function registerSendTool(): void {
		if (sendTool) return;
		sendTool = true;
		pi.registerTool({
			name: SEND_TOOL,
			label: "Envoyer au téléphone",
			description:
				"Envoie un fichier à la personne, sur son téléphone ou tout client Teskatl de la session. " +
				"Tout fichier ordinaire lisible convient, par son chemin réel.",
			promptSnippet: "Envoyer un fichier au téléphone de la personne",
			promptGuidelines: [
				`Utilise ${SEND_TOOL} quand la personne demande de lui envoyer, transmettre ou partager un fichier (rapport, image, archive).`,
			],
			parameters: Type.Object({
				path: Type.String({ description: "Chemin du fichier, absolu ou relatif au répertoire de travail" }),
				note: Type.Optional(Type.String({ description: "Courte légende montrée avec le fichier" })),
			}),
			// Pas d'annotation readOnlyHint : l'outil fait sortir un fichier de
			// la machine, et une extension de contrôle peut vouloir le savoir.
			annotations: { openWorldHint: true },
			async execute(_toolCallId, params, signal, _onUpdate, ctx) {
				const rt = runtime;
				if (!rt) throw new Error("Teskatl inactif dans cette session : fichier non envoyé");
				try {
					const offered = await rt.offers.offer(ctx.cwd, params.path, params.note, signal);
					return { content: [{ type: "text", text: offeredText(offered) }], details: { file: offered.file } };
				} catch (err) {
					const reason = err instanceof FileError ? `${err.message} (${err.code})` : err instanceof Error ? err.message : String(err);
					log(`${SEND_TOOL} ${params.path} : ${reason}`);
					throw new Error(`Fichier non envoyé : ${reason}`);
				}
			},
		});
	}

	pi.registerCommand(RELOAD_COMMAND, {
		description: "Recharger Pi, comme /reload (utilisée par Teskatl depuis un téléphone)",
		handler: async (_args, ctx) => {
			// Pi rechargé, cette instance de l'extension n'a plus de session.
			const before = runtime;
			try {
				await ctx.reload();
			} catch (err) {
				log(`rechargement : ${String(err)}`);
			}
			if (before && runtime === before) before.reloadFailed(Codes.agentRejected, "Pi ne s'est pas rechargé");
		},
	});

	pi.on("session_start", (event, ctx) => {
		const warning = obsoleteWarning(process.env);
		if (warning) {
			log(warning);
			try {
				if (ctx.hasUI) ctx.ui.notify(warning, "warning");
				else console.error(warning);
			} catch {
				// L'avertissement ne doit pas empêcher la session.
			}
		}
		if (!followed(ctx.mode)) {
			runtime = undefined;
			return;
		}
		try {
			registerSendTool();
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

	pi.on("agent_start", (_e, ctx) =>
		run("agent_start", ctx, (rt) => {
			rt.missedNotes();
			rt.publishSettings();
			rt.emit(rt.translator.agentStart());
		}),
	);
	pi.on("agent_settled", (e, ctx) =>
		run("agent_settled", ctx, (rt) => {
			rt.questions.closeAll();
			rt.refreshTasks();
			rt.missedNotes();
			rt.publishSettings();
			rt.emit(rt.translator.agentSettled(e.aborted));
		}),
	);
	pi.on("session_tree", (_e, ctx) =>
		run("session_tree", ctx, (rt) => {
			rt.refreshTasks();
			rt.publishSettings();
		}),
	);
	pi.on("message_start", (e, ctx) =>
		run("message_start", ctx, (rt) => rt.emit(rt.translator.messageStart(e.message as PiMessage))),
	);
	pi.on("message_update", (e, ctx) =>
		run("message_update", ctx, (rt) =>
			rt.emit(rt.translator.messageUpdate(e.message as PiMessage, e.assistantMessageEvent as PiStreamEvent)),
		),
	);
	pi.on("message_end", (e, ctx) =>
		run("message_end", ctx, (rt) => {
			if (e.message.role === "custom") rt.note(e.message as ExtensionNote);
			else rt.emit(rt.translator.messageEnd(e.message as PiMessage));
		}),
	);
	pi.on("tool_execution_start", (e, ctx) => run("tool_execution_start", ctx, (rt) => rt.emit(rt.translator.toolStart(e))));
	pi.on("tool_execution_update", (e, ctx) =>
		run("tool_execution_update", ctx, (rt) => rt.emit(rt.translator.toolUpdate(e))),
	);
	pi.on("tool_execution_end", (e, ctx) =>
		run("tool_execution_end", ctx, (rt) => {
			rt.emit(rt.translator.toolEnd(e));
			rt.toolDetails(e.toolName, e.toolCallId, e.result);
		}),
	);
	pi.on("ui_prompt_start", (e, ctx) => run("ui_prompt_start", ctx, (rt) => rt.promptStart(e.kind, e.title)));
	pi.on("ui_prompt_end", (_e, ctx) => run("ui_prompt_end", ctx, (rt) => rt.promptEnd()));
	pi.on("input", (e, ctx) => run("input", ctx, (rt) => rt.prompts.onInput(e.text, e.source)));
	pi.on("model_select", (_e, ctx) => run("model_select", ctx, (rt) => rt.publishSettings()));
	pi.on("thinking_level_select", (_e, ctx) => run("thinking_level_select", ctx, (rt) => rt.publishSettings()));
	pi.on("session_info_changed", (_e, ctx) => run("session_info_changed", ctx, (rt) => rt.publishSettings()));
}
