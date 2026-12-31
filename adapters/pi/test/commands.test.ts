import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, describe, it } from "node:test";
import { BUILTIN, resolveCommand, type PiCommand } from "../src/commands.ts";
import { PromptHandler } from "../src/prompts.ts";
import type { CommandAck, Content, Event } from "../src/protocol.ts";
import { Translator } from "../src/translate.ts";

const dir = mkdtempSync(join(tmpdir(), "tk-cmd-"));
after(() => rmSync(dir, { recursive: true, force: true }));

function template(name: string, body: string): PiCommand {
	const path = join(dir, `${name}.md`);
	writeFileSync(path, body);
	return { name, source: "prompt", sourceInfo: { path } };
}

const commands: PiCommand[] = [
	{ name: "stats", source: "extension" },
	{ name: "skill:unslop", source: "skill" },
	template("revue", "---\ndescription: x\n---\nRelis $1, puis ${2:-tout}.\nMerci."),
	template("fixe", "Fais le point."),
	template("libre", "$@"),
];

const resolve = (text: string) => resolveCommand(text, () => commands);

describe("resolveCommand", () => {
	it("laisse passer ce qui n'est pas une commande", () => {
		for (const t of ["bonjour", "", "/", "/ x", "/home/moi/projet est vide", "/tmp", "/inconnue x", "voir /reload"]) assert.equal(resolve(t).kind, "text", t);
	});

	it("reconnaît les commandes intégrées, d'extension et /reload", () => {
		assert.equal(resolve(" /reload\n").kind, "reload");
		assert.deepEqual(resolve("/model acme/large"), { kind: "terminal", name: "model" });
		assert.deepEqual(resolve("/stats\nsemaine  passée "), { kind: "extension", text: "/stats semaine  passée" });
	});

	it("connaît toutes les commandes intégrées de Pi", async () => {
		// Module interne de Pi : à relire si une nouvelle version le déplace.
		const url = new URL("../node_modules/@earendil-works/pi-coding-agent/dist/core/slash-commands.js", import.meta.url);
		const { BUILTIN_SLASH_COMMANDS } = (await import(url.href)) as { BUILTIN_SLASH_COMMANDS: { name: string }[] };
		assert.deepEqual([...BUILTIN].sort(), BUILTIN_SLASH_COMMANDS.map((c) => c.name).sort());
	});

	it("traite la commande interne de rechargement comme /reload", () => {
		for (const t of ["/teskatl-reload", "/teskatl-reload:2", "/teskatl-reload x"]) assert.equal(resolve(t).kind, "reload", t);
	});

	it("ne lit pas les commandes pour un texte ordinaire", () => {
		const list = () => assert.fail("liste lue");
		for (const t of ["bonjour", "/home/moi est vide".slice(1), "/new", "/reload"]) resolveCommand(t, list);
	});

	it("reconnaît le message d'un skill", () => {
		const c = resolve("/skill:unslop ce texte");
		assert.ok(c.kind === "expand");
		assert.equal(c.text, "/skill:unslop ce texte");
		const block = (args: string) => `<skill name="unslop" location="/s/SKILL.md">\nReferences are relative to /s.\n\nCorps\n</skill>${args}`;
		assert.ok(c.matches(block("\n\nce texte")));
		assert.ok(!c.matches(block("\n\nautre")));
		assert.ok(!c.matches(block("")));
		const bare = resolve("/skill:unslop");
		assert.ok(bare.kind === "expand" && bare.matches(block("")) && !bare.matches(block("\n\nce texte")));
	});

	it("reconnaît le message d'un modèle", () => {
		const c = resolve("/revue a.go");
		assert.ok(c.kind === "expand");
		assert.ok(c.matches("Relis a.go, puis tout.\nMerci."));
		assert.ok(c.matches("Relis , puis tout.\r\nMerci."));
		assert.ok(!c.matches("Relis a.go"));
		assert.ok(!c.matches("Autre chose"));
		const f = resolve("/fixe");
		assert.ok(f.kind === "expand" && f.matches("Fais le point.\n") && !f.matches("Fais le point. Vite"));
		// Sans texte fixe, rien ne permet de reconnaître le message.
		const l = resolve("/libre x");
		assert.ok(l.kind === "expand" && !l.matches("x"));
	});
});

function setup(list: () => PiCommand[] = () => commands) {
	const acks: CommandAck[] = [];
	const sent: { content: unknown; options: unknown }[] = [];
	const shown: Content[][] = [];
	const reloads: string[] = [];
	const tr = new Translator();
	const h = new PromptHandler({
		sendAck: (a) => acks.push(a),
		agent: { sendUserMessage: (content, options) => sent.push({ content, options }) },
		translator: tr,
		commands: { list, shell: () => assert.fail("pas une commande de shell"), show: (_id, c) => shown.push(c), reload: (id) => reloads.push(id) },
	});
	const say = (text: string, ...more: Content[]) => h.handle({ type: "prompt", command_id: "c1", content: [{ type: "text", text }, ...more] });
	return { h, tr, acks, sent, shown, reloads, say };
}

describe("PromptHandler, commandes", () => {
	it("n'envoie jamais au modèle une commande du terminal", () => {
		const { say, acks, sent } = setup();
		say("/new");
		assert.equal(acks[0].code, "terminal_only");
		assert.equal(sent.length, 0);
	});

	it("refuse une commande quand la liste est illisible", () => {
		const { say, acks, sent } = setup(() => {
			throw new Error("panne");
		});
		say("/stats");
		assert.deepEqual(acks.map((a) => a.code), ["agent_rejected"]);
		say("bonjour");
		assert.deepEqual(sent.map((x) => x.content), ["bonjour"]);
	});

	it("garde les sauts de ligne des arguments", () => {
		const { say, sent } = setup();
		say("/stats un\ndeux");
		assert.equal(sent[0].content, "/stats un\ndeux");
	});

	it("exécute une commande d'extension et la montre", () => {
		const { say, acks, sent, shown } = setup();
		say("/stats x");
		assert.deepEqual(sent, [{ content: "/stats x", options: { deliverAs: "followUp", expandPromptTemplates: true } }]);
		assert.deepEqual(shown, [[{ type: "text", text: "/stats x" }]]);
		assert.deepEqual(acks, [{ type: "command_ack", command_id: "c1", status: "accepted" }]);
	});

	it("refuse une pièce jointe à une commande qui n'en prend pas", () => {
		const { say, acks, sent, reloads } = setup();
		const file: Content = { type: "file", file: { id: "f", name: "a", size: 1 } };
		say("/stats", file);
		say("/reload", file);
		assert.deepEqual(acks.map((a) => a.code), ["bad_request", "bad_request"]);
		assert.equal(sent.length + reloads.length, 0);
		say("/reload");
		assert.deepEqual(reloads, ["c1"]);
	});

	it("relie un skill à sa commande et montre la commande", () => {
		const { h, tr, say, acks, sent } = setup();
		say("/skill:unslop ce texte");
		assert.deepEqual(sent[0].options, { deliverAs: "followUp", expandPromptTemplates: true });
		h.onInput("/skill:unslop ce texte", "extension");
		assert.equal(acks[0].status, "accepted");
		const user = (text: string) => ({ role: "user" as const, content: text });
		const message = user('<skill name="unslop" location="/s/SKILL.md">\nCorps\n</skill>\n\nce texte');
		const started = tr.messageStart(message).find((e: Event) => e.kind === "message_started");
		const [ended] = tr.messageEnd(message);
		for (const e of [started, ended]) assert.deepEqual(e?.content, [{ type: "text", text: "/skill:unslop ce texte" }]);
		assert.deepEqual(started?.origin, { kind: "client", command_id: "c1" });
	});

	it("ne demande pas à Pi de développer un texte ordinaire", () => {
		const { say, sent } = setup();
		say("/home/moi/projet est vide");
		assert.deepEqual(sent, [{ content: "/home/moi/projet est vide", options: { deliverAs: "followUp" } }]);
	});
});
