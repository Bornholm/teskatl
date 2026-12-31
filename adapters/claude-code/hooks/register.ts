// Teskatl pour Claude Code : la session du terminal, suivie et pilotée par les
// appareils appairés.
//
// Le mod écoute les événements de Claude Code et les traduit (follower.ts). La
// connexion au démon est tenue par un processus à part, `teskatl bridge`, sur
// son entrée et sa sortie standard : numérotation, renvois, reconnexion,
// démarrage du démon (internal/bridge).
//
// Le mod n'autorise ni ne refuse rien de lui-même. Quand Claude Code demande
// une approbation, ou que l'agent pose une question, le dialogue s'ouvre au
// terminal comme d'habitude et la demande part aussi aux clients : la première
// réponse l'emporte.
//
// Variables d'environnement :
//   TESKATL_DISABLE   désactiver le mod (1)
//   TESKATL_HEADLESS  suivre aussi les sessions sans terminal, claude -p (1)
//   TESKATL_BIN       commande teskatl (défaut : teskatl)
// Celles du pont (TESKATL_SOCKET, TESKATL_NO_SPAWN, TESKATL_SPAWN,
// TESKATL_BRIDGE_LOG) lui parviennent par l'environnement.
//
// Trois règles de Claude Code façonnent ce fichier :
// - un hook a 40 s de temps propre ; seule l'attente dans un appel à $ ne
//   compte pas. Une demande ou une question attend donc sur la lecture d'un
//   processus muet, que son issue ferme ;
// - ce qu'un hook envoie est perdu si l'utilisateur l'interrompt. Les messages
//   passent par une file, que vide une boucle lancée au démarrage ;
// - $ n'est pas conservable, et chaque appel s'écrit $.nom.verbe.

import type { Register } from "claude-code";
import { Follower, isDialog } from "./follower.ts";
import { chunks, historyEvents, type Row } from "./history.ts";
import { aliases, listModels, reasoningOf, type ConfigRow } from "./models.ts";
import { CAPABILITIES, type ApprovalReply, type Cancel, type Content, type FileOfferResult, type Hello, type Incoming, type ListModels, type Origin, type Outgoing, type Prompt, type QuestionReply, type QuestionResolution, type Resolution, type SetModel, type SetReasoning, type SetTitle } from "./protocol.ts";
import { ASK_TOOL, inputOf, questionsOf } from "./questions.ts";
import { report, SHELL_TIMEOUT, shellOf, Tail, type ShellCommand } from "./shell.ts";
import { pieces, textOf } from "./text.ts";

/** Octets écrits au pont d'un coup, au plus. */
const MAX_WRITE = 1 << 20;
/** Attente d'une réponse de Claude Code avant d'accuser une instruction mise en file, en ms. */
const QUEUED_AFTER = 1000;
/** Délai entre deux sorties partielles d'une commande de shell, en ms. */
const SHELL_REFRESH = 1000;
/** Attente du verdict de /effort une fois la commande finie, en ms. */
const VERDICT_TIMEOUT = 5000;
/** Attente du résultat d'une offre de fichier, en ms : plus que le pont (offerTTL), moins que le temps propre d'un hook. */
const OFFER_TIMEOUT = 30_000;

const instance = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
let conversations = 0;

let bridge: any;
let follower: Follower | undefined;
/** Commande teskatl. */
let bin = "teskatl";
/** Annonce de la conversation courante ; absente si rien n'est suivi. */
let hello: Hello | undefined;
/** Nom de la conversation, celui de /rename. */
let title: string | undefined;
/** Renommage demandé par un client, le temps qu'il s'applique. */
let naming: { title: string; origin: Origin } | undefined;
/** Niveau de raisonnement demandé par un client, le temps qu'il s'applique. */
let tuning: { level: string; origin: Origin; said: (verdict: string) => void } | undefined;

/** Offres de fichiers sans résultat encore. */
const offers = new Map<string, (r: FileOfferResult) => void>();
let offered = 0;

const queue: string[] = [];
/**
 * Version de ce mod, lue une seule fois : une mise à jour remplace le fichier
 * pendant que la session garde l'ancien code.
 */
let adapter_version: string | undefined;
/** Commandes de shell en cours, par ce qui les interrompt. */
const running = new Set<() => void>();
/** Attentes à libérer. */
const holds: any[] = [];
let wake = (): void => {};

const send = (m: Outgoing): void => {
	if (!bridge) return;
	queue.push(`${JSON.stringify(m)}\n`);
	wake();
};
const ack = (command_id: string): void => send({ type: "command_ack", command_id, status: "accepted" });
const reject = (command_id: string, code: string, message: string): void => send({ type: "command_ack", command_id, status: "rejected", code, message });
const message = (err: unknown): string => (err instanceof Error ? err.message : String(err));

const named = (name: unknown): void => {
	if (typeof name !== "string" || !name.trim() || name === title) return;
	title = name;
	const origin: Origin = naming?.title === name ? naming.origin : { kind: "local_ui" };
	if (hello) hello.title = name;
	follower?.named(name, origin);
};

/** Le pont est parti : plus rien n'est suivi, et le terminal décide seul. */
const lost = (): void => {
	bridge = undefined;
	naming = undefined;
	tuning = undefined;
	queue.length = 0;
	stopShells();
	follower?.cancelWaits();
	follower = undefined;
	for (const [offer_id, done] of offers) done({ type: "file_offer_result", offer_id, status: "rejected", message: "Teskatl s'est arrêté" });
	wake();
};

/** Ouvre la conversation courante, avec son historique. */
const open = async ($: any, link?: Hello["link"]): Promise<void> => {
	const agent_session_id = await $.session.id();
	const model = await $.session.model();
	const cwd = await $.session.cwd();
	const { version } = await $.session.version();
	// Le niveau reste celui du terminal d'une conversation à l'autre.
	const reasoning = follower?.reasoning;
	follower = new Follower(`${instance}.${++conversations}`, send, model, reasoning);
	hello = { type: "hello", agent: { name: "claude-code", version }, adapter_version, capabilities: CAPABILITIES, cwd, agent_session_id, model, ...(reasoning ? { reasoning } : {}), title };
	send(link ? { ...hello, link } : hello);
	const rows = await $.session.messages({ last: 4096 });
	if (Array.isArray(rows)) for (const events of chunks(historyEvents(rows as Row[]))) send({ type: "history", events });
};

/** Écrit la file au pont, tant qu'il vit. */
const writer = async ($: any): Promise<void> => {
	while (bridge || holds.length > 0) {
		while (holds.length > 0) await $.process.close({ token: holds.shift() }).catch(() => {});
		while (bridge && queue.length > 0) {
			let text = queue.shift() as string;
			while (queue.length > 0 && text.length + (queue[0] as string).length <= MAX_WRITE) text += queue.shift();
			// Une ligne plus longue part en morceaux : le pont lit un flux.
			for (const piece of pieces(text, MAX_WRITE)) await $.process.send({ token: bridge, text: piece });
		}
		if (bridge && queue.length === 0 && holds.length === 0) await new Promise<void>((ok) => (wake = ok));
	}
};

const reader = async ($: any): Promise<void> => {
	let buffer = "";
	let answered = false;
	for (;;) {
		const piece = await $.process.read({ token: bridge });
		if (piece.exit) {
			// Un teskatl plus ancien ne connaît pas la commande bridge.
			if (!answered) $.ui.status("la commande teskatl est trop ancienne, ou ne démarre pas");
			return;
		}
		if (piece.stream !== "stdout") continue;
		answered = true;
		buffer += piece.text;
		for (let i = buffer.indexOf("\n"); i >= 0; i = buffer.indexOf("\n")) {
			const line = buffer.slice(0, i);
			buffer = buffer.slice(i + 1);
			try {
				receive($, JSON.parse(line) as Incoming);
			} catch (err) {
				$.ui.log(`message illisible : ${message(err)}`, { to: "debug" });
			}
		}
	}
};

const receive = ($: any, m: Incoming): void => {
	switch (m.type) {
		case "bridge":
			$.ui.status(m.state === "connected" ? undefined : (m.message ?? "démon Teskatl injoignable"));
			return;
		case "prompt":
			void prompt($, m).catch((err) => {
				follower?.forget(m.command_id);
				reject(m.command_id, "agent_rejected", message(err));
			});
			return;
		case "cancel":
			void cancel($, m).catch((err) => reject(m.command_id, "turn_ended", message(err)));
			return;
		case "approval_reply":
			reply(m);
			return;
		case "question_reply":
			answer(m);
			return;
		case "list_models":
			void models($, m).catch((err) => $.ui.log(`modèles : ${message(err)}`, { to: "debug" }));
			return;
		case "set_model":
			void setModel($, m).catch((err) => reject(m.command_id, "agent_rejected", message(err)));
			return;
		case "set_reasoning":
			void setReasoning($, m).catch((err) => reject(m.command_id, "agent_rejected", message(err)));
			return;
		case "set_title":
			void rename($, m).catch((err) => reject(m.command_id, "agent_rejected", message(err)));
			return;
		case "file_offer_result":
			offers.get(m.offer_id)?.(m);
			return;
		case "error":
			$.ui.log(`erreur du démon : ${m.message} (${m.code})`, { to: "debug" });
	}
};

const prompt = async ($: any, m: Prompt): Promise<void> => {
	// Un mod ne peut pas joindre d'image : l'agent ouvre le fichier déposé.
	const files = m.content.flatMap((c) => (c.type === "file" && c.file ? [c.file] : []));
	const text = m.content.flatMap((c) => (c.type === "text" && c.text?.trim() ? [c.text] : []))
		.concat(files.map((f) => `[${f.mime_type?.startsWith("image/") ? "Image jointe" : "Fichier joint"}, à lire : ${f.path}]`))
		.join("\n");
	const shown = m.content.flatMap((c): Content[] => {
		if (c.type === "text" && c.text?.trim()) return [{ type: "text", text: c.text }];
		if (c.type !== "file" || !c.file) return [];
		const { path: _, ...file } = c.file;
		return [{ type: "file", file }];
	});
	const f = follower;
	if (!f) return reject(m.command_id, "session_unavailable", "session fermée");
	if (m.content.some((c) => c.type === "image")) return reject(m.command_id, "bad_request", "une image s'envoie en pièce jointe");
	const sh = shellOf(text);
	if (sh) {
		if (files.length > 0) return reject(m.command_id, "bad_request", "une commande ne prend pas de pièce jointe");
		return shell($, f, m, sh, shown);
	}
	f.expect(text, { kind: "client", command_id: m.command_id, client: m.origin?.client }, shown);
	const command = /^\/(\S+)(?:\s+([\s\S]*))?$/.exec(text.trim());
	if (command) {
		const known: { name: string }[] = await $.command.list();
		if (known.some((c) => c.name === command[1])) {
			if (files.length > 0) {
				f.forget(m.command_id);
				return reject(m.command_id, "bad_request", "une commande ne prend pas de pièce jointe");
			}
			// L'accusé part d'abord : /clear ou /exit ferment la session, et
			// /compact peut durer.
			ack(m.command_id);
			$.command.run({ command: command[1], ...(command[2] ? { args: command[2] } : {}) }).then(
				(r: { text?: string }) => {
					if (follower === f) f.commandDone(r.text);
					f.forget(m.command_id);
				},
				(err: unknown) => {
					f.forget(m.command_id);
					$.ui.log(`/${command[1]} : ${message(err)}`, { to: "debug" });
				},
			);
			return;
		}
	}
	const busy = f.busy;
	const submitted = $.prompt.submit({ text, asUser: true, ...(busy && m.delivery === "steer" ? { wait: false } : {}) }).then(
		(r: { drop?: string }) => r.drop,
		(err: unknown) => message(err),
	);
	// Un refus peut suivre l'accusé : le message n'arrivera plus.
	void submitted.then((drop: string | undefined) => drop && f.forget(m.command_id));
	// Pendant un tour, l'envoi ne se résout qu'à l'entrée de l'instruction.
	const drop = await (busy ? Promise.race([submitted, $.clock.sleep(QUEUED_AFTER)]) : submitted);
	if (!drop) return ack(m.command_id);
	// Après Échap ou Ctrl+C au terminal, Claude Code n'accepte plus rien d'un
	// mod avant la prochaine saisie de la personne à ce terminal.
	const stopped = /session was stopped/.test(drop);
	if (stopped) reject(m.command_id, "terminal_input_required", "interrompu au terminal : la prochaine instruction doit y être tapée");
	else reject(m.command_id, "agent_rejected", drop);
};

/** Lance une commande de shell dans le répertoire de la session. */
const shell = async ($: any, f: Follower, m: Prompt, { command, hidden }: ShellCommand, shown: Content[]): Promise<void> => {
	const argv = [(await $.env.get("SHELL")) || "/bin/sh", "-c", command];
	const { token } = await $.process.open({ argv });
	const tail = new Tail();
	let end: string | undefined;
	let over = false;
	const stop = (why: string): void => {
		if (over || end !== undefined) return;
		end = why;
		void $.process.close({ token }).catch(() => {});
	};
	// Conversation changée pendant le lancement : plus personne ne la suit.
	if (follower !== f) {
		stop("");
		return reject(m.command_id, "session_unavailable", "session fermée");
	}
	const interrupt = () => stop("[interrompue]");
	running.add(interrupt);
	const id = f.shellStart(command, { kind: "client", command_id: m.command_id, client: m.origin?.client }, shown);
	ack(m.command_id);
	void $.clock.sleep(SHELL_TIMEOUT).then(() => stop("[arrêtée après 10 minutes]"));
	let due = false;
	const progress = async (): Promise<void> => {
		if (due) return;
		due = true;
		await $.clock.sleep(SHELL_REFRESH);
		due = false;
		if (!over && follower === f) f.shellOutput(id, tail.text());
	};
	let code: number | null = null;
	try {
		// Rien à lire au clavier : une commande qui attend une saisie finit.
		await $.process.end({ token });
		for (;;) {
			const piece = await $.process.read({ token });
			if (piece.exit) {
				code = piece.exit.code;
				end ??= code === 0 ? "" : code === null ? `[arrêtée : ${piece.exit.signal ?? "signal inconnu"}]` : `[code de sortie ${code}]`;
				break;
			}
			tail.add(piece.text);
			void progress();
		}
	} catch (err) {
		// La fermeture par stop() coupe aussi la lecture.
		end ??= `[${message(err)}]`;
	}
	over = true;
	running.delete(interrupt);
	if (follower !== f) return;
	const out = tail.text(end);
	f.shellEnd(id, code === 0 && end === "", out);
	// Le terminal montre ce qui a été lancé, l'agent n'en lit rien.
	await $.session.append({ message: { type: "system", name: "teskatl.shell", content: [{ type: "text", text: `Teskatl : $ ${command}\n${out.output ?? ""}`.trimEnd() }] } }).catch((err: unknown) => $.ui.log(`commande non affichée : ${message(err)}`, { to: "debug" }));
	if (hidden) return;
	await $.session.append({ message: { type: "user", content: [{ type: "text", text: report(command, out.output, out.truncated) }] } }).then(
		(r: { deny?: string } | undefined) => r?.deny && $.ui.log(`sortie non transmise à l'agent : ${r.deny}`, { to: "debug" }),
		(err: unknown) => $.ui.log(`sortie non transmise à l'agent : ${message(err)}`, { to: "debug" }),
	);
};

const stopShells = (): void => {
	for (const stop of [...running]) stop();
};

const cancel = async ($: any, m: Cancel): Promise<void> => {
	if (!follower || follower.turn !== m.turn_id) return reject(m.command_id, "turn_ended", "ce tour n'est plus en cours");
	const agent = follower.busy;
	follower.stop();
	stopShells();
	if (agent) await $.turn.abort({ turnId: m.turn_id });
	ack(m.command_id);
};

const rename = async ($: any, m: SetTitle): Promise<void> => {
	if (!follower) return reject(m.command_id, "session_unavailable", "session fermée");
	const f = follower;
	// Pendant un tour, Claude Code garde la commande jusqu'à la fin.
	const mine = { title: m.title, origin: { kind: "client" as const, command_id: m.command_id, client: m.origin?.client } };
	naming = mine;
	const renamed = $.command.run({ command: "rename", args: m.title }).then(() => {
		if (follower === f && naming === mine) named(m.title);
	});
	const over = () => void (naming === mine && (naming = undefined));
	renamed.then(over, over);
	renamed.catch((err: unknown) => $.ui.log(`/rename : ${message(err)}`, { to: "debug" }));
	await (f.busy ? Promise.race([renamed, $.clock.sleep(QUEUED_AFTER)]) : renamed);
	ack(m.command_id);
};

const models = async ($: any, m: ListModels): Promise<void> => {
	if (!follower) return;
	const rows: ConfigRow[] = await $.config.list();
	const list = listModels(rows, await $.session.model(), follower.reasoning !== undefined);
	send({ type: "models", id: m.id, models: list, total: list.length });
};

const asked = (m: SetModel | SetReasoning): Origin => ({ kind: "client", command_id: m.command_id, client: m.origin?.client });

// Claude Code retient aussi ce choix pour les sessions suivantes : c'est ce que
// dit la capacité model_default.
const setModel = async ($: any, m: SetModel): Promise<void> => {
	const f = follower;
	if (!f) return reject(m.command_id, "session_unavailable", "session fermée");
	if (m.model !== (await $.session.model())) {
		const rows: ConfigRow[] = await $.config.list();
		if (!aliases(rows).includes(m.model)) return reject(m.command_id, "unknown_model", "Claude Code ne propose pas ce modèle");
		// Une commande /model ouvrirait une confirmation au terminal.
		const { deny } = await $.config.set({ key: "model", value: m.model });
		if (deny) return reject(m.command_id, "agent_rejected", deny);
	}
	f.configured(await $.session.model(), f.reasoning, asked(m));
	ack(m.command_id);
};

const setReasoning = async ($: any, m: SetReasoning): Promise<void> => {
	const f = follower;
	if (!f) return reject(m.command_id, "session_unavailable", "session fermée");
	const reasoning = reasoningOf(m.level);
	if (!reasoning || !f.reasoning) return reject(m.command_id, "unknown_level", "le modèle courant n'accepte pas ce niveau de raisonnement");
	// Pendant un tour, le verdict de /effort viendrait après l'accusé.
	const fixed = await $.env.get("CLAUDE_CODE_EFFORT_LEVEL");
	if (fixed && fixed !== m.level) return reject(m.command_id, "agent_rejected", `CLAUDE_CODE_EFFORT_LEVEL=${fixed} fixe le niveau sur cette machine`);
	// /effort ne rend rien et n'échoue pas quand elle n'a pas été appliquée :
	// son verdict est la ligne qu'elle ajoute ensuite à la
	// conversation (session.append). Pendant un tour, elle attend la fin.
	let mine: typeof tuning;
	const verdict = new Promise<string>((said) => (tuning = mine = { level: m.level, origin: asked(m), said }));
	const done = $.command
		.run({ command: "effort", args: m.level })
		.then(() => Promise.race([verdict, $.clock.sleep(VERDICT_TIMEOUT).then(() => "Claude Code n'a pas confirmé le niveau de raisonnement")]))
		.then((said: string) => {
			if (!said.startsWith("Set effort level to ")) throw new Error(said);
		});
	const over = () => void (tuning === mine && (tuning = undefined));
	done.then(over, over);
	done.catch((err: unknown) => $.ui.log(`/effort : ${message(err)}`, { to: "debug" }));
	await (f.busy ? Promise.race([done, $.clock.sleep(QUEUED_AFTER)]) : done);
	ack(m.command_id);
};

/** /effort a fixé un niveau, d'où qu'il vienne. */
const tuned = (level: unknown): void => {
	const reasoning = reasoningOf(level);
	if (!follower || !reasoning || follower.reasoning?.level === level) return;
	follower.configured(follower.model, reasoning, tuning && tuning.level === level ? tuning.origin : { kind: "local_ui" });
};

/** Offre un fichier aux clients de la session. */
const offer = async ($: any, path: string, caption?: string): Promise<FileOfferResult> => {
	const offer_id = `${instance}.f${++offered}`;
	const refused = (message: string): FileOfferResult => ({ type: "file_offer_result", offer_id, status: "rejected", message });
	if (!bridge) return refused("Teskatl ne suit pas cette session");
	const cwd = path.startsWith("/") ? "" : `${await $.session.cwd()}/`;
	const result = new Promise<FileOfferResult>((ok) => offers.set(offer_id, ok));
	send({ type: "file_offer", offer_id, path: cwd + path, size: 0, ...(caption?.trim() ? { caption } : {}) });
	try {
		return await Promise.race([result, $.clock.sleep(OFFER_TIMEOUT).then(() => refused("le démon Teskatl n'a pas répondu à temps"))]);
	} finally {
		offers.delete(offer_id);
	}
};

const reply = (m: ApprovalReply): void => {
	const done = follower?.settle(m.approval_id, {
		outcome: m.decision === "accept" ? "accepted" : "denied",
		decided_by: { kind: "client", command_id: m.command_id, ...(m.origin?.client ? { client: m.origin.client } : {}) },
	});
	if (!done) reject(m.command_id, "approval_resolved", "demande déjà tranchée");
};

const answer = (m: QuestionReply): void => {
	const done = follower?.closeQuestion(m.questionnaire_id, {
		outcome: m.decline ? "declined" : "answered",
		...(m.answers?.length ? { answers: m.answers } : {}),
		...(m.note ? { note: m.note } : {}),
		decided_by: { kind: "client", command_id: m.command_id, ...(m.origin?.client ? { client: m.origin.client } : {}) },
	});
	if (done) ack(m.command_id);
	else reject(m.command_id, "question_closed", "question déjà close");
};

/** Soumet une attente aux clients et rend son issue ; undefined si le pont est parti entre-temps. */
const hold = async <R>($: any, submit: (f: Follower, done: (r: R) => void) => void): Promise<R | undefined> => {
	const { token } = await $.process.open({ argv: ["/bin/cat"] });
	let issue: R | undefined;
	const release = () => {
		holds.push(token);
		wake();
	};
	if (!follower) {
		release();
		return undefined;
	}
	submit(follower, (r) => {
		issue = r;
		release();
	});
	await $.process.read({ token }).catch(() => {});
	return issue;
};

export const register: Register = (on) => {
	on("session.start", async ($: any, e, next) => {
		const r = await next(e);
		if ((await $.env.get("TESKATL_DISABLE")) === "1") return r;
		if (!e.isInteractive && (await $.env.get("TESKATL_HEADLESS")) !== "1") return r;
		const home = (await $.env.get("HOME")) ?? "~";
		bin = ((await $.env.get("TESKATL_BIN")) || "teskatl").replace(/^~(?=\/)/, home);
		try {
			bridge = (await $.process.open({ argv: [bin, "bridge"] })).token;
		} catch (err) {
			$.ui.status("commande teskatl introuvable");
			$.ui.log(`teskatl bridge : ${message(err)}`, { to: "debug" });
			return r;
		}
		void writer($).catch((err) => {
			$.ui.log(`écriture au pont : ${message(err)}`, { to: "debug" });
			lost();
		});
		void reader($)
			.catch((err) => $.ui.log(`lecture du pont : ${message(err)}`, { to: "debug" }))
			.then(lost);
		try {
			adapter_version ??= JSON.parse(await $.fs.read(`${$.plugin.root}/.claude-plugin/plugin.json`)).version;
		} catch (err) {
			$.ui.log(`version du plugin : ${message(err)}`, { to: "debug" });
		}
		await open($).catch((err) => $.ui.log(`ouverture : ${message(err)}`, { to: "debug" }));
		// Proposé dans une session suivie seulement : ailleurs, il échouerait.
		await $.tool
			.register({
				name: "send_to_phone",
				title: "Envoyer au téléphone",
				description:
					"Envoie un fichier à la personne, sur son téléphone ou tout autre appareil appairé à Teskatl. " +
					"Utilise-le quand elle demande de lui envoyer, montrer ou partager un fichier (capture, rapport, archive). " +
					"Un fichier déjà envoyé par SendUserFile y arrive aussi : ne l'envoie pas deux fois.",
				inputSchema: {
					type: "object",
					properties: {
						path: { type: "string", description: "Chemin du fichier, absolu ou relatif au répertoire de travail" },
						note: { type: "string", description: "Courte légende montrée avec le fichier" },
					},
					required: ["path"],
				},
				isDeferred: false,
			})
			.catch((err: unknown) => $.ui.log(`send_to_phone : ${message(err)}`, { to: "debug" }));
		return r;
	});

	// /clear, /resume et /branch changent de conversation sans session.start.
	on("session.load", async ($: any, e, next) => {
		const r = await next(e);
		const before = hello?.agent_session_id;
		if (!bridge || !before || r.id === undefined || r.id === before) return r;
		const [reason, relation] = e.id !== undefined ? (["resume", "resumes"] as const) : e.messages?.length ? (["fork", "forks"] as const) : (["new", "follows"] as const);
		stopShells();
		follower?.cancelWaits();
		send({ type: "bye", reason });
		naming = undefined;
		tuning = undefined;
		await open($, { relation, agent_session_id: relation === "resumes" ? r.id : before }).catch((err) => $.ui.log(`ouverture : ${message(err)}`, { to: "debug" }));
		return r;
	});

	// En quittant, Claude Code arrête le pont avant ce hook. Un second, le temps
	// d'un échange, termine la session : sans lui, le démon attendrait son
	// retour. Tout tient dans la seconde et demie laissée à ce hook.
	on("session.end", async ($: any, e, next) => {
		const last = hello;
		if (last && e.reason !== "clear" && e.reason !== "resume") {
			hello = undefined;
			try {
				if (bridge) await $.process.close({ token: bridge });
				await $.process.run([bin, "bridge", "--no-start"], { stdin: `${JSON.stringify(last)}\n${JSON.stringify({ type: "bye", reason: "closed" })}\n`, timeoutMs: 1000 });
			} catch (err) {
				$.ui.log(`fin de session : ${message(err)}`, { to: "debug" });
			}
		}
		return next(e);
	});

	on("session.append", async ($: any, e, next) => {
		if (e.agentId === undefined) {
			follower?.row(e as any);
			// /rename, tapé au terminal ou envoyé par un client ; sans argument,
			// Claude Code choisit le nom.
			if (e.door === "command") {
				const said = textOf((e as any).message?.content);
				named(/^\s*<local-command-stdout>Session renamed to: (.+?)\s*<\/local-command-stdout>\s*$/.exec(said)?.[1]);
				// /effort et /model : sans ces lignes, le changement ne se verrait
				// qu'à la requête suivante.
				tuned(/^\s*<local-command-stdout>Set effort level to (\w+)/.exec(said)?.[1]);
				const output = /^\s*<local-command-std(?:out|err)>([\s\S]*)<\/local-command-std(?:out|err)>\s*$/.exec(said)?.[1]?.trim();
				if (output && /effort/i.test(output)) tuning?.said(output);
				if (follower && /^\s*<local-command-stdout>Set model to /.test(said)) {
					const model = await $.session.model();
					if (follower && follower.model !== model) follower.configured(model, follower.reasoning, { kind: "local_ui" });
				}
			}
		}
		return next(e);
	});

	// Ces deux hooks portent le nom de la conversation, d'où qu'il vienne.
	on("classic.SessionStart", (_$, e: any, next) => {
		// Pendant un changement de conversation, il précède l'annonce de la
		// nouvelle : le nom est le sien, pas celui de la courante.
		if (e.session_id !== undefined && e.session_id === hello?.agent_session_id) named(e.session_title);
		else title = e.session_title;
		return next(e);
	});

	on("classic.UserPromptSubmit", (_$, e: any, next) => {
		named(e.session_title);
		return next(e);
	});

	on("session.stop", (_$, e, next) => {
		if (e.isTurnRunning) follower?.stop();
		return next(e);
	});

	on("turn.start", (_$, e, next) => {
		if (e.agentId === undefined) follower?.turnStart(e.turnId);
		return next(e);
	});

	on("turn.step", async function* (_$, e, next) {
		if (e.agentId !== undefined || !follower) return yield* next(e);
		const f = follower;
		f.step(e.turnId, e.model, e.effort);
		try {
			const stream = next(e);
			for (;;) {
				const { done, value } = await stream.next();
				if (done) return value;
				if (value.kind === "text") f.chunk("text", value.text);
				else if (value.kind === "thinking") f.chunk("thought", (value as any).text ?? (value as any).thinking ?? "");
				yield value;
			}
		} finally {
			f.stepEnd();
		}
	});

	on("turn.complete", (_$, e, next) => {
		if (e.agentId === undefined) follower?.turnEnd(e.turnId, e.reason);
		return next(e);
	});

	on("tool.check", async (_$, e: any, next) => {
		const r = await next(e);
		follower?.checked(e.tool_use_id, e.tool, e.input, r.decision);
		return r;
	});

	on("tool.call", async (_$, e: any, next) => {
		const f = follower;
		// Une question part aux clients quand son dialogue s'ouvre, plus bas.
		if (isDialog(e.tool) && e.tool !== ASK_TOOL) f?.dialogOpened(e.tool, e);
		try {
			const r: any = await next(e);
			if (e.tool === ASK_TOOL) f?.answered(e.tool_use_id, r.result);
			return r;
		} finally {
			if (isDialog(e.tool)) f?.dialogClosed();
			f?.returned(e.tool_use_id);
		}
	});

	on("tool.run", async ($: any, e: any, next) => {
		follower?.ran(e.tool_use_id);
		const r = await next(e);
		// L'agent envoie ces fichiers à l'application Claude : la personne qui
		// suit la session par Teskatl les attend aussi.
		if (e.tool === "SendUserFile" && bridge && r.deny === undefined && !r.isError && Array.isArray(e.files)) {
			// Claude lit son résultat sans attendre ce second envoi.
			const failed = (why: unknown) => $.ui.log(`SendUserFile : ${why}`, { to: "debug" });
			for (const f of e.files) void offer($, String(f), e.caption).then((res) => res.status !== "accepted" && failed(res.message), (err) => failed(message(err)));
		}
		return r;
	});

	// La personne, ou ses règles, ont déjà autorisé l'appel.
	on("tool.run", { tool: "mcp__teskatl__send_to_phone" }, async ($: any, e: any) => {
		if (typeof e.path !== "string" || !e.path.trim()) return { deny: "Fichier non envoyé : chemin vide" };
		const r = await offer($, e.path, typeof e.note === "string" ? e.note : undefined);
		if (r.status !== "accepted") return { deny: `Fichier non envoyé : ${r.message ?? r.code}` };
		return { result: `Fichier ${r.file?.name ?? e.path} envoyé (${r.file?.size ?? 0} octets) : il est disponible sur les appareils appairés.` };
	});

	on("classic.PermissionRequest", async ($: any, e, next) => {
		// Les hooks de la personne décident d'abord.
		const r = await next(e);
		if (r.decision || !follower) return r;
		if (e.tool_name === ASK_TOOL) {
			const questions = questionsOf(e.tool_input);
			if (!questions) {
				follower.dialogOpened(e.tool_name, e.tool_input);
				return r;
			}
			const issue = await hold<QuestionResolution>($, (f, done) => f.ask(e.tool_name, e.tool_input, questions, done));
			if (issue?.decided_by.kind !== "client") return r;
			if (issue.outcome === "answered") return { ...r, decision: { behavior: "allow", updatedInput: { ...(e.tool_input as object), ...inputOf(questions, issue) } } };
			return { ...r, decision: { behavior: "deny", message: `La personne ne veut pas répondre à ces questions.${issue.note ? ` Sa note : ${issue.note}` : ""}` } };
		}
		if (isDialog(e.tool_name)) return r;
		const issue = await hold<Resolution>($, (f, done) => f.request(e.tool_name, e.tool_input, done));
		switch (issue?.outcome) {
			case "accepted":
				return { ...r, decision: { behavior: "allow" } };
			case "denied":
				return { ...r, decision: { behavior: "deny", message: "Refusé depuis Teskatl" } };
			default:
				return r;
		}
	});
};
