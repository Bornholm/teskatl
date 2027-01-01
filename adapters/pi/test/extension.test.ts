// L'extension entière, avec un faux Pi et un faux démon : ce que les tests de
// chaque module ne voient pas.
import assert from "node:assert/strict";
import { mkdtempSync, rmSync } from "node:fs";
import { createServer, type Server, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, it } from "node:test";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import teskatl from "../index.ts";
import type { Event } from "../src/protocol.ts";
import { historyEvents } from "../src/translate.ts";
import { Channels } from "../src/questions.ts";

type Line = Record<string, unknown> & { type: string; event?: Event };

const large = { provider: "acme", id: "large", name: "Large", input: ["text", "image"], reasoning: false };
const small = { provider: "acme", id: "small", name: "Small", input: ["text"], reasoning: false };

/** Un faux démon, qui garde ce qu'il reçoit, et un faux Pi. */
class Bench {
	readonly dir = mkdtempSync(join(tmpdir(), "tk-ext-"));
	readonly lines: Line[] = [];
	readonly tools: { name: string }[] = [];
	title: string | undefined;
	readonly commands = new Map<string, (args: string, ctx: unknown) => Promise<void>>();
	/** Messages mis dans la conversation. */
	readonly told: { customType: string; content: string; details: unknown }[] = [];
	readonly sent: { content: unknown; options: unknown }[] = [];
	reload: () => Promise<void> = async () => {
		await this.fire("session_shutdown", { reason: "reload" });
		await this.load("reload");
	};
	private server: Server | undefined;
	private socket: Socket | undefined;
	private readonly handlers = new Map<string, ((e: unknown, ctx: unknown) => unknown)[]>();
	private readonly bus = new Map<string, Set<(d: unknown) => void>>();
	setModel: (m: unknown) => Promise<boolean> = async (m) => {
		this.ctx.model = m as typeof large;
		await this.fire("model_select", { model: m });
		return true;
	};
	readonly ctx = {
		mode: "tui",
		hasUI: true,
		ui: { notify: () => {}, setStatus: () => {} },
		cwd: this.dir,
		model: large,
		scopedModels: [],
		modelRegistry: { getAvailable: () => [large, small], getAll: () => [large, small] },
		sessionManager: { getBranch: () => [], getSessionId: () => "s1", getSessionFile: () => undefined },
		isIdle: () => true,
		abort: () => {},
	};

	async open(): Promise<void> {
		const path = join(this.dir, "d.sock");
		process.env.TESKATL_SOCKET = path;
		process.env.TESKATL_NO_SPAWN = "1";
		this.server = createServer((s) => {
			this.socket = s;
			let buf = "";
			s.setEncoding("utf8");
			s.on("error", () => {});
			s.on("data", (chunk: string) => {
				buf += chunk;
				for (let nl = buf.indexOf("\n"); nl >= 0; nl = buf.indexOf("\n")) {
					const msg = JSON.parse(buf.slice(0, nl)) as Line;
					buf = buf.slice(nl + 1);
					this.lines.push(msg);
					if (msg.type === "hello") this.send({ type: "welcome", version: 1, session_id: "abc" });
				}
			});
		});
		await new Promise<void>((r) => this.server?.listen(path, r));
	}

	/** Charge une instance de l'extension, comme Pi au démarrage ou après /reload. */
	async load(reason = "startup"): Promise<void> {
		this.handlers.clear();
		const n = this.of("hello").length;
		const api = {
			on: (name: string, fn: (e: unknown, ctx: unknown) => unknown) => this.handlers.set(name, [...(this.handlers.get(name) ?? []), fn]),
			events: {
				emit: (c: string, d: unknown) => this.bus.get(c)?.forEach((fn) => fn(d)),
				on: (c: string, fn: (d: unknown) => void) => {
					const set = this.bus.get(c) ?? new Set();
					this.bus.set(c, set.add(fn));
					return () => set.delete(fn);
				},
			},
			registerTool: (t: { name: string }) => this.tools.push(t),
			getAllTools: () => this.tools,
			registerCommand: (name: string, o: { handler: (args: string, ctx: unknown) => Promise<void> }) => this.commands.set(name, o.handler),
			getCommands: () => [{ name: "stats", source: "extension" }, ...[...this.commands.keys()].map((name) => ({ name, source: "extension" }))],
			// Comme Pi : une commande d'extension s'exécute sans événement d'entrée.
			sendUserMessage: (content: unknown, options: { expandPromptTemplates?: boolean }) => {
				this.sent.push({ content, options });
				const run = options.expandPromptTemplates && typeof content === "string" ? this.commands.get(content.slice(1)) : undefined;
				if (run) void run("", { reload: () => this.reload() });
				else if (!options.expandPromptTemplates) void this.fire("input", { text: content, source: "extension" });
			},
			sendMessage: (m: { customType: string; content: string; details: unknown }) => this.told.push(m),
			getSessionName: () => this.title,
			// Comme Pi : l'événement suit, sans être attendu.
			setSessionName: (name: string) => {
				this.title = name;
				void this.fire("session_info_changed", { name });
			},
			getThinkingLevel: () => "off",
			setModel: (m: unknown) => this.setModel(m),
		};
		teskatl(api as unknown as ExtensionAPI);
		await this.fire("session_start", { reason });
		await this.until(() => this.of("hello").length > n);
	}

	async fire(name: string, e: unknown = {}): Promise<void> {
		for (const fn of this.handlers.get(name) ?? []) await fn(e, this.ctx);
	}

	emit(channel: string, data: unknown): void {
		for (const fn of this.bus.get(channel) ?? []) fn(data);
	}

	send(msg: object): void {
		this.socket?.write(`${JSON.stringify(msg)}\n`);
	}

	of(type: string): Line[] {
		return this.lines.filter((l) => l.type === type);
	}

	events(kind: string): Event[] {
		return this.lines.flatMap((l) => (l.event?.kind === kind ? [l.event] : []));
	}

	async until(ok: () => boolean): Promise<void> {
		for (let i = 0; i < 200 && !ok(); i++) await new Promise((r) => setTimeout(r, 10));
		assert.ok(ok(), `rien après deux secondes : ${this.lines.map((l) => l.event?.kind ?? l.type).join(", ")}`);
	}

	async turn(id: string): Promise<void> {
		const message = { role: "assistant", content: [{ type: "text", text: id }], timestamp: Date.now() };
		await this.fire("agent_start");
		await this.fire("message_start", { message });
		await this.fire("message_end", { message });
		await this.fire("agent_settled", { aborted: false });
	}

	async close(): Promise<void> {
		await this.fire("session_shutdown", { reason: "quit" });
		this.socket?.destroy();
		this.server?.close();
		rmSync(this.dir, { recursive: true, force: true });
	}
}

describe("extension", () => {
	const env = { ...process.env };
	let bench: Bench;
	const start = async () => {
		bench = new Bench();
		await bench.open();
		await bench.load();
		return bench;
	};
	afterEach(async () => {
		await bench.close();
		process.env = { ...env };
	});

	it("ne réutilise pas ses identifiants après un rechargement", async () => {
		const b = await start();
		await b.turn("un");
		await b.until(() => b.events("turn_ended").length === 1);
		await b.fire("session_shutdown", { reason: "reload" });
		await b.load("reload");
		await b.turn("deux");
		await b.until(() => b.events("turn_ended").length === 2);
		for (const [kind, field] of [["turn_started", "turn_id"], ["message_started", "message_id"]] as const) {
			const ids = b.events(kind).map((e) => e[field]);
			assert.equal(ids.length, 2, kind);
			assert.notEqual(ids[0], ids[1], kind);
		}
	});

	it("déclare les questions dès que l'agent en pose, même si l'outil est venu après la connexion", async () => {
		const b = await start();
		assert.ok(!(b.of("hello")[0].capabilities as string[]).includes("questions"));
		b.tools.push({ name: "ask_user_question" });
		b.emit(Channels.prompt, { toolCallId: "c1", questions: [{ question: "Quoi ?", options: [] }] });
		await b.until(() => b.events("question_asked").length === 1);
		const order = b.lines.flatMap((l) => (l.event ? [l.event] : []));
		const declared = order.findIndex((e) => e.capabilities?.includes("questions"));
		assert.ok(declared >= 0 && declared < order.findIndex((e) => e.kind === "question_asked"), "capacité absente avant la question");
	});

	it("change de modèle malgré un échec précédent, avec l'origine de l'appareil", async () => {
		const b = await start();
		const works = b.setModel;
		b.setModel = async () => {
			throw new Error("panne");
		};
		b.send({ type: "set_model", command_id: "m1", model: "acme/small", origin: { kind: "client", client: "Pixel" } });
		await b.until(() => b.of("command_ack").length === 1);
		b.setModel = works;
		b.send({ type: "set_model", command_id: "m2", model: "acme/small", origin: { kind: "client", client: "Pixel" } });
		await b.until(() => b.of("command_ack").length === 2);
		assert.deepEqual(b.of("command_ack").map((a) => a.status), ["rejected", "accepted"]);
		const [ev] = b.events("session_updated");
		assert.equal(ev.model, "acme/small");
		assert.deepEqual(ev.origin, { kind: "client", client: "Pixel", command_id: "m2" });
		assert.ok(!ev.capabilities?.includes("images"));
	});

	it("renomme la session à la demande d'un client, ou suit le terminal", async () => {
		const b = await start();
		b.send({ type: "set_title", command_id: "t1", title: "Refonte", origin: { kind: "client", client: "Pixel" } });
		await b.until(() => b.of("command_ack").length === 1);
		assert.equal(b.of("command_ack")[0].status, "accepted");
		b.title = "Menu";
		await b.fire("session_info_changed", { name: "Menu" });
		await b.until(() => b.events("session_updated").length === 2);
		assert.deepEqual(
			b.events("session_updated").map((e) => [e.title, e.origin]),
			[
				["Refonte", { kind: "client", client: "Pixel", command_id: "t1" }],
				["Menu", { kind: "local_ui" }],
			],
		);
	});

	const ask = (b: Bench, id: string, text: string) => b.send({ type: "prompt", command_id: id, content: [{ type: "text", text }] });

	it("recharge Pi à la demande d'un client, et l'accuse avant de partir", async () => {
		const b = await start();
		ask(b, "r1", "/reload");
		await b.until(() => b.of("hello").length === 2);
		const ack = b.lines.findIndex((l) => l.type === "command_ack");
		const bye = b.lines.findIndex((l) => l.type === "bye");
		assert.equal(b.lines[ack].status, "accepted");
		assert.ok(ack < bye && b.lines[bye].reason === "reload");
		const [shown] = b.events("message_ended");
		assert.deepEqual(shown.content, [{ type: "text", text: "/reload" }]);
		assert.deepEqual(shown.origin, { kind: "client", command_id: "r1" });
		// L'instance suivante marche, et peut recharger à son tour.
		ask(b, "r2", "/reload");
		await b.until(() => b.of("hello").length === 3);
		assert.deepEqual(b.of("command_ack").map((a) => [a.command_id, a.status]), [["r1", "accepted"], ["r2", "accepted"]]);
	});

	it("ne recharge pas Pi pendant un tour, ni quand Pi refuse", async () => {
		const b = await start();
		await b.fire("agent_start");
		ask(b, "r0", "/teskatl-reload");
		ask(b, "r1", "/reload");
		await b.until(() => b.of("command_ack").length === 2);
		assert.equal(b.sent.length, 0);
		await b.fire("agent_settled", { aborted: false });
		b.reload = async () => {};
		ask(b, "r2", "/reload");
		await b.until(() => b.of("command_ack").length === 3);
		b.reload = async () => {
			throw new Error("panne");
		};
		ask(b, "r3", "/reload");
		await b.until(() => b.of("command_ack").length === 4);
		assert.deepEqual(b.of("command_ack").map((a) => a.code), ["agent_busy", "agent_busy", "agent_rejected", "agent_rejected"]);
		assert.equal(b.of("bye").length, 0);
		assert.equal(b.events("message_ended").length, 0);
	});

	it("refuse un rechargement que la fermeture de la session devance", async () => {
		const b = await start();
		b.reload = () => new Promise(() => {});
		ask(b, "r1", "/reload");
		await b.until(() => b.sent.length === 1);
		// Un second attend l'issue du premier.
		ask(b, "r2", "/reload");
		await b.until(() => b.of("command_ack").length === 1);
		await b.fire("session_shutdown", { reason: "quit" });
		await b.until(() => b.of("bye").length === 1);
		assert.deepEqual(b.of("command_ack").map((a) => [a.command_id, a.code]), [["r2", "agent_busy"], ["r1", "agent_rejected"]]);
	});

	it("lance une commande de shell, que l'agent lit sans y répondre", async () => {
		const b = await start();
		ask(b, "s1", "!pwd; echo raté >&2; exit 3");
		await b.until(() => b.events("turn_ended").length === 1);
		assert.equal(b.of("command_ack")[0].status, "accepted");
		assert.equal(b.sent.length, 0);
		assert.deepEqual(b.events("message_ended")[0].origin, { kind: "client", command_id: "s1" });
		const [call] = b.events("tool_call_ended");
		assert.equal(call.tool_call?.status, "failed");
		assert.match(call.tool_call?.output ?? "", /tk-ext-[\s\S]*raté\n\[code de sortie 3\]$/);
		assert.equal(b.told.length, 1);
		assert.match(b.told[0].content, /\$ pwd;[\s\S]*code de sortie 3/);

		// L'historique redonne les mêmes clés : rien n'apparaît deux fois.
		const entry = { type: "custom_message", id: "e1", display: true, ...b.told[0] };
		const keys = (events: Event[]) => events.map((e) => `${e.kind} ${e.key}`);
		const live = b.lines.flatMap((l) => (l.event?.key ? [l.event] : []));
		const past = historyEvents([JSON.parse(JSON.stringify(entry))]);
		assert.deepEqual(keys(past), keys(live));
		assert.deepEqual(past[0].origin, { kind: "client", command_id: "s1" });

		ask(b, "s2", "!!echo discret");
		await b.until(() => b.events("turn_ended").length === 2);
		assert.equal(b.told.length, 1);
	});

	it("n'accuse qu'une fois une commande dont la sortie n'entre pas dans la conversation", async () => {
		const b = await start();
		b.told.push = () => {
			throw new Error("panne");
		};
		ask(b, "s1", "!true");
		await b.until(() => b.events("turn_ended").length === 1);
		ask(b, "c1", "/stats");
		await b.until(() => b.of("command_ack").length === 2);
		assert.deepEqual(b.of("command_ack").map((a) => [a.command_id, a.status]), [["s1", "accepted"], ["c1", "accepted"]]);
	});

	it("interrompt une commande de shell sans toucher à l'agent", async () => {
		const b = await start();
		let aborted = 0;
		b.ctx.abort = () => aborted++;
		ask(b, "s1", "!echo prêt; sleep 60");
		await b.until(() => b.events("tool_call_updated").length === 1);
		b.send({ type: "cancel", command_id: "x", turn_id: b.events("turn_started")[0].turn_id });
		await b.until(() => b.events("turn_ended").length === 1);
		assert.equal(b.events("turn_ended")[0].stop_reason, "cancelled");
		assert.equal(b.events("tool_call_ended")[0].tool_call?.output, "prêt\n[interrompue]");
		assert.equal(aborted, 0);
	});

	it("garde une commande de shell interruptible quand un tour passe", async () => {
		const b = await start();
		ask(b, "s1", "!sleep 0.5; echo fini");
		await b.until(() => b.events("tool_call_started").length === 1);
		await b.turn("un");
		await b.until(() => b.events("tool_call_ended").length === 1 && b.events("turn_ended").length === 3);
		assert.deepEqual(b.events("turn_ended").map((e) => e.stop_reason), ["end_turn", "end_turn", "end_turn"]);
		// Elle finit dans le tour où elle a commencé.
		assert.equal(b.events("tool_call_ended")[0].turn_id, b.events("turn_started")[0].turn_id);
	});

	it("exécute une commande d'extension", async () => {
		const b = await start();
		ask(b, "c1", "/stats semaine");
		await b.until(() => b.of("command_ack").length === 1);
		assert.deepEqual(b.sent, [{ content: "/stats semaine", options: { deliverAs: "followUp", expandPromptTemplates: true } }]);
		assert.equal(b.events("message_ended").length, 1);
	});
});
