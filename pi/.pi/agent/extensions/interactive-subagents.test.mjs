import assert from "node:assert/strict";
import { createRequire } from "node:module";
import {
	existsSync,
	mkdirSync,
	mkdtempSync,
	readFileSync,
	readdirSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
	agentIsolationArgs,
	loadAgentDefaultsFromPaths,
	parseAgentDefinition,
} from "./interactive-subagents/pi-extension/subagents/agent-definitions.mjs";
import {
	configuredMcpServerNames,
	formatServerNamespace,
	isMcpAdapterEnabled,
	MCP_NAMESPACE_PREFIX,
	mcpAdapterToolNames,
} from "./interactive-subagents/pi-extension/subagents/mcp-tool-names.mjs";
import { HOMEBREW_JITI, NVM_JITI, resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);

const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI, NVM_JITI] });
const { createJiti } = require(jitiPath);
const jiti = createJiti(import.meta.url);

const savedRexSession = process.env.REX_SESSION;
const savedRexBlock = process.env.REX_BLOCK;
delete process.env.REX_SESSION;
delete process.env.REX_BLOCK;

const surface = jiti("./interactive-subagents/pi-extension/subagents/surface.ts");

for (const name of [
	"isMuxAvailable",
	"muxSetupHint",
	"createSurface",
	"withNewSurface",
	"sendCommand",
	"sendLongCommand",
	"waitForAgentReady",
	"sendAgentPrompt",
	"pollForExit",
	"closeSurface",
	"shellEscape",
	"readScreen",
]) {
	assert.equal(typeof surface[name], "function", `surface.${name} must be a function`);
}
assert.equal(typeof surface.readScreenAsync, "function", "surface.readScreenAsync must be a function");
assert.equal(typeof surface.__pollForExitTest__, "object", "surface.__pollForExitTest__ must be exported");

assert.equal(surface.shellEscape("simple"), "'simple'");
assert.equal(surface.shellEscape("it's"), "'it'\\''s'");

assert.ok(typeof surface.muxSetupHint() === "string" && surface.muxSetupHint().length > 0);

const initialPrompt = jiti("./interactive-subagents/pi-extension/subagents/initial-prompt.ts");
const encodedInitialPrompt = initialPrompt.encodeSubagentInitialPrompt({
	skills: ["professor", "demo-skill"],
	task: "Explain the launch race.",
});
assert.equal(
	initialPrompt.buildSubagentInitialPrompt(
		encodedInitialPrompt,
		[
			{ name: "professor", filePath: "/trusted/professor/SKILL.md", baseDir: "/trusted/professor" },
			{ name: "demo-skill", filePath: "/extension/demo-skill/SKILL.md", baseDir: "/extension/demo-skill" },
		],
		(skill) => `Resolved instructions for ${skill.name}.`,
	),
	'<skill name="professor" location="/trusted/professor/SKILL.md">\n' +
		'References are relative to /trusted/professor.\n\nResolved instructions for professor.\n</skill>\n\n' +
		'<skill name="demo-skill" location="/extension/demo-skill/SKILL.md">\n' +
		'References are relative to /extension/demo-skill.\n\nResolved instructions for demo-skill.\n</skill>\n\n' +
		"Explain the launch race.",
);
assert.throws(
	() => initialPrompt.buildSubagentInitialPrompt(encodedInitialPrompt, [], () => ""),
	/Subagent skill not found: professor/,
);

const shapePayload = (value) => Buffer.from(JSON.stringify(value), "utf8").toString("base64url");
assert.throws(
	() => initialPrompt.buildSubagentInitialPrompt(
		Buffer.from("not json at all", "utf8").toString("base64url"),
		[],
		() => "",
	),
	/Unexpected|Invalid subagent initial prompt/,
	"undecodable input throws instead of producing a prompt",
);
for (const bad of [
	{ skills: "professor", task: "x" },
	{ skills: ["professor"], task: 5 },
	{ task: "no skills key" },
]) {
	assert.throws(
		() => initialPrompt.buildSubagentInitialPrompt(shapePayload(bad), [], () => ""),
		/Invalid subagent initial prompt/,
		JSON.stringify(bad),
	);
}
assert.equal(
	initialPrompt.buildSubagentInitialPrompt(
		initialPrompt.encodeSubagentInitialPrompt({ skills: [], task: "Only the task." }),
		[],
		() => "",
	),
	"Only the task.",
);

const session = jiti("./interactive-subagents/pi-extension/subagents/session.ts");
const registryDir = mkdtempSync(join(tmpdir(), "subagent-name-registry-test-"));
try {
	const entry = { sessionFile: "/tmp/proto-session.jsonl", sessionId: "proto-session" };
	session.registerName(registryDir, "__proto__", entry);
	assert.deepEqual(session.resolveNameInRegistry(registryDir, "__proto__"), entry);
	const registryNames = new Set(Object.keys(session.readNameRegistry(registryDir)));
	assert.deepEqual([...registryNames], ["__proto__"]);
	assert.equal(session.uniqueSubagentName("__proto__", registryNames), "__proto__-2");

	writeFileSync(session.nameRegistryPath(registryDir), "{not json");
	const corrupt = session.readNameRegistry(registryDir);
	assert.equal(Object.getPrototypeOf(corrupt), null, "registry keeps a null prototype");
	assert.deepEqual(Object.keys(corrupt), []);
	writeFileSync(
		session.nameRegistryPath(registryDir),
		JSON.stringify({ bad: { sessionFile: 5, sessionId: null } }),
	);
	assert.equal(session.resolveNameInRegistry(registryDir, "bad"), null);
	session.registerName(registryDir, "worker", { sessionFile: "/tmp/a.jsonl", sessionId: "a" });
	session.registerName(registryDir, "worker", { sessionFile: "/tmp/b.jsonl", sessionId: "b" });
	assert.deepEqual(session.resolveNameInRegistry(registryDir, "worker"), {
		sessionFile: "/tmp/b.jsonl",
		sessionId: "b",
	});
	assert.equal(session.uniqueSubagentName("worker", new Set(["worker", "worker-2"])), "worker-3");
	assert.equal(session.uniqueSubagentName("fresh", new Set(["worker"])), "fresh");
} finally {
	rmSync(registryDir, { recursive: true, force: true });
}

const { interpretExitSidecar } = surface.__pollForExitTest__;
assert.deepEqual(interpretExitSidecar({ type: "error", errorMessage: "boom" }), {
	reason: "error",
	exitCode: 1,
	errorMessage: "boom",
});
assert.deepEqual(interpretExitSidecar({ type: "error" }), {
	reason: "error",
	exitCode: 1,
	errorMessage: "Subagent exited with stopReason=error (no errorMessage in sidecar).",
});
assert.deepEqual(interpretExitSidecar({}), { reason: "done", exitCode: 0 });
assert.deepEqual(surface.__pollForExitTest__.paneKilledResult(), {
	reason: "killed",
	exitCode: 130,
});

assert.deepEqual(agentIsolationArgs("researcher"), []);
assert.deepEqual(agentIsolationArgs("tuicr-review"), []);
const profileRoot = mkdtempSync(join(tmpdir(), "subagent-profile-test-"));
const profileAgentDir = join(profileRoot, ".pi", "agents");
mkdirSync(profileAgentDir, { recursive: true });
const bundledAgentsDir = fileURLToPath(
	new URL("./interactive-subagents/agents", import.meta.url),
);
try {
	const reviewer = loadAgentDefaultsFromPaths("tuicr-review", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.equal(
		reviewer.tools,
		"read, write, edit, bash, grep, find, ls, tuicr, tuicr_reply",
	);
	assert.equal(reviewer.autoExit, true);
	assert.match(reviewer.body, /existed before the watcher attached/);
	assert.match(reviewer.body, /tuicr review comments --session <slug> --repo <repo>/);
	assert.match(reviewer.body, /no pi-agent reply/);
	assert.match(reviewer.body, /watcher\s+stopped\s+early/);

	writeFileSync(
		join(profileAgentDir, "tuicr-review.md"),
		"---\nname: tuicr-review\ntools: read\n---\nOverride\n",
	);
	const overridden = loadAgentDefaultsFromPaths("tuicr-review", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.equal(overridden.tools, "read");
	assert.equal(overridden.body, "Override");

	assert.equal(parseAgentDefinition("---\nname: x\nagent-dir: parent\n---\nBody").agentDir, "parent");
	assert.equal(parseAgentDefinition("---\nname: x\n---\nBody").agentDir, undefined, "omission parses to undefined");
	assert.equal(parseAgentDefinition("---\nname: x\nagent-dir: repo\n---\nBody").agentDir, undefined, "unsupported value parses to undefined");

	const researcher = loadAgentDefaultsFromPaths("researcher", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.equal(
		researcher.tools,
		"web_search, web_fetch, bash, mermaid, tuicr, tuicr_reply",
	);

	const professor = loadAgentDefaultsFromPaths("professor", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.ok(professor.tools.split(", ").includes("tuicr_reply"));
	assert.ok(professor.tools.split(", ").includes("bash"));
	assert.deepEqual(professor.subagentAgents, ["researcher", "tuicr-review"]);
	assert.equal(professor.skills, "professor");
	assert.equal(professor.autoExit, false);

	const missionWorker = loadAgentDefaultsFromPaths("mission-worker", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.equal(missionWorker.tools, undefined);
	assert.equal(missionWorker.agentDir, "parent");
	assert.equal(missionWorker.autoExit, true);
} finally {
	rmSync(profileRoot, { recursive: true, force: true });
}

{
	const expectedThinking = {
		scout: "low",
		researcher: "medium",
		worker: "high",
		"tuicr-review": "high",
		professor: "high",
		"research-orchestrator": "high",
	};
	for (const [name, thinking] of Object.entries(expectedThinking)) {
		const defs = loadAgentDefaultsFromPaths(name, {
			cwd: tmpdir(),
			configDir: tmpdir(),
			bundledDir: bundledAgentsDir,
		});
		assert.equal(defs.model, undefined, `${name} inherits the session model (no model pin)`);
		assert.equal(defs.thinking, thinking, `${name} keeps its thinking level on the inherited model`);
	}
}

{
	const sessionRoot = mkdtempSync(join(tmpdir(), "subagent-session-core-"));
	try {
		const parent = join(sessionRoot, "parent.jsonl");
		writeFileSync(
			parent,
			[
				JSON.stringify({ type: "session", id: "s0", cwd: "/a" }),
				JSON.stringify({
					type: "message",
					id: "m1",
					message: { role: "user", content: [{ type: "text", text: "do it" }] },
				}),
				JSON.stringify({
					type: "message",
					id: "m2",
					message: {
						role: "assistant",
						model: "test-model",
						content: [{ type: "text", text: "working" }],
						usage: { input: 10, output: 20, cacheRead: 1, cacheWrite: 2, totalTokens: 30, cost: { total: 0.5 } },
					},
				}),
				JSON.stringify({
					type: "message",
					id: "m3",
					message: { role: "user", content: [{ type: "text", text: "more" }] },
				}),
			].join("\n") + "\n",
		);

		const fork = join(sessionRoot, "fork.jsonl");
		session.seedSubagentSessionFile({
			mode: "fork",
			parentSessionFile: parent,
			childSessionFile: fork,
			childCwd: sessionRoot,
		});
		const forkEntries = readFileSync(fork, "utf8").split("\n").filter(Boolean).map((line) => JSON.parse(line));
		assert.equal(forkEntries.length, 3, "fresh header + two history entries");
		assert.equal(forkEntries[0].type, "session");
		assert.equal(forkEntries[0].parentSession, parent);
		assert.equal(forkEntries[0].cwd, sessionRoot);
		assert.deepEqual(forkEntries.slice(1).map((entry) => entry.id), ["m1", "m2"]);

		const lineage = join(sessionRoot, "lineage.jsonl");
		session.seedSubagentSessionFile({
			mode: "lineage-only",
			parentSessionFile: parent,
			childSessionFile: lineage,
			childCwd: sessionRoot,
		});
		const lineageEntries = readFileSync(lineage, "utf8").split("\n").filter(Boolean);
		assert.equal(lineageEntries.length, 1);
		assert.equal(JSON.parse(lineageEntries[0]).type, "session");

		assert.equal(session.getSessionId(parent), "s0");
		assert.equal(session.getLeafId(parent), "m3");
		assert.equal(session.getSessionId(join(sessionRoot, "missing.jsonl")), null);

		assert.equal(session.findLastAssistantMessage(session.getNewEntries(parent, 0)), "working");
		const errored = [
			JSON.stringify({ type: "message", id: "e1", message: { role: "assistant", content: [{ type: "text", text: " " }], stopReason: "error", errorMessage: "rate limited" } }),
		].join("\n");
		assert.equal(
			session.findLastAssistantMessage([JSON.parse(errored)]),
			"Subagent error: rate limited",
		);
		assert.equal(
			session.findLastAssistantMessage([
				JSON.stringify({ type: "message", id: "u1", message: { role: "user", content: [] } }),
			].map((line) => JSON.parse(line))),
			null,
		);

		const sessionsDir = join(sessionRoot, "sessions");
		mkdirSync(sessionsDir, { recursive: true });
		const fileA = join(sessionsDir, "a.jsonl");
		const fileB = join(sessionsDir, "b.jsonl");
		writeFileSync(fileA, JSON.stringify({ type: "session", id: "abc123", cwd: "/a" }) + "\n");
		writeFileSync(fileB, JSON.stringify({ type: "session", id: "xyz789", cwd: "/b" }) + "\n");
		session.resetSessionIndexCache();
		assert.equal(session.resolveSessionFileById("abc123", sessionsDir), fileA);
		assert.equal(session.resolveSessionFileById("xyz", sessionsDir), fileB);
		assert.equal(session.resolveSessionFileById("zzz", sessionsDir), null);
		assert.equal(session.resolveSessionFileById("", sessionsDir), null);
		assert.equal(await session.resolveSessionFileByIdAsync("abc123", sessionsDir), fileA);

		assert.deepEqual(session.summarizeSessionStats(parent), {
			model: "test-model",
			toolCount: 0,
			inputTokens: 10,
			outputTokens: 20,
			cacheReadTokens: 1,
			cacheWriteTokens: 2,
			contextTokens: 30,
			cost: 0.5,
		});
		assert.equal(session.summarizeSessionStats(join(sessionRoot, "missing.jsonl")), null);

		assert.equal(session.countSessionEntryLines(parent), 4);
		const mergeTarget = join(sessionRoot, "merged.jsonl");
		const merged = session.mergeNewEntries(parent, mergeTarget, 3);
		assert.deepEqual(merged.map((entry) => entry.id), ["m3"]);
		assert.equal(
			readFileSync(mergeTarget, "utf8").trim(),
			JSON.stringify({ type: "message", id: "m3", message: { role: "user", content: [{ type: "text", text: "more" }] } }),
		);
	} finally {
		rmSync(sessionRoot, { recursive: true, force: true });
	}
}

assert.equal(parseAgentDefinition("no frontmatter here", "fallback"), null);
const richProfile = parseAgentDefinition(
	[
		"---",
		"name: rich",
		"description: Rich profile",
		"model: test-model",
		"tools: read, bash",
		"system-prompt: append",
		"skill: professor",
		"thinking: high",
		"subagent_agents: researcher, tuicr-review",
		"auto-exit: true",
		"interactive: false",
		"session-mode: fork",
		"agent-dir: parent",
		"cwd: /work",
		"cli: pi",
		"disable-model-invocation: true",
		"---",
		"Body text.",
	].join("\n"),
	"fallback",
);
assert.equal(richProfile.name, "rich");
assert.equal(richProfile.description, "Rich profile");
assert.equal(richProfile.model, "test-model");
assert.equal(richProfile.tools, "read, bash");
assert.equal(richProfile.systemPromptMode, "append");
assert.equal(richProfile.skills, "professor");
assert.equal(richProfile.thinking, "high");
assert.deepEqual(richProfile.subagentAgents, ["researcher", "tuicr-review"]);
assert.equal(richProfile.autoExit, true);
assert.equal(richProfile.interactive, false);
assert.equal(richProfile.sessionMode, "fork");
assert.equal(richProfile.agentDir, "parent");
assert.equal(richProfile.cwd, "/work");
assert.equal(richProfile.cli, "pi");
assert.equal(richProfile.disableModelInvocation, true);
assert.equal(richProfile.body, "Body text.");
const looseProfile = parseAgentDefinition(
	"---\nname: loose\nsystem-prompt: merge\nsession-mode: hybrid\nauto-exit: yes\n---\n",
	"loose",
);
assert.equal(looseProfile.systemPromptMode, undefined);
assert.equal(looseProfile.sessionMode, undefined);
assert.equal(looseProfile.autoExit, false, "any value except true parses to an explicit false");
assert.equal(parseAgentDefinition("---\nname: unset\n---\n", "unset").autoExit, undefined, "an omitted flag stays undefined");
assert.equal(
	loadAgentDefaultsFromPaths("ghost-agent", {
		cwd: tmpdir(),
		configDir: tmpdir(),
		bundledDir: bundledAgentsDir,
	}),
	null,
);

{
	const loadRoot = mkdtempSync(join(tmpdir(), "subagent-index-load-"));
	const loadBin = join(loadRoot, "bin");
	const stubDir = join(loadRoot, "stubs");
	const agentConfigDir = join(loadRoot, "agent-config");
	mkdirSync(loadBin, { recursive: true });
	mkdirSync(stubDir, { recursive: true });
	mkdirSync(agentConfigDir, { recursive: true });
	writeFileSync(join(loadBin, "tmux"), "#!/bin/sh\nexit 1\n", { mode: 0o755 });
	writeFileSync(
		join(stubDir, "agent.cjs"),
		"exports.defineTool = (tool) => tool;\nexports.keyHint = () => 'hint';\n",
	);
	writeFileSync(
		join(stubDir, "ai.cjs"),
		"exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n",
	);
	writeFileSync(
		join(stubDir, "tui.cjs"),
		[
			"exports.Box = class Box { constructor(...a) { this.a = a; } };",
			"exports.Text = class Text { constructor(text) { this.text = text; } render() { return String(this.text).split('\\n'); } };",
			"exports.truncateToWidth = (text, width) => String(text).slice(0, Math.max(0, width));",
			"exports.visibleWidth = (text) => String(text).length;",
			"exports.wrapTextWithAnsi = (text, width) => text.split('\\n').flatMap(line => line.match(new RegExp('.{1,' + width + '}', 'gu')) || ['']);",
			"",
		].join("\n"),
	);
	const savedLoadEnv = {
		PATH: process.env.PATH,
		TMUX: process.env.TMUX,
		TMUX_PANE: process.env.TMUX_PANE,
		PI_CODING_AGENT_DIR: process.env.PI_CODING_AGENT_DIR,
		PI_SUBAGENT_ALLOWED: process.env.PI_SUBAGENT_ALLOWED,
		PI_SUBAGENT_AGENT: process.env.PI_SUBAGENT_AGENT,
	};
	try {
		process.env.PATH = `${loadBin}:${savedLoadEnv.PATH}`;
		delete process.env.TMUX;
		delete process.env.TMUX_PANE;
		delete process.env.PI_SUBAGENT_ALLOWED;
		delete process.env.PI_SUBAGENT_AGENT;
		process.env.PI_CODING_AGENT_DIR = agentConfigDir;
		const index = createJiti(import.meta.url, {
			alias: {
				"@earendil-works/pi-coding-agent": join(stubDir, "agent.cjs"),
				"@earendil-works/pi-ai": join(stubDir, "ai.cjs"),
				"@earendil-works/pi-tui": join(stubDir, "tui.cjs"),
			},
		})(new URL("./interactive-subagents/pi-extension/subagents/index.ts", import.meta.url).href);
		const hooks = index.__test__;

		hooks.reservedNames.add("worker");
		assert.equal(hooks.uniqueRunningName("worker"), "worker-2");
		assert.equal(hooks.uniqueRunningName("worker", new Set(["worker", "worker-2"])), "worker-3");
		hooks.reservedNames.delete("worker");
		assert.equal(hooks.uniqueRunningName("worker"), "worker");

		assert.equal(hooks.buildSubagentToolAllowlist(undefined), null);
		assert.equal(hooks.buildSubagentToolAllowlist("read, bash"), "read,bash,ask_question");
		assert.deepEqual(
			hooks.buildSubagentToolAllowlist("read", { grantSpawning: true }).split(",").sort(),
			["ask_question", "read", "subagent", "subagent_message", "subagents_list"],
		);

		assert.deepEqual(
			hooks.buildPiPromptArgs({
				effectiveSkills: "professor, demo-skill",
				taskDelivery: "inline",
				taskArg: "Explain.",
			}),
			["/skill:professor", "/skill:demo-skill", "Explain."],
		);
		assert.deepEqual(
			hooks.buildPiPromptArgs({ effectiveSkills: "", taskDelivery: "inline", taskArg: "Plain." }),
			["Plain."],
		);

		{
			const now = Date.now();
			const mkState = (over = {}) => ({
				source: "pi",
				startTimeMs: now - 60_000,
				firstObservationAtMs: now - 60_000,
				lastActivityAtMs: now - 5_000,
				lastActivitySequence: 3,
				localOverrideAtMs: null,
				localOverrideSequence: null,
				activeNow: false,
				activeSinceMs: null,
				activeScope: null,
				waitingSinceMs: null,
				phase: "active",
				latestEvent: "tool",
				activityLabel: null,
				snapshotState: "present",
				snapshotProblemSinceMs: null,
				snapshotError: null,
				currentKind: "active",
				...over,
			});
			const mkAgent = (name, statusState, agent) => ({
				id: name,
				toolCallId: "",
				name,
				task: "t",
				surface: "tmux:1",
				startTime: now - 60_000,
				sessionFile: "/tmp/none.jsonl",
				statusState,
				interactive: true,
				...(agent ? { agent } : {}),
			});
			const agents = [
				mkAgent("scout", mkState()),
				mkAgent("planner", mkState({ phase: "waiting", waitingSinceMs: now - 10_000 })),
				mkAgent(
					"worker-2",
					mkState({
						snapshotState: "missing",
						lastActivityAtMs: null,
						firstObservationAtMs: now - 120_000,
					}),
				),
			];
			const expanded = hooks.renderSubagentWidgetLines(agents, 80);
			assert.equal(expanded.length, 5, "expanded box: top + one row per agent + bottom");
			assert.ok(expanded.some((line) => line.includes("planner")), "expanded rows name each agent");

			const minimized = hooks.renderSubagentWidgetLines(agents, 80, true);
			assert.equal(minimized.length, 1, "minimized widget is exactly one line");
			assert.match(minimized[0], /3 running: 1 active · 1 waiting · 1 stalled/);
			assert.ok(!minimized[0].includes("planner"), "minimized line drops agent names");

			assert.equal(hooks.toggleWidgetMinimized(), true);
			assert.equal(hooks.toggleWidgetMinimized(), false);
		}

		const unknownToolParts = [];
		hooks.applySandboxToParts(
			unknownToolParts,
			{
				agent: null,
				model: null,
				thinking: null,
				systemPromptMode: null,
				identity: null,
				toolAllowlist: "not_a_real_tool",
				spawnable: null,
				autoExit: true,
				cwd: null,
				agentDir: null,
			},
			{ artifactDir: loadRoot, name: "unknown-tool" },
		);
		const toolsFlagIndex = unknownToolParts.indexOf("--tools");
		assert.deepEqual(
			unknownToolParts.slice(toolsFlagIndex, toolsFlagIndex + 2),
			["--tools", "'not_a_real_tool'"],
		);
		assert.equal(
			unknownToolParts.includes("-e"),
			false,
			"an unknown tool gets no helper extension",
		);

		const loadTools = [];
		const loadCommands = new Map();
		const loadHandlers = new Map();
		const loadSent = [];
		const loadNotifications = [];
		const loadShortcuts = new Map();
		const renderers = new Map();
		const loadPi = {
			registerTool: (tool) => loadTools.push(tool),
			registerCommand: (name, def) => loadCommands.set(name, def),
			registerMessageRenderer: (type, renderer) => renderers.set(type, renderer),
			registerShortcut: (key, def) => loadShortcuts.set(key, def),
			sendMessage: (message, options) => loadSent.push({ message, options }),
			on: (event, handler) => loadHandlers.set(event, handler),
			events: { on() {}, emit() {} },
			getAllTools: () => [],
		};
		index.default(loadPi);
		assert.equal(loadShortcuts.size, 0, "no shortcuts are registered");
		const brief = (customType, details, content = "", expanded = false) => renderers.get(customType)(
			{ customType, details, content },
			{ expanded, keyHint: (id, label) => id === "app.tools.expand" ? `ctrl+o ${label}` : "" },
			{ fg: (_, text) => text, bold: text => text },
		);
		const report = 'Sub-agent "check" completed (17s).\n\n## Report\n**All checks passed.**\n\nEvidence\n'
			+ 'x'.repeat(600) + 'END\n\nFollow up with subagent_message({ name: "check", message: "…" })';
		const metadata = Object.freeze({ name: "check", agent: "worker", status: "sentinel", exitCode: 0, elapsed: 17,
			task: "Test the parser.", stats: { model: "sample", toolCount: 4 }, sessionFile: "private-file" });
		const resultRow = brief("subagent_result", metadata, report);
		assert.deepEqual(resultRow.render(96), [
			" ◆ subagent_result check · worker",
			" ├─ All checks passed.",
			" └─ ✓ completed · 17s  ctrl+o to expand",
		]);
		assert.equal(resultRow.handleMouse({type: "wheel"}), undefined);
		assert.ok(resultRow.handleMouse({type: "click", button: "left"}).handled);
		for (const width of [24, 44, 96]) {
			const lines = resultRow.render(width);
			assert.ok(lines.every(line => line.length <= width));
			assert.match(lines.join("\n"), /Evidence.*END.*Assignment.*Test the parser.*sample · 4 tools/s);
			assert.doesNotMatch(lines.join("\n"), /private-file|ctrl\+o/);
		}
		resultRow.handleMouse({type: "click", button: "left"});
		assert.equal(resultRow.render(44).length, 3);
		for (const [status, label] of [["stalled", "still running"], ["timeout", "timed out"], ["no-agent", "not started"],
			["agent-gone", "unconfirmed"], ["killed", "interrupted"], ["error", "failed"]]) {
			const lines = brief("subagent_result", {status, exitCode: status === "agent-gone" ? 0 : 1}, "Last output").render(96);
			assert.ok(lines[2].includes(label) && !lines[2].includes("completed"));
		}
		assert.match(brief("subagent_result", { status: "sentinel", exitCode: 2 }, "bad").render(96)[2], /failed · exit 2/);
		const question = { name: "check", question: "The label fits.\nKeep it?\nIt needs 13 columns." };
		assert.match(brief("subagent_question", question).render(44).join("\n"), /├─ Keep it\?\n.*needs reply/);
		assert.match(brief("subagent_question", question, "", true).render(96).join("\n"), /13 columns.*subagent_message.*check/s);
		const pending = { id: "stub", name: "check", pendingQuestion: question.question, statusState: {} };
		hooks.runningSubagents.set(pending.id, pending);
		try {
			const steer = (send) => hooks.handleSubagentSteer({ name: "check", message: "Keep it." }, send);
			assert.ok(steer(() => { throw new Error("offline"); }).details.error);
			assert.equal(steer(() => {}).details.replyTo, question.question);
			assert.equal(steer(() => {}).details.replyTo, undefined);
		} finally {
			hooks.runningSubagents.delete(pending.id);
		}
		const activity = { lines: ["check stalled"], overflow: 1, remaining: ["build recovered"] };
		assert.match(brief("subagent_status", activity).render(44)[2], /2 status updates/);
		assert.match(brief("subagent_status", activity, "", true).render(44).join("\n"), /check stalled.*build recovered/s);
		assert.match(brief("subagent_status", {lines: [], overflow: 2}, "", true).render(44).join("\n"), /\+2 more/);
		assert.equal(brief("subagent_status", {}), undefined);
		assert.equal(brief("subagent_result", {}, [{type:"text", text:"\x1b[31mred\x1b[0m"}]).render(44)[1], " ├─ red");
		const listTool = loadTools.find((tool) => tool.name === "subagents_list");
		assert.ok(listTool, "the subagents_list tool is registered");
		const theme = {
			fg: (token, text) => `<${token}>${text}</${token}>`,
			bold: (text) => `<bold>${text}</bold>`,
		};
		const renderList = (agents) =>
			listTool.renderResult({ details: { agents } }, {}, theme).render(1000).join("\n").trimEnd();
		const definitions = [
			{ name: "bundled", source: "package" },
			{ name: "shared", source: "global", model: "test-model" },
			{ name: "local", source: "project", model: "local-model", description: "Local helper" },
			{ name: "plain", source: "global", description: "Shared helper" },
		];
		assert.equal(renderList(definitions), [
			"<dim>project</dim>",
			" • <toolTitle><bold>local</bold></toolTitle><accent> (project)</accent><dim> [local-model]</dim><dim> — Local helper</dim>",
			"<dim>global</dim>",
			" • <toolTitle><bold>shared</bold></toolTitle><dim> [test-model]</dim>",
			" • <toolTitle><bold>plain</bold></toolTitle><dim> — Shared helper</dim>",
			"<dim>package</dim>",
			" • <toolTitle><bold>bundled</bold></toolTitle>",
		].join("\n"));
		for (const source of ["project", "global", "package"]) {
			const rendered = renderList(definitions.filter((agent) => agent.source === source));
			assert.equal(rendered.split("\n")[0], `<dim>${source}</dim>`);
			assert.equal((rendered.match(/^<dim>/gm) ?? []).length, 1, "omit empty groups");
		}
		assert.equal(renderList([]), "<dim>No subagent definitions found.</dim>");
		assert.equal(renderList(undefined), "<dim>No subagent definitions found.</dim>");

		const baselineRoot = join(loadRoot, "baseline");
		const emptyAgentDir = join(baselineRoot, "agent");
		mkdirSync(emptyAgentDir, { recursive: true });
		assert.deepEqual(hooks.baselineSubagentExtensionArgs(emptyAgentDir), []);
		const rendererDir = join(baselineRoot, "agent-with-renderer", "extensions");
		mkdirSync(rendererDir, { recursive: true });
		writeFileSync(join(rendererDir, "tool-call-renderer-public.ts"), "export {};\n");
		assert.deepEqual(hooks.baselineSubagentExtensionArgs(join(baselineRoot, "agent-with-renderer")), [
			"-e",
			`'${join(rendererDir, "tool-call-renderer-public.ts")}'`,
		]);
		const weirdDir = join(baselineRoot, "par ent's dir", "agent", "extensions");
		mkdirSync(weirdDir, { recursive: true });
		writeFileSync(join(weirdDir, "tool-call-renderer-public.ts"), "export {};\n");
		const [weirdFlag, weirdPath] = hooks.baselineSubagentExtensionArgs(join(baselineRoot, "par ent's dir", "agent"));
		assert.equal(weirdFlag, "-e");
		assert.equal(
			weirdPath,
			`'${join(weirdDir, "tool-call-renderer-public.ts").replace(/'/g, "'\\''")}'`,
			"spaces stay quoted and the apostrophe is escaped shell-style",
		);
		const relRoot = join(baselineRoot, "rel-cwd");
		mkdirSync(join(relRoot, "agent", "extensions"), { recursive: true });
		writeFileSync(join(relRoot, "agent", "extensions", "tool-call-renderer-public.ts"), "export {};\n");
		const previousCwd = process.cwd();
		process.chdir(relRoot);
		try {
			const [relFlag, relPath] = hooks.baselineSubagentExtensionArgs("agent");
			assert.equal(relFlag, "-e");
			assert.ok(relPath.startsWith("'"), "path is shell-quoted");
			assert.ok(
				!relPath.startsWith("'agent"),
				"resolve() made the relative agent dir absolute before quoting",
			);
			assert.ok(relPath.includes("tool-call-renderer-public.ts'"));
		} finally {
			process.chdir(previousCwd);
		}

		const sandboxRoot = join(loadRoot, "sandbox");
		const fixtureAgentDir = join(sandboxRoot, "agent");
		mkdirSync(join(fixtureAgentDir, "extensions"), { recursive: true });
		const fixtureRendererPath = join(fixtureAgentDir, "extensions", "tool-call-renderer-public.ts");
		writeFileSync(fixtureRendererPath, "export {};\n");
		const toolExtPath = join(sandboxRoot, "tools", "faketool.ts");
		mkdirSync(join(sandboxRoot, "tools"), { recursive: true });
		writeFileSync(toolExtPath, "export {};\n");
		index.registerToolExtension("faketool", toolExtPath);
		const savedAgentDir = process.env.PI_CODING_AGENT_DIR;
		process.env.PI_CODING_AGENT_DIR = fixtureAgentDir;
		try {
			const thinkingParts = [];
			hooks.applySandboxToParts(
				thinkingParts,
				{ model: null, thinking: "high", toolAllowlist: null },
				{ artifactDir: join(sandboxRoot, "artifacts"), name: "thinking-test" },
			);
			const thinkingIndex = thinkingParts.indexOf("--thinking");
			assert.ok(thinkingIndex !== -1, "a pinned thinking level yields a standalone --thinking flag");
			assert.deepEqual(
				thinkingParts.slice(thinkingIndex, thinkingIndex + 2),
				["--thinking", "'high'"],
				"the --thinking pair carries the shell-escaped level",
			);
			assert.ok(!thinkingParts.includes("--model"), "no model pin means no --model flag");

			const toolParts = [];
			hooks.applySandboxToParts(
				toolParts,
				{ model: null, thinking: null, toolAllowlist: "faketool" },
				{ artifactDir: join(sandboxRoot, "artifacts"), name: "tools-test" },
			);
			const baselineIndex = toolParts.indexOf(`'${fixtureRendererPath}'`);
			const grantedIndex = toolParts.indexOf(`'${toolExtPath}'`);
			assert.ok(baselineIndex !== -1, "the baseline renderer's -e pair is present");
			assert.ok(grantedIndex !== -1, "the granted tool's helper -e pair is present");
			assert.ok(
				baselineIndex < grantedIndex,
				"the baseline renderer's -e pair precedes the granted tool's -e pair",
			);
			assert.ok(toolParts.includes("--tools"), "the allowlist is replayed as --tools");
		} finally {
			if (savedAgentDir === undefined) delete process.env.PI_CODING_AGENT_DIR;
			else process.env.PI_CODING_AGENT_DIR = savedAgentDir;
		}

		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0 }), true, "clean auto-exit → close the tab");
		assert.equal(hooks.shouldCloseSubagentTab(true, { exitCode: 0 }), false, "interactive → park for the user");
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 1 }), false);
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0, killed: true }), false);
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0, errorMessage: "overload" }), false);

		assert.equal(
			hooks.shouldCloseSubagentTab(false, { exitCode: 0, reason: "stalled" }),
			false,
			"a stalled durable run keeps its tab even at a clean exit code",
		);
		assert.equal(
			hooks.shouldCloseSubagentTab(true, { exitCode: 0, reason: "stalled" }),
			false,
			"a stalled interactive run keeps its tab too",
		);
		assert.equal(
			hooks.shouldCloseSubagentTab(false, { exitCode: null, reason: "timeout" }),
			true,
			"an auto-exit timeout still closes the whole tab",
		);
		{
			const stalledPresentation = hooks.resolveResultPresentation(
				{ exitCode: 1, elapsed: 1200, summary: "Halfway: 2 of 5 files done.", reason: "stalled" },
				"mission-worker",
			);
			assert.match(stalledPresentation, /stalled/i, "the renderer says stalled");
			assert.match(stalledPresentation, /Halfway: 2 of 5 files done\./, "the last harvest rides along");
			assert.match(stalledPresentation, /mission reclaim/, "the release path stays the human's call");
			assert.doesNotMatch(stalledPresentation, /timed out/i, "a stall is not a timeout");
			assert.doesNotMatch(
				stalledPresentation,
				/failed \(exit code|exited with code/i,
				"a stall is not an error result",
			);
		}

		const brokenProfileDir = join(agentConfigDir, "agents");
		mkdirSync(brokenProfileDir, { recursive: true });
		writeFileSync(
			join(brokenProfileDir, "broken-tool.md"),
			"---\nname: broken-tool\ndescription: names a bogus tool\ntools: read, definitely_not_a_tool, also_missing\n---\nBody\n",
		);
		const subagentToolDef = loadTools.find((tool) => tool.name === "subagent");
		assert.ok(subagentToolDef, "the subagent tool is registered");
		const bogusSpawn = await subagentToolDef.execute(
			"call-bogus-tool",
			{ agent: "broken-tool", task: "Do things." },
			new AbortController().signal,
			undefined,
			{ cwd: loadRoot },
		);
		assert.match(bogusSpawn.content[0].text, /agent profile "broken-tool" names a nonexistent tool/);
		assert.match(bogusSpawn.content[0].text, /"definitely_not_a_tool"/);
		assert.match(bogusSpawn.content[0].text, /"also_missing"/);
		assert.match(bogusSpawn.content[0].text, /spawn was refused/);
		assert.deepEqual(bogusSpawn.details, {
			error: "unknown tool in profile",
			agent: "broken-tool",
			tools: ["definitely_not_a_tool", "also_missing"],
		});
		const fixtureExts = join(agentConfigDir, "extensions");
		mkdirSync(join(fixtureExts, "web-search"), { recursive: true });
		writeFileSync(join(fixtureExts, "web-search", "index.ts"), "export {};\n");
		mkdirSync(join(fixtureExts, "web-fetch"), { recursive: true });
		writeFileSync(join(fixtureExts, "web-fetch", "index.ts"), "export {};\n");
		writeFileSync(join(fixtureExts, "mermaid.ts"), "export {};\n");
		writeFileSync(join(fixtureExts, "tuicr.ts"), "export {};\n");
		assert.deepEqual(
			hooks.findUnknownProfileTools("read, write, edit, bash, web_search, web_fetch, mermaid, tuicr, tuicr_reply", [agentConfigDir]),
			[],
			"every bundled-worker tool resolves through the discovery scan",
		);
		mkdirSync(join(fixtureExts, "missions"));
		writeFileSync(join(fixtureExts, "missions", "index.ts"), "export {};\n");
		writeFileSync(join(fixtureExts, "ask-user-question.ts"), "export {};\n");
		for (const name of ["mission-captain", "mission-commander"]) {
			const profile = parseAgentDefinition(readFileSync(join(bundledAgentsDir, `${name}.md`), "utf8"), name);
			assert.deepEqual(hooks.findUnknownProfileTools(profile.tools, [agentConfigDir]), [], name);
			assert.equal(profile.subagentAgents, undefined, name);
			assert.equal(hooks.buildSubagentToolAllowlist(profile.tools),
				"mission,read,grep,find,ls,bash,tool_search,ask_user_question,ask_question", name);
		}
		const mcpProfile = "read, mcp, mcp__some-server, mcp__unconfigured";
		assert.deepEqual(
			hooks.findUnknownProfileTools(mcpProfile, [agentConfigDir]),
			["mcp", "mcp__some-server", "mcp__unconfigured"],
			"no adapter: every MCP name is refused",
		);
		writeFileSync(join(agentConfigDir, "settings.json"), JSON.stringify({ packages: ["npm:pi-mcp-adapter"] }));
		writeFileSync(
			join(agentConfigDir, "mcp-adapter.json"),
			JSON.stringify({ mcpServers: { "some-server": { command: "true" }, off: { command: "true", disabled: true } } }),
		);
		assert.deepEqual(
			hooks.findUnknownProfileTools("read, mcp, mcp__some_server, mcp__off, mcp__unconfigured", [agentConfigDir]),
			["mcp__off", "mcp__unconfigured"],
			"adapter loaded: mcp and configured servers' proxies resolve",
		);
	} finally {
		for (const [key, value] of Object.entries(savedLoadEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		rmSync(loadRoot, { recursive: true, force: true });
	}
}

{
	const knownTools = new Set([
		"read", "write", "edit", "bash", "grep", "find", "ls",
		"subagent", "subagent_message", "subagents_list", "ask_question",
		"tool_search",
		"web_search", "web_fetch", "video_extract", "youtube_search",
		"google_image_search", "tuicr", "tuicr_reply",
	]);
	const extensionsRoot = fileURLToPath(new URL(".", import.meta.url));
	const collectDeclared = (dir) => {
		for (const entry of readdirSync(dir, { withFileTypes: true })) {
			const full = join(dir, entry.name);
			if (entry.isDirectory()) {
				collectDeclared(full);
				knownTools.add(entry.name);
				knownTools.add(entry.name.replace(/-/g, "_"));
			} else if (entry.name.endsWith(".ts")) {
				const base = entry.name.replace(/\.ts$/, "");
				knownTools.add(base);
				knownTools.add(base.replace(/-/g, "_"));
				const source = readFileSync(full, "utf8");
				for (const match of source.matchAll(/\bname:\s*["']([a-z0-9_-]+)["']/g)) {
					knownTools.add(match[1]);
					knownTools.add(match[1].replace(/-/g, "_"));
				}
			}
		}
	};
	collectDeclared(extensionsRoot);
	const repoAgentDir = join(extensionsRoot, "..");
	assert.ok(isMcpAdapterEnabled(repoAgentDir), "settings.json loads npm:pi-mcp-adapter");
	for (const name of mcpAdapterToolNames({
		adapterEnabled: true,
		serverNames: configuredMcpServerNames([join(repoAgentDir, "mcp.json")]),
	})) {
		knownTools.add(name);
	}
	const isAdapterNamespaceProxy = (tool) => {
		if (!tool.startsWith(MCP_NAMESPACE_PREFIX)) return false;
		const namespace = tool.slice(MCP_NAMESPACE_PREFIX.length);
		return namespace.length > 0 && formatServerNamespace(namespace) === namespace;
	};
	const hostLocalMcpTools = new Set();
	for (const file of readdirSync(bundledAgentsDir).filter((name) => name.endsWith(".md"))) {
		const parsed = parseAgentDefinition(
			readFileSync(join(bundledAgentsDir, file), "utf8"),
			file.replace(/\.md$/, ""),
		);
		assert.ok(parsed, `${file} has parseable frontmatter`);
		const inheritsParentTools = file === "mission-worker.md";
		assert.equal(
			Boolean(parsed.tools),
			!inheritsParentTools,
			`${file} ${inheritsParentTools ? "must inherit the parent's tools (no tools list)" : "declares a tools list"}`,
		);
		for (const tool of (parsed.tools ?? "").split(",").map((tool) => tool.trim()).filter(Boolean)) {
			assert.notEqual(
				tool,
				"safe_bash",
				`${file} must not reference the removed safe_bash tool (#243)`,
			);
			if (!knownTools.has(tool) && isAdapterNamespaceProxy(tool)) {
				hostLocalMcpTools.add(tool);
				continue;
			}
			assert.ok(knownTools.has(tool), `${file} references unknown tool "${tool}"`);
		}
	}
	if (hostLocalMcpTools.size > 0) {
		console.log(
			`note: bundled profiles name MCP servers absent from mcp.json (host-local, checked at spawn): ${[...hostLocalMcpTools].join(", ")}`,
		);
	}
}

const matrixRoot = mkdtempSync(join(tmpdir(), "subagent-surface-matrix-"));
const matrixBin = join(matrixRoot, "bin");
mkdirSync(matrixBin, { recursive: true });
const matrixTmuxCapture = join(matrixRoot, "tmux-calls");
writeFileSync(join(matrixBin, "rex"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
writeFileSync(
	join(matrixBin, "tmux"),
	`#!/bin/sh
printf '%s\\n' "$@" >> "$MATRIX_TMUX_CAPTURE"
printf '%s\\n' --call-- >> "$MATRIX_TMUX_CAPTURE"
case "$1" in
	split-window) printf '%s\\n' '%12' ;;
	capture-pane) printf '%s\\n' "$MATRIX_TMUX_SCREEN" ;;
esac
exit 0
`,
	{ mode: 0o755 },
);
const matrixCalls = (file) =>
	readFileSync(file, "utf8")
		.split("--call--\n")
		.filter(Boolean)
		.map((call) => call.trim().split("\n"));
const savedMatrixEnv = {
	REX_SESSION: process.env.REX_SESSION,
	REX_BLOCK: process.env.REX_BLOCK,
	TERM: process.env.TERM,
	TMUX: process.env.TMUX,
	TMUX_PANE: process.env.TMUX_PANE,
};
process.env.MATRIX_TMUX_CAPTURE = matrixTmuxCapture;
process.env.PATH = `${matrixBin}:${process.env.PATH}`;
try {
	process.env.REX_SESSION = "session:matrix";
	process.env.REX_BLOCK = "block:matrix";
	process.env.TERM = "xterm-rex";
	delete process.env.TMUX;
	delete process.env.TMUX_PANE;
	const rexMatrix = createJiti(import.meta.url, { moduleCache: false })(
		"./interactive-subagents/pi-extension/subagents/surface.ts",
	);
	assert.equal(rexMatrix.activeSurface(), "rex");
	assert.equal(rexMatrix.isMuxAvailable(), true);
	assert.equal(rexMatrix.assertAdoptablePane !== undefined, true);

	delete process.env.REX_SESSION;
	delete process.env.REX_BLOCK;
	process.env.TMUX = "/tmp/fake-matrix-socket,1,0";
	process.env.TMUX_PANE = "%5";
	const tmuxMatrix = createJiti(import.meta.url, { moduleCache: false })(
		"./interactive-subagents/pi-extension/subagents/surface.ts",
	);
	assert.equal(tmuxMatrix.activeSurface(), "tmux");
	assert.equal(tmuxMatrix.isMuxAvailable(), true);
	const tmuxPane = tmuxMatrix.createSurface("matrix-tmux");
	assert.equal(tmuxPane, "%12");
	tmuxMatrix.sendCommand(tmuxPane, "pi --session matrix.jsonl");
	process.env.MATRIX_TMUX_SCREEN = "__SUBAGENT_DONE_3__";
	assert.deepEqual(
		await tmuxMatrix.pollForExit(tmuxPane, new AbortController().signal, { interval: 20 }),
		{ reason: "sentinel", exitCode: 3 },
	);
	tmuxMatrix.closeSurface(tmuxPane);
	assert.deepEqual(
		matrixCalls(matrixTmuxCapture).filter((call) => call[0] !== "select-layout"),
		[
			["split-window", "-d", "-h", "-t", "%5", "-P", "-F", "#{pane_id}"],
			["send-keys", "-t", "%12", "-l", "pi --session matrix.jsonl"],
			["send-keys", "-t", "%12", "Enter"],
			["capture-pane", "-p", "-t", "%12", "-S", "-5"],
			["kill-pane", "-t", "%12"],
		],
	);
	const tmuxSidecarSession = join(matrixRoot, "sidecar-session.jsonl");
	writeFileSync(`${tmuxSidecarSession}.exit`, JSON.stringify({ type: "error", errorMessage: "boom" }));
	assert.deepEqual(
		await tmuxMatrix.pollForExit(tmuxPane, new AbortController().signal, {
			interval: 20,
			sessionFile: tmuxSidecarSession,
		}),
		{ reason: "error", exitCode: 1, errorMessage: "boom" },
	);
	const tmuxPollAborted = new AbortController();
	tmuxPollAborted.abort();
	const tmuxCallsBefore = matrixCalls(matrixTmuxCapture).length;
	await assert.rejects(
		tmuxMatrix.pollForExit(tmuxPane, tmuxPollAborted.signal, { interval: 20 }),
		/Aborted while waiting/,
	);
	assert.equal(matrixCalls(matrixTmuxCapture).length, tmuxCallsBefore, "an aborted poll touches no panes");
	assert.equal(tmuxMatrix.createSurfaceSplit("matrix-split", "up"), "%12");
	assert.equal(tmuxMatrix.readScreen("%12", 5), "__SUBAGENT_DONE_3__\n");
	const tmuxLongScript = tmuxMatrix.sendLongCommand("%12", "echo hi", {
		scriptPath: join(matrixRoot, "long-cmd.sh"),
	});
	assert.equal(readFileSync(tmuxLongScript, "utf8"), "#!/bin/bash\necho hi\n");
	const tmuxTail = matrixCalls(matrixTmuxCapture)
		.filter((call) => call[0] !== "select-layout")
		.slice(-4);
	assert.deepEqual(tmuxTail[0], ["split-window", "-d", "-v", "-b", "-P", "-F", "#{pane_id}"]);
	assert.deepEqual(tmuxTail[1], ["capture-pane", "-p", "-t", "%12", "-S", "-5"]);
	assert.deepEqual(tmuxTail[2], ["send-keys", "-t", "%12", "-l", `bash '${tmuxLongScript}'`]);
	assert.deepEqual(tmuxTail[3], ["send-keys", "-t", "%12", "Enter"]);

	delete process.env.TMUX;
	delete process.env.TMUX_PANE;
	const noneMatrix = createJiti(import.meta.url, { moduleCache: false })(
		"./interactive-subagents/pi-extension/subagents/surface.ts",
	);
	assert.equal(noneMatrix.activeSurface(), "none");
	assert.equal(noneMatrix.isMuxAvailable(), false);
	const noneHint = noneMatrix.muxSetupHint();
	assert.match(noneHint, /Start pi inside Rex/);
	assert.match(noneHint, /tmux/);
} finally {
	for (const [key, value] of Object.entries(savedMatrixEnv)) {
		if (value === undefined) delete process.env[key];
		else process.env[key] = value;
	}
	delete process.env.MATRIX_TMUX_SCREEN;
}



{
	const tabCloseBin = mkdtempSync(join(tmpdir(), "subagent-tmux-tabclose-"));
	const tabCloseCapture = join(tabCloseBin, "calls");
	writeFileSync(
		join(tabCloseBin, "tmux"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$TAB_CLOSE_CAPTURE"
printf '%s\\n' --call-- >> "$TAB_CLOSE_CAPTURE"
case "$1" in
	list-panes)
		if [ "$TAB_CLOSE_LIST_FAIL" = 1 ]; then
			exit 1
		elif [ "$TAB_CLOSE_EMPTY" = 1 ]; then
			printf '%s\\n' ''
		else
			printf '%s\\n' '@3'
		fi
		;;
esac
exit 0
`,
		{ mode: 0o755 },
	);
	const savedTabClosePath = process.env.PATH;
	process.env.TAB_CLOSE_CAPTURE = tabCloseCapture;
	process.env.PATH = `${tabCloseBin}:${savedTabClosePath}`;
	try {
		const tmuxTabClose = createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/tmux.ts",
		);
		const readTabCloseCalls = () =>
			readFileSync(tabCloseCapture, "utf8")
				.split("--call--\n")
				.filter(Boolean)
				.map((call) => call.trim().split("\n"));
		tmuxTabClose.closeTabForPane("%12");
		assert.deepEqual(readTabCloseCalls(), [
			["list-panes", "-t", "%12", "-F", "#{window_id}"],
			["kill-window", "-t", "@3"],
		]);
		process.env.TAB_CLOSE_LIST_FAIL = "1";
		tmuxTabClose.closeTabForPane("%12");
		delete process.env.TAB_CLOSE_LIST_FAIL;
		assert.deepEqual(readTabCloseCalls().at(-1), ["kill-pane", "-t", "%12"]);
		process.env.TAB_CLOSE_EMPTY = "1";
		tmuxTabClose.closeTabForPane("%12");
		delete process.env.TAB_CLOSE_EMPTY;
		assert.deepEqual(readTabCloseCalls().at(-1), ["kill-pane", "-t", "%12"]);
	} finally {
		process.env.PATH = savedTabClosePath;
		delete process.env.TAB_CLOSE_CAPTURE;
		delete process.env.TAB_CLOSE_LIST_FAIL;
		delete process.env.TAB_CLOSE_EMPTY;
		rmSync(tabCloseBin, { recursive: true, force: true });
	}
}





{
	const savedRexSelectionEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
	};
	const rexSelectionRoot = mkdtempSync(join(tmpdir(), "rex-surface-test-"));
	const rexSelectionBin = join(rexSelectionRoot, "bin");
	mkdirSync(rexSelectionBin, { recursive: true });
	writeFileSync(join(rexSelectionBin, "rex"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
	const loadSurface = () =>
		createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/surface.ts",
		);
	try {
		delete process.env.TMUX;
		process.env.TERM = "xterm-rex";
		process.env.REX_SESSION = "session:test";
		process.env.REX_BLOCK = "block:test";
		process.env.PATH = `${rexSelectionBin}:${savedRexSelectionEnv.PATH ?? ""}`;
		const rexSelection = loadSurface();
		assert.equal(rexSelection.activeSurface(), "rex");
		assert.equal(rexSelection.isMuxAvailable(), true);
		assert.match(rexSelection.muxSetupHint(), /Rex/);

		process.env.TMUX = "/tmp/tmux-501/default,1,0";
		process.env.TERM = "tmux-256color";
		assert.equal(loadSurface().activeSurface(), "tmux");

		process.env.TMUX = "/tmp/tmux-501/default,1,0";
		process.env.TERM = "xterm-rex";
		assert.equal(loadSurface().activeSurface(), "rex");

		delete process.env.REX_SESSION;
		delete process.env.REX_BLOCK;
		delete process.env.TMUX;
		delete process.env.TERM;
		assert.equal(loadSurface().activeSurface(), "none");
	} finally {
		for (const [key, value] of Object.entries(savedRexSelectionEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
	}
}

{
	const savedRexSessionEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
	};
	const rexRoot = mkdtempSync(join(tmpdir(), "rex-session-test-"));
	const rexBin = join(rexRoot, "bin");
	const rexLog = join(rexRoot, "calls");
	mkdirSync(rexBin, { recursive: true });
	writeFileSync(
		join(rexBin, "rex"),
		`#!/bin/sh
printf '%s\\n' "$*" >> "$REX_TEST_CAPTURE"
case "$1" in
	ls) printf '%s\\n' "$REX_TEST_LIST" ;;
	new) printf '%s\\n' '{"session_id":"session:new","initial_windows":[{"block_ids":["block:new"]}]}' ;;
	session) printf '%s\\n' '{"windows":[{"layers":[{"blocks":[{"block_id":"block:root"}]}]}]}' ;;
	block) printf '%s\\n' "$REX_TEST_PROCESS" ;;
	window) printf '%s\\n' "$REX_TEST_WINDOW" ;;
	*) printf '%s\\n' '{}' ;;
esac
`,
		{ mode: 0o755 },
	);
	const rexCallsFor = () => {
		try {
			return readFileSync(rexLog, "utf8").split("\n").filter(Boolean);
		} catch {
			return [];
		}
	};
	const loadRex = () =>
		createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/rex.ts",
		);
	try {
		delete process.env.TMUX;
		process.env.TERM = "xterm-rex";
		process.env.REX_SESSION = "session:caller";
		process.env.REX_BLOCK = "block:caller";
		process.env.PATH = `${rexBin}:${savedRexSessionEnv.PATH}`;
		process.env.REX_TEST_CAPTURE = rexLog;

		process.env.REX_TEST_LIST = '{"sessions":[{"session_id":"session:dark","label":"dark-mode"}]}';
		const rex = loadRex();
		const reused = rex.createSession("dark-mode", "/tmp/worktree");
		assert.deepEqual(reused, { session: "session:dark", pane: "block:root" });
		assert.equal(
			rexCallsFor().some((call) => call.startsWith("new ")),
			false,
			"a labeled session means no second `rex new`",
		);

		process.env.REX_TEST_LIST = '{"sessions":[]}';
		const rex2 = loadRex();
		const made = rex2.createSession("other-mode", "/tmp/other");
		assert.deepEqual(made, { session: "session:new", pane: "block:new" });
		assert.equal(
			rexCallsFor().some((call) => call === "new other-mode -c /tmp/other --window other-mode --json"),
			true,
			"the new session is rooted at the worktree checkout",
		);

		process.env.REX_TEST_PROCESS = '{"foreground":{"name":"zsh","argv0":"-zsh","cwd":"/tmp/other"}}';
		rex2.closeTabForPane("block:new");
		assert.equal(
			rexCallsFor().some((call) => call.startsWith("block inspect -s session:new block:new")),
			true,
			"cross-session block calls carry -s",
		);

		process.env.REX_TEST_WINDOW = '{"block_ids":["block:newtab"]}';
		assert.equal(rex2.createSurface("probe"), "block:newtab");
		const windowCall = rexCallsFor().find((call) => call.startsWith("window new"));
		assert.ok(windowCall, "`rex window new` is called for the tab");
		assert.ok(windowCall.includes("π probe"), `the tab label keeps the π glyph: ${windowCall}`);

		rex2.sendLongCommand("block:new", "echo hi", { scriptPath: join(rexRoot, "long-cmd.sh") });
		const longSend = rexCallsFor().find(
			(call) => call.startsWith("send ") && call.includes("long-cmd.sh"),
		);
		assert.ok(longSend, "`rex send` carries the staged long-command script");
		assert.ok(
			longSend.includes("--norc --noprofile -i -c"),
			`the script runs under an interactive bash: ${longSend}`,
		);
		assert.ok(
			longSend.includes(`'. ${join(rexRoot, "long-cmd.sh")}'`),
			`the script is sourced, not executed: ${longSend}`,
		);

		assert.throws(
			() => rex2.assertAdoptablePane("block:caller", "/tmp/other"),
			/parent session's own block/,
		);
		process.env.REX_TEST_PROCESS = '{"foreground":{"name":"node","argv0":"pi","cwd":"/tmp/other"}}';
		assert.throws(
			() => rex2.assertAdoptablePane("block:new", "/tmp/other"),
			/pi is already running/,
		);
	} finally {
		for (const [key, value] of Object.entries(savedRexSessionEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		for (const key of ["REX_TEST_CAPTURE", "REX_TEST_LIST", "REX_TEST_PROCESS", "REX_TEST_WINDOW"]) {
			delete process.env[key];
		}
		rmSync(rexRoot, { recursive: true, force: true });
	}
}

{
	const savedRexRoutingEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TMUX_PANE: process.env.TMUX_PANE,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
		PI_SUBAGENT_SESSION: process.env.PI_SUBAGENT_SESSION,
		PI_SUBAGENT_REX_SESSION: process.env.PI_SUBAGENT_REX_SESSION,
	};
	const routingRoot = mkdtempSync(join(tmpdir(), "rex-routing-test-"));
	const routingBin = join(routingRoot, "bin");
	const routingLog = join(routingRoot, "calls");
	mkdirSync(routingBin, { recursive: true });
	writeFileSync(
		join(routingBin, "rex"),
		`#!/bin/sh
printf '%s\\n' "$*" >> "$REX_TEST_CAPTURE"
case "$1" in
	ls) printf '%s\\n' "$REX_TEST_LIST" ;;
	window) printf '%s\\n' '{"block_ids":["block:routed"]}' ;;
	*) printf '%s\\n' '{}' ;;
esac
`,
		{ mode: 0o755 },
	);
	const loadRoutingRex = () =>
		createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/rex.ts",
		);
	const lastWindowNew = () => {
		try {
			const calls = readFileSync(routingLog, "utf8").split("\n");
			return calls.filter((line) => line.startsWith("window new")).at(-1) ?? "";
		} catch {
			return "";
		}
	};
	try {
		delete process.env.TMUX;
		delete process.env.TMUX_PANE;
		delete process.env.PI_SUBAGENT_SESSION;
		delete process.env.PI_SUBAGENT_REX_SESSION;
		process.env.TERM = "xterm-rex";
		process.env.REX_SESSION = "session:caller";
		process.env.REX_BLOCK = "block:caller";
		process.env.PATH = `${routingBin}:${savedRexRoutingEnv.PATH}`;
		process.env.REX_TEST_CAPTURE = routingLog;

		process.env.REX_TEST_LIST = '{"sessions":[{"session_id":"session:x","label":"mission-x"}]}';
		process.env.PI_SUBAGENT_REX_SESSION = "mission-x";
		loadRoutingRex().createSurface("trooper-x");
		assert.match(
			lastWindowNew(),
			/-s session:x/,
			"PI_SUBAGENT_REX_SESSION routes the tab to the mission session",
		);

		delete process.env.PI_SUBAGENT_REX_SESSION;
		process.env.PI_SUBAGENT_SESSION =
			"/Users/x/.pi/agent/sessions/--a--/2026-01-01T00-00-00-000Z_abc.jsonl";
		loadRoutingRex().createSurface("trooper-path");
		const pathCall = lastWindowNew();
		assert.match(pathCall, /-s session:caller/, "a session file path is ignored for routing");
		assert.doesNotMatch(pathCall, /\.jsonl/, "the child's session file never reaches rex");

		process.env.PI_SUBAGENT_SESSION = "mission-y";
		process.env.REX_TEST_LIST =
			'{"sessions":[{"session_id":"session:x","label":"mission-x"},{"session_id":"session:y","label":"mission-y"}]}';
		loadRoutingRex().createSurface("trooper-y");
		assert.match(
			lastWindowNew(),
			/-s session:caller/,
			"a plain label in PI_SUBAGENT_SESSION never routes a child",
		);

		delete process.env.PI_SUBAGENT_SESSION;
		loadRoutingRex().createSurface("trooper-caller");
		assert.match(
			lastWindowNew(),
			/-s session:caller/,
			"no routing variable means the caller's own session",
		);

		process.env.PI_SUBAGENT_REX_SESSION = "mission-y";
		process.env.PI_SUBAGENT_SESSION = "mission-x";
		loadRoutingRex().createSurface("trooper-explicit", { session: "mission-x" });
		assert.match(lastWindowNew(), /-s session:x/, "the explicit session argument wins");
		delete process.env.PI_SUBAGENT_REX_SESSION;
		delete process.env.PI_SUBAGENT_SESSION;

		process.env.REX_TEST_LIST = '{"sessions":[]}';
		process.env.PI_SUBAGENT_REX_SESSION = "mission-late";
		const lateRex = loadRoutingRex();
		lateRex.createSurface("trooper-late-1");
		assert.doesNotMatch(lastWindowNew(), /-s session:late/, "the session does not exist yet");
		process.env.REX_TEST_LIST =
			'{"sessions":[{"session_id":"session:late","label":"mission-late"}]}';
		lateRex.createSurface("trooper-late-2");
		assert.match(lastWindowNew(), /-s session:late/, "a failed lookup is not cached");
	} finally {
		for (const [key, value] of Object.entries(savedRexRoutingEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		delete process.env.REX_TEST_CAPTURE;
		delete process.env.REX_TEST_LIST;
		rmSync(routingRoot, { recursive: true, force: true });
	}
}

{
	const propRoot = mkdtempSync(join(tmpdir(), "subagent-rex-propagation-"));
	const propBin = join(propRoot, "bin");
	const propStubs = join(propRoot, "stubs");
	const propConfigDir = join(propRoot, "agent-config");
	mkdirSync(propBin, { recursive: true });
	mkdirSync(propStubs, { recursive: true });
	mkdirSync(propConfigDir, { recursive: true });
	for (const dir of ["web-search", "web-fetch", "missions"]) {
		mkdirSync(join(propConfigDir, "extensions", dir), { recursive: true });
		writeFileSync(join(propConfigDir, "extensions", dir, "index.ts"), "export {};\n");
	}
	for (const file of ["mermaid.ts", "tuicr.ts"]) {
		writeFileSync(join(propConfigDir, "extensions", file), "export {};\n");
	}
	const workerMcpServers = parseAgentDefinition(
		readFileSync(join(bundledAgentsDir, "worker.md"), "utf8"),
		"worker",
	).tools.split(",").map((tool) => tool.trim())
		.filter((tool) => tool.startsWith(MCP_NAMESPACE_PREFIX))
		.map((tool) => tool.slice(MCP_NAMESPACE_PREFIX.length));
	writeFileSync(join(propConfigDir, "settings.json"), JSON.stringify({ packages: ["npm:pi-mcp-adapter"] }));
	writeFileSync(
		join(propConfigDir, "mcp-adapter.json"),
		JSON.stringify({ mcpServers: Object.fromEntries(workerMcpServers.map((server) => [server, { command: "true" }])) }),
	);
	writeFileSync(join(propStubs, "agent.cjs"), "exports.defineTool = (tool) => tool;\nexports.keyHint = () => 'hint';\n");
	writeFileSync(join(propStubs, "ai.cjs"), "exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n");
	writeFileSync(
		join(propStubs, "tui.cjs"),
		[
			"exports.Box = class Box { constructor(...a) { this.a = a; } };",
			"exports.Text = class Text { constructor(text) { this.text = text; } render() { return String(this.text).split('\\n'); } };",
			"exports.truncateToWidth = (text, width) => String(text).slice(0, Math.max(0, width));",
			"exports.visibleWidth = (text) => String(text).length;",
			"",
		].join("\n"),
	);
	writeFileSync(
		join(propBin, "tmux"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$PROP_CAPTURE"
printf '%s\\n' --call-- >> "$PROP_CAPTURE"
case "$1" in
	split-window) printf '%s\\n' '%31' ;;
	capture-pane) printf '%s\\n' '' ;;
esac
exit 0
`,
		{ mode: 0o755 },
	);
	const savedPropEnv = {
		PATH: process.env.PATH,
		TMUX: process.env.TMUX,
		TMUX_PANE: process.env.TMUX_PANE,
		TERM: process.env.TERM,
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		PI_CODING_AGENT_DIR: process.env.PI_CODING_AGENT_DIR,
		PI_SUBAGENT_AGENT: process.env.PI_SUBAGENT_AGENT,
		PI_SUBAGENT_ALLOWED: process.env.PI_SUBAGENT_ALLOWED,
		PI_SUBAGENT_REX_SESSION: process.env.PI_SUBAGENT_REX_SESSION,
		PI_SUBAGENT_SESSION: process.env.PI_SUBAGENT_SESSION,
		PI_SUBAGENT_SHELL_READY_DELAY_MS: process.env.PI_SUBAGENT_SHELL_READY_DELAY_MS,
	};
	const launchScriptFor = async (label) => {
		const sessionDir = join(propRoot, `sessions-${label}`);
		mkdirSync(sessionDir, { recursive: true });
		const parentFile = join(sessionDir, "parent.jsonl");
		writeFileSync(
			parentFile,
			JSON.stringify({ type: "session", version: 3, id: `parent-${label}`, cwd: propRoot, timestamp: new Date().toISOString() }) + "\n",
		);
		const capture = join(propRoot, `calls-${label}`);
		process.env.PROP_CAPTURE = capture;
		const registeredTools = new Map();
		const handlers = {};
		const fakePi = {
			registerTool: (tool) => registeredTools.set(tool.name, tool),
			registerCommand() {},
			registerMessageRenderer() {},
			registerShortcut() {},
			on: (name, handler) => { handlers[name] = handler; },
			events: { on() {}, emit() {} },
			getAllTools: () => [],
			sendMessage() {},
		};
		const mod = createJiti(import.meta.url, {
			moduleCache: false,
			alias: {
				"@earendil-works/pi-coding-agent": join(propStubs, "agent.cjs"),
				"@earendil-works/pi-ai": join(propStubs, "ai.cjs"),
				"@earendil-works/pi-tui": join(propStubs, "tui.cjs"),
			},
		})(new URL("./interactive-subagents/pi-extension/subagents/index.ts", import.meta.url).href);
		mod.default(fakePi);
		handlers.session_start?.({}, {});
		const tool = registeredTools.get("subagent");
		assert.ok(tool, "the subagent tool is registered");
		try {
			await tool.execute(
				`call-${label}`,
				{ agent: "worker", task: "Route me." },
				new AbortController().signal,
				undefined,
				{
					sessionManager: {
						getSessionFile: () => parentFile,
						getSessionId: () => `parent-${label}`,
						getSessionDir: () => sessionDir,
					},
					cwd: propRoot,
				},
			);
		} finally {
			handlers.session_shutdown?.({}, {});
		}
		const calls = readFileSync(capture, "utf8")
			.split("--call--\n")
			.filter(Boolean)
			.map((call) => call.trim().split("\n"));
		const sent = calls.find((call) => call[0] === "send-keys" && call.includes("-l"));
		assert.ok(sent, `the ${label} launch reached a pane`);
		const payload = sent[sent.indexOf("-l") + 1] ?? "";
		const scriptPath = /bash '(.+)'/.exec(payload)?.[1];
		assert.ok(scriptPath, `the ${label} launch ran a staged script: ${sent.join(" ")}`);
		return readFileSync(scriptPath, "utf8");
	};
	try {
		delete process.env.REX_SESSION;
		delete process.env.REX_BLOCK;
		delete process.env.PI_SUBAGENT_AGENT;
		delete process.env.PI_SUBAGENT_ALLOWED;
		delete process.env.PI_SUBAGENT_SESSION;
		process.env.PATH = `${propBin}:${savedPropEnv.PATH}`;
		process.env.TERM = "screen-256color";
		process.env.TMUX = "/tmp/fake-prop-socket,1,0";
		process.env.TMUX_PANE = "%7";
		process.env.PI_CODING_AGENT_DIR = propConfigDir;
		process.env.PI_SUBAGENT_SHELL_READY_DELAY_MS = "1";

		process.env.PI_SUBAGENT_REX_SESSION = "mission-x";
		const routedScript = await launchScriptFor("routed");
		assert.match(
			routedScript,
			/PI_SUBAGENT_REX_SESSION='mission-x'/,
			"the child inherits the Rex routing variable",
		);
		assert.match(
			routedScript,
			/PI_SUBAGENT_SESSION='[^']+\.jsonl'/,
			"the child's own pi session file keeps its own variable",
		);

		delete process.env.PI_SUBAGENT_REX_SESSION;
		const plainScript = await launchScriptFor("plain");
		assert.doesNotMatch(
			plainScript,
			/PI_SUBAGENT_REX_SESSION/,
			"an unset routing variable is not invented for the child",
		);
	} finally {
		for (const [key, value] of Object.entries(savedPropEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		delete process.env.PROP_CAPTURE;
		rmSync(propRoot, { recursive: true, force: true });
	}
}

{
	const savedGateEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
	};
	const gateRoot = mkdtempSync(join(tmpdir(), "mux-gate-test-"));
	const gateBin = join(gateRoot, "bin");
	mkdirSync(gateBin, { recursive: true });
	writeFileSync(join(gateBin, "rex"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
	try {
		process.env.PATH = `${gateBin}:${savedGateEnv.PATH ?? ""}`;
		delete process.env.TMUX;
		delete process.env.REX_SESSION;
		delete process.env.REX_BLOCK;
		process.env.TERM = "xterm-mux-gate";

		const gate = createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/surface.ts",
		);
		assert.equal(gate.isMuxAvailable(), false, "no REX_SESSION/REX_BLOCK → unavailable");
		assert.equal(gate.activeSurface(), "none");
		const noIdentityHint = gate.muxSetupHint();
		assert.match(noIdentityHint, /Rex/);
		assert.match(noIdentityHint, /Start pi inside Rex/);
		assert.match(noIdentityHint, /tmux/);

		process.env.REX_SESSION = "session:gate";
		assert.equal(gate.isMuxAvailable(), false);
		const halfHint = gate.muxSetupHint();
		assert.match(halfHint, /missing REX_BLOCK/, "names the missing REX_BLOCK");
		assert.doesNotMatch(halfHint, /REX_SESSION/, "does not blame the variable that is set");

		process.env.REX_BLOCK = "block:gate";
		assert.equal(gate.isMuxAvailable(), true, "same module load, now available");
		assert.equal(gate.activeSurface(), "rex");

		delete process.env.REX_BLOCK;
		assert.equal(gate.isMuxAvailable(), false);

		const rexModule = jiti("./interactive-subagents/pi-extension/subagents/rex.ts");
		const noCommand = () => false;
		const yesCommand = () => true;
		assert.deepEqual(
			rexModule.missingRexInputs({ env: { REX_BLOCK: "b" }, commandAvailable: yesCommand }),
			["REX_SESSION"],
		);
		assert.deepEqual(
			rexModule.missingRexInputs({ env: { REX_SESSION: "s" }, commandAvailable: yesCommand }),
			["REX_BLOCK"],
		);
		assert.deepEqual(
			rexModule.missingRexInputs({
				env: { REX_SESSION: "s", REX_BLOCK: "b" },
				commandAvailable: noCommand,
			}),
			["rex on PATH"],
		);
		for (const [env, wanted] of [
			[{ REX_BLOCK: "b" }, /REX_SESSION/],
			[{ REX_SESSION: "s" }, /REX_BLOCK/],
			[{ REX_SESSION: "s", REX_BLOCK: "b" }, /rex on PATH/],
		]) {
			const detail = rexModule.rexRefusalDetail({ env, commandAvailable: noCommand });
			assert.match(detail, wanted, `refusal names ${wanted}`);
		}
		assert.equal(rexModule.rexRefusalDetail({ env: {}, commandAvailable: yesCommand }), null);

		assert.throws(
			() => rexModule.createSurface("gate-refusal"),
			/rex is required for subagents; missing REX_BLOCK/,
			"requireRex names the missing input",
		);
	} finally {
		for (const [key, value] of Object.entries(savedGateEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		rmSync(gateRoot, { recursive: true, force: true });
	}
}

console.log("interactive-subagents surface smoke passed");
