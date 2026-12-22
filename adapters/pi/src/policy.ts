// Politique d'approbation de l'adaptateur (F-11).
//
// Pi n'a pas de mécanisme d'approbation : l'adaptateur décide quels appels
// d'outils attendent une décision humaine. Trois politiques :
//
//   never        aucune demande ajoutée ;
//   destructive  les appels d'outils destructeurs, selon la règle ci-dessous ;
//   always       tous les appels d'outils.
//
// Règle « outil destructeur », dans l'ordre, la première qui s'applique :
//
//   1. l'outil est nommé dans TESKATL_SAFE_TOOLS : non destructeur ;
//   2. l'outil est nommé dans TESKATL_DESTRUCTIVE_TOOLS : destructeur ;
//   3. l'outil porte des annotations (indications de son auteur, au sens des
//      annotations d'outils MCP) : non destructeur s'il se dit en lecture
//      seule (readOnlyHint) ou explicitement non destructeur
//      (destructiveHint: false), destructeur sinon, comme le veut la valeur
//      par défaut de destructiveHint ;
//   4. l'outil est dans la liste par défaut des outils de Pi en lecture
//      seule (read, grep, find, ls) : non destructeur ;
//   5. sinon, destructeur. Un outil inconnu sans annotation (bash,
//      powershell, edit, write, outils d'extensions) demande une décision :
//      dans le doute, la sécurité l'emporte (PF-08).
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

export type ApprovalMode = "never" | "destructive" | "always";

/** Indications d'un outil sur ce qu'il fait (voir ToolAnnotations de Pi). */
export interface ToolHints {
	readOnlyHint?: boolean;
	destructiveHint?: boolean;
}

export interface ApprovalPolicy {
	mode: ApprovalMode;
	/** Échéance d'une demande, en ms ; undefined : sans échéance (défaut). */
	timeoutMs?: number;
	/** Outils toujours tenus pour destructeurs. */
	destructive: Set<string>;
	/** Outils toujours tenus pour non destructeurs. */
	safe: Set<string>;
}

/** Politique par défaut : les outils destructeurs. */
export const DEFAULT_MODE: ApprovalMode = "destructive";

/** Outils de Pi en lecture seule, quand l'outil ne dit rien de lui-même. */
export const DEFAULT_SAFE_TOOLS: readonly string[] = ["read", "grep", "find", "ls"];

function list(value: string | undefined): Set<string> {
	return new Set(
		(value ?? "")
			.split(",")
			.map((s) => s.trim())
			.filter((s) => s !== ""),
	);
}

/**
 * Échéance la plus longue qu'un minuteur sait attendre (2^31-1 ms, environ
 * 24,8 jours) : au-delà, setTimeout se déclenche aussitôt.
 */
export const MAX_TIMEOUT_MS = 2 ** 31 - 1;

/**
 * Lit la politique dans l'environnement :
 *   TESKATL_APPROVALS          never, destructive ou always (défaut destructive)
 *   TESKATL_APPROVAL_TIMEOUT   échéance en secondes (défaut : aucune)
 *   TESKATL_DESTRUCTIVE_TOOLS  outils toujours destructeurs, séparés par des virgules
 *   TESKATL_SAFE_TOOLS         outils jamais destructeurs, séparés par des virgules
 * Une valeur invalide est signalée par warn et remplacée par la valeur par
 * défaut, jamais par une politique plus permissive.
 */
export function loadPolicy(env: NodeJS.ProcessEnv = process.env, warn?: (msg: string) => void): ApprovalPolicy {
	let mode: ApprovalMode = DEFAULT_MODE;
	const raw = env.TESKATL_APPROVALS?.trim().toLowerCase();
	if (raw) {
		if (raw === "never" || raw === "destructive" || raw === "always") mode = raw;
		else warn?.(`TESKATL_APPROVALS=${raw} inconnu : politique ${DEFAULT_MODE}`);
	}
	let timeoutMs: number | undefined;
	const t = env.TESKATL_APPROVAL_TIMEOUT?.trim();
	if (t) {
		const n = Number(t);
		if (Number.isFinite(n) && n > 0) {
			timeoutMs = Math.round(n * 1000);
			// Plafonnée plutôt qu'écartée : la demande expire (refus) au
			// plus tard au plafond, jamais aussitôt ni jamais acceptée.
			if (timeoutMs > MAX_TIMEOUT_MS) {
				warn?.(`TESKATL_APPROVAL_TIMEOUT=${t} trop grand : échéance ramenée à ${Math.floor(MAX_TIMEOUT_MS / 1000)} s`);
				timeoutMs = MAX_TIMEOUT_MS;
			}
		} else warn?.(`TESKATL_APPROVAL_TIMEOUT=${t} invalide : sans échéance`);
	}
	return { mode, timeoutMs, destructive: list(env.TESKATL_DESTRUCTIVE_TOOLS), safe: list(env.TESKATL_SAFE_TOOLS) };
}

/** Dit si un outil est destructeur, selon la règle documentée en tête. */
export function isDestructive(policy: ApprovalPolicy, toolName: string, hints?: ToolHints): boolean {
	if (policy.safe.has(toolName)) return false;
	if (policy.destructive.has(toolName)) return true;
	if (hints && (hints.readOnlyHint !== undefined || hints.destructiveHint !== undefined)) {
		if (hints.readOnlyHint === true) return false;
		return hints.destructiveHint !== false;
	}
	return !DEFAULT_SAFE_TOOLS.includes(toolName);
}

/** Dit si un appel de cet outil attend une décision. */
export function needsApproval(policy: ApprovalPolicy, toolName: string, hints?: ToolHints): boolean {
	switch (policy.mode) {
		case "never":
			return false;
		case "always":
			return true;
		default:
			return isDestructive(policy, toolName, hints);
	}
}
