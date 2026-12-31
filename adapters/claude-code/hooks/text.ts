// Lecture des lignes de conversation de Claude Code, en direct et dans
// l'historique.

import type { Content, ToolCall } from "./protocol.ts";

/** Taille maximale d'une sortie d'outil relayée, en caractères. */
export const MAX_OUTPUT = 16 << 10;
/** Taille maximale des arguments d'un outil relayés, encodés. */
export const MAX_ARGUMENTS = 64 << 10;

/** Balise de la sortie d'une commande de shell donnée à l'agent (shell.ts). */
export const SHELL_TAG = "teskatl-shell";

/** Bloc d'une ligne, dans la forme de l'API Messages. */
export interface Block {
	type: string;
	text?: string;
	thinking?: string;
	id?: string;
	name?: string;
	input?: unknown;
	tool_use_id?: string;
	content?: string | Block[];
	is_error?: boolean;
}

/** Texte d'un contenu ; ce qui n'en est pas est nommé entre crochets. */
export function textOf(content: string | Block[] | undefined): string {
	if (content === undefined) return "";
	if (typeof content === "string") return content;
	return content
		.map((b) => (b.type === "text" ? (b.text ?? "") : b.type === "image" ? "[image]" : b.type === "document" ? "[document]" : ""))
		.filter((s) => s !== "")
		.join("\n");
}

export const text = (s: string): Content[] => [{ type: "text", text: s }];

export function output(s: string): Pick<ToolCall, "output" | "truncated"> {
	if (s === "") return {};
	return s.length > MAX_OUTPUT ? { output: s.slice(0, MAX_OUTPUT), truncated: true } : { output: s };
}

/** Un JSON coupé ne se lirait plus : des arguments trop longs sont omis. */
export function args(input: unknown): Pick<ToolCall, "arguments" | "truncated"> {
	if (input === undefined) return {};
	return JSON.stringify(input).length > MAX_ARGUMENTS ? { truncated: true } : { arguments: input };
}

/** Découpe un texte en morceaux d'au plus max unités, sans couper un caractère. */
export function pieces(s: string, max: number): string[] {
	const out: string[] = [];
	for (let i = 0; i < s.length; ) {
		let end = Math.min(i + max, s.length);
		const last = s.charCodeAt(end - 1);
		if (end < s.length && end - i > 1 && last >= 0xd800 && last < 0xdc00) end--;
		out.push(s.slice(i, end));
		i = end;
	}
	return out;
}

const tag = (name: string, s: string): string | undefined => new RegExp(`^\\s*<${name}>([\\s\\S]*?)</${name}>`).exec(s)?.[1];

/**
 * Ce que la personne a tapé, d'après une ligne enregistrée : une commande
 * (« /nom arguments ») ou une ligne de shell (« !commande ») y est balisée.
 * undefined pour une ligne que Claude Code a écrite lui-même.
 */
export function typed(s: string): { text: string; command: boolean } | undefined {
	const name = tag("command-name", s) ?? /<command-name>([\s\S]*?)<\/command-name>/.exec(s)?.[1];
	if (name !== undefined && /^\s*<command-/.test(s)) {
		const rest = /<command-args>([\s\S]*?)<\/command-args>/.exec(s)?.[1]?.trim();
		return { text: `/${name.trim().replace(/^\//, "")}${rest ? ` ${rest}` : ""}`, command: true };
	}
	const shell = tag("bash-input", s);
	if (shell !== undefined) return { text: `!${shell}`, command: true };
	if (s.trim() === "" || /^\s*<(bash-stdout|bash-stderr|local-command-|command-|system-reminder|task-notification)/.test(s)) return undefined;
	if (/^\[Request interrupted by user/.test(s) || s.includes(`<${SHELL_TAG}>`)) return undefined;
	return { text: s, command: false };
}
