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

// Shared jiti resolution (test-lib): JITI_PATH/NODE_PATH or the pi-managed
// install; this file's historical macOS homebrew and homelab nvm installs
// stay as caller fallbacks.
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI, NVM_JITI] });
const { createJiti } = require(jitiPath);
const jiti = createJiti(import.meta.url);

// Every surface is simulated explicitly below (fake rex/tmux binaries on
// PATH). ./surface.ts selects its surface per call from the environment, so a
// real Rex shell that launches this suite exports REX_SESSION/REX_BLOCK and
// would make ./rex.ts win every dispatch. Clear them up front so the suite is
// hermetic.
const savedRexSession = process.env.REX_SESSION;
const savedRexBlock = process.env.REX_BLOCK;
delete process.env.REX_SESSION;
delete process.env.REX_BLOCK;

// --- Surface dispatcher loads cleanly and re-exports the index.ts contract ---
const surface = jiti("./interactive-subagents/pi-extension/subagents/surface.ts");

// Every symbol index.ts imports from ./surface.ts must be present.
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

// shellEscape is a pure string helper shared by both surfaces.
assert.equal(surface.shellEscape("simple"), "'simple'");
assert.equal(surface.shellEscape("it's"), "'it'\\''s'");

// muxSetupHint never throws and returns a non-empty string regardless of surface.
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

// Invalid payloads are rejected, never decoded into a broken prompt (#216).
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
// A payload with no skills round-trips to just the task text.
assert.equal(
	initialPrompt.buildSubagentInitialPrompt(
		initialPrompt.encodeSubagentInitialPrompt({ skills: [], task: "Only the task." }),
		[],
		() => "",
	),
	"Only the task.",
);

// --- Arbitrary explicit names remain registered and deduplicate ---
const session = jiti("./interactive-subagents/pi-extension/subagents/session.ts");
const registryDir = mkdtempSync(join(tmpdir(), "subagent-name-registry-test-"));
try {
	const entry = { sessionFile: "/tmp/proto-session.jsonl", sessionId: "proto-session" };
	session.registerName(registryDir, "__proto__", entry);
	assert.deepEqual(session.resolveNameInRegistry(registryDir, "__proto__"), entry);
	const registryNames = new Set(Object.keys(session.readNameRegistry(registryDir)));
	assert.deepEqual([...registryNames], ["__proto__"]);
	assert.equal(session.uniqueSubagentName("__proto__", registryNames), "__proto__-2");

	// A corrupt registry file reads as empty, never crashes the spawner (#209).
	writeFileSync(session.nameRegistryPath(registryDir), "{not json");
	const corrupt = session.readNameRegistry(registryDir);
	assert.equal(Object.getPrototypeOf(corrupt), null, "registry keeps a null prototype");
	assert.deepEqual(Object.keys(corrupt), []);
	// An entry without a usable sessionFile does not resolve.
	writeFileSync(
		session.nameRegistryPath(registryDir),
		JSON.stringify({ bad: { sessionFile: 5, sessionId: null } }),
	);
	assert.equal(session.resolveNameInRegistry(registryDir, "bad"), null);
	// Registration overwrites an existing name mapping.
	session.registerName(registryDir, "worker", { sessionFile: "/tmp/a.jsonl", sessionId: "a" });
	session.registerName(registryDir, "worker", { sessionFile: "/tmp/b.jsonl", sessionId: "b" });
	assert.deepEqual(session.resolveNameInRegistry(registryDir, "worker"), {
		sessionFile: "/tmp/b.jsonl",
		sessionId: "b",
	});
	// Disambiguation walks the -2, -3, … chain without gaps.
	assert.equal(session.uniqueSubagentName("worker", new Set(["worker", "worker-2"])), "worker-3");
	assert.equal(session.uniqueSubagentName("fresh", new Set(["worker"])), "fresh");
} finally {
	rmSync(registryDir, { recursive: true, force: true });
}

// --- pollForExit sidecar decoding (surface-agnostic logic) ---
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

// --- Runtime profile resolution: bundled defaults, then project overrides ---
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
	// The reviewer's own instructions must sweep pre-attach comments and stop
	// on any final steer, matching the task the tuicr extension builds.
	assert.match(reviewer.body, /existed before the watcher attached/);
	assert.match(reviewer.body, /tuicr review comments --session <slug> --repo <repo>/);
	assert.match(reviewer.body, /no pi-agent reply/);
	assert.match(reviewer.body, /watcher\s+stopped\s+early/);

	// A project-local profile now overrides the bundled one (no special case).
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

	// agent-dir frontmatter: "parent" is the only supported policy value.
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

	// A mission worker inherits the parent's full tool set, so its profile must
	// not narrow it: no `tools:` list means no `--tools` flag reaches the child.
	const missionWorker = loadAgentDefaultsFromPaths("mission-worker", {
		cwd: profileRoot,
		configDir: join(profileRoot, "global-agent-config"),
		bundledDir: bundledAgentsDir,
	});
	assert.equal(missionWorker.tools, undefined);
	assert.equal(missionWorker.agentDir, "parent");
	// A trooper ends after its step: parking it leaves the captain waiting forever.
	assert.equal(missionWorker.autoExit, true);
} finally {
	rmSync(profileRoot, { recursive: true, force: true });
}

// --- Bundled agents inherit the session model; per-agent thinking stays ---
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
	// With no model pin, the standalone --thinking behavior is asserted for
	// real through the whole-load __test__ hooks in the applySandboxToParts
	// section of the index.ts whole-load block below.
}

// --- List rendering, baseline renderer, and applySandboxToParts behavior ---
// These were the last source-string-split eval blocks (C29): index.ts is
// whole-loadable through __test__ hooks and a registered-tools harness, so
// the assertions now drive the loaded module's real functions inside the
// whole-load block below (list renderer via the registered subagents_list
// tool; baseline + sandbox via __test__ hooks with a fixture agent dir).
// --- session.ts: seeding, id resolution, result extraction, stats ---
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

		// A fork keeps history before the last user turn, minus session headers.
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

		// Lineage-only seeds just the header — no history copy.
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

		// The last assistant text wins; an error stop with no text falls back to
		// the error message; no assistant at all returns null.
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

		// Session id resolution: exact, then prefix; unknown ids miss.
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

		// Aggregate stats: model, token usage, context size, cost.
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

		// Entry counting and merging drive the resume path.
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

// --- Agent definition parsing: every frontmatter key, and loud misses ---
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
// Unsupported enum values parse to undefined, never to a bad string.
const looseProfile = parseAgentDefinition(
	"---\nname: loose\nsystem-prompt: merge\nsession-mode: hybrid\nauto-exit: yes\n---\n",
	"loose",
);
assert.equal(looseProfile.systemPromptMode, undefined);
assert.equal(looseProfile.sessionMode, undefined);
assert.equal(looseProfile.autoExit, false, "any value except true parses to an explicit false");
assert.equal(parseAgentDefinition("---\nname: unset\n---\n", "unset").autoExit, undefined, "an omitted flag stays undefined");
// An unknown agent name resolves to nothing — callers must treat that as a
// missing profile, never as an unrestricted spawn.
assert.equal(
	loadAgentDefaultsFromPaths("ghost-agent", {
		cwd: tmpdir(),
		configDir: tmpdir(),
		bundledDir: bundledAgentsDir,
	}),
	null,
);

// --- index.ts loads whole under stub aliases: __test__ hooks are real behavior ---
// The pi-package imports are stubbed the same way nvim-open.test.mjs stubs
// them, so the module's own test hooks can be exercised directly instead of
// string-splitting the source.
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

		// Parallel-spawn name reservation: reserve, disambiguate, release (#209).
		hooks.reservedNames.add("worker");
		assert.equal(hooks.uniqueRunningName("worker"), "worker-2");
		assert.equal(hooks.uniqueRunningName("worker", new Set(["worker", "worker-2"])), "worker-3");
		hooks.reservedNames.delete("worker");
		assert.equal(hooks.uniqueRunningName("worker"), "worker");

		// Tool allowlist construction: empty stays unrestricted; grants are additive.
		assert.equal(hooks.buildSubagentToolAllowlist(undefined), null);
		assert.equal(hooks.buildSubagentToolAllowlist("read, bash"), "read,bash,ask_question");
		assert.deepEqual(
			hooks.buildSubagentToolAllowlist("read", { grantSpawning: true }).split(",").sort(),
			["ask_question", "read", "subagent", "subagent_message", "subagents_list"],
		);

		// Every surface takes the task as a positional prompt, so the skills
		// and the task ride the same argv the child's pi parses (#216).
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

		// Minimized widget: the full box collapses to one line that counts
		// every live state; names and per-agent rows disappear. (No keybind
		// since pi 1.2.0; the render path and toggle hook remain tested.)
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

			// The toggle hook flips module state; the next render picks it up.
			assert.equal(hooks.toggleWidgetMinimized(), true);
			assert.equal(hooks.toggleWidgetMinimized(), false);
		}

		// Loadout REPLAY behavior: a recorded allowlist naming a tool with no
		// backing extension still lands in --tools but gets no -e helper pair
		// (the resume path replays snapshots exactly). A PROFILE can no longer
		// produce such an allowlist — the C30 spawn gate below refuses it
		// loudly before any surface is created.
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

		// ── list renderer (migrated from the source-split eval, C29): the REAL ──
		// ── registered subagents_list tool renders the grouped list ──────────
		const loadTools = [];
		const loadCommands = new Map();
		const loadHandlers = new Map();
		const loadSent = [];
		const loadNotifications = [];
		const loadShortcuts = new Map();
		const loadPi = {
			registerTool: (tool) => loadTools.push(tool),
			registerCommand: (name, def) => loadCommands.set(name, def),
			registerMessageRenderer: () => {},
			registerShortcut: (key, def) => loadShortcuts.set(key, def),
			sendMessage: (message, options) => loadSent.push({ message, options }),
			on: (event, handler) => loadHandlers.set(event, handler),
			events: { on() {}, emit() {} },
			getAllTools: () => [],
		};
		index.default(loadPi);
		// The widget minimize keybind was removed (pi 1.2.0 conflict);
		// loading must register no shortcuts.
		assert.equal(loadShortcuts.size, 0, "no shortcuts are registered");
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

		// ── baseline renderer (migrated from the source-split eval, C29): the ──
		// ── REAL baselineSubagentExtensionArgs hook ────────────────────────
		const baselineRoot = join(loadRoot, "baseline");
		// Missing renderer → no baseline args.
		const emptyAgentDir = join(baselineRoot, "agent");
		mkdirSync(emptyAgentDir, { recursive: true });
		assert.deepEqual(hooks.baselineSubagentExtensionArgs(emptyAgentDir), []);
		// Present renderer → exactly one shell-escaped -e pair.
		const rendererDir = join(baselineRoot, "agent-with-renderer", "extensions");
		mkdirSync(rendererDir, { recursive: true });
		writeFileSync(join(rendererDir, "tool-call-renderer-public.ts"), "export {};\n");
		assert.deepEqual(hooks.baselineSubagentExtensionArgs(join(baselineRoot, "agent-with-renderer")), [
			"-e",
			`'${join(rendererDir, "tool-call-renderer-public.ts")}'`,
		]);
		// A parent dir with spaces and an apostrophe is correctly quoted.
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
		// A relative agent dir resolves against the process cwd to an absolute path.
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

		// ── applySandboxToParts behavior (migrated from the source-split eval, ──
		// ── C29): the REAL hook, with a fixture agent dir behind
		// ── PI_CODING_AGENT_DIR and a runtime-registered helper extension ────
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
			// (a) No model pin: the agent's thinking level rides the inherited
			// default model as a standalone --thinking pair — no --model flag.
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

			// (b) The baseline renderer's -e pair is pushed BEFORE the granted
			// tool's helper-extension -e pair, regardless of source layout.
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

		// ── auto-exit tab close decision (migrated from the source-split eval, ──
		// ── C29): the REAL pure hook. Clean auto-exit closes the whole tab; ──
		// ── interactive, killed, errored, or non-zero exit do not. ────────────
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0 }), true, "clean auto-exit → close the tab");
		assert.equal(hooks.shouldCloseSubagentTab(true, { exitCode: 0 }), false, "interactive → park for the user");
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 1 }), false);
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0, killed: true }), false);
		assert.equal(hooks.shouldCloseSubagentTab(false, { exitCode: 0, errorMessage: "overload" }), false);

		// ── Durable runs: a stall keeps the tab AND is never rendered as an ──
		// ── error or a timeout (nothing is settled; the CLI attempt the ────
		// ── pane owns survives). ──────────────────────────────────────────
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

		// ── C30: an agent profile naming a nonexistent tool fails LOUDLY at ──
		// ── spawn, before any surface exists — never a silent --tools ───────
		// ── pass-through. A fixture profile in the configured agent dir ────
		// names one real built-in and two bogus tools.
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
		// A SOUND profile in the same environment passes the gate: the bundled
		// worker names only built-ins plus tools the fixture agent dir
		// provides through normal extension discovery.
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
		// pi-mcp-adapter tools resolve from the host's adapter config, the
		// same derivation as the bundled-profile check: refused while the
		// agent dir neither loads the adapter nor configures the server...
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
		// ...and accepted under the adapter's own names once it is: a hyphen
		// becomes `_` (mcp__some_server), a disabled server gets no proxy.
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

// --- S7: bundled agent profiles hold zero stale tool references (#243) ---
{
	// Names this repo or pi can provide: pi built-ins, this extension's own
	// tools, the conventional extension map in index.ts, every `name:` a repo
	// extension declares, and every extension file/dir basename.
	const knownTools = new Set([
		"read", "write", "edit", "bash", "grep", "find", "ls",
		"subagent", "subagent_message", "subagents_list", "ask_question",
		// pi's tool search: how a deferred tool (mission) is reached without
		// listing it, enabled through defaultTools in settings.json.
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
	// pi-mcp-adapter tools, by the spawn gate's own derivation
	// (mcp-tool-names.mjs): the repository's agent dir loads the adapter
	// through settings.json `packages`, and its tracked server config
	// (mcp.json, linked to ~/.pi/agent/mcp.json on every host) gives `mcp`
	// plus one `mcp__<server>` proxy each.
	const repoAgentDir = join(extensionsRoot, "..");
	assert.ok(isMcpAdapterEnabled(repoAgentDir), "settings.json loads npm:pi-mcp-adapter");
	for (const name of mcpAdapterToolNames({
		adapterEnabled: true,
		serverNames: configuredMcpServerNames([join(repoAgentDir, "mcp.json")]),
	})) {
		knownTools.add(name);
	}
	// MCP server config is host-local (docs/pi-live-config.md): the live
	// mcp-adapter.json can list servers the template omits, and the spawn
	// gate checks those against the host's config. Here such a name must at
	// least be exactly the proxy name the adapter gives some server.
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
		// mission-worker declares no tools list on purpose: it inherits the
		// parent's full tool set, so no --tools flag narrows the child. Every
		// other bundled profile narrows its tools, and each named tool resolves.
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

// --- S6: surface dispatch matrix — rex, tmux, neither (#191/#193) ---
// A tmux createSurface schedules a debounced select-layout that may fire
// after this block ends. The fake tmux bin stays first on PATH for the rest
// of this process so that late fire can never reach a real tmux; the bin dir
// is therefore intentionally kept until process exit.
const matrixRoot = mkdtempSync(join(tmpdir(), "subagent-surface-matrix-"));
const matrixBin = join(matrixRoot, "bin");
mkdirSync(matrixBin, { recursive: true });
const matrixTmuxCapture = join(matrixRoot, "tmux-calls");
// A rex on PATH is all the Rex surface needs to be selectable; the matrix
// exercises dispatch, not Rex's own command choreography (that lives in the
// Rex sections below).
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
	// REX_SESSION + REX_BLOCK + rex on PATH → the Rex surface.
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

	// No Rex identity + TMUX set + tmux on PATH → the tmux surface.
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
	// The same exit polling on the tmux surface: sidecar fast path, and an
	// already-aborted signal that touches no panes.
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
	// Direction mapping and the sync screen reader on the tmux surface.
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

	// Neither env var → no surface, and the hint names both multiplexers.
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
	// MATRIX_TMUX_CAPTURE stays set: the debounced select-layout writes into
	// the kept matrixRoot after this block, and must not print to stderr.
	// matrixRoot is intentionally kept: see the comment above this block.
}



// --- tmux closeTabForPane: list-panes → kill-window, with kill-pane fallback ---
// The tmux tab close: resolve the pane's window, kill the
// window so sibling panes die with it, and fall back to killing just the pane.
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
		// A failed window lookup falls back to killing just the pane.
		process.env.TAB_CLOSE_LIST_FAIL = "1";
		tmuxTabClose.closeTabForPane("%12");
		delete process.env.TAB_CLOSE_LIST_FAIL;
		assert.deepEqual(readTabCloseCalls().at(-1), ["kill-pane", "-t", "%12"]);
		// An empty window id also falls back to the pane kill.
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





// --- Rex surface: selection and the nested-mux tie-break ---
{
	const savedRexSelectionEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
	};
	// Selection also requires `rex` on PATH, so stub it here: this suite must
	// not depend on the host having Rex installed.
	const rexSelectionRoot = mkdtempSync(join(tmpdir(), "rex-surface-test-"));
	const rexSelectionBin = join(rexSelectionRoot, "bin");
	mkdirSync(rexSelectionBin, { recursive: true });
	writeFileSync(join(rexSelectionBin, "rex"), "#!/bin/sh\nexit 0\n", { mode: 0o755 });
	const loadSurface = () =>
		createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/surface.ts",
		);
	try {
		// A Rex block selects the rex surface.
		delete process.env.TMUX;
		process.env.TERM = "xterm-rex";
		process.env.REX_SESSION = "session:test";
		process.env.REX_BLOCK = "block:test";
		process.env.PATH = `${rexSelectionBin}:${savedRexSelectionEnv.PATH ?? ""}`;
		const rexSelection = loadSurface();
		assert.equal(rexSelection.activeSurface(), "rex");
		assert.equal(rexSelection.isMuxAvailable(), true);
		assert.match(rexSelection.muxSetupHint(), /Rex/);

		// tmux running inside a Rex block still splits with tmux: TERM names
		// the innermost multiplexer, so the outer tmux owns the panes.
		process.env.TMUX = "/tmp/tmux-501/default,1,0";
		process.env.TERM = "tmux-256color";
		assert.equal(loadSurface().activeSurface(), "tmux");

		// Rex running inside tmux splits with Rex (xterm-rex is innermost).
		process.env.TMUX = "/tmp/tmux-501/default,1,0";
		process.env.TERM = "xterm-rex";
		assert.equal(loadSurface().activeSurface(), "rex");

		// With no identity at all there is no surface left to select.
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

// --- Rex session surface: reuse, creation, and cross-session scoping ---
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

		// An existing session with the same label is reused, never duplicated.
		process.env.REX_TEST_LIST = '{"sessions":[{"session_id":"session:dark","label":"dark-mode"}]}';
		const rex = loadRex();
		const reused = rex.createSession("dark-mode", "/tmp/worktree");
		assert.deepEqual(reused, { session: "session:dark", pane: "block:root" });
		assert.equal(
			rexCallsFor().some((call) => call.startsWith("new ")),
			false,
			"a labeled session means no second `rex new`",
		);

		// No match creates one session rooted at the worktree.
		process.env.REX_TEST_LIST = '{"sessions":[]}';
		const rex2 = loadRex();
		const made = rex2.createSession("other-mode", "/tmp/other");
		assert.deepEqual(made, { session: "session:new", pane: "block:new" });
		assert.equal(
			rexCallsFor().some((call) => call === "new other-mode -c /tmp/other --window other-mode --json"),
			true,
			"the new session is rooted at the worktree checkout",
		);

		// A block created on another session is addressed with that session's
		// scope, or Rex reports "block target not found".
		process.env.REX_TEST_PROCESS = '{"foreground":{"name":"zsh","argv0":"-zsh","cwd":"/tmp/other"}}';
		rex2.closeTabForPane("block:new");
		assert.equal(
			rexCallsFor().some((call) => call.startsWith("block inspect -s session:new block:new")),
			true,
			"cross-session block calls carry -s",
		);

		// A subagent tab keeps pi's glyph, because a named window shows its
		// label instead of the terminal title.
		process.env.REX_TEST_WINDOW = '{"block_ids":["block:newtab"]}';
		assert.equal(rex2.createSurface("probe"), "block:newtab");
		const windowCall = rexCallsFor().find((call) => call.startsWith("window new"));
		assert.ok(windowCall, "`rex window new` is called for the tab");
		assert.ok(windowCall.includes("π probe"), `the tab label keeps the π glyph: ${windowCall}`);

		// A long command runs under an interactive bash so the foreground job owns
		// the terminal, and the script is sourced to keep its done sentinel.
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

		// The parent's own block is never adoptable.
		assert.throws(
			() => rex2.assertAdoptablePane("block:caller", "/tmp/other"),
			/parent session's own block/,
		);
		// A live agent is never adoptable.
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

// --- Rex routing: a child's session file is never a session target ---
// `PI_SUBAGENT_SESSION` carries the child's pi session FILE
// (`…/2026-…_abc.jsonl`) for subagent-done and the resume path, while
// `PI_SUBAGENT_REX_SESSION` carries the Rex label a child should join. A child
// that spawned a grandchild used to hand its own .jsonl path to the label
// lookup, find nothing, and create a tab with no `-s` scope at all — Rex then
// placed that tab wherever it liked. The lookup must also never be cached on a
// miss, or a corrected environment is ignored for the life of the process.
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
	// A fresh module per case: the session cache is module-level, so reusing an
	// instance would test the cache instead of the environment.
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

		// 1. The routing variable names the session the child joins.
		process.env.REX_TEST_LIST = '{"sessions":[{"session_id":"session:x","label":"mission-x"}]}';
		process.env.PI_SUBAGENT_REX_SESSION = "mission-x";
		loadRoutingRex().createSurface("trooper-x");
		assert.match(
			lastWindowNew(),
			/-s session:x/,
			"PI_SUBAGENT_REX_SESSION routes the tab to the mission session",
		);

		// 2. A child's pi session file is not a session target. A grandchild
		// used to get no scope at all here; now it falls back to the caller.
		delete process.env.PI_SUBAGENT_REX_SESSION;
		process.env.PI_SUBAGENT_SESSION =
			"/Users/x/.pi/agent/sessions/--a--/2026-01-01T00-00-00-000Z_abc.jsonl";
		loadRoutingRex().createSurface("trooper-path");
		const pathCall = lastWindowNew();
		assert.match(pathCall, /-s session:caller/, "a session file path is ignored for routing");
		assert.doesNotMatch(pathCall, /\.jsonl/, "the child's session file never reaches rex");

		// 3. A plain label in PI_SUBAGENT_SESSION is not a session target either.
		// The variable names the child's own pi session file, so a label there used
		// to send troopers to a mission session nobody watched. It follows the
		// caller now.
		process.env.PI_SUBAGENT_SESSION = "mission-y";
		process.env.REX_TEST_LIST =
			'{"sessions":[{"session_id":"session:x","label":"mission-x"},{"session_id":"session:y","label":"mission-y"}]}';
		loadRoutingRex().createSurface("trooper-y");
		assert.match(
			lastWindowNew(),
			/-s session:caller/,
			"a plain label in PI_SUBAGENT_SESSION never routes a child",
		);

		// 4. No routing variable at all: the child follows the caller.
		delete process.env.PI_SUBAGENT_SESSION;
		loadRoutingRex().createSurface("trooper-caller");
		assert.match(
			lastWindowNew(),
			/-s session:caller/,
			"no routing variable means the caller's own session",
		);

		// 5. An explicit session argument beats both variables.
		process.env.PI_SUBAGENT_REX_SESSION = "mission-y";
		process.env.PI_SUBAGENT_SESSION = "mission-x";
		loadRoutingRex().createSurface("trooper-explicit", { session: "mission-x" });
		assert.match(lastWindowNew(), /-s session:x/, "the explicit session argument wins");
		delete process.env.PI_SUBAGENT_REX_SESSION;
		delete process.env.PI_SUBAGENT_SESSION;

		// 6. A miss is never cached: one module instance recomputes the lookup
		// once the session exists.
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

// --- The Rex routing variable survives into a launched child ---
// A child that spawns a grandchild routes with its own environment, so the
// launch script must carry PI_SUBAGENT_REX_SESSION when the caller had it —
// and must not write the variable at all when it did not (an empty or
// path-shaped value would re-break routing one generation down).
{
	const propRoot = mkdtempSync(join(tmpdir(), "subagent-rex-propagation-"));
	const propBin = join(propRoot, "bin");
	const propStubs = join(propRoot, "stubs");
	const propConfigDir = join(propRoot, "agent-config");
	mkdirSync(propBin, { recursive: true });
	mkdirSync(propStubs, { recursive: true });
	mkdirSync(propConfigDir, { recursive: true });
	// The worker profile's extension tools must be discoverable in the child's
	// agent dir — the spawn gate refuses a profile naming tools no source
	// provides.
	for (const dir of ["web-search", "web-fetch"]) {
		mkdirSync(join(propConfigDir, "extensions", dir), { recursive: true });
		writeFileSync(join(propConfigDir, "extensions", dir, "index.ts"), "export {};\n");
	}
	for (const file of ["mermaid.ts", "tuicr.ts"]) {
		writeFileSync(join(propConfigDir, "extensions", file), "export {};\n");
	}
	// Its MCP tools (`mcp`, `mcp__<server>`) need a host that loads
	// pi-mcp-adapter and configures those servers.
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
	// Launch one worker on a fake tmux surface and return the launch script
	// index.ts wrote for it (the command line the child actually runs).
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
			// No watcher outlives the case (the suite must exit on its own).
			handlers.session_shutdown?.({}, {});
		}
		const calls = readFileSync(capture, "utf8")
			.split("--call--\n")
			.filter(Boolean)
			.map((call) => call.trim().split("\n"));
		// tmux delivers the launch as `send-keys -t <pane> -l "bash '<script>'"`.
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
		// A plain tmux entry puts this process on the tmux surface without a
		// real server: the fake above answers every call.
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

// --- The mux gate is lazy: the surface follows the environment per call ---
{
	const savedGateEnv = {
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		TMUX: process.env.TMUX,
		TERM: process.env.TERM,
		PATH: process.env.PATH,
	};
	// Selection needs `rex` on PATH and no competing surface. Stub the binary
	// and neutralise Rex/tmux *before* the single load below, so the one
	// cached PATH probe sees it.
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

		// One load for the whole block: the gate must follow the environment
		// without a reload, which a load-time constant cannot do.
		const gate = createJiti(import.meta.url, { moduleCache: false })(
			"./interactive-subagents/pi-extension/subagents/surface.ts",
		);
		assert.equal(gate.isMuxAvailable(), false, "no REX_SESSION/REX_BLOCK → unavailable");
		assert.equal(gate.activeSurface(), "none");
		// With no Rex identity at all the hint names every supported surface.
		const noIdentityHint = gate.muxSetupHint();
		assert.match(noIdentityHint, /Rex/);
		assert.match(noIdentityHint, /Start pi inside Rex/);
		assert.match(noIdentityHint, /tmux/);

		// Half an identity: the refusal names the exact missing inputs in turn.
		process.env.REX_SESSION = "session:gate";
		assert.equal(gate.isMuxAvailable(), false);
		const halfHint = gate.muxSetupHint();
		assert.match(halfHint, /missing REX_BLOCK/, "names the missing REX_BLOCK");
		assert.doesNotMatch(halfHint, /REX_SESSION/, "does not blame the variable that is set");

		// The identity completes; the same module instance now spawns.
		process.env.REX_BLOCK = "block:gate";
		assert.equal(gate.isMuxAvailable(), true, "same module load, now available");
		assert.equal(gate.activeSurface(), "rex");

		// Losing the identity flips it back: nothing about the environment is cached.
		delete process.env.REX_BLOCK;
		assert.equal(gate.isMuxAvailable(), false);

		// Each of the three inputs named in turn, with no PATH change and no session.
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
		// A wholly absent identity is not a Rex shortfall: no detail to report.
		assert.equal(rexModule.rexRefusalDetail({ env: {}, commandAvailable: yesCommand }), null);

		// The requireRex refusal carries the same detail, before it runs `rex`.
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
