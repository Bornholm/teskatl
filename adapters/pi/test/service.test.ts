import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { defaultSocketPath } from "../src/connection.ts";
import { checksService, serviceHold } from "../src/service.ts";

const show = (load: string, file: string, active: string) => async (args: string[]) => {
	assert.deepEqual(args.slice(0, 3), ["--user", "show", "teskatl.service"]);
	return `LoadState=${load}\nActiveState=${active}\nUnitFileState=${file}\n`;
};

describe("service systemd du démon", () => {
	it("laisse la main à un service activé, même arrêté ou en échec", async () => {
		assert.match((await serviceHold(undefined, show("loaded", "enabled", "inactive"))) ?? "", /arrêté : systemctl --user start teskatl$/);
		assert.match((await serviceHold(undefined, show("loaded", "enabled", "failed"))) ?? "", /échec/);
		assert.ok(await serviceHold(undefined, show("loaded", "enabled-runtime", "inactive")));
	});

	it("laisse la main pendant un redémarrage, service activé ou non", async () => {
		for (const state of ["deactivating", "activating", "active", "reloading"]) assert.ok(await serviceHold(undefined, show("loaded", "disabled", state)), state);
	});

	it("ne s'oppose à rien sans service utilisable", async () => {
		assert.equal(await serviceHold(undefined, show("not-found", "", "inactive")), undefined);
		assert.equal(await serviceHold(undefined, show("masked", "masked", "inactive")), undefined);
		assert.equal(await serviceHold(undefined, show("loaded", "disabled", "inactive")), undefined);
		assert.equal(await serviceHold(undefined, async () => ""), undefined);
		assert.equal(await serviceHold(undefined, async () => Promise.reject(new Error("ENOENT"))), undefined);
	});

	it("n'est consulté que pour le socket par défaut, sauf TESKATL_SPAWN=systemd", () => {
		const env = { XDG_RUNTIME_DIR: "/run/user/1" };
		const socket = defaultSocketPath(env);
		assert.equal(checksService(socket, env), true);
		for (const v of ["1", "true", "Systemd", ""]) assert.equal(checksService(socket, { ...env, TESKATL_SPAWN: v }), true, v);
		assert.equal(checksService(socket, { ...env, TESKATL_SPAWN: "systemd" }), false);
		assert.equal(checksService("/tmp/autre.sock", { ...env, TESKATL_SOCKET: "/tmp/autre.sock" }), false);
	});
});
