// Réglages d'approbation retirés : l'extension ne demande plus rien et ne
// bloque plus aucun appel. Quelqu'un qui comptait dessus doit l'apprendre.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

const REMOVED = ["TESKATL_APPROVALS", "TESKATL_APPROVAL_TIMEOUT", "TESKATL_SAFE_TOOLS", "TESKATL_DESTRUCTIVE_TOOLS"];

/** Avertissement à afficher si un réglage retiré est encore posé. */
export function obsoleteWarning(env: NodeJS.ProcessEnv): string | undefined {
	const set = REMOVED.filter((name) => env[name] !== undefined && env[name] !== "");
	if (set.length === 0) return undefined;
	return `Teskatl ne contrôle plus les appels d'outils : ${set.join(", ")} sans effet, aucune approbation ne sera demandée. Pour en garder une, installer une extension de contrôle pour Pi (voir docs/pi-adapter.md).`;
}
