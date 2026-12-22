// Dialogues ouverts dans le terminal par l'agent ou ses extensions.
//
// L'agent prévient de l'ouverture et de la fermeture d'une période
// d'attente, sans dire quelle extension l'a ouverte, et fond les dialogues
// imbriqués ou simultanés dans la première : une ouverture et une fermeture
// par période (withUIPrompt, dans le lanceur d'extensions de Pi 1.10).
// L'adaptateur le signale aux clients ; il n'ouvre lui-même aucun dialogue
// et ne répond à aucun.
//
// Pi remet chaque événement aux extensions l'une après l'autre. Une autre
// extension qui tarde sur une fermeture peut donc la faire arriver après
// l'ouverture suivante : les ouvertures sont comptées, et seule la dernière
// fermeture ferme.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import type { LocalPrompt } from "./protocol.ts";

/** Longueur maximale du titre transmis. */
const MAX_TITLE = 200;

const KINDS: Record<string, LocalPrompt["kind"]> = { confirm: "confirm", select: "select", input: "input", editor: "input" };

/** Dialogue à signaler, d'après le genre et le titre donnés par l'agent. */
export function localPrompt(kind: string, title?: string): LocalPrompt {
	const prompt: LocalPrompt = { kind: KINDS[kind] ?? "other" };
	const clean = cleanTitle(title);
	if (clean) prompt.title = clean;
	return prompt;
}

/** Première ligne du titre, sans séquences de terminal ni caractères de contrôle. */
function cleanTitle(title: string | undefined): string {
	const line = (title ?? "")
		.replace(/\u001b\[[0-9;?]*[ -/]*[@-~]/g, "")
		.trim()
		.split(/\r?\n/, 1)[0]
		.replace(/[\u0000-\u001f\u007f-\u009f]/g, "")
		.trim();
	const chars = [...line];
	return chars.length > MAX_TITLE ? `${chars.slice(0, MAX_TITLE).join("")}…` : line;
}

/** Suit la période d'attente en cours. */
export class PromptSpan {
	private depth = 0;
	/** Dialogue signalé. */
	current: LocalPrompt | undefined;

	/**
	 * Une ouverture. prompt absent : elle est comptée sans être signalée.
	 * Rend vrai si le dialogue signalé a changé.
	 */
	start(prompt: LocalPrompt | undefined): boolean {
		this.depth++;
		if (!prompt) return false;
		this.current = prompt;
		return true;
	}

	/** Une fermeture. Rend vrai si le dialogue signalé est fermé. */
	end(): boolean {
		this.depth = Math.max(0, this.depth - 1);
		if (this.depth > 0 || !this.current) return false;
		this.current = undefined;
		return true;
	}
}
