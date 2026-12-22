// Service systemd utilisateur du démon : quand s'abstenir d'en démarrer un.
//
// Un service activé démarre avec la session de l'utilisateur, et systemd le
// relance s'il tombe. S'il est arrêté, c'est donc que la personne l'a arrêté,
// pour une mise à jour le plus souvent, ou qu'il a échoué. Un démon détaché
// prendrait alors son socket et son fichier d'état, et le service ne pourrait
// plus démarrer (code 4). Le démarrer à sa place ne vaut pas mieux : il
// repartirait avec l'ancien binaire, et le démarrage que la personne lance
// après la mise à jour ne ferait rien. L'extension attend, et dit comment
// démarrer le service.
//
// Un service qui démarre, s'arrête ou tourne a la même priorité sans être
// activé : pendant un redémarrage, le socket manque un instant.
//
// Ce module ne dépend pas de Pi à l'exécution : il est testé seul.

import { execFile } from "node:child_process";
import { defaultSocketPath } from "./connection.ts";

export const SERVICE = "teskatl.service";

/**
 * Dit s'il faut consulter le service avant de démarrer un démon. Il n'écoute
 * que sur le socket par défaut, et avec TESKATL_SPAWN=systemd la personne a
 * choisi de le démarrer. Une autre valeur ne choisit rien : elle ne lève pas
 * cette précaution.
 */
export function checksService(socketPath: string, env: NodeJS.ProcessEnv = process.env): boolean {
	return env.TESKATL_SPAWN !== "systemd" && socketPath === defaultSocketPath({ ...env, TESKATL_SOCKET: undefined });
}

/** Lance systemctl et rend sa sortie ; rejette s'il manque ou échoue. */
export type Systemctl = (args: string[]) => Promise<string>;

const systemctl: Systemctl = (args) =>
	new Promise((resolve, reject) => {
		const child = execFile("systemctl", args, { timeout: 2000 }, (err, stdout) => (err ? reject(err) : resolve(stdout)));
		child.unref();
	});

/**
 * Dit pourquoi laisser le démon à son service, ou undefined si rien ne s'y
 * oppose : pas de systemd, service absent, ou ni activé ni en marche.
 */
export async function serviceHold(unit = SERVICE, run: Systemctl = systemctl): Promise<string | undefined> {
	let out: string;
	try {
		out = await run(["--user", "show", unit, "--property=LoadState,UnitFileState,ActiveState"]);
	} catch {
		return undefined;
	}
	const props = new Map(out.split("\n").map((l) => [l.slice(0, l.indexOf("=")), l.slice(l.indexOf("=") + 1).trim()]));
	if (props.get("LoadState") !== "loaded") return undefined;
	const state = props.get("ActiveState") ?? "";
	const start = `systemctl --user start ${unit.replace(/\.service$/, "")}`;
	if (["active", "activating", "deactivating", "reloading", "refreshing"].includes(state)) return "service en cours de démarrage ou d'arrêt";
	if (!props.get("UnitFileState")?.startsWith("enabled")) return undefined;
	return state === "failed" ? `service en échec : ${start}` : `service arrêté : ${start}`;
}
