// Commandes de shell d'un client : « !commande », comme au terminal.
//
// Claude Code n'exécute pas les siennes à la demande d'un mod : ce mod les
// lance lui-même, et donne leur sortie à l'agent.

import { MAX_OUTPUT, SHELL_TAG as TAG } from "./text.ts";

/** Durée maximale d'une commande. */
export const SHELL_TIMEOUT = 10 * 60_000;

export interface ShellCommand {
	command: string;
	/** « !!commande » : l'agent n'en sait rien. */
	hidden: boolean;
}

export function shellOf(text: string): ShellCommand | undefined {
	const m = /^(!!?)\s*([^!\s][\s\S]*)$/.exec(text.trim());
	return m ? { command: m[2] as string, hidden: m[1] === "!!" } : undefined;
}

/** Fin d'une sortie : dans une sortie trop longue, l'erreur est à la fin. */
export class Tail {
	private s = "";
	private cut = false;
	add(piece: string): void {
		this.s += piece;
		if (this.s.length <= 2 * MAX_OUTPUT) return;
		this.s = this.s.slice(-MAX_OUTPUT);
		this.cut = true;
	}
	/** La sortie, puis ce qu'il faut savoir de sa fin. */
	text(end = ""): { output?: string; truncated?: boolean } {
		// Couleurs et déplacements du curseur.
		const clean = this.s.replace(/\x1b\[[0-?]*[ -/]*[@-~]/g, "").replace(/\s+$/, "");
		const room = MAX_OUTPUT - (end ? end.length + 1 : 0);
		const output = [clean.slice(-room), end].filter(Boolean).join("\n");
		return { ...(output ? { output } : {}), ...(this.cut || clean.length > room ? { truncated: true } : {}) };
	}
}

export function report(command: string, output: string | undefined, truncated: boolean | undefined): string {
	return `<${TAG}>\nLa personne a lancé cette commande elle-même, depuis Teskatl. Sa sortie est donnée pour information : ne la commente que si elle le demande.\n$ ${command}\n${truncated ? "[début omis]\n" : ""}${output ?? "[aucune sortie]"}\n</${TAG}>`;
}
