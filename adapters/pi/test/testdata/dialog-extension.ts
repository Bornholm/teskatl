// Extension de test, chargée par conformance_test.go à côté de l'adaptateur :
// une instruction qui contient « dialogue-de-test » ouvre un dialogue au
// début du tour, fermé seul après deux secondes.
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI): void {
	let armed = false;
	pi.on("input", (e) => {
		armed = e.text.includes("dialogue-de-test");
	});
	pi.on("agent_start", async (_e, ctx) => {
		if (!armed) return;
		armed = false;
		await ctx.ui.confirm("Dialogue de test", "Se ferme seul.", { timeout: 2000 });
	});
}
