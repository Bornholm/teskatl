// Le câblage du mod, contre un faux Claude Code et un faux pont.

import assert from "node:assert/strict";
import { beforeEach, test } from "node:test";

type Hook = ($: any, e: any, next: any) => any;

/** Un processus tenu ouvert : ce qu'il reçoit, et ce qu'il écrit. */
class Child {
	readonly sent: any[] = [];
	private readonly pieces: any[] = [];
	private waiting: ((p: any) => void) | undefined;
	closed = false;
	write(piece: any): void {
		if (this.waiting) this.waiting(piece);
		else this.pieces.push(piece);
		this.waiting = undefined;
	}
	/** Le pont transmet un message. */
	say(m: object): void {
		this.write({ stream: "stdout", text: `${JSON.stringify(m)}\n` });
	}
	read(): Promise<any> {
		const p = this.pieces.shift();
		return p ? Promise.resolve(p) : new Promise((ok) => (this.waiting = ok));
	}
	close(): void {
		this.closed = true;
		this.write({ exit: { code: 0 } });
	}
}

let hooks: Map<string, Hook>;
let children: Child[];
let session: string;
let status: (string | undefined)[];
let runs: { argv: string[]; stdin: string }[];
let env: Record<string, string>;
/** Réponse à la prochaine instruction. */
let submit: (p: any) => Promise<any>;
let commands: any[];
let aborted: string[];
let tools: any[];
let appended: any[];
let manifest: string;
let model: string;
/** Ce que répond /effort. */
let effort: (level: string) => string;

const $ = {
	plugin: { name: "teskatl", root: "/mod" },
	fs: { read: async (p: string) => (assert.equal(p, "/mod/.claude-plugin/plugin.json"), manifest) },
	env: { get: async (n: string) => env[n] },
	session: { id: async () => session, model: async () => model, cwd: async () => "/travail", version: async () => ({ version: "2" }), append: async ({ message }: any) => void appended.push(message), messages: async () => [{ role: "user", text: "avant", uuid: "h1", toolUses: [] }] },
	process: {
		open: async ({ argv }: any) => {
			if (argv[0] === "absent") throw new Error("ENOENT");
			const token = new Child();
			children.push(token);
			return { token };
		},
		send: async ({ token, text }: any) => {
			if (token.closed) throw new Error("fermé");
			token.sent.push(...text.trimEnd().split("\n").map((l: string) => JSON.parse(l)));
		},
		end: async () => {},
		read: ({ token }: any) => token.read(),
		close: async ({ token }: any) => token.close(),
		run: async (argv: string[], { stdin }: any) => runs.push({ argv, stdin }),
	},
	clock: { sleep: (ms: number) => new Promise<void>((ok) => setTimeout(ok, ms).unref()) },
	ui: { status: (s?: string) => status.push(s), log: () => {} },
	prompt: { submit: (p: any) => submit(p) },
	command: { list: async () => [{ name: "cost" }], run: async (c: any) => {
			commands.push(c);
			if (c.command !== "effort") return { text: "3 centimes" };
			// Le verdict suit la fin de la commande.
			setImmediate(() => void output(effort(c.args)));
			return {};
		} },
	config: {
		list: async () => [{ key: "model", options: ["default", "sonnet", "fable"] }],
		set: async ({ key, value }: any) => {
			assert.equal(key, "model");
			if (value === "fable") return { deny: "non disponible" };
			model = `claude-${value}`;
			return { value };
		},
	},
	tool: { register: async (t: any) => void tools.push(t) },
	turn: { abort: async ({ turnId }: any) => void aborted.push(turnId) },
};

const fire = (event: string, e: object, next: (e: any) => any = async () => ({})): Promise<any> => (hooks.get(event) as Hook)($, e, next);
const settle = () => new Promise((ok) => setTimeout(ok, 5));
const bridge = () => children[0] as Child;
const sent = (type: string) => bridge().sent.filter((m) => m.type === type);
const start = async () => {
	await fire("session.start", { isInteractive: true });
	await settle();
};

let instance = 0;
/** Une commande du terminal écrit sa sortie. */
const output = (text: string) => fire("session.append", { door: "command", uuid: "u", message: { type: "user", content: [{ type: "text", text: `<local-command-stdout>${text}</local-command-stdout>` }] } });

beforeEach(async () => {
	[hooks, children, session, status, runs, env, commands, aborted, tools, appended] = [new Map(), [], "s1", [], [], { HOME: "/moi", SHELL: "/bin/zsh" }, [], [], [], []];
	submit = async () => ({});
	manifest = '{"version":"0.5.0"}';
	model = "modele";
	effort = (level) => `Set effort level to ${level} (saved as your default for new sessions)`;
	// L'état du mod vit dans son module : un module neuf par essai.
	const { register } = await import(`../hooks/register.ts?${++instance}`);
	register((event: string, matcher: { tool: string } | Hook, hook?: Hook) => {
		const name = typeof matcher === "function" ? event : `${event} ${matcher.tool}`;
		assert.ok(!hooks.has(name), `${name} en double`);
		hooks.set(name, hook ?? (matcher as Hook));
	});
});

test("annonce puis historique", async () => {
	await start();
	assert.deepEqual(
		bridge().sent.map((m) => m.type),
		["hello", "history"],
	);
	assert.equal(bridge().sent[0].agent_session_id, "s1");
	bridge().say({ type: "bridge", state: "held", message: "service arrêté" });
	bridge().say({ type: "bridge", state: "connected" });
	await settle();
	assert.deepEqual(status, ["service arrêté", undefined]);
});

test("la version annoncée est celle du chargement", async () => {
	await start();
	manifest = '{"version":"0.6.0"}';
	session = "s2";
	await fire("session.load", {}, async () => ({ id: "s2" }));
	await settle();
	assert.deepEqual(
		sent("hello").map((m) => m.adapter_version),
		["0.5.0", "0.5.0"],
	);
});

test("version illisible", async () => {
	manifest = "";
	await start();
	assert.equal(sent("hello").length, 1);
	assert.equal(sent("hello")[0].adapter_version, undefined);
});

test("sessions non suivies", async () => {
	await fire("session.start", { isInteractive: false });
	env.TESKATL_DISABLE = "1";
	await start();
	assert.equal(children.length, 0);
	env = { TESKATL_BIN: "absent" };
	await start();
	assert.deepEqual(status, ["commande teskatl introuvable"]);
	assert.deepEqual(await fire("classic.PermissionRequest", { tool_name: "Bash", tool_input: {} }), {});
	assert.equal(children.length, 0, "sans pont, le terminal décide seul");
});

test("commandes de shell", async () => {
	await start();
	const run = async (id: string, text: string) => {
		bridge().say({ type: "prompt", command_id: id, content: [{ type: "text", text }] });
		await settle();
		return children.at(-1) as Child;
	};
	const last = (kind: string) => sent("event").map((m) => m.event).filter((e) => e.kind === kind).at(-1);
	const make = await run("a", "!make");
	assert.equal(sent("command_ack").at(-1).status, "accepted");
	make.write({ stream: "stderr", text: "\x1b[31mraté\x1b[0m\n" });
	make.write({ exit: { code: 2 } });
	await settle();
	assert.deepEqual([last("tool_call_ended").tool_call.status, last("tool_call_ended").tool_call.output], ["failed", "raté\n[code de sortie 2]"]);
	assert.equal(last("turn_ended").stop_reason, "end_turn");
	assert.deepEqual(appended.map((m) => m.type), ["system", "user"]);
	assert.match(appended[1].content[0].text, /\$ make\nraté/);

	// Le terminal la montre, l'agent n'en sait rien.
	(await run("b", "!!date")).write({ exit: { code: 0 } });
	await settle();
	assert.deepEqual(appended.slice(2).map((m) => m.type), ["system"]);

	// Interrompre ne touche pas à l'agent, qui est libre.
	const server = await run("c", "!npm start");
	bridge().say({ type: "cancel", command_id: "x", turn_id: last("turn_started").turn_id });
	await settle();
	assert.ok(server.closed);
	assert.deepEqual([last("turn_ended").stop_reason, last("tool_call_ended").tool_call.output, aborted], ["cancelled", "[interrompue]", []]);

	// Un tour passe pendant une commande : elle finit dans le sien.
	const slow = await run("e", "!make");
	const own = last("turn_started").turn_id;
	await fire("turn.start", { turnId: "t", text: "salut" });
	await fire("turn.complete", { turnId: "t", reason: "answer" });
	assert.notEqual(last("turn_started").turn_id, "t", "la commande reste interruptible");
	slow.write({ exit: { code: 0 } });
	await settle();
	assert.equal(last("tool_call_ended").turn_id, own);
	assert.equal(last("turn_ended").turn_id, last("turn_started").turn_id);

	// Une autre conversation arrête celles de la précédente.
	const orphan = await run("d", "!npm start");
	await fire("session.load", {}, async () => ((session = "s2"), { id: "s2" }));
	assert.ok(orphan.closed);
});

test("instructions", async () => {
	await start();
	const prompts: any[] = [];
	submit = async (p) => (prompts.push(p), {});
	const say = async (id: string, text: string, delivery?: string) => {
		bridge().say({ type: "prompt", command_id: id, content: [{ type: "text", text }], delivery });
		await settle();
		return sent("command_ack").at(-1);
	};
	assert.equal((await say("a", "salut", "steer")).status, "accepted");
	assert.deepEqual(prompts[0], { text: "salut", asUser: true }, "sans tour, rien à réorienter");
	await fire("turn.start", { turnId: "t", text: "salut" });
	await say("b", "plutôt", "steer");
	assert.equal(prompts[1].wait, false);
	submit = async () => ({ drop: "the session was stopped and nobody has sent input since" });
	const refused = await say("c", "encore");
	assert.equal(refused.status, "rejected");
	assert.equal(refused.code, "terminal_input_required");
	await say("d", "/cost détail");
	assert.deepEqual(commands, [{ command: "cost", args: "détail" }]);
	submit = async (p) => (prompts.push(p), {});
	await say("e", "/tmp/fichier");
	assert.equal(prompts.at(-1).text, "/tmp/fichier");

	const file = { id: "f1", name: "ecran.png", size: 3, mime_type: "image/png" };
	const join = async (id: string, text: string) => {
		bridge().say({ type: "prompt", command_id: id, content: [{ type: "text", text }, { type: "file", file: { ...file, path: "/travail/.teskatl/inbox/ecran.png" } }] });
		await settle();
		return sent("command_ack").at(-1);
	};
	assert.equal((await join("f", "/cost")).code, "bad_request");
	assert.equal((await join("g", "regarde")).status, "accepted");
	const said = "regarde\n[Image jointe, à lire : /travail/.teskatl/inbox/ecran.png]";
	assert.equal(prompts.at(-1).text, said);
	await fire("session.append", { door: "prompt", uuid: "u1", message: { type: "user", content: [{ type: "text", text: said }] } });
	assert.deepEqual(sent("event").at(-1).event.content, [
		{ type: "text", text: "regarde" },
		{ type: "file", file },
	]);
});

test("interruption", async () => {
	await start();
	await fire("turn.start", { turnId: "t", text: "" });
	bridge().say({ type: "cancel", command_id: "a", turn_id: "autre" });
	bridge().say({ type: "cancel", command_id: "b", turn_id: "t" });
	await settle();
	assert.deepEqual(aborted, ["t"]);
	assert.deepEqual(
		sent("command_ack").map((a) => [a.command_id, a.status]),
		[
			["a", "rejected"],
			["b", "accepted"],
		],
	);
});

test("approbation", async () => {
	await start();
	const e = { tool_name: "Bash", tool_input: { command: "ls" } };
	for (const [decision, behavior] of [
		["accept", "allow"],
		["deny", "deny"],
	] as const) {
		const answer = fire("classic.PermissionRequest", e);
		await settle();
		const { id } = sent("approval_request").at(-1).approval;
		bridge().say({ type: "approval_reply", command_id: id, approval_id: id, decision });
		assert.equal((await answer).decision.behavior, behavior);
		await settle();
		assert.ok((children.at(-1) as Child).closed, "l'attente est libérée");
		bridge().say({ type: "approval_reply", command_id: `${id}-tard`, approval_id: id, decision });
		await settle();
		assert.equal(sent("command_ack").at(-1).code, "approval_resolved");
	}
	const n = children.length;
	const settled = { decision: { behavior: "deny" } };
	assert.equal(await fire("classic.PermissionRequest", e, async () => settled), settled, "un hook de la personne a décidé");
	assert.deepEqual(await fire("classic.PermissionRequest", { tool_name: "AskUserQuestion", tool_input: {} }), {});
	assert.equal(children.length, n);
	// Le pont s'arrête : la demande revient au terminal seul.
	const answer = fire("classic.PermissionRequest", e);
	await settle();
	bridge().close();
	assert.deepEqual(await answer, {});
	await settle();
	assert.ok(children.every((c) => c.closed));
});

test("questions", async () => {
	await start();
	const tool_input = { questions: [{ question: "Couleur ?", options: [{ label: "Rouge" }, { label: "Vert" }] }] };
	const ask = async () => {
		const answer = fire("classic.PermissionRequest", { tool_name: "AskUserQuestion", tool_input });
		await settle();
		return { answer, id: sent("event").at(-1).event.questionnaire.id };
	};
	const reply = async (id: string, more: object) => {
		bridge().say({ type: "question_reply", command_id: "a", questionnaire_id: id, origin: { client: "Pixel" }, ...more });
		await settle();
		return sent("command_ack").at(-1);
	};
	const last = () => sent("event").at(-1).event.questionnaire.resolution;

	let { answer, id } = await ask();
	assert.equal((await reply(id, { answers: [{ question: 0, options: [1] }] })).status, "accepted");
	assert.deepEqual((await answer).decision, { behavior: "allow", updatedInput: { ...tool_input, answers: { "Couleur ?": "Vert" } } });
	assert.deepEqual([last().outcome, last().decided_by.client], ["answered", "Pixel"]);
	assert.equal((await reply(id, { decline: true })).code, "question_closed");

	({ answer, id } = await ask());
	await reply(id, { decline: true, note: "plus tard" });
	const { decision } = await answer;
	assert.equal(decision.behavior, "deny");
	assert.match(decision.message, /plus tard/);

	// Répondu au terminal : le hook ne décide rien.
	await fire("tool.check", { tool_use_id: "t1", tool: "AskUserQuestion", input: tool_input }, async () => ({ decision: "ask" }));
	({ answer, id } = await ask());
	await fire("tool.call", { tool: "AskUserQuestion", tool_use_id: "t1", ...tool_input }, async () => ({ result: { answers: { "Couleur ?": "Rouge" } } }));
	assert.deepEqual(await answer, {});
	await settle();
	assert.deepEqual(last(), { outcome: "answered", answers: [{ question: 0, options: [0] }], decided_by: { kind: "local_ui" } });
	assert.ok(!sent("event").some((m) => m.event.kind.startsWith("local_prompt")));

	// Une forme inconnue se répond au terminal, qui est annoncé.
	await fire("tool.call", { tool: "AskUserQuestion", tool_use_id: "t2" }, () => fire("classic.PermissionRequest", { tool_name: "AskUserQuestion", tool_input: {} }));
	await settle();
	assert.deepEqual(sent("event").slice(-2).map((m) => m.event.kind), ["local_prompt_opened", "local_prompt_closed"]);

	({ answer } = await ask());
	bridge().close();
	assert.deepEqual(await answer, {});
	await settle();
	assert.ok(children.every((c) => c.closed));
});

test("modèle et raisonnement", async () => {
	await start();
	const last = () => sent("event").at(-1).event;
	const ask = async (type: string, more: object) => {
		bridge().say({ type, command_id: "a", origin: { client: "Pixel" }, ...more });
		await settle();
		const { status, code } = sent("command_ack").at(-1);
		return [status, code];
	};
	bridge().say({ type: "list_models", id: "m" });
	await settle();
	assert.deepEqual([sent("models")[0].id, sent("models")[0].models.map((m: any) => m.id)], ["m", ["modele", "default", "sonnet", "fable"]]);

	assert.deepEqual(await ask("set_model", { model: "sonnet" }), ["accepted", undefined]);
	assert.deepEqual([last().model, last().origin.client], ["claude-sonnet", "Pixel"]);
	assert.deepEqual(await ask("set_model", { model: "gpt" }), ["rejected", "unknown_model"]);
	assert.deepEqual(await ask("set_model", { model: "fable" }), ["rejected", "agent_rejected"]);
	assert.deepEqual(await ask("set_reasoning", { level: "low" }), ["rejected", "unknown_level"], "niveau pas encore connu");

	const step = (effort: string) => (hooks.get("turn.step") as Hook)($, { turnId: "t", model, effort }, async function* () {}).next();
	await step("medium");
	assert.deepEqual(await ask("set_reasoning", { level: "high" }), ["accepted", undefined]);
	assert.deepEqual(commands.at(-1), { command: "effort", args: "high" });
	assert.deepEqual([last().reasoning.level, last().origin.client], ["high", "Pixel"]);

	// Un refus de /effort n'est pas annoncé comme un changement.
	const n = sent("event").length;
	effort = () => "Couldn't set effort level: EACCES";
	assert.deepEqual(await ask("set_reasoning", { level: "low" }), ["rejected", "agent_rejected"]);
	assert.match(sent("command_ack").at(-1).message, /EACCES/);
	// Fixé par l'environnement : refusé sans attendre la fin du tour.
	const ran = commands.length;
	env.CLAUDE_CODE_EFFORT_LEVEL = "high";
	assert.deepEqual(await ask("set_reasoning", { level: "low" }), ["rejected", "agent_rejected"]);
	assert.match(sent("command_ack").at(-1).message, /CLAUDE_CODE_EFFORT_LEVEL/);
	assert.equal(commands.length, ran);
	assert.equal(sent("event").length, n);

	// Changés au terminal.
	await output("Set effort level to low (saved as your default for new sessions): Quick");
	model = "claude-haiku";
	await output("Set model to `Haiku` and saved as your default for new sessions");
	await settle();
	assert.deepEqual([last().model, last().reasoning.level, last().origin.kind], ["claude-haiku", "low", "local_ui"]);

	bridge().say({ type: "prompt", command_id: "i", content: [{ type: "image", data: "x", mime_type: "image/png" }] });
	await settle();
	assert.equal(sent("command_ack").at(-1).code, "bad_request");
});

test("changements de conversation", async () => {
	await start();
	const load = async (id: string, e: object) => {
		await fire("session.load", e, async () => ((session = id), { id }));
		await settle();
		return [sent("bye").at(-1)?.reason, sent("hello").at(-1).link];
	};
	assert.deepEqual(await load("s2", { messages: [] }), ["new", { relation: "follows", agent_session_id: "s1" }]);
	assert.deepEqual(await load("s1", { id: "s1" }), ["resume", { relation: "resumes", agent_session_id: "s1" }]);
	assert.deepEqual(await load("s3", { messages: [{}] }), ["fork", { relation: "forks", agent_session_id: "s1" }]);
	const n = bridge().sent.length;
	await load("s3", { id: "s3", messages: [{}] });
	assert.equal(bridge().sent.length, n, "un retour en arrière garde la conversation");
});

test("nom de la conversation", async () => {
	await fire("classic.SessionStart", { source: "startup", session_title: "Menu" });
	await start();
	assert.equal(sent("hello")[0].title, "Menu");
	const row = (text: string) => ({ door: "command", uuid: "u", message: { type: "system", content: [{ type: "text", text }] } });
	await fire("session.append", row("<local-command-stdout>Session renamed to: Refonte du menu</local-command-stdout>"));
	await fire("classic.UserPromptSubmit", { prompt: "x", session_title: "Refonte du menu" });
	await fire("classic.UserPromptSubmit", { prompt: "x" });
	bridge().say({ type: "set_title", command_id: "a", title: "Été", origin: { client: "Pixel" } });
	await settle();
	assert.deepEqual(commands, [{ command: "rename", args: "Été" }]);
	assert.equal(sent("command_ack").at(-1).status, "accepted");
	assert.deepEqual(
		sent("event").map(({ event }) => [event.title, event.origin.kind, event.origin.client]),
		[
			["Refonte du menu", "local_ui", undefined],
			["Été", "client", "Pixel"],
		],
	);
	// SessionStart passe pendant session.load, avant l'annonce.
	// La ligne du terminal peut précéder la fin de la commande.
	const run = $.command.run;
	$.command.run = async (c: any) => (await fire("session.append", row(`<local-command-stdout>Session renamed to: ${c.args}</local-command-stdout>\n`)), { text: "" });
	bridge().say({ type: "set_title", command_id: "b", title: "Hiver", origin: { client: "Pixel" } });
	await settle();
	$.command.run = run;
	assert.deepEqual([sent("event").at(-1).event.title, sent("event").at(-1).event.origin.command_id], ["Hiver", "b"]);
	const n = sent("event").length;
	const load = async (id: string, session_title?: string) => {
		await fire("session.load", { id }, async () => {
			await fire("classic.SessionStart", { session_id: id, session_title });
			session = id;
			return { id };
		});
		await settle();
		return sent("hello").at(-1).title;
	};
	assert.equal(await load("s2", "Ancienne"), "Ancienne");
	assert.equal(await load("s3"), undefined);
	assert.equal(sent("event").length, n);
	await fire("classic.SessionStart", { session_id: "s3", session_title: "Tardif" });
	await settle();
	assert.equal(sent("event").at(-1).event.title, "Tardif");
});

test("fichiers envoyés aux clients", async () => {
	const tool = "tool.run mcp__teskatl__send_to_phone";
	assert.match((await fire(tool, { path: "a" })).deny, /ne suit pas/);
	await start();
	assert.deepEqual(tools.map((t) => t.name), ["send_to_phone"]);
	const answer = (more: object) => bridge().say({ type: "file_offer_result", offer_id: sent("file_offer").at(-1).offer_id, ...more });

	let call = fire(tool, { path: "out/capture.png", note: "La liste" });
	await settle();
	const { offer_id, ...rest } = sent("file_offer")[0];
	assert.deepEqual(rest, { type: "file_offer", path: "/travail/out/capture.png", size: 0, caption: "La liste" });
	answer({ status: "accepted", file: { id: "f", name: "capture.png", size: 12 } });
	assert.match((await call).result, /capture\.png envoyé \(12 octets\)/);

	call = fire(tool, { path: "/absent" });
	await settle();
	assert.equal(sent("file_offer")[1].path, "/absent");
	answer({ status: "rejected", code: "unknown_file", message: "fichier introuvable" });
	assert.deepEqual(await call, { deny: "Fichier non envoyé : fichier introuvable" });
	assert.match((await fire(tool, { path: " " })).deny, /vide/);

	// SendUserFile garde son résultat, quoi qu'il arrive au fichier.
	const done = { result: { files: [] } };
	assert.equal(await fire("tool.run", { tool: "SendUserFile", files: ["b.txt"], caption: "b" }, async () => done), done);
	await settle();
	assert.equal(sent("file_offer")[2].path, "/travail/b.txt");
	answer({ status: "rejected", message: "non" });
	for (const r of [{ deny: "non" }, { result: "", isError: true }]) await fire("tool.run", { tool: "SendUserFile", files: ["c"] }, async () => r);
	assert.equal(sent("file_offer").length, 3, "un envoi raté ne part pas");

	// Le pont s'arrête pendant l'offre.
	call = fire(tool, { path: "d" });
	await settle();
	bridge().close();
	assert.match((await call).deny, /arrêté/);
});

test("fin de session", async () => {
	await start();
	for (const reason of ["clear", "resume"]) await fire("session.end", { reason });
	assert.equal(runs.length, 0);
	bridge().close();
	await settle();
	await fire("session.end", { reason: "prompt_input_exit" });
	assert.deepEqual(runs[0]?.argv, ["teskatl", "bridge", "--no-start"]);
	const [hello, bye] = (runs[0]?.stdin ?? "").trimEnd().split("\n").map((l) => JSON.parse(l));
	assert.equal(hello.agent_session_id, "s1");
	assert.deepEqual(bye, { type: "bye", reason: "closed" });
});
