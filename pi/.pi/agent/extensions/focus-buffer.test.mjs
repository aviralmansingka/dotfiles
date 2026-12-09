import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { HOMEBREW_JITI, NVM_JITI, resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI, NVM_JITI] });
const { createJiti } = require(jitiPath);

const tempRoot = mkdtempSync(join(tmpdir(), "focus-buffer-test-"));
const stubAgent = join(tempRoot, "pi-coding-agent.cjs");
const stubAi = join(tempRoot, "pi-ai.cjs");
const stubTui = join(tempRoot, "pi-tui.cjs");
writeFileSync(stubTui, "module.exports = {};\n");
writeFileSync(stubAgent, "exports.defineTool = (t) => t;\n");
writeFileSync(stubAi, "exports.Type = new Proxy({}, { get: () => (...args) => ({ args }) });\n");
const jiti = createJiti(import.meta.url, {
	alias: {
		"@earendil-works/pi-coding-agent": stubAgent,
		"@earendil-works/pi-ai": stubAi,
		"@earendil-works/pi-tui": stubTui,
	},
});
const {
	editorSocketPath,
	ensureEditorReady,
	focusNodeBuffer,
	isEditorMissing,
	nodeBufferName,
	nodeSlug,
	overviewBufferName,
	showNodeBuffer,
	showOverviewBuffer,
} = jiti("./focus-buffer.ts");

assert.equal(nodeSlug("Node E — ROV drop scope"), "node-e-rov-drop-scope");
assert.equal(nodeSlug("Node E — ROV drop  scope!"), "node-e-rov-drop-scope");
assert.equal(nodeSlug("  "), "node");
assert.equal(nodeBufferName("session-abc", "Node E — ROV drop scope"), "pi-focus://session-abc/node-e-rov-drop-scope");
assert.equal(overviewBufferName("session-abc"), "pi-focus://session-abc/overview");
assert.equal(nodeBufferName("a b", "x"), nodeBufferName("a-b", "x"), "session keys sanitize to the same buffer family");
assert.equal(nodeSlug("Node_A/B: C!"), "node_a-b-c");
assert.equal(nodeSlug("--trim me--"), "trim-me");
assert.equal(nodeSlug("x".repeat(80)), "x".repeat(64), "node slugs cap at 64 chars");
assert.equal(nodeSlug("Ünïcode node"), "n-code-node", "non-ASCII collapses without killing the slug");
assert.equal(nodeBufferName("a:b/c d", "x"), "pi-focus://a-b-c-d/x", "session keys sanitize separators");
assert.equal(
	nodeBufferName("k".repeat(80), "x").length,
	"pi-focus://".length + 64 + "/x".length,
	"session keys cap at 64 chars",
);
assert.equal(nodeBufferName("", "x"), "pi-focus://session/x", "an empty session key still names a family");

assert.equal(editorSocketPath(999_999_999), undefined);

const originalPlatform = process.platform;
const originalPath = process.env.PATH;
const originalTmpdir = process.env.TMPDIR;
const originalUser = process.env.USER;
const macPid = 999_999_998;
const macUser = "focus-test";
const socketDir = join(tempRoot, `nvim.${macUser}`, "session");
const macSocket = join(socketDir, `nvim.${macPid}.0`);
const binDir = join(tempRoot, "bin");
mkdirSync(socketDir, { recursive: true });
mkdirSync(binDir);
writeFileSync(macSocket, "");
writeFileSync(
	join(binDir, "nvim"),
	`#!/bin/sh\n[ "$2" = "${macSocket}" ] && exit 0\nexit 1\n`,
);
chmodSync(join(binDir, "nvim"), 0o755);
try {
	Object.defineProperty(process, "platform", { value: "darwin" });
	process.env.TMPDIR = `${tempRoot}/`;
	process.env.USER = macUser;
	process.env.PATH = binDir;
	assert.equal(editorSocketPath(macPid), macSocket);
} finally {
	Object.defineProperty(process, "platform", { value: originalPlatform });
	if (originalTmpdir === undefined) delete process.env.TMPDIR;
	else process.env.TMPDIR = originalTmpdir;
	if (originalUser === undefined) delete process.env.USER;
	else process.env.USER = originalUser;
	process.env.PATH = originalPath;
}

process.env.PI_DISABLE_FOCUS_BUFFER = "1";
const disabled = showNodeBuffer("session-abc", "Node A", "Node A", "body");
assert.equal(disabled.ok, false);
assert.ok(disabled.message.includes("disabled"));
const disabledFocus = focusNodeBuffer("session-abc", "Node A");
assert.equal(disabledFocus.ok, false);
assert.ok(disabledFocus.message.includes("disabled"));
delete process.env.PI_DISABLE_FOCUS_BUFFER;

process.env.PATH = "/nonexistent";
const noEditor = showNodeBuffer("session-abc", "Node A", "Node A", "body");
assert.equal(noEditor.ok, false);
assert.ok(noEditor.message.length > 0);
const noEditorFocus = focusNodeBuffer("session-abc", "Node A");
assert.equal(noEditorFocus.ok, false);
assert.ok(noEditorFocus.message.length > 0);
process.env.PATH = originalPath;

assert.equal(isEditorMissing("no editor pane found"), true);
assert.equal(isEditorMissing("editor pane is not nvim (no RPC socket)"), true);
assert.equal(isEditorMissing("no live nvim RPC socket for the editor pane"), true);
assert.equal(isEditorMissing("focus buffer disabled (PI_DISABLE_FOCUS_BUFFER=1)"), true);
assert.equal(isEditorMissing('no node "Node A" buffer yet'), false, "a missing buffer is not a missing editor");
assert.equal(isEditorMissing('node "A" buffer update failed: boom'), false, "a failed update is not a missing editor");

const savedDisable = process.env.PI_DISABLE_FOCUS_BUFFER;
try {
	process.env.PI_DISABLE_FOCUS_BUFFER = "1";
	const before = Date.now();
	assert.equal(await ensureEditorReady(300), false);
	assert.ok(Date.now() - before < 2000, "the readiness poll respects its timeout");
} finally {
	if (savedDisable === undefined) delete process.env.PI_DISABLE_FOCUS_BUFFER;
	else process.env.PI_DISABLE_FOCUS_BUFFER = savedDisable;
}

const uid = process.getuid?.();
if (typeof uid === "number" && existsSync(`/run/user/${uid}`)) {
	const fakePid = 987_654_321;
	const fallbackSock = join(`/run/user/${uid}`, `nvim.${fakePid}.0`);
	writeFileSync(fallbackSock, "");
	try {
		assert.equal(
			editorSocketPath(fakePid),
			fallbackSock,
			"the runtime-dir socket is the Linux fallback",
		);
	} finally {
		rmSync(fallbackSock, { force: true });
	}
} else {
	console.log("skip /run/user socket fallback (no runtime dir)");
}
assert.equal(editorSocketPath(987_654_320), undefined, "no socket anywhere means no editor socket");

if (existsSync("/proc")) {
	const binDir = join(tempRoot, "bin");
	const stateDir = join(tempRoot, "state");
	const runDir = join(tempRoot, "run");
	const harnessTmp = join(tempRoot, "hr-tmp");
	mkdirSync(stateDir, { recursive: true });
	mkdirSync(binDir, { recursive: true });
	mkdirSync(runDir, { recursive: true });
	mkdirSync(harnessTmp, { recursive: true });
	writeFileSync(join(binDir, "nvim"), [
		"#!/usr/bin/env node",
		"const fs = require('node:fs');",
		"const args = process.argv.slice(2);",
		"if (args[0] === '--listen') {",
		"	// Listener mode: stay alive so /proc/<pid>/cmdline keeps --listen.",
		"	setInterval(() => {}, 1 << 30);",
		"} else {",
		"	if (args[0] === '--server') {",
		"		const i = args.indexOf('--remote-expr');",
		"		if (i !== -1) {",
		"			if (args[i + 1] === '1') process.exit(0);",
		"			const state = process.env.FAKE_NVIM_STATE;",
		"			if (state && fs.existsSync(state + '/nvim-fail')) process.exit(1);",
		"			const m = args[i + 1].match(/readfile\\(\"([^\"]+)\"\\)/);",
		"			let lua = '';",
		"			try { lua = m ? fs.readFileSync(m[1], 'utf-8') : ''; } catch {}",
		"			console.log(lua.indexOf('return \"missing\"') === -1 ? 'ok' : 'missing');",
		"		}",
		"	}",
		"	process.exit(0);",
		"}",
	].join("\n"), "utf-8");
	chmodSync(join(binDir, "nvim"), 0o755);
	writeFileSync(join(binDir, "rex"), [
		"#!/usr/bin/env node",
		"const args = process.argv.slice(2);",
		"if (args[0] === 'split') { console.log(JSON.stringify({ block_ids: ['block:9'] })); process.exit(0); }",
		"if (args[0] === 'capture') { console.log(''); process.exit(0); }",
		"process.exit(0);",
	].join("\n"), "utf-8");
	chmodSync(join(binDir, "rex"), 0o755);

	const listener = spawn(join(binDir, "nvim"), ["--listen", join(stateDir, "listener.sock")], {
		stdio: "ignore",
	});
	const waitForListen = (pid, budgetMs = 3000) => {
		const deadline = Date.now() + budgetMs;
		for (;;) {
			try {
				if (readFileSync(`/proc/${pid}/cmdline`, "utf-8").includes("--listen")) return true;
			} catch {}
			if (Date.now() >= deadline) return false;
			Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 10);
		}
	};
	const savedHarnessTmpdir = process.env.TMPDIR;
	const savedHarnessXdg = process.env.XDG_RUNTIME_DIR;
	try {
		process.env.PATH = `${binDir}:${originalPath}`;
		process.env.TMPDIR = harnessTmp;
		process.env.XDG_RUNTIME_DIR = runDir;
		process.env.REX_BLOCK = "block:1";
		process.env.REX_SESSION = "session:1";
		process.env.FAKE_NVIM_STATE = stateDir;
		assert.ok(waitForListen(listener.pid), "the fake nvim listener must expose --listen");
		writeFileSync(join(stateDir, "editor-pid"), String(listener.pid));
		process.env.NVIM_LISTEN_ADDRESS = join(stateDir, "listener.sock");

		const shown = showNodeBuffer("session-abc", "Node A", "Node A", "body");
		assert.equal(shown.ok, true, shown.message);
		assert.ok(shown.message.includes('node "Node A" buffer "Node A" updated'), shown.message);

		const overviewShown = showOverviewBuffer("session-abc", "Arc overview", "nodes and verdicts");
		assert.equal(overviewShown.ok, true, overviewShown.message);
		assert.ok(overviewShown.message.includes('overview buffer "Arc overview" updated'), overviewShown.message);

		const missing = focusNodeBuffer("session-abc", "Node A");
		assert.equal(missing.ok, false);
		assert.ok(missing.message.includes('no node "Node A" buffer yet'), missing.message);

		writeFileSync(join(stateDir, "nvim-fail"), "1");
		const rpcFailed = showNodeBuffer("session-abc", "Node B", "Node B", "body");
		assert.equal(rpcFailed.ok, false);
		assert.ok(rpcFailed.message.includes("buffer update failed"), rpcFailed.message);
		rmSync(join(stateDir, "nvim-fail"), { force: true });

		assert.equal(await ensureEditorReady(1000), true);
	} finally {
		listener.kill();
		process.env.PATH = originalPath;
		if (savedHarnessTmpdir === undefined) delete process.env.TMPDIR;
		else process.env.TMPDIR = savedHarnessTmpdir;
		if (savedHarnessXdg === undefined) delete process.env.XDG_RUNTIME_DIR;
		else process.env.XDG_RUNTIME_DIR = savedHarnessXdg;
		delete process.env.REX_BLOCK;
		delete process.env.REX_SESSION;
		delete process.env.NVIM_LISTEN_ADDRESS;
		delete process.env.FAKE_NVIM_STATE;
	}
} else {
	console.log("skip live fake-editor scenarios (no /proc)");
}

rmSync(tempRoot, { recursive: true, force: true });
console.log("focus-buffer tests passed");
