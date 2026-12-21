// Connexion de l'adaptateur au démon Teskatl, par le socket Unix local.
//
// Règle d'or (F01-10) : une panne du démon ne gêne jamais l'agent. Aucune
// méthode ne lève d'exception ni ne bloque ; les messages produits pendant
// une coupure attendent dans une file bornée, et la connexion se rétablit
// seule, en démarrant le démon s'il ne répond pas.

import { spawn as nodeSpawn, type ChildProcess, type SpawnOptions } from "node:child_process";
import { closeSync, lstatSync, mkdirSync, openSync } from "node:fs";
import { createConnection as nodeCreateConnection, type Socket } from "node:net";
import { homedir, tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { PROTOCOL_VERSIONS, type Bye, type Event, type Hello, type Incoming, type Outgoing, type Prompt } from "./protocol.ts";

export type LinkStatus = "connecting" | "connected" | "disconnected" | "refused" | "closed";

export interface LinkOptions {
	socketPath: string;
	/** Commande qui démarre le démon ; null pour ne jamais le démarrer. */
	daemonCommand: string[] | null;
	/** Journal du démon démarré par l'adaptateur. */
	daemonLog?: string;
	/** Construit l'annonce à chaque connexion : l'état peut avoir changé. */
	hello: () => Hello;
	onPrompt: (p: Prompt) => void;
	onStatus?: (status: LinkStatus, detail?: string) => void;
	log?: (msg: string) => void;
	/** Nombre de messages gardés pendant une coupure. */
	maxQueue?: number;
	/** Délais de reconnexion, en ms. */
	minBackoff?: number;
	maxBackoff?: number;
	/** Délai minimal entre deux démarrages du démon, en ms. */
	spawnInterval?: number;
	/** Attente maximale de la réponse à l'annonce, en ms. */
	helloTimeout?: number;
	/** Au-delà, le démon ne lit plus : la connexion est coupée. */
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

/** Commande qui démarre le démon sur ce socket. */
export function defaultDaemonCommand(socketPath: string, env: NodeJS.ProcessEnv = process.env): string[] {
	const bin = env.TESKATL_BIN || "teskatl";
	return [bin.startsWith("~/") ? join(homedir(), bin.slice(2)) : bin, "daemon", "--socket", socketPath];
}

type State = "idle" | "connecting" | "handshake" | "ready" | "closed";

export class DaemonLink {
	private readonly opts: Required<Omit<LinkOptions, "daemonLog" | "onStatus" | "log">> &
		Pick<LinkOptions, "daemonLog" | "onStatus" | "log">;
	private state: State = "idle";
	private socket: Socket | undefined;
	private queue: Outgoing[] = [];
	private dropped = 0;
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
			maxQueue: 5000,
			minBackoff: 200,
			maxBackoff: 5000,
			spawnInterval: 30_000,
			helloTimeout: 5000,
			maxBuffered: 8 << 20,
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

	/** Envoie un événement, ou le garde pour la reconnexion. */
	event(event: Event): void {
		this.send({ type: "event", event });
	}

	/** Envoie un message, ou le garde pour la reconnexion. */
	send(msg: Outgoing): void {
		try {
			if (this.stopped) return;
			if (this.state === "ready" && this.socket) {
				this.write(msg);
				return;
			}
			this.enqueue(msg);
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
		this.state = "closed";
		this.queue = [];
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

	private enqueue(msg: Outgoing): void {
		this.queue.push(msg);
		if (this.queue.length > this.opts.maxQueue) {
			this.queue.shift();
			this.dropped++;
		}
	}

	private write(msg: Outgoing): void {
		const socket = this.socket;
		if (!socket || socket.destroyed) {
			this.enqueue(msg);
			return;
		}
		if (socket.writableLength > this.opts.maxBuffered) {
			// Le démon ne lit plus : on coupe, la reconnexion fera le reste.
			this.debug("démon trop lent, connexion coupée");
			this.enqueue(msg);
			socket.destroy();
			return;
		}
		socket.write(JSON.stringify(msg) + "\n");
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
				socket.write(JSON.stringify(this.opts.hello()) + "\n");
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
			this.state = "idle";
			if (!wasConnecting) {
				this.emitStatus("disconnected");
				this.backoff = this.opts.minBackoff;
			}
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
				this.sessionId = w.session_id;
				this.version = w.version;
				this.backoff = this.opts.minBackoff;
				this.emitStatus("connected", w.resumed ? "resumed" : undefined);
				this.flush();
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
					this.queue = [];
				}
				socket.destroy();
				return;
			}
			case "prompt":
				if (this.state === "ready") this.opts.onPrompt(msg as Prompt);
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

	private flush(): void {
		const queued = this.queue;
		this.queue = [];
		if (this.dropped > 0) {
			// Des événements sont perdus : le journal le signale.
			this.write({ type: "event", event: { kind: "history_gap", missing: this.dropped } });
			this.dropped = 0;
		}
		for (const msg of queued) this.write(msg);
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
