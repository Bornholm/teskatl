// Commandes « / » venues d'un client.
//
// Pi en exécute trois sortes à la demande d'une extension : les commandes
// d'extension, les skills et les modèles de prompt (pi.getCommands). Ses
// commandes intégrées ne marchent que tapées dans son terminal : elles sont
// refusées, plutôt que transmises au modèle comme du texte. /reload fait
// exception, une extension pouvant recharger Pi.
//
// Un texte qui commence par « / » sans nommer une commande connue, un chemin
// par exemple, reste une instruction ordinaire, comme dans Pi.

import { readFileSync } from "node:fs";

/** Commande de Pi, réduite à ce que l'adaptateur utilise (pi.getCommands). */
export interface PiCommand {
	name: string;
	source: string;
	sourceInfo?: { path?: string };
}

export type Resolved =
	/** Instruction ordinaire. */
	| { kind: "text" }
	/** Commande intégrée, réservée au terminal. */
	| { kind: "terminal"; name: string }
	| { kind: "reload" }
	/** Commande d'extension : Pi l'exécute, sans message dans la conversation. */
	| { kind: "extension"; text: string }
	/**
	 * Skill ou modèle : Pi remplace le texte par son contenu. matches reconnaît
	 * le message qui en résulte.
	 */
	| { kind: "expand"; text: string; matches: (message: string) => boolean };

/**
 * Commande de Pi qui le recharge. Pi ne laisse recharger qu'un gestionnaire
 * de commande : l'extension la lance pour un client qui demande /reload.
 */
export const RELOAD_COMMAND = "teskatl-reload";

/**
 * Commandes intégrées de Pi 1.10 et 1.11 (dist/core/slash-commands.js, non
 * exporté). Un test compare cette liste à celle du Pi des dépendances.
 */
export const BUILTIN: ReadonlySet<string> = new Set([
	"settings", "model", "tree", "thinking", "scoped-models", "export", "import", "share", "bug", "copy", "name", "session",
	"changelog", "hotkeys", "fork", "clone", "trust", "login", "logout", "new", "compact", "resume", "reload", "quit",
]);

/** Reconnaît la commande d'un texte parmi celles de Pi, lues au besoin. */
export function resolveCommand(text: string, list: () => readonly PiCommand[]): Resolved {
	const m = /^\/(\S+)(?:\s+([\s\S]*))?$/.exec(text.trim());
	if (!m) return { kind: "text" };
	const name = m[1];
	const args = (m[2] ?? "").trim();
	// Pi sépare le nom des arguments par une espace, pas par un saut de ligne.
	const line = args ? `/${name} ${args}` : `/${name}`;
	// Tapée par un client, la commande interne passe par les mêmes contrôles.
	// Pi numérote deux commandes de même nom.
	if (name === "reload" || name.replace(/:\d+$/, "") === RELOAD_COMMAND) return { kind: "reload" };
	if (BUILTIN.has(name)) return { kind: "terminal", name };
	const found = list().find((c) => c.name === name);
	switch (found?.source) {
		case "extension":
			return { kind: "extension", text: line };
		case "skill": {
			const head = `<skill name="${name.replace(/^skill:/, "")}" location="`;
			const tail = args ? `\n</skill>\n\n${args}` : "\n</skill>";
			return { kind: "expand", text: line, matches: (t) => t.startsWith(head) && t.endsWith(tail) };
		}
		case "prompt":
			return { kind: "expand", text: line, matches: templateMatcher(found.sourceInfo?.path) };
		default:
			return { kind: "text" };
	}
}

/** Paramètres d'un modèle de prompt : $1, $@, $ARGUMENTS, ${1:-défaut}, ${@:2}… */
const PLACEHOLDER = /\$\{(?:\d+|ARGUMENTS|@):-[^}]*\}|\$\{@:\d+(?::\d+)?\}|\$(?:ARGUMENTS|@|\d+)/;

/**
 * Reconnaît un message tiré d'un modèle : son texte fixe, avec n'importe quoi
 * à la place des paramètres. Un modèle illisible, ou sans texte fixe, ne
 * reconnaît rien : le message paraît alors sans lien avec la commande.
 */
function templateMatcher(path: string | undefined): (message: string) => boolean {
	const never = () => false;
	if (!path) return never;
	let body: string;
	try {
		body = lf(readFileSync(path, "utf8")).replace(/^---\n[\s\S]*?\n---(?:\n|$)/, "").trim();
	} catch {
		return never;
	}
	const fixed = body.split(PLACEHOLDER);
	if (fixed.join("").trim() === "") return never;
	return (message) => {
		const text = lf(message).trim();
		if (fixed.length === 1) return text === body;
		// Les bouts sont rognés : un paramètre vide peut toucher un bord.
		const first = fixed[0].trimEnd();
		const last = fixed[fixed.length - 1].trimStart();
		if (!text.startsWith(first)) return false;
		let at = first.length;
		for (const part of fixed.slice(1, -1)) {
			const i = text.indexOf(part, at);
			if (i < 0) return false;
			at = i + part.length;
		}
		return text.length - last.length >= at && text.endsWith(last);
	};
}

function lf(s: string): string {
	return s.replace(/\r\n?/g, "\n");
}
