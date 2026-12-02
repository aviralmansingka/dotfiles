// worktree tool — create/reuse a linked worktree from main and open it as a
// session (an unfocused pi in the worktree's Rex tab), dispatching the required
// task into that tab's pi and refusing a missing, empty, or whitespace-only
// task before any checkout or tab exists.
//
// Coverage here mirrors the house offline pattern (cleanup.test.mjs fixtures
// + the interactive-subagents fake-mux bins): stubbed pi package imports, a
// PATH-first fake `rex` that records argv and serves canned JSON, real temp Git
// repos for the ownership/decision facts, and a recording
// __pi_interactive_subagents global that must stay untouched. No live Rex, no
// live sessions, no sleeps.

import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);

// #291 class guard: every captured child call pipes stdio so child
// stderr never inherits the TTY (scripts/test-child-stdio.py enforces this).
const gitx = (args, opts = {}) =>
	execFileSync("git", args, { stdio: ["pipe", "pipe", "pipe"], ...opts });

const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);

// macOS realpath-normalized once: git (rev-parse, worktree list) reports
// realpaths (/private/var vs /var), and every argv/path comparison below
// must match what the tool actually saw.
const root = realpathSync(mkdtempSync(join(tmpdir(), "worktree-tool-test-")));
try {
	// typebox stub: mirror required-ness so the suite can assert the schema
	// demands a task. Real validation belongs to pi, not this suite.
	const typebox = join(root, "typebox.cjs");
	writeFileSync(
		typebox,
		`exports.Type = {
	Object: (properties) => ({
		type: "object",
		properties,
		required: Object.keys(properties).filter((key) => properties[key]?.__optional !== true),
	}),
	String: (options = {}) => ({ type: "string", ...options }),
	Optional: (schema) => ({ ...schema, __optional: true }),
	Literal: (value) => ({ const: value }),
	Union: (schemas) => ({ anyOf: schemas }),
};
`,
	);

	const ext = createJiti(import.meta.url, { alias: { typebox } })(
		"./worktree.ts",
	);

	// --- pure helpers -------------------------------------------------------
	assert.equal(ext.labelFor("feat/dark-mode"), "dark-mode");
	assert.equal(ext.labelFor("fix/a-very-long-slug-that-runs-past-the-label-cap-of-32"), "a-very-long-slug-that-runs-past-");
	assert.equal(ext.normalizeBranch("dark-mode"), "feat/dark-mode");
	assert.equal(ext.normalizeBranch("feat/dark-mode"), "feat/dark-mode");
	assert.equal(ext.normalizeBranch("explore/herdr-plannotator"), "explore/herdr-plannotator");
	assert.equal(ext.rexTabLabel("feat/dark-mode"), "π dark-mode");
	for (const bad of ["", "   ", "docs/readme", "feat/a..b", "feat/", "feat/x@y"]) {
		assert.throws(() => ext.normalizeBranch(bad), `refuses ${JSON.stringify(bad)}`);
	}

	// --- modes: context by default, and the prompt each mode hands over ---
	assert.equal(ext.DEFAULT_WORKTREE_MODE, "context", "a fresh tab waits for the human");
	assert.equal(ext.resolveWorktreeMode(undefined), "context", "an omitted mode means context");
	assert.equal(ext.resolveWorktreeMode(""), "context");
	assert.equal(ext.resolveWorktreeMode("nonsense"), "context", "an unknown mode falls back to the safe one");
	assert.equal(ext.resolveWorktreeMode("work"), "work");
	const promptArgs = {
		seed: "add the dark-mode toggle",
		branch: "feat/dark-mode",
		path: "/w/feat-dark-mode",
		tab: "π dark-mode",
	};
	const contextPrompt = ext.buildWorktreePrompt({ ...promptArgs, mode: "context" });
	assert.match(contextPrompt, /Background for branch feat\/dark-mode/);
	assert.match(contextPrompt, /add the dark-mode toggle/, "the seed reaches the tab as background");
	assert.match(contextPrompt, /It is not an instruction/);
	assert.match(
		contextPrompt,
		/Report the branch \(feat\/dark-mode\), the path \(\/w\/feat-dark-mode\), and the tab \(π dark-mode\)/,
		"a context tab reports the branch, path and tab",
	);
	assert.match(contextPrompt, /wait for the human's first instruction/);
	assert.match(contextPrompt, /do not read the codebase/);
	assert.equal(
		ext.buildWorktreePrompt({ ...promptArgs, mode: "work" }),
		"add the dark-mode toggle",
		"work mode hands the seed over as the job, unchanged",
	);
	assert.match(
		ext.buildWorktreePrompt({ ...promptArgs, mode: "context", seed: "line one\nline two" }),
		/\| line one\n\| line two/,
		"a multi-line seed stays delimited as background",
	);

	// Surface detection is Rex-only: a Rex block is REX_SESSION plus REX_BLOCK.
	assert.equal(ext.detectSurface({ REX_SESSION: "s", REX_BLOCK: "b" }), "rex");
	assert.equal(ext.detectSurface({ REX_SESSION: "s" }), null);
	assert.equal(ext.detectSurface({ REX_BLOCK: "b" }), null);
	assert.equal(ext.detectSurface({}), null);

	// worktreeRoot: the neutral Rex bucket for a repo with no legacy checkout
	// root, and the pre-existing legacy bucket when one is already there.
	{
		const savedHome = process.env.HOME;
		const home = realpathSync(mkdtempSync(join(tmpdir(), "worktree-root-")));
		process.env.HOME = home;
		try {
			const repo = join(home, "repo");
			mkdirSync(repo, { recursive: true });
			const expectedNeutral = join(home, ".local", "share", "rex", "worktrees", "repo");
			assert.equal(ext.worktreeRoot(repo), expectedNeutral, "new checkouts use the neutral root");
			assert.equal(
				ext.worktreePathFor(repo, "feat/dark-mode"),
				join(expectedNeutral, "feat-dark-mode"),
				"the branch's slash becomes a dash",
			);

			// A bucket left by the retired layout already holds this repo's
			// checkouts, so it keeps being used and existing worktrees resolve.
			const legacy = join(home, ".herdr", "worktrees", "repo");
			mkdirSync(legacy, { recursive: true });
			assert.equal(ext.worktreeRoot(repo), legacy, "an existing legacy bucket still wins");
		} finally {
			if (savedHome === undefined) delete process.env.HOME;
			else process.env.HOME = savedHome;
			rmSync(home, { recursive: true, force: true });
		}
	}

	// Ownership-marked decision table.
	const entry = (path, branch) => ({ path, branch, head: "abc", bare: false, detached: false });
	const opts = (over) => ({
		branch: "feat/x",
		base: "main",
		worktrees: [],
		branchExists: false,
		owned: false,
		checkoutExists: () => true,
		...over,
	});
	assert.deepEqual(ext.decideWorktreeAction(opts({})), { action: "create-fresh", base: "main" });
	assert.deepEqual(
		ext.decideWorktreeAction(opts({ branchExists: true, owned: true })),
		{ action: "create-branch" },
		"an owned branch without a checkout is checked out again",
	);
	assert.deepEqual(
		ext.decideWorktreeAction(opts({ worktrees: [entry("/w/feat-x", "feat/x")], owned: true })),
		{ action: "open", path: "/w/feat-x" },
	);
	assert.equal(
		ext.decideWorktreeAction(opts({ worktrees: [entry("/w/feat-x", "feat/x")] })).action,
		"refuse",
		"an existing worktree the tool does not own is refused",
	);
	assert.equal(
		ext.decideWorktreeAction(opts({ branchExists: true })).action,
		"refuse",
		"an existing branch the tool did not create is never taken over",
	);
	assert.equal(
		ext.decideWorktreeAction(
			opts({ worktrees: [entry("/w/feat-x", "feat/x")], owned: true, checkoutExists: () => false }),
		).action,
		"refuse",
		"a registered worktree whose directory is gone is refused",
	);

	// --- tool harness: fake rex bin, recording subagent global, git fixtures ---
	const bin = join(root, "bin");
	const rexCapture = join(root, "rex-calls");
	mkdirSync(bin, { recursive: true });
	writeFileSync(
		join(bin, "rex"),
		`#!/bin/sh
# NUL-delimited: a worktree prompt is multi-line, and a newline-delimited
# capture would split one argument into several.
printf '%s\\0' "$@" >> "$WT_REX_CAPTURE"
printf '\\0--call--\\0' >> "$WT_REX_CAPTURE"
case "$1:$2" in
	window:ls)
		printf '%s\\n' "$WT_REX_LIST"
		;;
	window:inspect)
		printf '%s\\n' "$WT_REX_INSPECT"
		;;
	window:new)
		printf '%s\\n' "$WT_REX_NEW"
		;;
	block:inspect)
		printf '%s\\n' "$WT_REX_BLOCK_INSPECT"
		;;
	*) printf '%s\\n' '{}' ;;
esac
`,
		{ mode: 0o755 },
	);
	const rexCalls = () => {
		try {
			return readFileSync(rexCapture, "utf8")
				.split("\0--call--\0")
				.filter(Boolean)
				.map((call) => call.split("\0").filter((arg) => arg !== ""));
		} catch {
			return [];
		}
	};
	const clearRexCalls = () => {
		try { rmSync(rexCapture); } catch {}
	};

	// The tool must never reach for the subagent machinery.
	const spawnCalls = [];
	globalThis.__pi_interactive_subagents = {
		executeSubagent: async (params, ctx) => {
			spawnCalls.push({ params, ctx });
			return {
				content: [{ type: "text", text: "ok" }],
				details: { name: "spawned", sessionFile: "/tmp/wt-spawn.jsonl", status: "started" },
			};
		},
		createWorktreeSession: (label, cwd) => {
			spawnCalls.push({ createWorktreeSession: { label, cwd } });
			return { session: "session:stub", pane: "block:stub" };
		},
	};

	let tool;
	ext.default({ registerTool: (value) => { tool = value; } });
	assert.equal(tool.name, "worktree");
	assert.deepEqual(
		tool.annotations,
		{ readOnlyHint: false, destructiveHint: false, idempotentHint: true },
		"creating a worktree mutates but does not destroy; repeat calls reuse",
	);
	assert.deepEqual(
		Object.keys(tool.parameters.properties).sort(),
		["base", "branch", "mode", "task"],
		"the seed holds the work; mode says whether the tab starts it",
	);
	assert.deepEqual(
		tool.parameters.required.slice().sort(),
		["branch", "task"],
		"a missing task fails schema validation; base and mode stay optional",
	);
	assert.deepEqual(
		tool.parameters.properties.mode.anyOf.map((schema) => schema.const),
		["context", "work"],
		"the two modes are context and work",
	);

	function makeRepo() {
		const dir = mkdtempSync(join(tmpdir(), "worktree-repo-"));
		gitx(["-C", dir, "init", "-q", "-b", "main"]);
		gitx(["-C", dir, "config", "user.email", "t@example.com"]);
		gitx(["-C", dir, "config", "user.name", "t"]);
		gitx(["-C", dir, "commit", "-q", "--allow-empty", "-m", "init"]);
		// git rev-parse --show-toplevel (used by the tool) reports the
		// realpath; normalize the fixture once so every argv comparison matches.
		return gitx(["-C", dir, "rev-parse", "--show-toplevel"], { encoding: "utf8" }).trim();
	}

	const run = (params, cwd) => tool.execute("t", params, undefined, undefined, { cwd });
	const finish = async (promise) => {
		const outcome = await promise;
		return {
			text: outcome.content[0].text,
			isError: outcome.isError === true,
			details: outcome.details ?? {},
		};
	};

	const savedEnv = {
		PATH: process.env.PATH,
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
		REX_SERVER: process.env.REX_SERVER,
		TERM_PROGRAM: process.env.TERM_PROGRAM,
	};
	try {
		process.env.PATH = `${bin}:${savedEnv.PATH}`;
		process.env.REX_SESSION = "session:test";
		process.env.REX_BLOCK = "block:test";
		process.env.WT_REX_CAPTURE = rexCapture;
		process.env.WT_REX_LIST = '{"windows":[]}';
		process.env.WT_REX_NEW =
			'{"window_id":"window:wt","block_ids":["block:wt"]}';
		process.env.WT_REX_BLOCK_INSPECT = '{"session_id":"session:from-block"}';

		// Outside Rex there is no surface to open a tab on: a clear refusal.
		{
			delete process.env.REX_SESSION;
			delete process.env.REX_BLOCK;
			const repo = makeRepo();
			const { isError, text } = await finish(run({ branch: "x", task: "do the work" }, repo));
			assert.equal(isError, true);
			assert.match(text, /requires a session inside Rex/);
			process.env.REX_SESSION = "session:test";
			process.env.REX_BLOCK = "block:test";
		}

		// Outside a git repo: refused before any rex call.
		{
			const empty = mkdtempSync(join(tmpdir(), "worktree-empty-"));
			clearRexCalls();
			const { isError, text } = await finish(run({ branch: "x", task: "do the work" }, empty));
			assert.equal(isError, true);
			assert.match(text, /is not inside a Git repository/);
			assert.equal(rexCalls().length, 0, "no rex call outside a repo");
			rmSync(empty, { recursive: true, force: true });
		}

		// Invalid branch / missing base / base==branch: refused before any rex call.
		for (const [params, pattern] of [
			[{ branch: "docs/readme", task: "write the docs" }, /branch type "docs"/],
			[{ branch: "feat/a..b", task: "do the work" }, /\.\./],
			[
				{ branch: "feat/x", base: "develop", task: "do the work" },
				/base branch "develop" does not exist locally/,
			],
			[
				{ branch: "feat/x", base: "feat/x", task: "do the work" },
				/base and branch are both feat\/x/,
			],
		]) {
			clearRexCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const { isError, text } = await finish(run(params, repo));
			assert.equal(isError, true, JSON.stringify(params));
			assert.match(text, pattern);
			assert.equal(rexCalls().length, 0, "no rex call for a refused request");
			assert.equal(spawnCalls.length, 0, "no spawn for a refused request");
		}

		// Missing, empty, and whitespace-only tasks are refused at the top of
		// execute: before Git runs, so no checkout appears, and before the mux,
		// so no tab opens. Non-string input is treated the same way.
		{
			const repo = makeRepo();
			for (const task of [undefined, "", "   ", "\n\t ", 42]) {
				clearRexCalls();
				const { isError, text } = await finish(run({ branch: "task-guard", task }, repo));
				assert.equal(isError, true, JSON.stringify(task));
				assert.match(text, /needs a non-empty `task`/);
				assert.equal(rexCalls().length, 0, "no rex call for a rejected task");
			}
		}

		// Fresh create: git makes the checkout, the ownership marker is set, and
		// one unfocused tab runs an ordinary pi on the task.
		{
			clearRexCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			process.env.HOME = homeRoot;
			process.env.WT_REX_LIST = '{"windows":[]}';
			try {
				const { isError, text, details } = await finish(
					run({ branch: "dark-mode", task: "build the dark-mode toggle" }, repo),
				);
				assert.equal(isError, false, text);
				const expectedPath = join(
					realpathSync(homeRoot),
					".local",
					"share",
					"rex",
					"worktrees",
					basename(repo),
					"feat-dark-mode",
				);
				assert.equal(details.surface, "rex");
				assert.equal(details.path, expectedPath, "the neutral worktree root and <type>-<slug> naming");
				assert.equal(existsSync(join(expectedPath, ".git")), true, "the checkout exists on disk");
				assert.deepEqual(
					rexCalls()[0],
					["window", "ls", "-s", "session:test", "--json"],
					"the tool looks for the worktree's tab in this repository's session first",
				);
				// The tab runs `pi <prompt>`; in the default context mode the prompt is
				// the background seed, not the bare task.
				assert.deepEqual(
					rexCalls()[1].slice(0, 11),
					[
						"window", "new", "-s", "session:test", "π dark-mode",
						"--focus=false", "-c", expectedPath, "--json", "--", "pi",
					],
					"one tab per worktree, in the caller's session, unfocused, running an ordinary pi",
				);
				assert.match(rexCalls()[1][11], /^Background for branch feat\/dark-mode/);
				assert.match(rexCalls()[1][11], /build the dark-mode toggle/);
				assert.match(rexCalls()[1][11], /It is not an instruction/);
				assert.equal(details.session, "session:test", "the tab joins the repository's session");
				assert.equal(details.tab, "π dark-mode");
				assert.equal(details.pane, "block:wt");
				assert.equal(details.label, "dark-mode");
				assert.equal(details.startedPi, true);
				assert.equal(details.dispatched, true);
				assert.equal(details.promptMode, "context", "the default mode is context");
				assert.match(text, /- mode: context \(background seed only/, "context is the default mode");
				assert.match(text, /- context: dispatched to that tab's pi as background/);
				assert.match(
					text,
					/rex send -b block:wt '<text>' && rex send-key -b block:wt enter/,
					"the parent steers the other agent over rex send",
				);
				assert.equal(
					gitx(["-C", repo, "config", "--local", "--get", "branch.feat/dark-mode.piWorktree"], { encoding: "utf8" }).trim(),
					"pi-worktree",
					"a fresh branch is ownership-marked",
				);

				// A task rides in as pi's positional prompt, trimmed.
				process.env.WT_REX_LIST = '{"windows":[]}';
				clearRexCalls();
				const dispatched = await finish(
					run({ branch: "rex-task", task: "  fix the failing suite  ", mode: "work" }, repo),
				);
				assert.equal(dispatched.isError, false, dispatched.text);
				// Work mode dispatches the seed as the job, unchanged.
				assert.deepEqual(rexCalls()[1].slice(0, 11), [
					"window", "new", "-s", "session:test", "π rex-task",
					"--focus=false", "-c", dispatched.details.path, "--json", "--", "pi",
				], "the tab starts as `pi <prompt>`, so no send can race the shell");
				assert.equal(rexCalls()[1][11], "fix the failing suite");
				assert.equal(dispatched.details.promptMode, "work");
				assert.equal(dispatched.details.task, "fix the failing suite");
				assert.equal(dispatched.details.cwd, dispatched.details.path);
				assert.match(dispatched.text, /Do not edit the parent checkout/);

				// Idempotent reuse: the second call finds the worktree's tab by label,
				// opens the same checkout, and starts no second pi.
				process.env.WT_REX_LIST =
					'{"windows":[{"label":"π dark-mode","window_id":"window:wt"}]}';
				process.env.WT_REX_INSPECT = '{"focused_block_id":"block:wt"}';
				clearRexCalls();
				const again = await finish(run({ branch: "dark-mode", task: "keep going" }, repo));
				assert.equal(again.isError, false, again.text);
				assert.equal(again.details.mode, "reused");
				assert.equal(again.details.path, expectedPath);
				assert.equal(again.details.session, "session:test");
				assert.equal(again.details.pane, "block:wt");
				assert.equal(again.details.startedPi, false, "a reused tab is never relaunched");
				assert.equal(again.details.dispatched, false);
				assert.match(
					again.text,
					/- context: not sent \(the tab already existed\)/,
					"a reused tab in context mode says the context was not sent",
				);
				assert.equal(
					rexCalls().some((call) => call[0] === "window" && call[1] === "new"),
					false,
					"reuse never creates a second tab",
				);
				process.env.WT_REX_LIST = '{"windows":[]}';
			} finally {
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// A pane that lost REX_SESSION is still a Rex pane: the app re-attached it
		// after a restart, or a wrapper launched it, leaving REX_BLOCK and
		// TERM_PROGRAM=rex. The tool must create the checkout and resolve the owning
		// session from the block instead of refusing the call.
		{
			clearRexCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.REX_SESSION;
			delete process.env.REX_SERVER;
			process.env.REX_BLOCK = "block:nosession";
			process.env.TERM_PROGRAM = "rex";
			process.env.HOME = homeRoot;
			process.env.WT_REX_LIST = '{"windows":[]}';
			process.env.WT_REX_BLOCK_INSPECT = '{"session_id":"session:from-block"}';
			try {
				const { isError, text, details } = await finish(
					run({ branch: "no-session", task: "open the tab anyway" }, repo),
				);
				assert.equal(isError, false, text);
				assert.equal(details.surface, "rex", "REX_BLOCK beside a Rex marker is a Rex pane");
				assert.equal(existsSync(join(details.path, ".git")), true, "the checkout still exists");
				assert.deepEqual(
					rexCalls()[0],
					["block", "inspect", "block:nosession", "--json"],
					"the session is resolved from the block when REX_SESSION is missing",
				);
				assert.deepEqual(
					rexCalls()[1],
					["window", "ls", "-s", "session:from-block", "--json"],
					"the tab is looked up in the resolved session",
				);
				assert.equal(details.session, "session:from-block");
				assert.equal(details.startedPi, true);
				assert.equal(spawnCalls.length, 0, "no subagent for a worktree tab");
			} finally {
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.TERM_PROGRAM;
				process.env.REX_BLOCK = "block:test";
				process.env.REX_SESSION = "session:test";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// Rex session failure: the worktree stays and the error names the way out.
		{
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			process.env.HOME = homeRoot;
			const savedNew = process.env.WT_REX_NEW;
			process.env.WT_REX_NEW = "not json";
			try {
				const { isError, text, details } = await finish(
					run({ branch: "rex-fail", task: "fail to open a tab" }, repo),
				);
				assert.equal(isError, true);
				assert.match(text, /its tab could not be opened/);
				assert.match(text, /rex window new π rex-fail -c /);
				assert.equal(existsSync(details.path), true, "the checkout survives a failed tab");
			} finally {
				process.env.WT_REX_NEW = savedNew;
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// Refusals: unowned worktree, unowned branch, gone directory.
		{
			const repo = makeRepo();
			gitx(["-C", repo, "worktree", "add", "-q", "-b", "feat/foreign", join(root, "foreign-checkout")]);
			clearRexCalls();
			const { isError, text } = await finish(run({ branch: "foreign", task: "x" }, repo));
			assert.equal(isError, true);
			assert.match(text, /was not created by the worktree tool/);
			assert.equal(rexCalls().length, 0);
		}
		{
			const repo = makeRepo();
			gitx(["-C", repo, "branch", "feat/loose"]);
			const { isError, text } = await finish(run({ branch: "loose", task: "x" }, repo));
			assert.equal(isError, true);
			assert.match(text, /was not created by the worktree tool/);
		}
		{
			const repo = makeRepo();
			const gonePath = join(root, "gone-checkout");
			gitx(["-C", repo, "worktree", "add", "-q", "-b", "feat/gone", gonePath]);
			gitx(["-C", repo, "config", "--local", "branch.feat/gone.piWorktree", "pi-worktree"]);
			rmSync(gonePath, { recursive: true, force: true });
			const { isError, text } = await finish(run({ branch: "gone", task: "x" }, repo));
			assert.equal(isError, true);
			assert.match(text, /git worktree prune/);
		}

		// Owned branch without a worktree: created again, checked out, no --base.
		{
			clearRexCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			gitx(["-C", repo, "branch", "feat/owned"]);
			gitx(["-C", repo, "config", "--local", "branch.feat/owned.piWorktree", "pi-worktree"]);
			const { isError, details } = await finish(
				run({ branch: "owned", task: "check out the owned branch" }, repo),
			);
			assert.equal(isError, false);
			assert.equal(details.mode, "created-existing");
			assert.equal(details.startedPi, true);
			assert.equal(
				rexCalls()[1].includes("--base"),
				false,
				"an existing branch is checked out, not rebased onto base",
			);
			assert.equal(spawnCalls.length, 0);
		}
	} finally {
		for (const [key, value] of Object.entries(savedEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		for (const key of [
			"WT_REX_CAPTURE", "WT_REX_LIST", "WT_REX_INSPECT", "WT_REX_NEW",
			"WT_REX_BLOCK_INSPECT",
		]) {
			delete process.env[key];
		}
		delete globalThis.__pi_interactive_subagents;
	}
} finally {
	rmSync(root, { recursive: true, force: true });
}

console.log("worktree.test.mjs: all assertions passed");
