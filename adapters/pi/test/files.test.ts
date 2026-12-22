import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, symlinkSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, it } from "node:test";
import { checkOffer, escapesDir, FileError, numberedName, placeInInbox, sanitizeName } from "../src/files.ts";
import { OfferManager } from "../src/offers.ts";
import { PromptHandler, type PiUserContent } from "../src/prompts.ts";
import type { CommandAck, Event, FileInfo, FileOffer } from "../src/protocol.ts";
import { Translator } from "../src/translate.ts";

const sha = (b: Buffer | string) => createHash("sha256").update(b).digest("hex");
const tmp = (p: string) => mkdtempSync(join(tmpdir(), p));

/** Fichier vérifié du démon, tel que le décrit un bloc file. */
function stored(content: string | Buffer, name: string, mime = "text/plain"): FileInfo {
	const dir = tmp("tk-store-");
	const path = join(dir, "f-1");
	writeFileSync(path, content);
	const b = Buffer.from(content);
	return { id: `f-${sha(b).slice(0, 8)}`, name, size: b.length, sha256: sha(b), mime_type: mime, path, state: "verified" };
}

describe("sanitizeName", () => {
	it("garde le nom de base et retire ce qui est dangereux", () => {
		assert.equal(sanitizeName("../../etc/passwd"), "passwd");
		assert.equal(sanitizeName("a\\b\\c.txt"), "c.txt");
		assert.equal(sanitizeName("x\u0000y.txt"), "xy.txt");
		assert.equal(sanitizeName(".."), "fichier");
		assert.equal(sanitizeName(""), "fichier");
		assert.equal(sanitizeName("dir/"), "fichier");
		const long = sanitizeName("a".repeat(500) + ".txt");
		assert.ok(Buffer.byteLength(long) <= 200 && long.endsWith(".txt"));
		assert.equal(numberedName("r.md", 2), "r (2).md");
		assert.equal(numberedName(".env", 1), ".env (1)");
	});
});

describe("placeInInbox", () => {
	it("dépose le fichier vérifié avec un .gitignore, sans écraser", async () => {
		const cwd = tmp("tk-cwd-");
		const f = stored("bonjour\n", "../../note.txt");
		const a = await placeInInbox(cwd, f);
		assert.equal(a.rel, join(".teskatl", "inbox", "note.txt"));
		assert.equal(readFileSync(a.abs, "utf8"), "bonjour\n");
		assert.match(readFileSync(join(cwd, ".teskatl", ".gitignore"), "utf8"), /^\*$/m);
		const b = await placeInInbox(cwd, f);
		assert.equal(b.rel, join(".teskatl", "inbox", "note (1).txt"));
		// Aucun fichier temporaire ne reste.
		assert.deepEqual(readdirSync(join(cwd, ".teskatl")).sort(), [".gitignore", "inbox"]);
	});

	it("refuse une copie dont l'empreinte diffère", async () => {
		const cwd = tmp("tk-cwd-");
		const f = { ...stored("abc", "a.txt"), sha256: sha("abd") };
		await assert.rejects(placeInInbox(cwd, f), (e: FileError) => e.code === "checksum_mismatch");
		assert.deepEqual(readdirSync(join(cwd, ".teskatl", "inbox")), []);
	});

	it("refuse une boîte de réception qui est un lien", async () => {
		const cwd = tmp("tk-cwd-");
		const elsewhere = tmp("tk-else-");
		symlinkSync(elsewhere, join(cwd, ".teskatl"));
		await assert.rejects(placeInInbox(cwd, stored("x", "x.txt")), (e: FileError) => e.code === "path_refused");
		assert.deepEqual(readdirSync(elsewhere), []);
	});
});

describe("placeInInbox et liens", () => {
	it("refuse une boîte de réception remplacée par un lien pendant le dépôt", async () => {
		const cwd = tmp("tk-cwd-");
		const elsewhere = tmp("tk-else-");
		const swap = () => {
			const inbox = join(cwd, ".teskatl", "inbox");
			renameSync(inbox, inbox + "-old");
			symlinkSync(elsewhere, inbox);
		};
		await assert.rejects(placeInInbox(cwd, stored("x", "x.txt"), { beforeLink: swap }), (e: FileError) => e.code === "path_refused");
		assert.deepEqual(readdirSync(elsewhere), []);
	});
});

describe("placeInInbox, copie temporaire", () => {
	it("refuse un .teskatl remplacé par un lien avant la copie", async () => {
		const cwd = tmp("tk-cwd-");
		const elsewhere = tmp("tk-else-");
		const swap = () => {
			const dot = join(cwd, ".teskatl");
			renameSync(dot, dot + "-old");
			symlinkSync(elsewhere, dot);
		};
		await assert.rejects(placeInInbox(cwd, stored("x", "x.txt"), { beforeTemp: swap }), (e: FileError) => e.code === "path_refused");
		assert.deepEqual(readdirSync(elsewhere), []);
	});

	it("retire les copies temporaires anciennes laissées par un arrêt", async () => {
		const cwd = tmp("tk-cwd-");
		await placeInInbox(cwd, stored("a", "a.txt"));
		const old = join(cwd, ".teskatl", ".incoming-ancien");
		const recent = join(cwd, ".teskatl", ".incoming-recent");
		writeFileSync(old, "x");
		writeFileSync(recent, "x");
		const past = new Date(Date.now() - 2 * 3600_000);
		utimesSync(old, past, past);
		await placeInInbox(cwd, stored("b", "b.txt"));
		const left = readdirSync(join(cwd, ".teskatl")).filter((n) => n.startsWith(".incoming-"));
		assert.deepEqual(left, [".incoming-recent"]);
	});
});

describe("checkOffer", () => {
	it("n'accepte qu'un fichier ordinaire du répertoire de travail, borné", async () => {
		const cwd = tmp("tk-cwd-");
		const outside = tmp("tk-out-");
		writeFileSync(join(outside, "secret"), "s");
		writeFileSync(join(cwd, "ok.txt"), "contenu");
		writeFileSync(join(cwd, "gros.bin"), Buffer.alloc(100));
		mkdirSync(join(cwd, "rep"));
		symlinkSync(join(outside, "secret"), join(cwd, "lien"));
		const ok = await checkOffer(cwd, "ok.txt");
		assert.equal(ok.size, 7);
		assert.equal(ok.sha256, sha("contenu"));
		const code = async (p: string, opts = {}) => {
			try {
				await checkOffer(cwd, p, opts);
				return "ok";
			} catch (e) {
				return (e as FileError).code;
			}
		};
		assert.equal(await code(join(outside, "secret")), "path_refused");
		assert.equal(await code("../" + outside.split("/").pop() + "/secret"), "path_refused");
		assert.equal(await code("lien"), "path_refused");
		assert.equal(await code("lien", { allowOutside: true }), "ok");
		assert.equal(await code("rep"), "not_regular_file");
		assert.equal(await code("absent"), "unknown_file");
		assert.equal(await code("gros.bin", { maxSize: 99 }), "file_too_large");
		assert.equal(await code(""), "bad_request");
	});

	it("voit qu'un chemin sort du répertoire de travail, liens compris", () => {
		const cwd = tmp("tk-cwd-");
		const outside = tmp("tk-out-");
		writeFileSync(join(outside, "secret"), "s");
		writeFileSync(join(cwd, "ok.txt"), "x");
		symlinkSync(join(outside, "secret"), join(cwd, "lien"));
		assert.equal(escapesDir(cwd, "ok.txt"), false);
		assert.equal(escapesDir(cwd, "absent.txt"), false);
		assert.equal(escapesDir(cwd, join(cwd, "ok.txt")), false);
		assert.equal(escapesDir(cwd, "lien"), true);
		assert.equal(escapesDir(cwd, join(outside, "secret")), true);
		assert.equal(escapesDir(cwd, "../x"), true);
	});
});

describe("OfferManager", () => {
	it("envoie l'offre et rend le fichier accepté", async () => {
		const cwd = tmp("tk-cwd-");
		writeFileSync(join(cwd, "r.md"), "# R");
		const sent: FileOffer[] = [];
		const m = new OfferManager({ send: (o) => (sent.push(o), true), connected: () => true, newId: () => "o1" });
		const p = m.offer(cwd, "r.md", " légende ");
		await new Promise((r) => setTimeout(r, 20));
		assert.equal(sent.length, 1);
		assert.equal(sent[0].caption, "légende");
		assert.equal(sent[0].sha256, sha("# R"));
		m.onResult({ type: "file_offer_result", offer_id: "o1", status: "accepted", file: { id: "f-1", name: "r.md", size: 3 } });
		assert.equal((await p).file.id, "f-1");
	});

	it("renvoie après reconnexion une offre restée sans résultat", async () => {
		const cwd = tmp("tk-cwd-");
		writeFileSync(join(cwd, "r.md"), "# R");
		const sent: FileOffer[] = [];
		const m = new OfferManager({ send: (o) => (sent.push(o), true), connected: () => true, newId: () => "o9" });
		const p = m.offer(cwd, "r.md");
		await new Promise((r) => setTimeout(r, 20));
		// Coupure : le résultat est perdu ; reconnexion : l'offre repart
		// sous le même identifiant, et le résultat rejoué la termine.
		m.resend();
		assert.equal(sent.length, 2);
		assert.deepEqual(sent[1], sent[0]);
		m.onResult({ type: "file_offer_result", offer_id: "o9", status: "accepted", file: { id: "f-9", name: "r.md", size: 3 } });
		assert.equal((await p).file.id, "f-9");
		m.resend();
		assert.equal(sent.length, 2);
	});

	it("n'envoie pas une offre interrompue pendant le contrôle du fichier", async () => {
		const cwd = tmp("tk-cwd-");
		writeFileSync(join(cwd, "gros.bin"), Buffer.alloc(32 << 20));
		const sent: FileOffer[] = [];
		const m = new OfferManager({ send: (o) => (sent.push(o), true), connected: () => true });
		const ac = new AbortController();
		const p = m.offer(cwd, "gros.bin", undefined, ac.signal);
		setTimeout(() => ac.abort(), 1);
		await assert.rejects(p, (e: FileError) => e.code === "cancelled");
		// Déjà interrompu avant l'appel : rien n'est lu ni envoyé.
		await assert.rejects(m.offer(cwd, "gros.bin", undefined, AbortSignal.abort()), (e: FileError) => e.code === "cancelled");
		await new Promise((r) => setTimeout(r, 20));
		assert.equal(sent.length, 0);
	});

	it("ne sort du répertoire de travail qu'avec l'option et l'accord de l'appel", async () => {
		const cwd = tmp("tk-cwd-");
		const outside = tmp("tk-out-");
		writeFileSync(join(outside, "secret"), "s");
		const sent: FileOffer[] = [];
		const m = new OfferManager({ send: (o) => (sent.push(o), true), connected: () => true, allowOutside: true, newId: () => "o3" });
		await assert.rejects(m.offer(cwd, join(outside, "secret"), undefined, undefined, false), (e: FileError) => e.code === "path_refused");
		assert.equal(sent.length, 0);
		const p = m.offer(cwd, join(outside, "secret"), undefined, undefined, true);
		await new Promise((r) => setTimeout(r, 20));
		assert.equal(sent.length, 1);
		m.onResult({ type: "file_offer_result", offer_id: "o3", status: "accepted", file: { id: "f-3", name: "secret", size: 1 } });
		await p;
		const strict = new OfferManager({ send: () => true, connected: () => true });
		await assert.rejects(strict.offer(cwd, join(outside, "secret"), undefined, undefined, true), (e: FileError) => e.code === "path_refused");
	});

	it("rend le motif d'un refus du démon, et refuse sans démon", async () => {
		const cwd = tmp("tk-cwd-");
		writeFileSync(join(cwd, "r.md"), "# R");
		const m = new OfferManager({ send: () => true, connected: () => true, newId: () => "o2" });
		const p = m.offer(cwd, "r.md");
		await new Promise((r) => setTimeout(r, 20));
		m.onResult({ type: "file_offer_result", offer_id: "o2", status: "rejected", code: "quota_exceeded", message: "quota" });
		await assert.rejects(p, (e: FileError) => e.code === "quota_exceeded");
		const off = new OfferManager({ send: () => false, connected: () => false });
		await assert.rejects(off.offer(cwd, "r.md"), (e: FileError) => e.code === "daemon_unavailable");
		const lost = new OfferManager({ send: () => true, connected: () => true });
		const q = lost.offer(cwd, "r.md");
		await new Promise((r) => setTimeout(r, 20));
		lost.failAll("perdu");
		await assert.rejects(q, (e: FileError) => e.code === "daemon_unavailable");
	});
});

describe("PromptHandler et pièces jointes", () => {
	function setup(images: boolean) {
		const cwd = tmp("tk-cwd-");
		const acks: CommandAck[] = [];
		const sent: PiUserContent[] = [];
		const received: Event[] = [];
		const h = new PromptHandler({
			sendAck: (a) => acks.push(a),
			agent: { sendUserMessage: (c) => void sent.push(c) },
			translator: new Translator(),
			timeoutMs: 1000,
			files: {
				place: (f) => placeInInbox(cwd, f),
				imagesAllowed: () => images,
				readBase64: async (abs) => readFileSync(abs).toString("base64"),
				received: (f) => void received.push({ kind: "file_received", file: f }),
			},
		});
		return { cwd, h, acks, sent, received };
	}
	const until = async (cond: () => boolean) => {
		for (let i = 0; i < 100 && !cond(); i++) await new Promise((r) => setTimeout(r, 10));
	};

	it("dépose le fichier, puis injecte l'instruction qui le cite", async () => {
		const { cwd, h, acks, sent, received } = setup(false);
		const f = stored("données", "d.csv", "text/csv");
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "text", text: "lis ceci" }, { type: "file", file: f }] });
		await until(() => sent.length > 0);
		const text = sent[0] as string;
		assert.equal(text, "lis ceci\n[Fichier joint : .teskatl/inbox/d.csv (text/csv, 8 o)]");
		assert.equal(readFileSync(join(cwd, ".teskatl/inbox/d.csv"), "utf8"), "données");
		// Annoncé quand l'agent prend l'instruction, avant son message.
		assert.equal(received.length, 0);
		h.onInput(text, "extension");
		assert.equal(received[0].file?.path, ".teskatl/inbox/d.csv");
		assert.equal(acks[0].status, "accepted");
		h.dispose();
	});

	it("montre aux clients l'instruction telle qu'écrite, avec ses pièces jointes", async () => {
		const cwd = tmp("tk-cwd-");
		const tr = new Translator();
		const sent: PiUserContent[] = [];
		const h = new PromptHandler({
			sendAck: () => {},
			agent: { sendUserMessage: (c) => void sent.push(c) },
			translator: tr,
			timeoutMs: 1000,
			files: {
				place: (f) => placeInInbox(cwd, f),
				imagesAllowed: () => false,
				readBase64: async (abs) => readFileSync(abs).toString("base64"),
				received: () => {},
			},
		});
		const f = stored("données", "d.csv", "text/csv");
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "text", text: "lis ceci" }, { type: "file", file: f }] });
		await until(() => sent.length > 0);
		const user = { role: "user", content: [{ type: "text", text: sent[0] as string }], timestamp: 1 };
		const [, started] = tr.messageStart(user as never);
		const [ended] = tr.messageEnd(user as never);
		for (const ev of [started, ended]) {
			assert.equal(ev.content?.[0].text, "lis ceci");
			assert.equal(ev.content?.length, 2);
			assert.equal(ev.content?.[1].type, "file");
			assert.equal(ev.content?.[1].file?.name, "d.csv");
			assert.equal(ev.content?.[1].file?.sha256, f.sha256);
		}
		assert.deepEqual(started.origin, { kind: "client", command_id: "c1" });
		h.dispose();
	});

	it("passe une image en ligne si le modèle lit les images", async () => {
		const png = Buffer.from("89504e470d0a1a0a", "hex");
		for (const images of [true, false]) {
			const { h, sent } = setup(images);
			h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: stored(png, "i.png", "image/png") }] });
			await until(() => sent.length > 0);
			if (images) {
				const parts = sent[0] as Exclude<PiUserContent, string>;
				assert.equal(parts[0].type, "text");
				assert.match((parts[0] as { text: string }).text, /^\[Image jointe : \.teskatl\/inbox\/i\.png/);
				assert.deepEqual(parts[1], { type: "image", data: png.toString("base64"), mimeType: "image/png" });
			} else {
				assert.match(sent[0] as string, /^\[Fichier joint : \.teskatl\/inbox\/i\.png/);
			}
			h.dispose();
		}
	});

	it("rejette sans rien injecter un fichier qui ne peut être déposé", async () => {
		const { h, acks, sent } = setup(false);
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: { ...stored("x", "x"), sha256: sha("y") } }] });
		await until(() => acks.length > 0);
		assert.equal(acks[0].status, "rejected");
		assert.equal(acks[0].code, "agent_rejected");
		assert.equal(sent.length, 0);
	});

	it("retire les pièces déjà déposées quand une suivante est refusée", async () => {
		const { cwd, h, acks, sent, received } = setup(false);
		h.handle({
			type: "prompt",
			command_id: "c1",
			content: [
				{ type: "file", file: stored("un", "a.txt") },
				{ type: "file", file: stored("deux", "b.txt") },
				{ type: "file", file: { ...stored("x", "c.txt"), sha256: sha("y") } },
			],
		});
		await until(() => acks.length > 0);
		assert.equal(acks[0].status, "rejected");
		assert.equal(sent.length, 0);
		assert.equal(received.length, 0);
		assert.deepEqual(readdirSync(join(cwd, ".teskatl/inbox")), []);
	});

	it("n'annonce ni ne garde les pièces d'une instruction que l'agent refuse", async () => {
		const cwd = tmp("tk-cwd-");
		const acks: CommandAck[] = [];
		const received: Event[] = [];
		const h = new PromptHandler({
			sendAck: (a) => acks.push(a),
			agent: {
				sendUserMessage: () => {
					throw new Error("agent occupé");
				},
			},
			translator: new Translator(),
			timeoutMs: 1000,
			files: {
				place: (f) => placeInInbox(cwd, f),
				imagesAllowed: () => false,
				readBase64: async (abs) => readFileSync(abs).toString("base64"),
				received: (f) => void received.push({ kind: "file_received", file: f }),
			},
		});
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: stored("un", "a.txt") }] });
		await until(() => acks.length > 0);
		await new Promise((r) => setTimeout(r, 20));
		assert.equal(acks[0].status, "rejected");
		assert.equal(received.length, 0);
		assert.deepEqual(readdirSync(join(cwd, ".teskatl/inbox")), []);
		h.dispose();
	});

	// Pi refuse en différé (compaction en cours) sans le dire à l'extension :
	// l'instruction expire. Ses pièces ne sont annoncées qu'à la
	// confirmation, et retirées si aucune confirmation tardive ne vient.
	it("retire les pièces d'une instruction jamais confirmée, garde celles d'une confirmation tardive", async () => {
		const cwd = tmp("tk-cwd-");
		const acks: CommandAck[] = [];
		const sent: PiUserContent[] = [];
		const received: Event[] = [];
		const h = new PromptHandler({
			sendAck: (a) => acks.push(a),
			agent: { sendUserMessage: (c) => void sent.push(c) },
			translator: new Translator(),
			timeoutMs: 20,
			lateMs: 60,
			files: {
				place: (f) => placeInInbox(cwd, f),
				imagesAllowed: () => false,
				readBase64: async (abs) => readFileSync(abs).toString("base64"),
				received: (f) => void received.push({ kind: "file_received", file: f }),
			},
		});
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: stored("un", "a.txt") }] });
		await until(() => acks.length > 0);
		assert.equal(acks[0].code, "not_confirmed");
		assert.equal(received.length, 0);
		await new Promise((r) => setTimeout(r, 120));
		assert.deepEqual(readdirSync(join(cwd, ".teskatl/inbox")).filter((n) => n !== ".gitignore"), []);

		// Confirmée après l'expiration : la pièce reste et est annoncée.
		h.handle({ type: "prompt", command_id: "c2", content: [{ type: "file", file: stored("deux", "b.txt") }] });
		await until(() => acks.length > 1);
		h.onInput(sent[1] as string, "extension");
		await new Promise((r) => setTimeout(r, 120));
		assert.equal(received.length, 1);
		assert.deepEqual(readdirSync(join(cwd, ".teskatl/inbox")).filter((n) => n !== ".gitignore"), ["b.txt"]);
		h.dispose();
	});

	it("retire à l'arrêt les pièces des instructions non confirmées", async () => {
		const { cwd, h, sent } = setup(false);
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: stored("un", "a.txt") }] });
		await until(() => sent.length > 0);
		h.dispose();
		await until(() => readdirSync(join(cwd, ".teskatl/inbox")).length === 0);
		assert.deepEqual(readdirSync(join(cwd, ".teskatl/inbox")), []);
	});

	it("rejette une pièce jointe si l'adaptateur ne reçoit pas de fichiers", async () => {
		const acks: CommandAck[] = [];
		const h = new PromptHandler({ sendAck: (a) => acks.push(a), agent: { sendUserMessage: () => {} }, translator: new Translator() });
		h.handle({ type: "prompt", command_id: "c1", content: [{ type: "file", file: stored("x", "x") }] });
		await until(() => acks.length > 0);
		assert.equal(acks[0].status, "rejected");
	});
});

describe("messages de fichiers", () => {
	it("correspondent au fichier de référence", async () => {
		const cwd = tmp("tk-cwd-");
		writeFileSync(join(cwd, "rapport.md"), "# Rapport\n");
		const sent: FileOffer[] = [];
		const m = new OfferManager({ send: (o) => (sent.push(o), true), connected: () => true, newId: () => "offer-1" });
		const p = m.offer(cwd, "rapport.md", "le rapport");
		await new Promise((r) => setTimeout(r, 20));
		m.onResult({ type: "file_offer_result", offer_id: "offer-1", status: "accepted", file: { id: "f-1" } });
		await p;
		const offer = { ...sent[0], path: "/projet/rapport.md" };
		const f = stored("bonjour\n", "note.txt");
		const placed = await placeInInbox(cwd, f);
		const received: Event = { kind: "file_received", key: `file-${f.id}`, file: { id: f.id, name: f.name, size: f.size, mime_type: f.mime_type, sha256: f.sha256, path: placed.rel } };
		const messages = [offer, { type: "event", seq: 1, event: received }];
		const fixture = new URL("./testdata/files.messages.json", import.meta.url);
		if (process.env.UPDATE_GOLDEN === "1") writeFileSync(fixture, JSON.stringify(messages, null, 2) + "\n");
		assert.deepEqual(messages, JSON.parse(readFileSync(fixture, "utf8")));
	});
});
