import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, rmSync } from "node:fs";
import { createServer, type Server, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, describe, it } from "node:test";
import { DaemonLink, MAX_HISTORY_CHUNK, MAX_PENDING, defaultDaemonCommand, defaultSocketPath, type LinkStatus } from "../src/connection.ts";
import type { Hello, Prompt } from "../src/protocol.ts";

const dirs: string[] = [];
after(() => {
	for (const d of dirs) rmSync(d, { recursive: true, force: true });
});

function socketPath(): string {
	const dir = mkdtempSync(join(tmpdir(), "tkpi"));
	dirs.push(dir);
	return join(dir, "d.sock");
}

const hello = (): Hello => ({
	type: "hello",
	versions: [1],
	agent: { name: "pi", version: "test" },
	capabilities: [],
	cwd: "/w",
	agent_session_id: "s1",
});

/** Faux démon : répond à l'annonce et garde les lignes reçues. */
class FakeDaemon {
	server: Server;
	lines: Record<string, unknown>[] = [];
	/** Lignes brutes reçues, telles qu'encodées par l'adaptateur. */
	raw: string[] = [];
	sockets: Socket[] = [];
	reply: (hello: Record<string, unknown>) => object = () => ({ type: "welcome", version: 1, session_id: "abc" });
	private waiters: (() => void)[] = [];
	readonly path: string;

	constructor(path: string) {
		this.path = path;
		this.server = createServer((s) => {
			this.sockets.push(s);
			let buf = "";
			s.setEncoding("utf8");
			s.on("data", (chunk: string) => {
				buf += chunk;
				let nl: number;
				while ((nl = buf.indexOf("\n")) >= 0) {
					const line = buf.slice(0, nl);
					const msg = JSON.parse(line);
					this.raw.push(line);
					buf = buf.slice(nl + 1);
					this.lines.push(msg);
					if (msg.type === "hello") s.write(JSON.stringify(this.reply(msg)) + "\n");
					for (const w of this.waiters.splice(0)) w();
				}
			});
			s.on("error", () => {});
		});
	}

	listen(): Promise<void> {
		return new Promise((r) => this.server.listen(this.path, r));
	}

	async close(): Promise<void> {
		for (const s of this.sockets) s.destroy();
		await new Promise((r) => this.server.close(r));
	}

	send(msg: object): void {
		for (const s of this.sockets) if (!s.destroyed) s.write(JSON.stringify(msg) + "\n");
	}

	async waitFor(pred: (lines: Record<string, unknown>[]) => boolean, ms = 3000): Promise<void> {
		const deadline = Date.now() + ms;
		while (!pred(this.lines)) {
			if (Date.now() > deadline) throw new Error(`attente dépassée : ${JSON.stringify(this.lines)}`);
			await new Promise<void>((r) => {
				this.waiters.push(r);
				setTimeout(r, 50);
			});
		}
	}
}

function types(lines: Record<string, unknown>[]): string[] {
	return lines.map((l) => (l.type === "event" ? `event:${(l.event as { kind: string }).kind}` : String(l.type)));
}

describe("DaemonLink", () => {
	it("annonce, garde les messages jusqu'à l'accueil, puis les envoie dans l'ordre", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const statuses: LinkStatus[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, onStatus: (s) => statuses.push(s) });
		link.event({ kind: "turn_started", turn_id: "t1" });
		link.start();
		link.event({ kind: "turn_ended", turn_id: "t1" });
		await d.waitFor((l) => l.length >= 3);
		assert.deepEqual(types(d.lines), ["hello", "event:turn_started", "event:turn_ended"]);
		assert.equal(link.sessionId, "abc");
		assert.ok(statuses.includes("connected"));
		await link.close({ type: "bye", reason: "closed" });
		await d.waitFor((l) => l.some((x) => x.type === "bye"));
		await d.close();
	});

	it("reçoit les instructions et ignore les types inconnus", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const prompts: Prompt[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: (p) => prompts.push(p) });
		link.start();
		await d.waitFor((l) => l.length >= 1);
		await new Promise((r) => setTimeout(r, 20));
		d.send({ type: "teleport" });
		d.send({ type: "prompt", command_id: "c1", content: [{ type: "text", text: "x" }] });
		for (let i = 0; i < 50 && prompts.length === 0; i++) await new Promise((r) => setTimeout(r, 20));
		assert.equal(prompts[0]?.command_id, "c1");
		await link.close();
		await d.close();
	});

	it("se reconnecte quand le démon redémarre, sans perdre ce qui suit la coupure", async () => {
		const path = socketPath();
		let d = new FakeDaemon(path);
		await d.listen();
		let disconnected!: () => void;
		const lost = new Promise<void>((r) => (disconnected = r));
		const link = new DaemonLink({
			socketPath: path,
			daemonCommand: null,
			hello,
			onPrompt: () => {},
			minBackoff: 20,
			maxBackoff: 50,
			onStatus: (s) => s === "disconnected" && disconnected(),
		});
		link.start();
		await d.waitFor((l) => l.length >= 1);
		await d.close();
		await lost;
		// Pendant la coupure, les événements attendent.
		link.event({ kind: "message_delta", text: "a" });
		d = new FakeDaemon(path);
		await d.listen();
		await d.waitFor((l) => l.length >= 2);
		assert.deepEqual(types(d.lines), ["hello", "event:message_delta"]);
		await link.close();
		await d.close();
	});

	it("signale les événements perdus quand la file déborde", async () => {
		const path = socketPath();
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, maxQueue: 2, minBackoff: 20, maxBackoff: 40 });
		for (let i = 0; i < 5; i++) link.event({ kind: "message_delta", text: String(i) });
		link.start();
		const d = new FakeDaemon(path);
		await d.listen();
		await d.waitFor((l) => l.length >= 4);
		assert.deepEqual(types(d.lines), ["hello", "event:history_gap", "event:message_delta", "event:message_delta"]);
		assert.equal((d.lines[1].event as { missing: number }).missing, 3);
		await link.close();
		await d.close();
	});

	it("renvoie ce que le démon n'a pas journalisé avant de mourir, sans le reste", async () => {
		const path = socketPath();
		let d = new FakeDaemon(path);
		await d.listen();
		let disconnected!: () => void;
		const lost = new Promise<void>((r) => (disconnected = r));
		const link = new DaemonLink({
			socketPath: path,
			daemonCommand: null,
			hello,
			onPrompt: () => {},
			minBackoff: 20,
			maxBackoff: 50,
			onStatus: (s) => s === "disconnected" && disconnected(),
		});
		link.start();
		await d.waitFor((l) => l.length >= 1);
		await new Promise((r) => setTimeout(r, 20));
		// Trois événements écrits avec succès ; le démon meurt après avoir
		// journalisé le premier seulement.
		for (const t of ["a", "b", "c"]) link.event({ kind: "message_delta", text: t });
		await d.waitFor((l) => l.length >= 4);
		assert.deepEqual(
			d.lines.slice(1).map((l) => l.seq),
			[1, 2, 3],
		);
		await d.close();
		await lost;
		link.event({ kind: "message_delta", text: "d" });
		d = new FakeDaemon(path);
		d.reply = (h) => {
			assert.equal(h.stream, link.stream);
			return { type: "welcome", version: 1, session_id: "abc", resumed: true, received: 1 };
		};
		await d.listen();
		await d.waitFor((l) => l.length >= 4);
		await new Promise((r) => setTimeout(r, 30));
		assert.deepEqual(
			d.lines.slice(1).map((l) => [l.seq, (l.event as { text: string }).text]),
			[
				[2, "b"],
				[3, "c"],
				[4, "d"],
			],
		);
		await link.close();
		await d.close();
	});

	it("signale une lacune numérotée quand la réserve n'a plus les messages", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		d.reply = () => ({ type: "welcome", version: 1, session_id: "abc", resumed: true, received: 2 });
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, maxQueue: 3, minBackoff: 20, maxBackoff: 40 });
		for (let i = 1; i <= 10; i++) link.event({ kind: "message_delta", text: String(i) });
		link.start();
		await d.listen();
		await d.waitFor((l) => l.length >= 5);
		const gap = d.lines[1] as { seq: number; event: { kind: string; missing: number } };
		assert.equal(gap.event.kind, "history_gap");
		// Le démon a les messages 1 et 2, la réserve garde 8 à 10 : 3 à 7 manquent.
		assert.equal(gap.seq, 7);
		assert.equal(gap.event.missing, 5);
		assert.deepEqual(
			d.lines.slice(2).map((l) => l.seq),
			[8, 9, 10],
		);
		await link.close();
		await d.close();
	});

	it("découpe l'historique sans séparer une entrée, et le numérote", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {} });
		const big = "x".repeat(400_000);
		const events = [];
		for (let i = 0; i < 4; i++) {
			events.push({ kind: "message_started", key: `k${i}`, content: [{ type: "text", text: big }] });
			events.push({ kind: "message_ended", key: `k${i}`, content: [{ type: "text", text: big }] });
		}
		link.history(events);
		link.event({ kind: "turn_started" });
		link.start();
		await d.waitFor((l) => l.some((x) => x.type === "event"));
		const hist = d.lines.filter((l) => l.type === "history") as { seq: number; events: { key: string }[] }[];
		assert.ok(hist.length >= 2, `${hist.length} messages d'historique`);
		assert.deepEqual(
			hist.flatMap((h) => h.events.map((e) => e.key)),
			events.map((e) => e.key),
		);
		for (const h of hist) assert.equal(h.events.length % 2, 0, "une entrée coupée en deux");
		assert.deepEqual(
			d.lines.filter((l) => l.type !== "hello").map((l) => l.seq),
			hist.map((_, i) => i + 1).concat([hist.length + 1]),
		);
		await link.close();
		await d.close();
	});

	it("envoie un gros historique au rythme du démon, sans couper", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const statuses: string[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, onStatus: (s) => statuses.push(s) });
		// 20 Mo : bien plus que le socket ne retient.
		const text = "x".repeat(200_000);
		link.history(Array.from({ length: 100 }, (_, i) => ({ kind: "message_ended", key: `k${i}`, content: [{ type: "text" as const, text }] })));
		link.start();
		await d.waitFor((l) => l.length >= 2);
		// Pendant l'envoi : l'ordre est gardé, et l'accusé suit.
		link.event({ kind: "turn_started" });
		link.send({ type: "command_ack", command_id: "c1", status: "accepted" });
		await d.waitFor((l) => l.some((x) => x.type === "command_ack"), 10_000);
		assert.equal(d.sockets.length, 1, "connexion coupée");
		assert.ok(!statuses.includes("disconnected"));
		const hist = d.lines.filter((l) => l.type === "history") as { events: { key: string }[] }[];
		assert.deepEqual(hist.flatMap((h) => h.events.map((e) => e.key)), Array.from({ length: 100 }, (_, i) => `k${i}`));
		assert.deepEqual(types(d.lines).slice(-2), ["event:turn_started", "command_ack"]);
		const seqs = d.lines.filter((l) => l.seq !== undefined).map((l) => l.seq);
		assert.deepEqual(seqs, seqs.map((_, i) => i + 1));
		await link.close();
		await d.close();
	});

	it("ne garde pas plus que la réserve quand le démon ne lit plus, et signale la perte", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, maxQueue: 10, maxBuffered: 100_000 });
		link.start();
		await d.waitFor((l) => l.length >= 1);
		for (let i = 0; i < 100 && !link.connected; i++) await new Promise((r) => setTimeout(r, 5));
		d.sockets[0].pause();
		const pad = "x".repeat(50_000);
		for (let i = 0; i < 100; i++) link.event({ kind: "message_delta", text: pad });
		link.event({ kind: "turn_ended" });
		d.sockets[0].resume();
		await d.waitFor((l) => types(l).includes("event:turn_ended"));
		const events = d.lines.filter((l) => l.type === "event") as { seq: number; event: { kind: string; missing?: number } }[];
		const gaps = events.filter((e) => e.event.kind === "history_gap");
		assert.equal(gaps.length, 1);
		// Reçus et perdus font le compte.
		assert.equal(events.length - 1 + (gaps[0].event.missing as number), 101);
		assert.equal(events.at(-1)?.seq, 101);
		await link.close();
		await d.close();
	});

	it("espace les réessais quand la connexion se perd aussitôt établie", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		d.server.on("connection", (s) => setTimeout(() => s.destroy(), 15));
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, minBackoff: 20, maxBackoff: 2000 });
		link.start();
		await new Promise((r) => setTimeout(r, 700));
		assert.ok(d.sockets.length >= 3 && d.sockets.length <= 7, `${d.sockets.length} connexions`);
		await link.close();
		await d.close();
	});

	it("borne les messages d'historique en octets encodés, pas en caractères", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {} });
		// 200 000 caractères, 400 000 octets en UTF-8 : trois tiennent en
		// caractères dans la borne, pas en octets.
		const text = "é".repeat(200_000);
		const events = [0, 1, 2].map((i) => ({ kind: "message_ended", key: `k${i}`, content: [{ type: "text" as const, text }] }));
		link.history(events);
		link.event({ kind: "turn_started" });
		link.start();
		await d.waitFor((l) => l.some((x) => x.type === "event"));
		const raw = d.raw.filter((l) => l.startsWith('{"type":"history"'));
		assert.ok(raw.length >= 2, `${raw.length} message(s) d'historique`);
		for (const line of raw) {
			assert.ok(Buffer.byteLength(line) <= MAX_HISTORY_CHUNK + 1024, `message de ${Buffer.byteLength(line)} octets`);
		}
		const hist = d.lines.filter((l) => l.type === "history") as { events: { key: string; content: { text: string }[] }[] }[];
		assert.deepEqual(
			hist.flatMap((h) => h.events.map((e) => e.key)),
			["k0", "k1", "k2"],
		);
		assert.equal(hist[0].events[0].content[0].text, text);
		await link.close();
		await d.close();
	});

	it("replie les accusés d'une même commande et trace ceux qu'il abandonne", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		await d.listen();
		const logs: string[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, log: (m) => logs.push(m) });
		// Avant la connexion : tout attend.
		link.send({ type: "command_ack", command_id: "c-same", status: "accepted" });
		for (let i = 0; i < MAX_PENDING; i++) link.send({ type: "command_ack", command_id: `c${i}`, status: "accepted" });
		link.send({ type: "command_ack", command_id: "c-same", status: "rejected", code: "agent_rejected" });
		link.start();
		await d.waitFor((l) => l.filter((x) => x.type === "command_ack").length >= MAX_PENDING);
		await new Promise((r) => setTimeout(r, 50));
		const acks = d.lines.filter((l) => l.type === "command_ack") as { command_id: string; status: string }[];
		assert.equal(acks.length, MAX_PENDING);
		const same = acks.filter((a) => a.command_id === "c-same");
		assert.deepEqual(same.map((a) => a.status), ["rejected"], "accusés d'une commande non repliés");
		// Le plus ancien accusé d'une autre commande est abandonné, et tracé.
		assert.ok(!acks.some((a) => a.command_id === "c0"));
		assert.ok(logs.some((m) => m.includes("accusé de la commande c0 abandonné")), logs.join("\n"));
		await link.close();
		await d.close();
	});

	it("abandonne sur une version refusée", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		d.reply = () => ({ type: "refused", code: "unsupported_version", message: "non", versions: [2] });
		await d.listen();
		const statuses: string[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, onStatus: (s) => statuses.push(s), minBackoff: 10 });
		link.start();
		await d.waitFor((l) => l.length >= 1);
		await new Promise((r) => setTimeout(r, 100));
		assert.equal(d.lines.filter((l) => l.type === "hello").length, 1);
		assert.ok(statuses.includes("refused"));
		link.event({ kind: "turn_started" });
		await link.close();
		await d.close();
	});

	it("refuse un socket dont le répertoire est ouvert aux autres", async () => {
		const path = socketPath();
		chmodSync(dirname(path), 0o777);
		const d = new FakeDaemon(path);
		await d.listen();
		const details: (string | undefined)[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, onStatus: (_s, detail) => details.push(detail), minBackoff: 10, maxBackoff: 20 });
		link.start();
		await new Promise((r) => setTimeout(r, 100));
		assert.equal(d.lines.length, 0);
		assert.ok(details.some((x) => /autres utilisateurs/.test(x ?? "")), String(details));
		await link.close();
		await d.close();
	});

	it("réessaie après un refus bad_request", async () => {
		const path = socketPath();
		const d = new FakeDaemon(path);
		let n = 0;
		d.reply = () => (++n === 1 ? { type: "refused", code: "bad_request", message: "hello illisible" } : { type: "welcome", version: 1, session_id: "s1", resumed: false });
		await d.listen();
		const statuses: string[] = [];
		const link = new DaemonLink({ socketPath: path, daemonCommand: null, hello, onPrompt: () => {}, onStatus: (s) => statuses.push(s), minBackoff: 10, maxBackoff: 20 });
		link.start();
		await d.waitFor((l) => l.filter((x) => x.type === "hello").length >= 2);
		assert.ok(statuses.includes("refused"));
		link.event({ kind: "turn_started" });
		await d.waitFor((l) => l.some((x) => x.type === "event"));
		await link.close();
		await d.close();
	});

	it("démarre le démon absent, une seule fois par intervalle, sans lever", async () => {
		const path = socketPath();
		const spawned: string[][] = [];
		const link = new DaemonLink({
			socketPath: path,
			daemonCommand: ["teskatl-introuvable", "daemon"],
			hello,
			onPrompt: () => {},
			minBackoff: 10,
			maxBackoff: 20,
			spawn: (cmd, args) => {
				spawned.push([cmd, ...args]);
				// Un processus factice : la commande n'existe pas.
				const handlers: Record<string, (e: Error) => void> = {};
				const child = {
					on: (ev: string, h: (e: Error) => void) => {
						handlers[ev] = h;
						return child;
					},
					unref: () => {},
				};
				setTimeout(() => handlers.error?.(new Error("ENOENT")), 5);
				return child as never;
			},
		});
		link.start();
		link.event({ kind: "turn_started" });
		await new Promise((r) => setTimeout(r, 150));
		assert.deepEqual(spawned, [["teskatl-introuvable", "daemon"]]);
		assert.equal(link.connected, false);
		await link.close({ type: "bye", reason: "closed" });
	});

	it("ne démarre rien quand le service s'en charge, puis se connecte à son retour", async () => {
		const path = socketPath();
		const spawned: string[] = [];
		const held: (string | undefined)[] = [];
		const link = new DaemonLink({
			socketPath: path,
			daemonCommand: ["teskatl", "daemon"],
			hold: async () => "service arrêté",
			hello,
			onPrompt: () => {},
			onStatus: (s, detail) => s === "held" && held.push(detail),
			minBackoff: 10,
			maxBackoff: 20,
			spawnInterval: 0,
			spawn: ((cmd: string) => spawned.push(cmd)) as never,
		});
		link.start();
		await new Promise((r) => setTimeout(r, 100));
		assert.deepEqual(spawned, []);
		assert.equal(held[0], "service arrêté");
		const d = new FakeDaemon(path);
		await d.listen();
		await d.waitFor((l) => l.length >= 1);
		await link.close();
		await d.close();
	});

	it("démarre un vrai processus absent sans lever", async () => {
		const path = socketPath();
		const link = new DaemonLink({
			socketPath: path,
			daemonCommand: ["/nonexistent/teskatl", "daemon"],
			daemonLog: join(path, "..", "log", "daemon.log"),
			hello,
			onPrompt: () => {},
			minBackoff: 10,
		});
		link.start();
		await new Promise((r) => setTimeout(r, 100));
		await link.close();
	});

	it("calcule le socket comme le démon", () => {
		assert.equal(defaultSocketPath({ TESKATL_SOCKET: "/x.sock" }), "/x.sock");
		assert.equal(defaultSocketPath({ XDG_RUNTIME_DIR: "/run/user/7" }), "/run/user/7/teskatl/daemon.sock");
		assert.deepEqual(defaultDaemonCommand("/s", { TESKATL_BIN: "/opt/teskatl" }), ["/opt/teskatl", "daemon", "--socket", "/s"]);
		const run = "/run/user/7/teskatl/daemon.sock";
		assert.deepEqual(defaultDaemonCommand(run, { XDG_RUNTIME_DIR: "/run/user/7", TESKATL_SPAWN: "systemd", TESKATL_BIN: "/opt/teskatl" }), [
			"systemctl",
			"--user",
			"start",
			"teskatl.service",
		]);
		assert.deepEqual(defaultDaemonCommand(run, { XDG_RUNTIME_DIR: "/run/user/7", TESKATL_SOCKET: run, TESKATL_SPAWN: "systemd" })[0], "systemctl");
	});

	it("ne démarre pas le service systemd pour un socket qu'il n'écoute pas", () => {
		const warnings: string[] = [];
		const cmd = defaultDaemonCommand(
			"/tmp/essai.sock",
			{ XDG_RUNTIME_DIR: "/run/user/7", TESKATL_SOCKET: "/tmp/essai.sock", TESKATL_SPAWN: "systemd", TESKATL_BIN: "/opt/teskatl" },
			(m) => warnings.push(m),
		);
		assert.deepEqual(cmd, ["/opt/teskatl", "daemon", "--socket", "/tmp/essai.sock"]);
		assert.equal(warnings.length, 1);
		assert.match(warnings[0], /TESKATL_SPAWN=systemd/);
	});
});
