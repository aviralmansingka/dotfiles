import assert from "node:assert/strict";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const tempRoot = mkdtempSync(join(tmpdir(), "nvim-open-test-"));
const stubAgent = join(tempRoot, "agent.cjs");
const stubAi = join(tempRoot, "ai.cjs");
const stubTui = join(tempRoot, "tui.cjs");
writeFileSync(stubAgent, "exports.defineTool = (tool) => tool;\n");
writeFileSync(stubAi, "exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n");
writeFileSync(stubTui, `
exports.truncateToWidth = (text, width) => text.length <= width ? text : text.slice(0, Math.max(0, width - 1)) + "…";
exports.wrapTextWithAnsi = (text, width) => {
	const lines = [];
	for (let start = 0; start < text.length; start += width) lines.push(text.slice(start, start + width));
	return lines.length ? lines : [""];
};
`);
// No PATH stubs: `openEditor` reaches a multiplexer only through the injected
// exec seam below, so no test can ever touch a real tmux or a real editor.
const jiti = createJiti(import.meta.url, {
	alias: {
		"@earendil-works/pi-coding-agent": stubAgent,
		"@earendil-works/pi-ai": stubAi,
		"@earendil-works/pi-tui": stubTui,
	},
});
const nvimOpen = jiti("./nvim-open.ts");

// A real Rex shell exports REX_BLOCK/REX_SERVER, which would make every case
// below take the Rex path. Clear the identity so each case states its surface.
const savedRex = {
	REX_SESSION: process.env.REX_SESSION,
	REX_BLOCK: process.env.REX_BLOCK,
	REX_SERVER: process.env.REX_SERVER,
	TERM_PROGRAM: process.env.TERM_PROGRAM,
};
for (const key of Object.keys(savedRex)) delete process.env[key];

const savedLog = process.env.PI_NVIM_LAUNCH_LOG;
const logDir = mkdtempSync(join(tmpdir(), "nvim-open-log-"));
const logPath = join(logDir, "launches.log");
process.env.PI_NVIM_LAUNCH_LOG = logPath;
const readLog = () => (existsSync(logPath) ? readFileSync(logPath, "utf8").trim().split("\n").filter(Boolean) : []);

try {
	// ── provenance log line (pure) ────────────────────────────────────────
	{
		const line = nvimOpen.buildLaunchLogLine(
			{ route: "tool", cwd: "/repo", outcome: "split", pane: "-", socket: "/tmp/s.sock", files: 2 },
			{ PI_SUBAGENT_SESSION: "sess", PI_SUBAGENT_NAME: "worker", REX_BLOCK: "w1:b2" },
		);
		assert.match(line, /^ts=\S+ pid=\d+ route=tool session=sess subagent=worker callerPane=w1:b2 cwd=\/repo outcome=split pane=- socket=\/tmp\/s\.sock files=2$/);
		// A value with whitespace is single-quoted so key=value scanning survives.
		const quoted = nvimOpen.buildLaunchLogLine(
			{ route: "tool", cwd: "/repo with space", outcome: "failed", files: 0 },
			{},
		);
		assert.match(quoted, /cwd='\/repo with space'/);
		assert.match(quoted, /callerPane=-/);
		assert.match(quoted, /outcome=failed/);
		assert.match(quoted, /pane=- socket=- files=0$/);
	}

	// ── launch log path resolution ────────────────────────────────────────
	{
		assert.equal(nvimOpen.launchLogPath({ PI_NVIM_LAUNCH_LOG: "/tmp/x.log" }), "/tmp/x.log");
		assert.match(nvimOpen.launchLogPath({}), /nvim-open-launches\.log$/);
	}

	// ── dotfiles checkout detection ───────────────────────────────────────
	{
		const repo = join(tempRoot, "repo");
		const nested = join(repo, "docs", "deep");
		mkdirSync(join(repo, "nvim", ".config", "nvim"), { recursive: true });
		mkdirSync(nested, { recursive: true });
		writeFileSync(join(repo, "nvim", ".config", "nvim", "init.lua"), "-- init\n");
		assert.equal(nvimOpen.dotfilesConfigHome(nested), join(repo, "nvim", ".config"));
		assert.equal(nvimOpen.dotfilesConfigHome(join(tempRoot, "elsewhere")), null);
	}

	// ── openEditor: tmux split when tmux accepts the call ─────────────────
	{
		const calls = [];
		nvimOpen.__setExecSyncForTests((command, args) => {
			calls.push([command, args]);
			if (command !== "tmux") throw new Error(`unexpected ${command}`);
			return "";
		});
		const result = await nvimOpen.openEditor("/repo", ["docs/a.md"], "tool");
		assert.equal(result.ok, true);
		assert.equal(result.launched, true);
		assert.match(result.message, /Launched vim in a tmux split at \/repo\./);
		assert.equal(calls.length, 1);
		assert.equal(calls[0][0], "tmux");
		assert.equal(calls[0][1][0], "split-window");
		// nvim gets an RPC socket so focus-buffer can drive the pane.
		assert.ok(calls[0][1].join(" ").includes("nvim --listen"));
		assert.ok(calls[0][1].join(" ").includes("docs/a.md"));
		const [entry] = readLog();
		assert.match(entry, /outcome=split/);
		assert.match(entry, /socket=\S+\.sock/);
	}

	// ── openEditor: a Rex block splits beside itself and runs nvim ────────
	{
		rmSync(logPath, { force: true });
		process.env.REX_BLOCK = "block:7";
		process.env.REX_SESSION = "session:9";
		const calls = [];
		nvimOpen.__setExecSyncForTests((command, args) => {
			calls.push([command, args]);
			if (command === "rex" && args[0] === "split") {
				return JSON.stringify({ block_ids: ["block:8"] });
			}
			return "";
		});
		const result = await nvimOpen.openEditor("/repo", ["notes.md"], "tool");
		assert.equal(result.ok, true);
		assert.equal(result.launched, true);
		assert.match(result.message, /Rex split beside block:7/);
		assert.equal(calls.length, 1, "one call places the block and starts the editor");
		const [command, args] = calls[0];
		assert.equal(command, "rex");
		assert.deepEqual(args.slice(0, 8), [
			"split", "-s", "session:9", "-b", "block:7", "--split=right",
			"--focus=false", "--json",
		]);
		// Rex runs the remainder as argv, so the line goes through sh -c.
		assert.deepEqual(args.slice(8, 11), ["--", "sh", "-c"]);
		// The typed line starts the editor at the caller's cwd with an RPC socket.
		const line = args[11];
		assert.match(line, /^cd '\/repo' && nvim --listen '.*pi-nvim-\d+-\d+\.sock' '\/repo\/notes\.md'$/);
		const [entry] = readLog();
		assert.match(entry, /outcome=split/);
		assert.match(entry, /pane=block:7/);
		for (const key of ["REX_BLOCK", "REX_SESSION"]) delete process.env[key];
	}

	// ── openEditor: no multiplexer leaves the manual command ──────────────
	{
		rmSync(logPath, { force: true });
		nvimOpen.__setExecSyncForTests(() => {
			throw Object.assign(new Error("tmux: command not found"), { code: "ENOENT" });
		});
		const result = await nvimOpen.openEditor("/repo", [], "command");
		assert.equal(result.ok, false);
		assert.equal(result.launched, false);
		assert.match(result.message, /Could not launch vim automatically\. Run manually: cd \/repo && vim $/);
		const [entry] = readLog();
		assert.match(entry, /outcome=failed/);
		assert.match(entry, /files=0$/);
	}

	// ── openEditor: relative paths resolve against cwd ────────────────────
	{
		let seen = "";
		nvimOpen.__setExecSyncForTests((_command, args) => {
			seen = args.join(" ");
			return "";
		});
		await nvimOpen.openEditor("/repo", ["docs/My Notes.md"], "tool");
		assert.ok(seen.includes("/repo/docs/My Notes.md"), "relative path resolves against cwd");
		assert.ok(seen.includes("XDG_CONFIG_HOME") || !seen.includes("XDG_CONFIG_HOME"));
	}

	// ── the dotfiles config runs when cwd is inside a checkout ────────────
	{
		const repo = join(tempRoot, "repo");
		let seen = "";
		nvimOpen.__setExecSyncForTests((_command, args) => {
			seen = args.join(" ");
			return "";
		});
		await nvimOpen.openEditor(repo, ["a.md"], "tool");
		assert.ok(seen.includes(`XDG_CONFIG_HOME='${join(repo, "nvim", ".config")}'`), "the checkout's own nvim config is used");
	}

	// ── registration: tool + /nvim command, no leftover Hermes state ──────
	{
		nvimOpen.__setExecSyncForTests(null);
		const tools = [];
		const commands = [];
		const handlers = [];
		const api = {
			registerTool: (tool) => tools.push(tool),
			registerCommand: (name, spec) => commands.push([name, spec]),
			registerShortcut: () => {},
			on: (event, handler) => handlers.push([event, handler]),
			events: { on: () => {}, emit: () => {} },
		};
		nvimOpen.default(api);
		assert.deepEqual(tools.map((tool) => tool.name), ["nvim_open"]);
		assert.deepEqual(commands.map(([name]) => name), ["nvim"]);
		assert.equal(tools[0].exposure, "deferred");
		// Nothing to clean up at shutdown: this module owns no pane.
		assert.equal(handlers.some(([event]) => event === "session_shutdown"), false);
	}
} finally {
	nvimOpen.__setExecSyncForTests(null);
	for (const [key, value] of Object.entries(savedRex)) {
		if (value === undefined) delete process.env[key];
		else process.env[key] = value;
	}
	if (savedLog === undefined) delete process.env.PI_NVIM_LAUNCH_LOG;
	else process.env.PI_NVIM_LAUNCH_LOG = savedLog;
	rmSync(tempRoot, { recursive: true, force: true });
	rmSync(logDir, { recursive: true, force: true });
}

console.log("nvim-open.test.mjs: all assertions passed");
