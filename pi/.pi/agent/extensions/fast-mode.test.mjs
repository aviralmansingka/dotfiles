import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const tempRoot = mkdtempSync(join(tmpdir(), "fast-mode-test-"));
const stubPi = join(tempRoot, "pi-coding-agent.cjs");
writeFileSync(stubPi, "module.exports = {};\n");
const jiti = createJiti(import.meta.url, {
	alias: { "@earendil-works/pi-coding-agent": stubPi },
});
const savedFastMode = process.env.PI_FAST_MODE;
delete process.env.PI_FAST_MODE;

try {
	const { applyFastMode, fastModeEnabled, default: fastMode } = jiti("./fast-mode.ts");
	const gptModel = { provider: "openai", id: "gpt-5.5" };
	const base = { model: "gpt-5.5", input: [{ role: "user", content: "hi" }] };
	const fast = applyFastMode(base, gptModel);
	assert.deepEqual(fast, { ...base, service_tier: "priority" });
	assert.equal(base.service_tier, undefined, "incoming payload is never mutated");
	assert.notEqual(fast, base);
	assert.equal(applyFastMode(base, gptModel, false), undefined);
	assert.equal(applyFastMode({ model: "o3" }, { provider: "openai", id: "o3" }), undefined);
	assert.equal(applyFastMode(base, undefined), undefined);
	for (const payload of [null, [], "payload"]) assert.equal(applyFastMode(payload, gptModel), undefined);
	const flex = { ...base, service_tier: "flex" };
	assert.equal(applyFastMode(flex, gptModel), undefined, "an explicit tier wins");
	assert.equal(flex.service_tier, "flex");
	for (const provider of ["openai-codex", "fireworks", "radius", "claude-code", "local", "anthropic", "opengateway"]) {
		assert.equal(applyFastMode(base, { provider, id: "gpt-5.5" }), undefined, `${provider} never gets a priority tier`);
	}
	for (const value of ["off", "OFF", " 0 ", "false", "No"]) {
		assert.equal(fastModeEnabled({ PI_FAST_MODE: value }), false, `${value} disables at load`);
	}
	assert.equal(fastModeEnabled({ PI_FAST_MODE: "1" }), true);
	assert.equal(fastModeEnabled({}), true);

	function makeSession(env) {
		if (env === undefined) delete process.env.PI_FAST_MODE;
		else process.env.PI_FAST_MODE = env;
		const hooks = new Map();
		const commands = new Map();
		const notifications = [];
		fastMode({
			on: (name, handler) => hooks.set(name, handler),
			registerCommand: (name, command) => commands.set(name, command),
			setModel: () => assert.fail("/fast must never switch models"),
		});
		return {
			hook: hooks.get("before_provider_request"),
			fast: commands.get("fast"),
			notifications,
			makeCtx: (model) => ({
				model,
				get modelRegistry() { assert.fail("/fast must not look up sibling models"); },
				ui: { notify: (message, kind) => notifications.push({ message, kind }) },
			}),
		};
	}
	const alias = { provider: "openai", id: "latest-astra", api: "pi-virtual" };
	const aliasSession = makeSession();
	assert.deepEqual(aliasSession.hook({ payload: base }, { model: alias }), { ...base, service_tier: "priority" }, "physical payload model controls priority for a virtual selection");
	assert.equal(aliasSession.hook({ payload: flex }, { model: alias }), undefined, "explicit tiers survive alias routing");
	for (const model of ["o3", "latest-astra", null, 42, {}]) {
		assert.equal(aliasSession.hook({ payload: { model } }, { model: alias }), undefined);
		assert.equal(aliasSession.hook({ payload: { model } }, { model: gptModel }), undefined, "invalid or non-GPT payload models never inherit priority from the selection");
	}
	assert.equal(aliasSession.hook({ payload: {} }, { model: alias }), undefined);
	for (const provider of ["anthropic", "opengateway", "fireworks", "openai-codex"]) {
		assert.equal(aliasSession.hook({ payload: base }, { model: { ...alias, provider } }), undefined, "a GPT payload cannot bypass the provider check");
	}
	await aliasSession.fast.handler("", aliasSession.makeCtx(alias));
	assert.match(aliasSession.notifications.at(-1).message, /latest-astra: OpenAI priority tier for gpt-\* requests/);
	await aliasSession.fast.handler("off", aliasSession.makeCtx(alias));
	assert.equal(aliasSession.hook({ payload: base }, { model: alias }), undefined);
	await aliasSession.fast.handler("on", aliasSession.makeCtx(alias));
	assert.equal(aliasSession.hook({ payload: base }, { model: alias }).service_tier, "priority");
	const wiring = makeSession();
	const hookThrough = () => wiring.hook({ payload: base }, { model: gptModel });
	assert.equal(hookThrough().service_tier, "priority");
	await wiring.fast.handler("off", wiring.makeCtx(gptModel));
	assert.equal(hookThrough(), undefined);
	await wiring.fast.handler("on", wiring.makeCtx(gptModel));
	assert.equal(hookThrough().service_tier, "priority");
	await wiring.fast.handler("toggle", wiring.makeCtx(gptModel));
	assert.equal(hookThrough(), undefined);
	await wiring.fast.handler("toggle", wiring.makeCtx(gptModel));
	assert.equal(hookThrough().service_tier, "priority");
	await wiring.fast.handler("", wiring.makeCtx(gptModel));
	assert.match(wiring.notifications.at(-1).message, /ON.*gpt-5\.5.*OpenAI priority tier/);
	await wiring.fast.handler("off", wiring.makeCtx(gptModel));
	await wiring.fast.handler("", wiring.makeCtx(gptModel));
	assert.match(wiring.notifications.at(-1).message, /OFF/);
	for (const model of [
		{ provider: "fireworks", id: "glm-latest" },
		{ provider: "fireworks", id: "glm-fast-latest" },
		{ provider: "openai-codex", id: "gpt-5.1-codex" },
		{ provider: "anthropic", id: "claude-4" },
		{ provider: "opengateway", id: "gpt-5.5" },
	]) {
		for (const arg of ["", "on", "off", "toggle"]) {
			await wiring.fast.handler(arg, wiring.makeCtx(model));
			assert.match(wiring.notifications.at(-1).message, /no fast variant/);
			assert.equal(wiring.hook({ payload: base }, { model }), undefined);
		}
	}
	await wiring.fast.handler("", wiring.makeCtx(undefined));
	assert.match(wiring.notifications.at(-1).message, /no active model/);
	const envOff = makeSession("off");
	assert.equal(envOff.hook({ payload: base }, { model: gptModel }), undefined);
	await envOff.fast.handler("on", envOff.makeCtx(gptModel));
	assert.equal(envOff.hook({ payload: base }, { model: gptModel }).service_tier, "priority");
	const usage = makeSession();
	await usage.fast.handler("warp", usage.makeCtx(gptModel));
	assert.equal(usage.notifications.length, 1);
	assert.match(usage.notifications[0].message, /[Uu]sage.*\/fast/);
	assert.equal(usage.notifications[0].kind, "warning");
	assert.equal(usage.hook({ payload: base }, { model: gptModel }).service_tier, "priority");
	console.log("fast-mode.test.mjs: all assertions passed");
} finally {
	if (savedFastMode === undefined) delete process.env.PI_FAST_MODE;
	else process.env.PI_FAST_MODE = savedFastMode;
	rmSync(tempRoot, { recursive: true, force: true });
}
