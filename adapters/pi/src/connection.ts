// Connexion de l'adaptateur au démon Teskatl, par le socket Unix local.
//
// Règle d'or (F01-10) : une panne du démon ne gêne jamais l'agent. Aucune
// méthode ne lève d'exception ni ne bloque, et la connexion se rétablit
// seule, en démarrant le démon s'il ne répond pas.
//
// Reprise (ERR-01). Les événements et l'historique sont numérotés dans un
// flux propre à cette instance (Hello.stream). Chaque message numéroté reste
// dans une réserve bornée, même après son écriture : une écriture réussie
// ne prouve pas que le démon l'a lue avant de s'arrêter. À la reconnexion,
// le démon dit le dernier numéro qu'il a journalisé (Welcome.received) ;
// l'adaptateur renvoie la suite, et signale par un history_gap ce que la
// réserve n'a plus.
//
// Débit. Un historique peut peser des dizaines de Mo : il part au rythme où
// le démon le lit, jamais d'un bloc. Tant que le socket retient maxBuffered
// octets, la suite reste dans la réserve.

import { spawn as nodeSpawn, type ChildProcess, type SpawnOptions } from "node:child_process";
import { closeSync, lstatSync, mkdirSync, openSync } from "node:fs";
import { createConnection as nodeCreateConnection, type Socket } from "node:net";
import { homedir, tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { PROTOCOL_VERSIONS, type Bye, type Cancel, type Event, type FileOfferResult, type Hello, type Incoming, type Outgoing, type ListModels, type Prompt, type QuestionReply, type SetModel, type SetReasoning, type SetTitle } from "./protocol.ts";

export type LinkStatus = "connecting" | "connected" | "disconnected" | "held" | "refused" | "closed";

export interface LinkOptions {
	socketPath: string;
	/** Commande qui démarre le démon ; null pour ne jamais le démarrer. */
	daemonCommand: string[] | null;
	/**
	 * Consulté avant de démarrer le démon : une raison de s'abstenir, signalée
	 * par le statut "held", ou undefined.
	 */
	hold?: () => Promise<string | undefined>;
	/** Journal du démon démarré par l'adaptateur. */
	daemonLog?: string;
	/** Construit l'annonce à chaque connexion : l'état peut avoir changé. */
	hello: () => Hello;
	onPrompt: (p: Prompt) => void;
	onCancel?: (c: Cancel) => void;
	onQuestionReply?: (r: QuestionReply) => void;
	onListModels?: (m: ListModels) => void;
	onSetModel?: (m: SetModel) => void;
	onSetReasoning?: (m: SetReasoning) => void;
	onSetTitle?: (m: SetTitle) => void;
	onFileOfferResult?: (r: FileOfferResult) => void;
	onStatus?: (status: LinkStatus, detail?: string) => void;
	log?: (msg: string) => void;
	/** Identifiant du flux de messages numérotés de cette instance. */
	stream?: string;
	/** Nombre de messages numérotés gardés pour un renvoi. */
	maxQueue?: number;
	/** Taille maximale de la réserve, en octets encodés. */
	maxQueueBytes?: number;
	/** Délais de reconnexion, en ms. */
	minBackoff?: number;
	maxBackoff?: number;
	/** Délai minimal entre deux démarrages du démon, en ms. */
	spawnInterval?: number;
	/** Attente maximale de la réponse à l'annonce, en ms. */
	helloTimeout?: number;
	/** Octets en attente dans le socket au-delà desquels l'envoi fait une pause. */
	maxBuffered?: number;
	createConnection?: (path: string) => Socket;
	spawn?: (cmd: string, args: string[], opts: SpawnOptions) => ChildProcess;
}

/** Chemin du socket, comme le calcule le démon. */
export function defaultSocketPath(env: NodeJS.ProcessEnv = process.env): string {
	if (env.TESKATL_SOCKET) return env.TESKATL_SOCKET;
	if (env.XDG_RUNTIME_DIR) return join(env.XDG_RUNTIME_DIR, "teskatl", "daemon.sock");
	const uid = typeof process.getuid === "function" ? process.getuid() : 0;
	return join(tmpdir(), `teskatl-${uid}`, "daemon.sock");
}

/**
 * Problème de sûreté du répertoire du socket, ou undefined s'il est sûr ou
 * absent. Il doit appartenir à l'utilisateur courant et ne pas être
 * accessible aux autres : sinon son propriétaire pourrait y substituer son
 * propre socket et recevoir la session (répertoire de repli dans /tmp créé
 * d'avance par un autre utilisateur, ou lien symbolique).
 */
export function socketDirProblem(dir: string): string | undefined {
	let st;
	try {
		st = lstatSync(dir);
	} catch (err) {
		if ((err as NodeJS.ErrnoException).code === "ENOENT") return undefined;
		return `répertoire du socket illisible : ${String(err)}`;
	}
	if (st.isSymbolicLink()) return `${dir} est un lien symbolique`;
	if (!st.isDirectory()) return `${dir} n'est pas un répertoire`;
	const uid = typeof process.getuid === "function" ? process.getuid() : undefined;
	if (uid !== undefined && st.uid !== uid) return `${dir} appartient à l'uid ${st.uid}, pas à ${uid}`;
	if ((st.mode & 0o077) !== 0) return `${dir} est accessible à d'autres utilisateurs`;
	return undefined;
}

/**
 * Commande qui démarre le démon sur ce socket. Avec TESKATL_SPAWN=systemd,
 * l'extension démarre le service systemd utilisateur (teskatl.service) au
 * lieu d'un démon détaché : un seul démon, supervisé, sur le socket et
 * l'état par défaut. Le service n'écoute que sur le socket par défaut : avec
 * un TESKATL_SOCKET autre, il serait injoignable, et l'extension avertit
 * (warn) puis démarre un démon détaché sur ce socket.
 */
export function defaultDaemonCommand(socketPath: string, env: NodeJS.ProcessEnv = process.env, warn?: (msg: string) => void): string[] {
	if (env.TESKATL_SPAWN === "systemd") {
		const unitSocket = defaultSocketPath({ ...env, TESKATL_SOCKET: undefined });
		if (socketPath === unitSocket) return ["systemctl", "--user", "start", "teskatl.service"];
		warn?.(`TESKATL_SPAWN=systemd ignoré : le service écoute sur ${unitSocket}, pas sur TESKATL_SOCKET=${socketPath} ; démarrage d'un démon détaché`);
	}
	const bin = env.TESKATL_BIN || "teskatl";
	return [bin.startsWith("~/") ? join(homedir(), bin.slice(2)) : bin, "daemon", "--socket", socketPath];
}

type State = "idle" | "connecting" | "handshake" | "ready" | "closed";

/** Un message numéroté, gardé encodé pour un renvoi. */
interface Numbered {
	seq: number;
	line: string;
	/** Taille de la ligne en octets UTF-8. */
	bytes: number;
}

/** Taille maximale d'un message d'historique, en octets encodés. */
export const MAX_HISTORY_CHUNK = 1 << 20;

/** Nombre maximal de messages non numérotés (accusés) gardés pendant une coupure. */
export const MAX_PENDING = 1000;

export class DaemonLink {
	private readonly opts: Required<Omit<LinkOptions, "hold" | "daemonLog" | "onStatus" | "log" | "onCancel" | "onQuestionReply" | "onListModels" | "onSetModel" | "onSetReasoning" | "onSetTitle" | "onFileOfferResult">> &
		Pick<LinkOptions, "hold" | "daemonLog" | "onStatus" | "log" | "onCancel" | "onQuestionReply" | "onListModels" | "onSetModel" | "onSetReasoning" | "onSetTitle" | "onFileOfferResult">;
	private state: State = "idle";
	private socket: Socket | undefined;
	/** Messages numérotés envoyés ou à envoyer, non confirmés. */
	private reserve: Numbered[] = [];
	private reserveBytes = 0;
	private seq = 0;
	/** Dernier numéro écrit sur la connexion en cours, ou déjà reçu du démon. */
	private sent = 0;
	/** Heure de l'accueil sur la connexion en cours. */
	private readyAt = 0;
	/**
	 * Messages non numérotés en attente de connexion, dans l'ordre. Un
	 * accusé est rangé sous l'identifiant de sa commande : seul le dernier
	 * accusé d'une commande compte.
	 */
	private pending = new Map<string, Outgoing>();
	private pendingN = 0;
	private backoff: number;
	private retryTimer: ReturnType<typeof setTimeout> | undefined;
	private helloTimer: ReturnType<typeof setTimeout> | undefined;
	private lastSpawn = 0;
	private buffer = "";
	private stopped = false;
	/** Identifiant Teskatl de la session, après l'accueil du démon. */
	sessionId: string | undefined;
	/** Version du contrat retenue. */
	version: number | undefined;

	constructor(opts: LinkOptions) {
		this.opts = {
			stream: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`,
			maxQueue: 5000,
			maxQueueBytes: 32 << 20,
			minBackoff: 200,
			maxBackoff: 5000,
			spawnInterval: 30_000,
			helloTimeout: 5000,
			maxBuffered: 1 << 20,
			createConnection: (path) => nodeCreateConnection(path),
			spawn: nodeSpawn,
			...opts,
		};
		this.backoff = this.opts.minBackoff;
	}

	/** Lance la connexion, sans attendre. */
	start(): void {
		if (this.state !== "idle" || this.stopped) return;
		this.connect();
	}

	get connected(): boolean {
		return this.state === "ready";
	}

	/** Identifiant du flux, à mettre dans l'annonce. */
	get stream(): string {
		return this.opts.stream;
	}

	/** Envoie un événement, numéroté, et le garde pour un renvoi. */
	event(event: Event): void {
		this.numbered((seq) => ({ type: "event", seq, event }));
	}

	/**
	 * Envoie l'historique, en messages numérotés d'au plus MAX_HISTORY_CHUNK
	 * octets encodés environ. Les événements d'une même entrée (même clé)
	 * restent ensemble. Chaque événement n'est sérialisé qu'une fois.
	 */
	history(events: Event[]): void {
		let chunk: string[] = [];
		let size = 0;
		const flush = () => {
			if (chunk.length === 0) return;
			const body = chunk.join(",");
			this.numberedLine((seq) => `{"type":"history","seq":${seq},"events":[${body}]}`);
			chunk = [];
			size = 0;
		};
		for (let i = 0; i < events.length; i++) {
			const ev = events[i];
			const json = JSON.stringify(ev);
			const n = Buffer.byteLength(json);
			const sameEntry = i > 0 && ev.key !== undefined && ev.key === events[i - 1].key;
			if (size + n > MAX_HISTORY_CHUNK && !sameEntry) flush();
			chunk.push(json);
			size += n + 1;
		}
		flush();
	}

	/**
	 * Envoie un message non numéroté (accusé), ou le garde : jusqu'à la
	 * reconnexion, ou derrière les messages numérotés qui attendent encore.
	 */
	send(msg: Outgoing): void {
		try {
			if (this.stopped) return;
			if (this.state === "ready" && this.sent === this.seq && this.pending.size === 0 && !this.congested()) {
				this.write(JSON.stringify(msg));
				return;
			}
			const key = msg.type === "command_ack" ? `ack:${msg.command_id}` : `msg:${++this.pendingN}`;
			// Un nouvel accusé de la même commande remplace l'ancien, à sa
			// place de dernier arrivé.
			this.pending.delete(key);
			this.pending.set(key, msg);
			while (this.pending.size > MAX_PENDING) {
				const [oldest, dropped] = this.pending.entries().next().value as [string, Outgoing];
				this.pending.delete(oldest);
				const what = dropped.type === "command_ack" ? `accusé de la commande ${dropped.command_id}` : `message ${dropped.type}`;
				this.debug(`${what} abandonné : plus de ${MAX_PENDING} messages en attente du démon`);
			}
			this.pump();
		} catch (err) {
			this.debug(`envoi impossible : ${String(err)}`);
		}
	}

	private numbered(build: (seq: number) => Outgoing): void {
		this.numberedLine((seq) => JSON.stringify(build(seq)));
	}

	private numberedLine(build: (seq: number) => string): void {
		try {
			if (this.stopped) return;
			const seq = ++this.seq;
			const line = build(seq);
			const bytes = Buffer.byteLength(line);
			this.reserve.push({ seq, line, bytes });
			this.reserveBytes += bytes;
			// La réserve garde les plus récents ; au-delà, le renvoi signalera
			// une lacune.
			while (this.reserve.length > 1 && (this.reserve.length > this.opts.maxQueue || this.reserveBytes > this.opts.maxQueueBytes)) {
				this.reserveBytes -= (this.reserve.shift() as Numbered).bytes;
			}
			this.pump();
		} catch (err) {
			this.debug(`envoi impossible : ${String(err)}`);
		}
	}

	/**
	 * Annonce le départ et ferme la connexion. Attend au plus timeoutMs que le
	 * message parte ; ne lève jamais.
	 */
	async close(bye?: Bye, timeoutMs = 500): Promise<void> {
		if (this.stopped) return;
		this.stopped = true;
		this.clearTimers();
		const socket = this.socket;
		const ready = this.state === "ready";
		// Ce qui attend encore part avant l'adieu, dans la limite de timeoutMs.
		if (ready) this.pump(true);
		this.state = "closed";
		this.reserve = [];
		this.reserveBytes = 0;
		this.pending.clear();
		this.emitStatus("closed");
		if (!socket) return;
		try {
			await new Promise<void>((resolve) => {
				const timer = setTimeout(done, timeoutMs);
				timer.unref?.();
				function done() {
					clearTimeout(timer);
					socket?.destroy();
					resolve();
				}
				if (ready && bye && !socket.destroyed) {
					socket.end(JSON.stringify(bye) + "\n", done);
				} else {
					done();
				}
			});
		} catch {
			socket.destroy();
		}
	}

	/**
	 * Écrit une ligne. Un message numéroté perdu ici reste dans la réserve ;
	 * un accusé perdu ne gêne pas : le démon clôt de lui-même une commande
	 * dont l'adaptateur a disparu.
	 */
	private write(line: string): void {
		const socket = this.socket;
		if (!socket || socket.destroyed) return;
		socket.write(line + "\n");
	}

	/** Le socket retient déjà assez d'octets que le démon n'a pas lus. */
	private congested(): boolean {
		return this.socket !== undefined && this.socket.writableLength >= this.opts.maxBuffered;
	}

	/**
	 * Écrit ce qui attend, dans l'ordre : les messages numérotés, puis les
	 * accusés. S'arrête quand le socket est plein ; l'événement "drain"
	 * reprend. Avec all, écrit tout.
	 */
	private pump(all = false): void {
		if (this.state !== "ready" || !this.socket || this.socket.destroyed) return;
		while (this.sent < this.seq) {
			if (!all && this.congested()) return;
			// La réserve est contiguë et finit à seq.
			const oldest = this.seq - this.reserve.length + 1;
			if (oldest > this.sent + 1) {
				// La réserve n'a plus la suite. La lacune prend le dernier numéro
				// perdu : renvoyée après une nouvelle coupure, elle n'est
				// journalisée qu'une fois.
				const missing = oldest - 1 - this.sent;
				this.debug(`${missing} messages perdus avant leur envoi`);
				this.write(JSON.stringify({ type: "event", seq: oldest - 1, event: { kind: "history_gap", missing } }));
				this.sent = oldest - 1;
				continue;
			}
			this.write(this.reserve[this.sent + 1 - oldest].line);
			this.sent++;
		}
		for (const [key, msg] of this.pending) {
			if (!all && this.congested()) return;
			this.pending.delete(key);
			this.write(JSON.stringify(msg));
		}
	}

	private connect(): void {
		if (this.stopped) return;
		this.state = "connecting";
		this.emitStatus("connecting");
		const unsafe = socketDirProblem(dirname(this.opts.socketPath));
		if (unsafe) {
			// Ni connexion ni démarrage du démon : le réessai suit le délai,
			// le temps que le répertoire soit corrigé.
			this.debug(`répertoire du socket non sûr : ${unsafe}`);
			this.state = "idle";
			this.emitStatus("disconnected", `répertoire du socket non sûr : ${unsafe}`);
			this.scheduleRetry();
			return;
		}
		let socket: Socket;
		try {
			socket = this.opts.createConnection(this.opts.socketPath);
		} catch (err) {
			this.onConnectError(err as NodeJS.ErrnoException);
			return;
		}
		this.socket = socket;
		this.buffer = "";
		// Le socket ne doit jamais retenir le processus de l'agent.
		socket.unref?.();
		socket.setEncoding("utf8");
		socket.on("connect", () => {
			if (this.socket !== socket || this.stopped) return;
			this.state = "handshake";
			try {
				// Le flux de cette instance accompagne toute annonce.
				socket.write(JSON.stringify({ ...this.opts.hello(), stream: this.opts.stream }) + "\n");
			} catch (err) {
				this.debug(`annonce impossible : ${String(err)}`);
				socket.destroy();
				return;
			}
			this.helloTimer = setTimeout(() => {
				this.debug("pas de réponse à l'annonce");
				socket.destroy();
			}, this.opts.helloTimeout);
			this.helloTimer.unref?.();
		});
		socket.on("drain", () => {
			if (this.socket === socket) this.pump();
		});
		socket.on("data", (chunk: string) => this.onData(socket, chunk));
		socket.on("error", (err: NodeJS.ErrnoException) => {
			if (this.socket !== socket) return;
			if (this.state === "connecting") {
				this.onConnectError(err);
			} else {
				this.debug(`erreur de connexion : ${err.message}`);
			}
		});
		socket.on("close", () => {
			if (this.socket !== socket) return;
			this.socket = undefined;
			if (this.helloTimer) clearTimeout(this.helloTimer);
			if (this.stopped || this.state === "closed") return;
			const wasConnecting = this.state === "connecting";
			// Une connexion perdue aussitôt établie n'abrège pas le délai : si la
			// cause demeure, les réessais s'espacent.
			if (this.state === "ready" && Date.now() - this.readyAt >= this.opts.maxBackoff) this.backoff = this.opts.minBackoff;
			this.state = "idle";
			if (!wasConnecting) this.emitStatus("disconnected");
			this.scheduleRetry();
		});
	}

	private onConnectError(err: NodeJS.ErrnoException): void {
		this.debug(`démon injoignable : ${err.code ?? err.message}`);
		this.socket?.destroy();
		this.socket = undefined;
		this.state = "idle";
		this.emitStatus("disconnected", err.code ?? err.message);
		if (err.code === "ENOENT" || err.code === "ECONNREFUSED") {
			this.maybeSpawn();
		}
		this.scheduleRetry();
	}

	private scheduleRetry(): void {
		if (this.stopped || this.retryTimer) return;
		const delay = this.backoff;
		this.backoff = Math.min(this.backoff * 2, this.opts.maxBackoff);
		this.retryTimer = setTimeout(() => {
			this.retryTimer = undefined;
			if (this.state === "idle") this.connect();
		}, delay);
		this.retryTimer.unref?.();
	}

	/** Démarre le démon, détaché, au plus une fois par intervalle. */
	private maybeSpawn(): void {
		const cmd = this.opts.daemonCommand;
		if (!cmd || cmd.length === 0) return;
		const now = Date.now();
		if (now - this.lastSpawn < this.opts.spawnInterval) return;
		this.lastSpawn = now;
		const hold = this.opts.hold;
		if (!hold) {
			this.spawnDaemon(cmd);
			return;
		}
		hold().then(
			(reason) => {
				// Le démon a pu répondre entre-temps.
				if (this.stopped || this.state === "ready" || this.state === "handshake") return;
				if (reason === undefined) {
					this.spawnDaemon(cmd);
					return;
				}
				this.debug(`démon non démarré : ${reason}`);
				this.emitStatus("held", reason);
			},
			(err) => this.debug(`état du service inconnu, démon non démarré : ${String(err)}`),
		);
	}

	private spawnDaemon(cmd: string[]): void {
		let fd: number | undefined;
		try {
			let stdio: SpawnOptions["stdio"] = "ignore";
			if (this.opts.daemonLog) {
				mkdirSync(dirname(this.opts.daemonLog), { recursive: true, mode: 0o700 });
				fd = openSync(this.opts.daemonLog, "a", 0o600);
				stdio = ["ignore", fd, fd];
			}
			const child = this.opts.spawn(cmd[0], cmd.slice(1), { detached: true, stdio });
			child.on("error", (err) => {
				this.debug(`démarrage du démon impossible : ${err.message}`);
				this.emitStatus("disconnected", `démarrage du démon impossible : ${err.message}`);
			});
			child.unref();
			this.debug(`démarrage du démon : ${cmd.join(" ")}`);
			// Le démon met un instant à ouvrir son socket.
			this.backoff = this.opts.minBackoff;
		} catch (err) {
			this.debug(`démarrage du démon impossible : ${String(err)}`);
		} finally {
			if (fd !== undefined) {
				try {
					closeSync(fd);
				} catch {
					// rien à faire
				}
			}
		}
	}

	private onData(socket: Socket, chunk: string): void {
		if (this.socket !== socket) return;
		this.buffer += chunk;
		if (this.buffer.length > 32 << 20) {
			this.debug("ligne trop longue du démon");
			socket.destroy();
			return;
		}
		let nl: number;
		while ((nl = this.buffer.indexOf("\n")) >= 0) {
			const line = this.buffer.slice(0, nl).trim();
			this.buffer = this.buffer.slice(nl + 1);
			if (!line) continue;
			let msg: Incoming;
			try {
				msg = JSON.parse(line) as Incoming;
			} catch {
				this.debug("ligne illisible du démon");
				continue;
			}
			try {
				this.onMessage(socket, msg);
			} catch (err) {
				this.debug(`traitement impossible : ${String(err)}`);
			}
		}
	}

	private onMessage(socket: Socket, msg: Incoming): void {
		switch (msg.type) {
			case "welcome": {
				if (this.state !== "handshake") return;
				const w = msg as Extract<Incoming, { type: "welcome" }>;
				if (this.helloTimer) clearTimeout(this.helloTimer);
				this.state = "ready";
				this.readyAt = Date.now();
				this.sessionId = w.session_id;
				this.version = w.version;
				this.emitStatus("connected", w.resumed ? "resumed" : undefined);
				this.flush(typeof w.received === "number" ? w.received : 0);
				return;
			}
			case "refused": {
				const r = msg as Extract<Incoming, { type: "refused" }>;
				this.debug(`refusé par le démon : ${r.message} (${r.code})`);
				this.emitStatus("refused", `${r.message} (${r.code})`);
				if (r.code === "unsupported_version") {
					// Réessayer ne changerait rien (F20-13). Les autres refus
					// (bad_request compris) suivent le délai de reconnexion :
					// un démon mis à jour entre-temps peut accepter.
					this.stopped = true;
					this.clearTimers();
					this.state = "closed";
					this.reserve = [];
					this.reserveBytes = 0;
					this.pending.clear();
				}
				socket.destroy();
				return;
			}
			case "prompt":
				if (this.state === "ready") this.opts.onPrompt(msg as Prompt);
				return;
			case "cancel":
				if (this.state === "ready") this.opts.onCancel?.(msg as Cancel);
				return;
			case "question_reply":
				if (this.state === "ready") this.opts.onQuestionReply?.(msg as QuestionReply);
				return;
			case "list_models":
				if (this.state === "ready") this.opts.onListModels?.(msg as ListModels);
				return;
			case "set_model":
				if (this.state === "ready") this.opts.onSetModel?.(msg as SetModel);
				return;
			case "set_reasoning":
				if (this.state === "ready") this.opts.onSetReasoning?.(msg as SetReasoning);
				return;
			case "set_title":
				if (this.state === "ready") this.opts.onSetTitle?.(msg as SetTitle);
				return;
			case "file_offer_result":
				if (this.state === "ready") this.opts.onFileOfferResult?.(msg as FileOfferResult);
				return;
			case "error": {
				const e = msg as Extract<Incoming, { type: "error"; code: string }>;
				this.debug(`erreur du démon : ${e.message} (${e.code})`);
				return;
			}
			default:
				// Type inconnu : ignoré (CE-03).
				this.debug(`type inconnu ignoré : ${msg.type}`);
		}
	}

	/**
	 * Après l'accueil : oublie ce que le démon a journalisé, puis renvoie le
	 * reste.
	 */
	private flush(received: number): void {
		if (received > this.seq) received = this.seq;
		while (this.reserve.length > 0 && this.reserve[0].seq <= received) {
			this.reserveBytes -= (this.reserve.shift() as Numbered).bytes;
		}
		this.sent = received;
		this.pump();
	}

	private clearTimers(): void {
		if (this.retryTimer) clearTimeout(this.retryTimer);
		if (this.helloTimer) clearTimeout(this.helloTimer);
		this.retryTimer = undefined;
		this.helloTimer = undefined;
	}

	private emitStatus(status: LinkStatus, detail?: string): void {
		try {
			this.opts.onStatus?.(status, detail);
		} catch {
			// Le rappel ne doit pas casser la connexion.
		}
	}

	private debug(msg: string): void {
		try {
			this.opts.log?.(msg);
		} catch {
			// idem
		}
	}
}
