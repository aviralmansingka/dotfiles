import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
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
	assert.equal(config.refreshModels, undefined, "static provider with list prices");

	const models = config.models;
	assert.equal(models.length, 2);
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

	const ergo = models[1];
	assert.equal(ergo.id, "amazon/ergo-1.0-ultrafast");
	assert.equal(ergo.name, "Amazon Ergo 1.0 UltraFast");
	assert.equal(ergo.reasoning, true);
	assert.deepEqual(ergo.input, ["text"]);
	assert.equal(ergo.contextWindow, 1_000_000);
	assert.equal(ergo.maxTokens, 65_536);
	assert.deepEqual(ergo.cost, { input: 1, output: 3, cacheRead: 0.03, cacheWrite: 0 });
	assert.deepEqual(ergo.thinkingLevelMap, {
		off: null, minimal: null, low: null, medium: null, high: "high", xhigh: null, max: null,
	});
	assert.equal(ergo.promptCache, undefined);
	assert.deepEqual(ergo.compat, { supportsReasoningEffort: false }, "use fixed default reasoning without an unverified effort field");
	const configFile = JSON.parse(readFileSync(new URL("../models.json", import.meta.url), "utf8"));
	assert.equal(configFile.providers.opengateway, undefined, "the extension owns OpenGateway registration");

	const held = Symbol.for("OPENGATEWAY_API_KEY");
	globalThis[held] = "!a$b";
	assert.equal(ext.openGatewayKeySpec(), "$!a$$b", "a withheld key is passed as an escaped literal");
	delete globalThis[held];

	const preload = new URL("../../../../nix/packages/pi/withhold-key.mjs", import.meta.url).href;
	const probe = `
		const inherited = require("node:child_process").execFileSync("env", { encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] });
		console.log(JSON.stringify([globalThis[Symbol.for("OPENGATEWAY_API_KEY")], inherited.includes("probe-key")]));`;
	const child = spawnSync(process.execPath, ["--import", preload, "-e", probe], {
		encoding: "utf8",
		env: { ...process.env, OPENGATEWAY_API_KEY: "probe-key" },
	});
	assert.deepEqual(JSON.parse(child.stdout), ["probe-key", false], "pi holds the key and its children do not inherit it");

	console.log("opengateway.test.mjs: all assertions passed");
} finally {
	rmSync(tempRoot, { recursive: true, force: true });
}
