import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const tempRoot = mkdtempSync(join(tmpdir(), "explain-grader-test-"));
const stubAgent = join(tempRoot, "pi-coding-agent.cjs");
const stubAi = join(tempRoot, "pi-ai.cjs");
const stubTypes = join(tempRoot, "types.cjs");
const stubTui = join(tempRoot, "pi-tui.cjs");
const stubMdLog = join(tempRoot, "md-log.cjs");
writeFileSync(stubMdLog, `
exports.openNodeView = async () => ({ mode: "node", message: "node view" });
exports.openJournalInEditor = async () => ({ mode: "journal", message: "journal" });
`);
writeFileSync(stubAgent, "exports.defineTool = (t) => t;\n");
writeFileSync(stubAi, "exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n");
writeFileSync(stubTypes, "exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n");
writeFileSync(stubTui, `
class Editor {
	constructor() { this.text = ""; }
	getText() { return this.text; }
	handleInput(data) { this.text += data; }
	render() { return [this.text]; }
	invalidate() {}
}
exports.Editor = Editor;
exports.Key = { enter: "\\r", escape: "\\x1b" };
exports.Loader = class Loader { start() {} stop() {} render() { return ["grading"]; } };
exports.Text = class Text { constructor(text) { this.text = text; } };
exports.matchesKey = (data, key) => data === key;
exports.truncateToWidth = (text, width) => text.slice(0, width);
exports.visibleWidth = text => text.length;
exports.wrapTextWithAnsi = text => [text];
`);
const jiti = createJiti(import.meta.url, {
	alias: {
		"@earendil-works/pi-coding-agent": stubAgent,
		"@earendil-works/pi-ai": stubAi,
		"@earendil-works/pi-tui": stubTui,
		typebox: stubTypes,
		"./md-log": stubMdLog,
	},
});

const { default: registerExplain } = jiti("./explain.ts");
let explainTool;
registerExplain({ registerTool(tool) { explainTool = tool; } });
assert.equal(explainTool?.name, "explain");
assert.ok(
	explainTool.promptGuidelines.some((guideline) =>
		guideline.includes("press `h` while the answer field is empty or in the verdict phase") &&
		guideline.includes("`H` (Shift+H) opens the full journal")
	),
	"generated explain guidance should describe both lesson shortcuts",
);

const savedGraderModel = process.env.PI_EXPLAIN_GRADER_MODEL;
delete process.env.PI_EXPLAIN_GRADER_MODEL;
const calls = [];
const notifications = [];
let component;
let renderRequests = 0;
const rendered = {};
const gradingJson = JSON.stringify({
	verdict: "correct",
	grade: "A",
	summary: "All required claims are present.",
	correctAnswer: "Occupancy counts resident warps.",
	refinements: [],
});
const ctx = {
	hasUI: true,
	model: { provider: "openai", id: "gpt-6.3-astra" },
	modelRegistry: {
		getAvailable: () => [],
		isUsingOAuth: () => true,
		complete: () => assert.fail("grading must use the provider-neutral stream API"),
		streamSimple(model, prompt, options) {
			calls.push({ model, prompt, options });
			return { result: async () => ({ content: [{ type: "text", text: gradingJson }] }) };
		},
	},
	ui: {
		notify(message, level) {
			notifications.push({ message, level });
		},
		custom(factory) {
			return new Promise((done) => {
				const tui = {
					requestRender() {
						renderRequests++;
						if (renderRequests === 1) rendered.grading = component.render(120).join("\n");
						if (renderRequests === 2) {
							rendered.verdict = component.render(120).join("\n");
							queueMicrotask(() => {
								component.handleInput("h");
								component.handleInput("\r");
							});
						}
					},
				};
				const theme = { fg: (_color, text) => text, bold: (text) => text };
				component = factory(tui, theme, {}, done);
				rendered.empty = component.render(120).join("\n");
				component.handleInput("shift+h");
				component.handleInput("h");
				component.handleInput(" ");
				component.handleInput("h");
				component.handleInput("Occupancy counts resident warps.");
				rendered.composing = component.render(120).join("\n");
				component.handleInput("\r");
				component.handleInput("shift+h");
			});
		},
	},
};

const signal = new AbortController().signal;
const result = await explainTool.execute(
	"grader-regression",
	{
		question: "What does occupancy count?",
		expected: "Occupancy counts resident warps, not currently executing warps.",
	},
	signal,
	undefined,
	ctx,
);

assert.equal(calls.length, 1);
assert.deepEqual(calls[0].model, ctx.model, "the active OAuth model reaches streamSimple unchanged, without a fallback");
assert.equal(calls[0].options.signal, signal);
assert.equal(calls[0].options.maxTokens, 800);
assert.equal(calls[0].options.reasoning, "low");
assert.ok(!Object.hasOwn(calls[0].options, "reasoningEffort"));
assert.match(calls[0].prompt.messages[0].content, /Learner's answer \(their own words\):\nhOccupancy/);
assert.equal(notifications.filter(({ message }) => message === "Opening lesson journal…").length, 2);
assert.equal(notifications.filter(({ message }) => message === "Opening current node…").length, 2);
assert.match(rendered.empty, /h \(empty\) — node · H — journal/);
assert.match(rendered.composing, /hOccupancy counts resident warps\./);
assert.match(rendered.grading, /H — journal · Esc — abort grading/);
assert.match(rendered.verdict, /Enter — continue · h — node · H — journal/);
assert.equal(result.details.grading.verdict, "correct");
assert.match(result.content[0].text, /Grader verdict: CORRECT/);

if (process.env.EXPLAIN_TEST_EVIDENCE === "1") {
	console.log([
		"EMPTY ANSWER — bare h opened the node view, Shift+H the journal, without changing the answer:",
		rendered.empty,
		"",
		"COMPOSING — printable h stayed in the answer:",
		rendered.composing,
		"",
		"GRADING — Shift+H remained available:",
		rendered.grading,
		"",
		"VERDICT — bare h opened the node view:",
		rendered.verdict,
	].join("\n"));
}
const allowedProviders = ["claude-code", "openai", "opengateway"];
const retiredProviders = ["fireworks", "openai-codex", "radius", "anthropic", "local", "llama.cpp", "google"];
const available = [...allowedProviders, ...retiredProviders].map((provider) => ({
	provider, id: provider === "claude-code" ? "claude-opus-5-5" : "gpt-6.3-astra",
}));
ctx.modelRegistry.getAvailable = () => available;

async function checkGrader({ provider = "claude-code", oauth = true, override, selected }) {
	if (override === undefined) delete process.env.PI_EXPLAIN_GRADER_MODEL;
	else process.env.PI_EXPLAIN_GRADER_MODEL = override;
	ctx.model = available.find((model) => model.provider === provider);
	ctx.modelRegistry.isUsingOAuth = () => oauth;
	renderRequests = 0;
	const before = calls.length;
	const graded = await explainTool.execute("policy", {
		question: "What does occupancy count?",
		expected: "Occupancy counts resident warps.",
	}, signal, undefined, ctx);
	if (selected) {
		assert.equal(calls.length, before + 1, `${provider}, OAuth=${oauth}, override=${override}`);
		assert.deepEqual(calls.at(-1).model, selected);
		assert.equal(graded.details.grading.verdict, "correct");
	} else {
		assert.equal(calls.length, before, `no fallback for ${provider}, OAuth=${oauth}, override=${override}`);
		assert.equal(graded.details.grading, undefined);
		assert.match(graded.content[0].text, /Grader fork unavailable: no eligible grader/);
		assert.match(rendered.verdict, /grading unavailable/);
		assert.match(graded.content[0].text, /Evaluate the prose yourself/);
	}
}
try {
	for (const provider of [...allowedProviders, ...retiredProviders]) {
		const model = available.find((model) => model.provider === provider);
		for (const oauth of [true, false]) {
			await checkGrader({ provider, oauth,
				selected: oauth && ["claude-code", "openai"].includes(provider) ? model : undefined });
			await checkGrader({ provider, oauth, override: `${provider}/${model.id}`,
				selected: allowedProviders.includes(provider) && (provider === "opengateway" || oauth)
					? model : undefined });
		}
	}
	for (const override of ["", " ", "malformed", "openai/", "openai/missing", "claude-code/missing", "anthropic/missing", "/grader/model", "OPENAI/grader/model"]) {
		await checkGrader({ override });
	}
	await checkGrader({ provider: "local", oauth: false, override: " opengateway/gpt-6.3-astra ",
		selected: { provider: "opengateway", id: "gpt-6.3-astra" } });
	await checkGrader({ provider: "local", oauth: true, override: " openai/gpt-6.3-astra ",
		selected: { provider: "openai", id: "gpt-6.3-astra" } });
	ctx.model = undefined;
	delete process.env.PI_EXPLAIN_GRADER_MODEL;
	renderRequests = 0;
	const before = calls.length;
	const missing = await explainTool.execute("missing-model", { question: "Question?", expected: "Claim" }, signal, undefined, ctx);
	assert.equal(calls.length, before);
	assert.match(missing.content[0].text, /no eligible grader/);

	process.env.PI_EXPLAIN_GRADER_MODEL = "openai/gpt-6.3-astra";
	ctx.modelRegistry.streamSimple = (model) => {
		calls.push({ model });
		return { result: async () => { throw new Error("provider unavailable"); } };
	};
	renderRequests = 0;
	const failed = await explainTool.execute("failed-model", { question: "Question?", expected: "Claim" }, signal, undefined, ctx);
	assert.equal(calls.length, before + 1, "a failed explicit grader never retries another provider");
	assert.match(failed.content[0].text, /grader call failed: provider unavailable/);
	assert.equal(failed.details.grading, undefined);
} finally {
	if (savedGraderModel === undefined) delete process.env.PI_EXPLAIN_GRADER_MODEL;
	else process.env.PI_EXPLAIN_GRADER_MODEL = savedGraderModel;
	rmSync(tempRoot, { recursive: true, force: true });
}
console.log("explain shortcut and grader policy regressions passed");
