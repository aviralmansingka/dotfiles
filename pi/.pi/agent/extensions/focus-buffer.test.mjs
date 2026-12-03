import assert from "node:assert/strict";
import { chmodSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { HOMEBREW_JITI, NVM_JITI, resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI, NVM_JITI] });
const { createJiti } = require(jitiPath);

// Peer stubs (house pattern). focus-buffer imports nvim-open, which imports
// defineTool and Type — stub those. Editor IO only ever reaches the fake nvim
// on PATH below, never a live editor.
const tempRoot = mkdtempSync(join(tmpdir(), "focus-buffer-test-"));
const stubAgent = join(tempRoot, "pi-coding-agent.cjs");
const stubAi = join(tempRoot, "pi-ai.cjs");
const stubTui = join(tempRoot, "pi-tui.cjs");
writeFileSync(stubTui, "module.exports = {};\n"); // nvim-open rendering is not exercised here.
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
	ensureEditorReady,
	focusNodeBuffer,
	isEditorMissing,
	nodeBufferName,
	nodeSlug,
	overviewBufferName,
	showNodeBuffer,
	showOverviewBuffer,
} = jiti("./focus-buffer.ts");

// ── buffer naming (pure) ─────────────────────────────────────────────

// One stable buffer per node: the slug collapses separators and case, so
// the same node always lands in the same buffer.
assert.equal(nodeSlug("Node E — ROV drop scope"), "node-e-rov-drop-scope");
assert.equal(nodeSlug("Node E — ROV drop  scope!"), "node-e-rov-drop-scope");
assert.equal(nodeSlug("  "), "node");
assert.equal(nodeBufferName("session-abc", "Node E — ROV drop scope"), "pi-focus://session-abc/node-e-rov-drop-scope");
assert.equal(overviewBufferName("session-abc"), "pi-focus://session-abc/overview");
assert.equal(nodeBufferName("a b", "x"), nodeBufferName("a-b", "x"), "session keys sanitize to the same buffer family");
// Slug edges: disallowed runs collapse to single dashes, edges trim, keys
// and slugs cap at 64 chars, non-ASCII falls away, empty never yields "".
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

const originalPath = process.env.PATH;
const originalListen = process.env.NVIM_LISTEN_ADDRESS;

// ── hard off-switch ──────────────────────────────────────────────────────────

// PI_DISABLE_FOCUS_BUFFER=1 must never touch a live editor pane: it returns
// before any nvim call. This is what keeps tests and headless runs safe.
process.env.PI_DISABLE_FOCUS_BUFFER = "1";
const disabled = showNodeBuffer("session-abc", "Node A", "Node A", "body");
assert.equal(disabled.ok, false);
assert.ok(disabled.message.includes("disabled"));
const disabledFocus = focusNodeBuffer("session-abc", "Node A");
assert.equal(disabledFocus.ok, false);
assert.ok(disabledFocus.message.includes("disabled"));
delete process.env.PI_DISABLE_FOCUS_BUFFER;

// Without the guard, the very first step is editor resolution: with no
// NVIM_LISTEN_ADDRESS there is no editor, and the call fails cleanly.
delete process.env.NVIM_LISTEN_ADDRESS;
const noEditor = showNodeBuffer("session-abc", "Node A", "Node A", "body");
assert.equal(noEditor.ok, false);
assert.ok(noEditor.message.includes("no editor pane found"), noEditor.message);
const noEditorFocus = focusNodeBuffer("session-abc", "Node A");
assert.equal(noEditorFocus.ok, false);
assert.ok(isEditorMissing(noEditorFocus.message), noEditorFocus.message);

// A socket that answers no RPC is a missing editor too, not a failed update.
process.env.NVIM_LISTEN_ADDRESS = join(tempRoot, "dead.sock");
process.env.PATH = "/nonexistent";
const deadEditor = showNodeBuffer("session-abc", "Node A", "Node A", "body");
assert.equal(deadEditor.ok, false);
assert.ok(deadEditor.message.includes("no live nvim RPC socket"), deadEditor.message);
process.env.PATH = originalPath;
if (originalListen === undefined) delete process.env.NVIM_LISTEN_ADDRESS;
else process.env.NVIM_LISTEN_ADDRESS = originalListen;

// ── editor-missing classification ──────────────────────────────────
// Only the three no-editor classes count as "launch one": a missing node
// buffer or a failed RPC must NOT trigger an editor launch.
assert.equal(isEditorMissing("no editor pane found"), true);
assert.equal(isEditorMissing("no live nvim RPC socket for the editor pane"), true);
assert.equal(isEditorMissing("focus buffer disabled (PI_DISABLE_FOCUS_BUFFER=1)"), true);
assert.equal(isEditorMissing('no node "Node A" buffer yet'), false, "a missing buffer is not a missing editor");
assert.equal(isEditorMissing('node "A" buffer update failed: boom'), false, "a failed update is not a missing editor");

// ── readiness poll under the off-switch ─────────────────────────────
// With the buffer disabled there is never a usable editor: the poll must
// return false within its own budget, not hang or throw.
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

// ── live fake editor: show/focus round trip ─────────────────────────
// A fake nvim on PATH (house pattern) stands in for the editor whose socket
// NVIM_LISTEN_ADDRESS names. It answers the liveness probe, "missing" for
// pure-focus lua and "ok" otherwise, and a state marker makes it fail to
// cover RPC-failure handling.
{
	const binDir = join(tempRoot, "bin");
	const stateDir = join(tempRoot, "state");
	mkdirSync(stateDir, { recursive: true });
	mkdirSync(binDir, { recursive: true });
	writeFileSync(join(binDir, "nvim"), [
		"#!/usr/bin/env node",
		"const fs = require('node:fs');",
		"const args = process.argv.slice(2);",
		"if (args[0] === '--server') {",
		"	const i = args.indexOf('--remote-expr');",
		"	if (i !== -1) {",
		"		if (args[i + 1] === '1') process.exit(0);",
		"		const state = process.env.FAKE_NVIM_STATE;",
		"		if (state && fs.existsSync(state + '/nvim-fail')) process.exit(1);",
		"		const m = args[i + 1].match(/readfile\\(\"([^\"]+)\"\\)/);",
		"		let lua = '';",
		"		try { lua = m ? fs.readFileSync(m[1], 'utf-8') : ''; } catch {}",
		"		console.log(lua.indexOf('return \"missing\"') === -1 ? 'ok' : 'missing');",
		"	}",
		"}",
		"process.exit(0);",
	].join("\n"), "utf-8");
	chmodSync(join(binDir, "nvim"), 0o755);
	try {
		process.env.PATH = `${binDir}:${originalPath}`;
		process.env.NVIM_LISTEN_ADDRESS = join(stateDir, "editor.sock");
		process.env.FAKE_NVIM_STATE = stateDir;

		const shown = showNodeBuffer("session-abc", "Node A", "Node A", "body");
		assert.equal(shown.ok, true, shown.message);
		assert.ok(shown.message.includes('node "Node A" buffer "Node A" updated'), shown.message);

		const overviewShown = showOverviewBuffer("session-abc", "Arc overview", "nodes and verdicts");
		assert.equal(overviewShown.ok, true, overviewShown.message);
		assert.ok(overviewShown.message.includes('overview buffer "Arc overview" updated'), overviewShown.message);

		// Pure focus on a never-shown buffer reports it missing — the caller
		// falls back to the overview, and an empty buffer is never created.
		const missing = focusNodeBuffer("session-abc", "Node A");
		assert.equal(missing.ok, false);
		assert.ok(missing.message.includes('no node "Node A" buffer yet'), missing.message);

		// An RPC failure (nvim exits nonzero) surfaces as a failed update,
		// never as a throw into the conversation.
		writeFileSync(join(stateDir, "nvim-fail"), "1");
		const rpcFailed = showNodeBuffer("session-abc", "Node B", "Node B", "body");
		assert.equal(rpcFailed.ok, false);
		assert.ok(rpcFailed.message.includes("buffer update failed"), rpcFailed.message);
		rmSync(join(stateDir, "nvim-fail"), { force: true });

		// With a live editor pane the readiness poll succeeds at once.
		assert.equal(await ensureEditorReady(1000), true);
	} finally {
		process.env.PATH = originalPath;
		if (originalListen === undefined) delete process.env.NVIM_LISTEN_ADDRESS;
		else process.env.NVIM_LISTEN_ADDRESS = originalListen;
		delete process.env.FAKE_NVIM_STATE;
	}
}

rmSync(tempRoot, { recursive: true, force: true });
console.log("focus-buffer tests passed");
