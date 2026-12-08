import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const root = mkdtempSync(join(tmpdir(), "call-shape-test-"));
try {
	const agent = join(root, "agent.cjs");
	writeFileSync(agent, "module.exports = {};\n");
	const jiti = createJiti(import.meta.url, { alias: { "@earendil-works/pi-coding-agent": agent } });
	const mod = await jiti.import(new URL("./call-shape.ts", import.meta.url).href);
	const handlers = new Map();
	mod.default({ on: (event, handler) => handlers.set(event, handler) });
	const guard = handlers.get("tool_call");
	assert.ok(guard, "the extension registers a tool_call handler");
	const call = (toolName, input, cwd = "/work/repo") => guard({ toolName, input }, { cwd });

	// Title comment: allowed shapes pass through untouched.
	for (const [toolName, input] of [
		["bash", { command: "# list files changed on this branch against main\ngit diff --name-only main...HEAD" }],
		["bash", { command: "\n# check the tree for stale herdr references\nrg herdr" }],
		["python", { code: "# parse the session log for nested bash calls\nrows = []" }],
		["mcpScript", { code: "// fan out the workspace searches and filter failures\n// @options: x\nawait f()" }],
		["powershell", { command: "Get-ChildItem" }],
		["read", { path: "a.md" }],
	]) {
		assert.equal(call(toolName, input), undefined, `${toolName} ${JSON.stringify(input)} is allowed`);
	}

	// Title comment: every mechanical violation blocks with its reason.
	for (const [label, toolName, input, reason] of [
		["no comment", "bash", { command: "git status" }, /not a `#` comment/],
		["shebang", "bash", { command: "#!/bin/sh\necho hi" }, /not a `#` comment/],
		["comment after code", "python", { code: "x = 1\n# set x" }, /not a `#` comment/],
		["too short", "bash", { command: "# status\ngit status" }, /fewer than 3 words/],
		["period", "bash", { command: "# show the working tree status.\ngit status" }, /ends with a period/],
		["hash in mcpScript", "mcpScript", { code: "# run the searches in parallel\nawait f()" }, /not a `\/\/` comment/],
		["options first", "mcpScript", { code: "// @options: x\n// run the searches in parallel\nawait f()" }, /@options/],
	]) {
		const result = call(toolName, input);
		assert.equal(result?.block, true, `${label} is blocked`);
		assert.match(result.reason, reason, `${label} names its problem`);
		assert.match(result.reason, /Re-send the same call/, `${label} says how to fix it`);
	}

	// Edit paths: absolute inside cwd blocks and names the relative form.
	const inside = call("edit", { path: "/work/repo/src/main.rs" });
	assert.equal(inside?.block, true, "an absolute path inside cwd is blocked");
	assert.match(inside.reason, /path=src\/main\.rs/);
	for (const path of ["src/main.rs", "/etc/hosts", "/work/repo-other/a.rs", "/work/repo"]) {
		assert.equal(call("edit", { path }), undefined, `edit path ${path} is allowed`);
	}

	console.log("call-shape: title and edit-path guards pass");
} finally {
	rmSync(root, { recursive: true, force: true });
}
