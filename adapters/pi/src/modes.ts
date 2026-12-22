/**
 * Dit si une session de ce mode est reliée au démon. Un Pi sans terminal est
 * lancé par un programme (revue de code, sous-agent, script) : personne ne le
 * suit, et il remplirait la liste des sessions du téléphone.
 */
export function followed(mode: string | undefined, env: NodeJS.ProcessEnv = process.env): boolean {
	return mode === "tui" || env.TESKATL_HEADLESS === "1";
}
