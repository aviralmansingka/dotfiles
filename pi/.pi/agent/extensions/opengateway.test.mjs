import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const tempRoot = mkdtempSync(join(tmpdir(), "opengateway-test-"));
const stubPi = join(tempRoot, "pi-agent.cjs");
writeFileSync(stubPi, "exports.registerCommand = () => {};\n");
const jiti = createJiti(import.meta.url, {
	alias: { "@earendil-works/pi-coding-agent": stubPi },
});

try {
	const ext = jiti("./opengateway.ts");

	assert.equal(typeof ext.default, "function", "default export must be a factory");

	const registrations = [];
	const apiCalls = [];
	ext.default({
		registerProvider: (name, config) => {
			registrations.push({ name, config });
		},
		registerCommand: () => {
			apiCalls.push("registerCommand");
		},
	});

	assert.equal(registrations.length, 1, "exactly one provider registration");
	assert.equal(apiCalls.length, 0, "no other extension APIs used");
	const [registration] = registrations;
	assert.equal(registration.name, "opengateway");

	const { config } = registration;
	assert.equal(config.name, "OpenGateway");
	assert.equal(config.baseUrl, "https://apis.opengateway.ai/v1");
	assert.equal(config.api, "openai-completions");
	assert.equal(config.apiKey, "$OPENGATEWAY_API_KEY");
	assert.equal(config.authHeader, true);
	assert.equal(config.refreshModels, undefined, "static single-model provider");

	const models = config.models;
	assert.equal(models.length, 1);
	const model = models[0];
	assert.equal(model.id, "deepseek/deepseek-v4.1-flash-ultrafast");
	assert.equal(model.name, "DeepSeek V4.1 Flash UltraFast");
	assert.equal(model.reasoning, true);
	assert.deepEqual(model.input, ["text", "image"]);
	assert.equal(model.contextWindow, 1_000_000);
	assert.equal(model.maxTokens, 65_536);
	assert.deepEqual(model.cost, { input: 0.3, output: 1.2, cacheRead: 0.006, cacheWrite: 0 });
	assert.deepEqual(model.thinkingLevelMap, { minimal: null, xhigh: null, max: null });
	assert.equal(model.promptCache, undefined);

	console.log("opengateway.test.mjs: all assertions passed");
} finally {
	rmSync(tempRoot, { recursive: true, force: true });
}
