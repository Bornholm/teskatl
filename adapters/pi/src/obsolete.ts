// Réglages retirés. Ceux des approbations : l'extension ne demande plus rien
// et ne bloque plus aucun appel ; quelqu'un qui comptait dessus doit
// l'apprendre. TESKATL_SEND_ANYWHERE : send_to_phone n'est plus confiné.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

const APPROVALS = ["TESKATL_APPROVALS", "TESKATL_APPROVAL_TIMEOUT", "TESKATL_SAFE_TOOLS", "TESKATL_DESTRUCTIVE_TOOLS"];
const ANYWHERE = "TESKATL_SEND_ANYWHERE";

/** Avertissement à afficher si un réglage retiré est encore posé. */
export function obsoleteWarning(env: NodeJS.ProcessEnv): string | undefined {
	const out: string[] = [];
	const set = APPROVALS.filter((name) => env[name]);
	if (set.length > 0) {
		out.push(
			`Teskatl ne contrôle plus les appels d'outils : ${set.join(", ")} sans effet, aucune approbation ne sera demandée. Pour en garder une, installer une extension de contrôle pour Pi (voir docs/pi-adapter.md).`,
		);
	}
	if (env[ANYWHERE]) {
		out.push(`${ANYWHERE} sans effet : send_to_phone envoie tout fichier lisible. Pour le limiter au répertoire de travail, poser TESKATL_SEND_CWD_ONLY=1.`);
	}
	return out.length > 0 ? out.join("\n") : undefined;
}
