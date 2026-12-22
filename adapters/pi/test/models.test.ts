import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { listModels, modelId, readsImages, reasoningOf, type PiModel } from "../src/models.ts";

// Comme les modèles de Pi : ils portent plus que ce qui doit sortir.
const secret = { baseUrl: "https://cle@exemple.invalid/v1", headers: { Authorization: "Bearer secret" }, apiKey: "secret", cost: { input: 1 } };
const large = { provider: "acme", id: "org/large", name: "Large", input: ["text", "image"], reasoning: true, contextWindow: 200000, ...secret };
const small = { provider: "acme", id: "small", name: "Small", input: ["text"], reasoning: false, contextWindow: 32000, ...secret };
const other = { provider: "zeta", id: "other", ...secret };

const levels = (m: PiModel) => (m.reasoning ? ["off", "high"] : ["off"]);

describe("modèles", () => {
	it("ne dit réglable qu'un raisonnement qui a plusieurs niveaux", () => {
		const one = () => ["high"];
		assert.equal(listModels([large], [], large, one)[0].reasoning, undefined);
		assert.equal(reasoningOf(large, "high", one()), undefined);
		assert.equal(listModels([large], [], large, levels)[0].reasoning, true);
		assert.ok(reasoningOf(large, "high", levels(large)));
	});

	it("liste le courant, les retenus, puis les autres, sans rien d'autre que les champs choisis", () => {
		const list = listModels([other, small, large], [small, { provider: "acme", id: "disparu" }], large, levels);
		assert.deepEqual(list, [
			{ id: "acme/org/large", name: "Large", provider: "acme", images: true, reasoning: true, context: 200000, current: true },
			{ id: "acme/small", name: "Small", provider: "acme", context: 32000, favorite: true },
			{ id: "zeta/other", provider: "zeta" },
		]);
		assert.doesNotMatch(JSON.stringify(list), /secret|invalid|Bearer/);
	});

	it("garde le modèle courant même s'il n'est plus utilisable", () => {
		assert.deepEqual(listModels([small], [], large, levels).map((m) => m.id), ["acme/org/large", "acme/small"]);
		assert.deepEqual(listModels([], [], undefined, levels), []);
	});

	it("dit les images et le raisonnement du modèle", () => {
		assert.equal(modelId(large), "acme/org/large");
		assert.equal(readsImages(large), true);
		assert.equal(readsImages(other), false);
		assert.deepEqual(reasoningOf(large, "low", ["off", "low"]), { level: "low", levels: ["off", "low"] });
		assert.equal(reasoningOf(small, "off", ["off"]), undefined);
		assert.equal(reasoningOf(undefined, "off", ["off", "low"]), undefined);
	});
});
