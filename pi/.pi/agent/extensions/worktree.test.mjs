// worktree tool — create/reuse a linked worktree from main and open it as a
// session (an unfocused pi in the worktree pane or Rex tab), dispatching the
// required task into a Rex tab's pi and refusing a missing, empty, or
// whitespace-only task before any checkout or tab exists.
//
// Coverage here mirrors the house offline pattern (cleanup.test.mjs fixtures
// + the interactive-subagents fake-mux bins): stubbed pi package imports, a
// PATH-first fake `herdr` and `rex` that record argv and serve canned JSON,
// real temp Git repos for the ownership/decision facts, and a recording
// __pi_interactive_subagents global that must stay untouched. No live Herdr,
// no live Rex, no live sessions, no sleeps.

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
};
`,
	);
	// pi-coding-agent stub: worktree.ts/cleanup.ts import only types from it.
	const agentStub = join(root, "agent.cjs");
	writeFileSync(agentStub, "exports.registerCommand = () => {};\n");
	const jiti = createJiti(import.meta.url, {
		alias: { typebox, "@earendil-works/pi-coding-agent": agentStub },
	});
	const ext = jiti("./worktree.ts");

	// --- pure helpers: branch normalization and session labels ---
	assert.equal(ext.normalizeBranch("dark-mode"), "feat/dark-mode");
	assert.equal(ext.normalizeBranch("Dark Mode"), "feat/dark-mode");
	assert.equal(ext.normalizeBranch("fix/Pane Size"), "fix/pane-size");
	assert.equal(ext.normalizeBranch("explore/herdr-plannotator"), "explore/herdr-plannotator");
	assert.equal(ext.normalizeBranch("task/23-build-links"), "task/23-build-links");
	assert.throws(() => ext.normalizeBranch("docs/readme"), /branch type "docs" is not one of/);
	assert.throws(() => ext.normalizeBranch(""), /branch must not be empty/);
	assert.throws(() => ext.normalizeBranch("feat/"), /slug "" is invalid/);
	assert.throws(() => ext.normalizeBranch("feat/UPPER!"), /slug "upper!" is invalid/);
	assert.throws(() => ext.normalizeBranch("feat/a..b"), /\.\./);
	assert.throws(() => ext.normalizeBranch("feat/x.lock"), /\.lock/);
	assert.equal(ext.labelFor("feat/dark-mode"), "dark-mode");
	assert.equal(
		ext.labelFor(`feat/${"a".repeat(40)}`).length,
		32,
		"long slugs truncate to a session-safe label",
	);
	assert.equal(ext.ownershipKey("feat/x"), "branch.feat/x.piWorktree");

	// --- surface detection: REX_BLOCK alone is enough, Herdr is unchanged ---
	assert.equal(ext.detectSurface({ REX_BLOCK: "block:1" }), "rex", "REX_BLOCK alone is a Rex surface");
	assert.equal(
		ext.detectSurface({ REX_SESSION: "session:1", REX_BLOCK: "block:1" }),
		"rex",
		"REX_SESSION plus REX_BLOCK is the same surface",
	);
	assert.equal(
		ext.detectSurface({ REX_SESSION: "session:1" }),
		null,
		"REX_SESSION alone names no block, so it is not a Rex surface",
	);
	assert.equal(ext.detectSurface({}), null);
	assert.equal(
		ext.detectSurface({ REX_BLOCK: "block:1", HERDR_ENV: "1", HERDR_PANE_ID: "wT:p0" }),
		"rex",
		"an inner Rex block wins over Herdr env inherited from an outer pane",
	);
	assert.equal(
		ext.detectSurface({ HERDR_ENV: "1", HERDR_PANE_ID: "wT:p0" }),
		"herdr",
		"the Herdr path is unchanged",
	);

	// --- pure decision table ---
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
		"an existing branch the tool does not own is refused",
	);
	assert.equal(
		ext.decideWorktreeAction(
			opts({ worktrees: [entry("/w/gone", "feat/x")], owned: true, checkoutExists: () => false }),
		).action,
		"refuse",
		"a registered worktree whose directory is gone is refused",
	);
	assert.match(
		ext.decideWorktreeAction(
			opts({ worktrees: [entry("/w/gone", "feat/x")], owned: true, checkoutExists: () => false }),
		).reason,
		/git worktree prune/,
	);

	// --- tool harness: fake mux bins, recording subagent global, git fixtures ---
	const bin = join(root, "bin");
	const capture = join(root, "herdr-calls");
	const fakePath = join(root, "fake-worktree");
	mkdirSync(bin, { recursive: true });
	writeFileSync(
		join(bin, "herdr"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$WT_TEST_CAPTURE"
printf '%s\\n' --call-- >> "$WT_TEST_CAPTURE"
case "$1:$2" in
	pane:run)
		if [ "$WT_TEST_FAIL_PANE" = 1 ]; then
			echo 'boom pane' >&2
			exit 1
		fi
		true
		;;
	worktree:create)
		if [ "$WT_TEST_FAIL_CREATE" = 1 ]; then
			printf '%s\\n' '{"error":{"message":"boom create"}}' >&2
			exit 1
		fi
		printf '{"result":{"root_pane":{"pane_id":"%s"},"workspace":{"workspace_id":"wT"},"worktree":{"path":"%s","branch":"%s"}}}\\n' "$WT_TEST_PANE" "$WT_TEST_PATH" "$WT_TEST_BRANCH"
		;;
	worktree:open)
		printf '{"result":{"type":"worktree_opened","root_pane":{"pane_id":"%s"},"workspace":{"workspace_id":"wT2"},"worktree":{"path":"%s"}}}\\n' "$WT_TEST_OPEN_PANE" "$WT_TEST_OPEN_PATH"
		;;
	*) printf '%s\\n' '{"result":{}}' ;;
esac
`,
		{ mode: 0o755 },
	);
	mkdirSync(fakePath, { recursive: true });

	// Fake rex: records argv and serves the answers the Rex worktree path
	// needs (`block inspect` for the owning session, `ls` for label reuse,
	// `window inspect` for the block, `new` for a fresh tab). WT_REX_BLOCK_FAIL
	// stands in for a block Rex cannot read.
	const rexCapture = join(root, "rex-calls");
	writeFileSync(
		join(bin, "rex"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$WT_REX_CAPTURE"
printf '%s\\n' --call-- >> "$WT_REX_CAPTURE"
case "$1:$2" in
	block:inspect)
		if [ "$WT_REX_BLOCK_FAIL" = 1 ]; then
			echo 'block not found' >&2
			exit 1
		fi
		printf '%s\\n' "$WT_REX_BLOCK_INFO"
		;;
	window:ls)
		printf '%s\\n' "$WT_REX_LIST"
		;;
	window:inspect)
		printf '%s\\n' "$WT_REX_INSPECT"
		;;
	window:new)
		printf '%s\\n' "$WT_REX_NEW"
		;;
	*) printf '%s\\n' '{}' ;;
esac
`,
		{ mode: 0o755 },
	);
	const rexCalls = () => {
		try {
			return readFileSync(rexCapture, "utf8")
				.split("--call--\n")
				.filter(Boolean)
				.map((call) => call.trim().split("\n"));
		} catch {
			return [];
		}
	};
	const clearRexCalls = () => {
		try { rmSync(rexCapture); } catch {}
	};

	// The tool must never reach for the subagent machinery again.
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
		["base", "branch", "task"],
		"a task holds the work; there is no other dispatch input",
	);
	assert.deepEqual(
		tool.parameters.required.slice().sort(),
		["branch", "task"],
		"a missing task fails schema validation; only base stays optional",
	);

	const calls = () => {
		try {
			return readFileSync(capture, "utf8")
				.split("--call--\n")
				.filter(Boolean)
				.map((call) => call.trim().split("\n"));
		} catch {
			return []; // no capture file yet — no herdr call was made
		}
	};
	const clearCalls = () => {
		try { rmSync(capture); } catch {}
	};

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
		HERDR_ENV: process.env.HERDR_ENV,
		HERDR_PANE_ID: process.env.HERDR_PANE_ID,
		REX_SESSION: process.env.REX_SESSION,
		REX_BLOCK: process.env.REX_BLOCK,
	};
	try {
		process.env.PATH = `${bin}:${savedEnv.PATH}`;
		// A real Rex shell that launches this suite exports REX_SESSION/REX_BLOCK,
		// and ./worktree.ts prefers rex over herdr (innermost mux). Clear them so
		// every simulated Herdr case below starts from a Herdr-only session.
		delete process.env.REX_SESSION;
		delete process.env.REX_BLOCK;
		process.env.HERDR_ENV = "1";
		process.env.HERDR_PANE_ID = "wT:p0";
		process.env.WT_TEST_CAPTURE = capture;
		process.env.WT_TEST_PANE = "wT:p1";
		process.env.WT_TEST_PATH = fakePath;
		process.env.WT_TEST_OPEN_PANE = "wT:p2";
		process.env.WT_TEST_OPEN_PATH = join(root, "open-worktree");
		process.env.WT_REX_CAPTURE = rexCapture;
		process.env.WT_REX_LIST = '{"windows":[]}';
		process.env.WT_REX_BLOCK_INFO = '{"session_id":"session:test"}';
		process.env.WT_REX_NEW =
			'{"window_id":"window:wt","block_ids":["block:wt"]}';

		// Fresh create: exact herdr argv, ownership marker, pi started in the
		// pane, and nothing spawned.
		{
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			process.env.WT_TEST_BRANCH = "feat/dark-mode";
			const { text, isError, details } = await finish(
				run({ branch: "dark-mode", task: "add the dark-mode toggle" }, repo),
			);
			assert.equal(isError, false, text);
			assert.match(text, /session in the worktree pane/);
			assert.match(text, /No task was sent and no subagent runs there/);
			assert.ok(
				text.includes(`cd ${fakePath} &&`),
				"the ack names the path to work at",
			);
			assert.match(text, /`subagent` and `cwd: /, "the ack names the dispatch route");
			assert.deepEqual(calls()[0], [
				"worktree", "create", "--cwd", repo,
				"--branch", "feat/dark-mode", "--base", "main", "--no-focus",
			], "create is unfocused and based on local main");
			assert.deepEqual(
				calls()[1],
				["pane", "run", "wT:p1", "pi"],
				"an ordinary pi is started in the worktree pane",
			);
			assert.equal(
				gitx(["-C", repo, "config", "--local", "--get", "branch.feat/dark-mode.piWorktree"], { encoding: "utf8" }).trim(),
				"pi-worktree",
				"the fresh branch is ownership-marked like gh-dash marks PR branches",
			);
			assert.equal(spawnCalls.length, 0, "no subagent is spawned");
			assert.equal(details.branch, "feat/dark-mode");
			assert.equal(details.base, "main");
			assert.equal(details.path, fakePath);
			assert.equal(details.pane, "wT:p1");
			assert.equal(details.label, "dark-mode");
			assert.equal(details.mode, "created");
			assert.equal(details.startedPi, true);
			assert.match(
				String(details.warning),
				/only Rex tabs take one/,
				"a Herdr pane never receives the task, and the ack says so",
			);
			assert.equal(details.cwd, fakePath, "the ack carries the path as cwd for subagent");
			assert.equal(details.block, "wT:p1");
			assert.equal(details.task, "add the dark-mode toggle");
			assert.equal(details.dispatched, false, "Herdr tabs park: no task is dispatched there");
		}

		// Herdr never dispatches a task: it parks pi, says so, and names the two
		// routes that do work (work at the path, or subagent with cwd).
		{
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			process.env.WT_TEST_BRANCH = "feat/with-task";
			const { text, isError, details } = await finish(
				run({ branch: "with-task", task: "make the tests pass" }, repo),
			);
			assert.equal(isError, false, text);
			assert.equal(details.dispatched, false);
			assert.equal(details.task, "make the tests pass");
			assert.match(String(details.warning), /only Rex tabs take one/);
			assert.deepEqual(
				calls()[1],
				["pane", "run", "wT:p1", "pi"],
				"the task is never typed into a Herdr pane",
			);
		}

		// A session inside a linked worktree still addresses herdr through the
		// repo's PRIMARY checkout (herdr: "New and open worktree actions start
		// from the repo parent workspace") — never its own toplevel.
		{
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const linkedPath = join(root, "linked-checkout");
			gitx(["-C", repo, "worktree", "add", "-q", "-b", "feat/other", linkedPath]);
			process.env.WT_TEST_BRANCH = "feat/from-linked";
			const { isError } = await finish(
				run({ branch: "from-linked", task: "check the linked checkout" }, linkedPath),
			);
			assert.equal(isError, false);
			const createCall = calls()[0];
			assert.equal(createCall[1], "create");
			assert.equal(
				createCall[3], repo,
				"--cwd names the primary checkout, not the linked worktree the session sits in",
			);
			assert.equal(createCall.includes(linkedPath), false);
			assert.equal(spawnCalls.length, 0);
		}

		// A full <type>/<slug> branch is respected verbatim after normalization.
		{
			clearCalls();
			const repo = makeRepo();
			process.env.WT_TEST_BRANCH = "fix/pane-size";
			const { isError, details } = await finish(
				run({ branch: "fix/pane-size", task: "fix the pane size" }, repo),
			);
			assert.equal(isError, false);
			assert.equal(details.branch, "fix/pane-size");
			assert.equal(details.label, "pane-size");
		}

		// Invalid branch / missing base / base==branch: refused before any herdr call.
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
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const { isError, text } = await finish(run(params, repo));
			assert.equal(isError, true, JSON.stringify(params));
			assert.match(text, pattern);
			assert.equal(calls().length, 0, "no herdr call for a refused request");
			assert.equal(spawnCalls.length, 0, "no spawn for a refused request");
		}

		// Missing, empty, and whitespace-only tasks are refused at the top of
		// execute: before Git runs, so no checkout appears, and before the mux, so
		// no tab opens. Non-string input is treated the same way.
		{
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			process.env.REX_SESSION = "session:test";
			process.env.REX_BLOCK = "block:test";
			process.env.HOME = homeRoot;
			try {
				const wtRoot = join(realpathSync(homeRoot), ".herdr", "worktrees", basename(repo));
				for (const params of [
					{ branch: "no-task" },
					{ branch: "empty-task", task: "" },
					{ branch: "blank-task", task: " \n\t " },
					{ branch: "wrong-type-task", task: 42 },
				]) {
					clearCalls();
					clearRexCalls();
					spawnCalls.length = 0;
					const { isError, text } = await finish(run(params, repo));
					assert.equal(isError, true, JSON.stringify(params));
					assert.match(text, /needs a non-empty `task`/);
					assert.deepEqual(calls(), [], "no Herdr call for a rejected task");
					assert.deepEqual(rexCalls(), [], "no tab for a rejected task");
					assert.equal(existsSync(wtRoot), false, "no checkout for a rejected task");
					assert.equal(
						gitx(["-C", repo, "branch", "--list", "feat/*"], { encoding: "utf8" }).trim(),
						"",
						"no branch was created",
					);
					assert.equal(
						gitx(["-C", repo, "worktree", "list", "--porcelain"], { encoding: "utf8" })
							.trim()
							.split("\n\n").length,
						1,
						"no checkout was added",
					);
					assert.equal(spawnCalls.length, 0, "no subagent for a rejected task");
				}
			} finally {
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.REX_SESSION;
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// Reuse: an owned, checked-out worktree is opened (never recreated), and
		// no second pi is started in a pane that may already host one.
		{
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const reusePath = join(root, "reuse-checkout");
			gitx(["-C", repo, "worktree", "add", "-q", "-b", "feat/reuse", reusePath]);
			gitx(["-C", repo, "config", "--local", "branch.feat/reuse.piWorktree", "pi-worktree"]);
			const { text, isError, details } = await finish(
				run({ branch: "reuse", task: "keep working the reuse case" }, repo),
			);
			assert.equal(isError, false, text);
			assert.match(text, /Worktree reused/);
			assert.deepEqual(calls()[0], [
				"worktree", "open", "--cwd", repo, "--branch", "feat/reuse", "--no-focus",
			], "reuse opens the existing worktree without focus");
			assert.equal(calls().filter((c) => c[1] === "create").length, 0);
			assert.equal(calls().filter((c) => c[0] === "pane").length, 0, "a reuse starts no pi");
			assert.equal(details.path, reusePath);
			assert.equal(details.mode, "reused");
			assert.equal(details.base, null, "no base applies to a reuse");
			assert.equal(details.startedPi, false);
			assert.match(text, /pi: not started/);
		}

		// Refusals: unowned worktree, unowned branch, gone directory.
		{
			const repo = makeRepo();
			gitx(["-C", repo, "worktree", "add", "-q", "-b", "feat/foreign", join(root, "foreign-checkout")]);
			clearCalls();
			const { isError, text } = await finish(run({ branch: "foreign", task: "x" }, repo));
			assert.equal(isError, true);
			assert.match(text, /was not created by the worktree tool/);
			assert.equal(calls().length, 0);
		}
		{
			const repo = makeRepo();
			gitx(["-C", repo, "branch", "feat/loose"]);
			clearCalls();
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
			clearCalls();
			const { isError, text } = await finish(run({ branch: "gone", task: "x" }, repo));
			assert.equal(isError, true);
			assert.match(text, /git worktree prune/);
		}

		// Owned branch without a worktree: created again, checked out, no --base.
		{
			clearCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			gitx(["-C", repo, "branch", "feat/owned"]);
			gitx(["-C", repo, "config", "--local", "branch.feat/owned.piWorktree", "pi-worktree"]);
			process.env.WT_TEST_BRANCH = "feat/owned";
			const { isError, details } = await finish(
				run({ branch: "owned", task: "check out the owned branch" }, repo),
			);
			assert.equal(isError, false);
			const createCall = calls()[0];
			assert.equal(createCall[1], "create");
			assert.equal(createCall.includes("--base"), false, "an existing branch is checked out, not rebased onto base");
			assert.equal(details.mode, "created-existing");
			assert.equal(details.startedPi, true);
			assert.equal(spawnCalls.length, 0);
		}

		// A failed pi launch keeps the worktree and reports the warning instead
		// of failing the whole call: the checkout is still usable.
		{
			const repo = makeRepo();
			process.env.WT_TEST_FAIL_PANE = "1";
			const { isError, text, details } = await finish(
				run({ branch: "pi-fail", task: "survive the failed launch" }, repo),
			);
			assert.equal(isError, false, text);
			assert.equal(details.startedPi, false);
			assert.match(String(details.warning), /pi did not start/);
			assert.match(String(details.warning), /boom pane/);
			assert.match(text, /warning:/);
			delete process.env.WT_TEST_FAIL_PANE;
		}

		// herdr create failing surfaces the CLI error context.
		{
			const repo = makeRepo();
			process.env.WT_TEST_FAIL_CREATE = "1";
			const { isError, text } = await finish(
				run({ branch: "herdrfail", task: "surface the create failure" }, repo),
			);
			assert.equal(isError, true);
			assert.match(text, /herdr worktree create .* failed/);
			assert.match(text, /boom create/);
			delete process.env.WT_TEST_FAIL_CREATE;
		}

		// Rex: no worktree CLI, so the tool runs git itself and opens one durable
		// tab per worktree in the repository's own session — no subagent and no
		// adoption. REX_BLOCK alone identifies the surface; the owning session is
		// read from that block, never from REX_SESSION.
		{
			clearCalls();
			clearRexCalls();
			spawnCalls.length = 0;
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			// A captain pane: Rex sets REX_BLOCK and no REX_SESSION.
			delete process.env.REX_SESSION;
			process.env.REX_BLOCK = "block:test";
			process.env.HOME = homeRoot;
			process.env.WT_REX_LIST = '{"windows":[]}';
			process.env.WT_REX_BLOCK_INFO = '{"session_id":"session:resolved"}';
			try {
				assert.equal(process.env.REX_SESSION, undefined, "the case runs with REX_BLOCK only");
				const { isError, text, details } = await finish(
					run({ branch: "dark-mode", task: "build the dark-mode toggle" }, repo),
				);
				assert.equal(isError, false, text);
				const expectedPath = join(
					realpathSync(homeRoot),
					".herdr",
					"worktrees",
					basename(repo),
					"feat-dark-mode",
				);
				assert.equal(details.surface, "rex");
				assert.equal(details.path, expectedPath, "the shared worktree root and <type>-<slug> naming");
				assert.equal(existsSync(join(expectedPath, ".git")), true, "the checkout exists on disk");
				assert.deepEqual(
					rexCalls()[0],
					["block", "inspect", "block:test", "--json"],
					"the owning session is read from REX_BLOCK, not from an env var",
				);
				assert.deepEqual(
					rexCalls()[1],
					["window", "ls", "-s", "session:resolved", "--json"],
					"the tool looks for the worktree's tab in the block's own session first",
				);
				assert.deepEqual(
					rexCalls()[2],
					[
						"window", "new", "-s", "session:resolved", "π dark-mode",
						"--focus=false", "-c", expectedPath, "--json", "--",
						"env", "REX_SESSION=session:resolved", "pi",
						"build the dark-mode toggle",
					],
					"one tab in the resolved session, unfocused, with REX_SESSION set inside the child for nested calls",
				);
				assert.equal(details.session, "session:resolved", "the tab joins the block's session");
				assert.equal(details.tab, "π dark-mode");
				assert.equal(details.pane, "block:wt");
				assert.equal(details.label, "dark-mode");
				assert.equal(details.startedPi, true);
				assert.equal(details.dispatched, true, "a Rex tab takes the task at startup");
				assert.equal(spawnCalls.length, 0, "no subagent and no worktree-session adoption");
				assert.equal(calls().length, 0, "Rex is created with git and rex, never through Herdr");

				// A task rides in as pi's positional prompt, and the ack hands back the
				// rex send line that steers that tab afterwards.
				process.env.WT_REX_LIST = '{"windows":[]}';
				clearRexCalls();
				const dispatched = await finish(
					run({ branch: "rex-task", task: "  fix the failing suite  " }, repo),
				);
				assert.equal(dispatched.isError, false, dispatched.text);
				assert.deepEqual(
					rexCalls()[2],
					[
						"window", "new", "-s", "session:resolved", "π rex-task",
						"--focus=false", "-c", dispatched.details.path, "--json", "--",
						"env", "REX_SESSION=session:resolved", "pi",
						"fix the failing suite",
					],
					"the tab starts as `pi <task>`, so no send can race the shell",
				);
				assert.equal(dispatched.details.dispatched, true);
				assert.equal(dispatched.details.task, "fix the failing suite");
				assert.equal(dispatched.details.cwd, dispatched.details.path);
				assert.match(dispatched.text, /task: dispatched to that tab's pi at startup/);
				assert.match(
					dispatched.text,
					/rex send -b block:wt '<text>' && rex send-key -b block:wt enter/,
					"the parent steers the other agent over rex send",
				);
				assert.match(dispatched.text, /Do not edit the parent checkout/);
				assert.equal(
					gitx(["-C", repo, "config", "--local", "--get", "branch.feat/dark-mode.piWorktree"], { encoding: "utf8" }).trim(),
					"pi-worktree",
					"the Rex path keeps the same ownership marker",
				);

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
				assert.equal(again.details.session, "session:resolved");
				assert.equal(again.details.pane, "block:wt");
				assert.equal(again.details.startedPi, false, "a reused tab is never relaunched");
				assert.match(again.text, /task: not sent \(the tab already existed\)/);
				assert.equal(
					rexCalls().some((call) => call[0] === "window" && call[1] === "new"),
					false,
					"reuse never creates a second tab",
				);
				process.env.WT_REX_LIST = '{"windows":[]}';
			} finally {
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.REX_SESSION;
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// REX_SESSION plus REX_BLOCK: the block still decides, so a stale or
		// borrowed REX_SESSION cannot redirect the tab to another session.
		{
			clearCalls();
			clearRexCalls();
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			process.env.REX_SESSION = "session:from-env";
			process.env.REX_BLOCK = "block:both";
			process.env.HOME = homeRoot;
			process.env.WT_REX_LIST = '{"windows":[]}';
			process.env.WT_REX_BLOCK_INFO = '{"session_id":"session:owner"}';
			try {
				const { isError, text, details } = await finish(
					run({ branch: "both-env", task: "check the block wins" }, repo),
				);
				assert.equal(isError, false, text);
				assert.deepEqual(rexCalls()[0], ["block", "inspect", "block:both", "--json"]);
				assert.equal(details.session, "session:owner", "the block owns the session, not REX_SESSION");
				assert.equal(
					rexCalls()[2].includes("REX_SESSION=session:owner"),
					true,
					"the resolved id is what the new tab receives",
				);				assert.equal(rexCalls()[2].includes("session:from-env"), false);
			} finally {
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.REX_SESSION;
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// Neither REX_BLOCK nor a Herdr pane: refused before any checkout, and the
		// message names both inputs.
		{
			const repo = makeRepo();
			delete process.env.REX_BLOCK;
			delete process.env.REX_SESSION;
			delete process.env.HERDR_ENV;
			clearRexCalls();
			try {
				const { isError, text } = await finish(run({ branch: "no-mux", task: "do the work" }, repo));
				assert.equal(isError, true);
				assert.match(text, /requires a session inside Herdr or Rex/);
				assert.match(text, /HERDR_ENV \+ HERDR_PANE_ID, or REX_BLOCK/);
				assert.deepEqual(rexCalls(), [], "no rex call when no block identifies the surface");
			} finally {
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
			}
		}

		// `rex block inspect` failing: loud, actionable, and nothing on disk — the
		// tool never falls back to the calling checkout.
		{
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			delete process.env.REX_SESSION;
			process.env.REX_BLOCK = "block:unknown";
			process.env.HOME = homeRoot;
			process.env.WT_REX_BLOCK_FAIL = "1";
			clearCalls();
			clearRexCalls();
			try {
				const { isError, text } = await finish(run({ branch: "inspect-fail", task: "x" }, repo));
				assert.equal(isError, true);
				assert.match(text, /Could not read Rex block block:unknown/);
				assert.match(text, /block not found/);
				assert.match(text, /will not fall back to the current checkout/);
				assert.deepEqual(rexCalls(), [["block", "inspect", "block:unknown", "--json"]], "no tab was attempted");
				assert.equal(
					existsSync(join(realpathSync(homeRoot), ".herdr", "worktrees", basename(repo))),
					false,
					"the session is resolved before any checkout, so a bad block leaves none",
				);
			} finally {
				delete process.env.WT_REX_BLOCK_FAIL;
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// A block view that names no session: refused, never guessed.
		{
			const repo = makeRepo();
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			delete process.env.REX_SESSION;
			process.env.REX_BLOCK = "block:nameless";
			process.env.WT_REX_BLOCK_INFO = '{"block":{"block_id":"block:nameless"}}';
			clearRexCalls();
			try {
				const { isError, text } = await finish(run({ branch: "nameless", task: "x" }, repo));
				assert.equal(isError, true);
				assert.match(text, /Rex block block:nameless names no session_id/);
				assert.match(text, /will not fall back to the current checkout/);
				assert.equal(
					rexCalls().some((call) => call[0] === "window"),
					false,
					"no tab without a session",
				);
			} finally {
				process.env.WT_REX_BLOCK_INFO = '{"session_id":"session:test"}';
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
			}
		}

		// `rex` missing from PATH with REX_BLOCK set: refused by name, never
		// resolved to a default session.
		{
			const savedPathForRex = process.env.PATH;
			process.env.PATH = join(root, "no-such-bin");
			try {
				assert.throws(
					() => ext.resolveRexSession("block:test"),
					/REX_BLOCK=block:test is set, but the `rex` CLI is not on PATH/,
				);
			} finally {
				process.env.PATH = savedPathForRex;
			}
		}

		// Rex tab failure: the worktree stays and the error names the way out.
		{
			const repo = makeRepo();
			const homeRoot = mkdtempSync(join(tmpdir(), "worktree-home-"));
			const savedHome = process.env.HOME;
			delete process.env.HERDR_ENV;
			delete process.env.HERDR_PANE_ID;
			delete process.env.REX_SESSION;
			process.env.REX_BLOCK = "block:test";
			process.env.HOME = homeRoot;
			process.env.WT_REX_BLOCK_INFO = '{"session_id":"session:test"}';
			const savedNew = process.env.WT_REX_NEW;
			process.env.WT_REX_NEW = "not json";
			try {
				const { isError, text, details } = await finish(
					run({ branch: "rex-fail", task: "fail to open a tab" }, repo),
				);
				assert.equal(isError, true);
				assert.match(text, /its tab could not be opened/);
				assert.match(text, /rex window new -s session:test π rex-fail -c \S+ -- env REX_SESSION=session:test pi/);
				assert.equal(existsSync(details.path), true, "the checkout survives a failed tab");
			} finally {
				process.env.WT_REX_NEW = savedNew;
				if (savedHome === undefined) delete process.env.HOME;
				else process.env.HOME = savedHome;
				delete process.env.REX_SESSION;
				delete process.env.REX_BLOCK;
				process.env.HERDR_ENV = "1";
				process.env.HERDR_PANE_ID = "wT:p0";
				rmSync(homeRoot, { recursive: true, force: true });
			}
		}

		// Outside a git repo, and outside Herdr/Rex: clear refusals.
		{
			const empty = mkdtempSync(join(tmpdir(), "worktree-empty-"));
			const { isError, text } = await finish(run({ branch: "x", task: "do the work" }, empty));
			assert.equal(isError, true);
			assert.match(text, /is not inside a Git repository/);
			rmSync(empty, { recursive: true, force: true });
		}
		{
			delete process.env.HERDR_ENV;
			const repo = makeRepo();
			const { isError, text } = await finish(run({ branch: "x", task: "do the work" }, repo));
			assert.equal(isError, true);
			assert.match(text, /requires a session inside Herdr or Rex/);
			process.env.HERDR_ENV = "1";
		}
	} finally {
		for (const [key, value] of Object.entries(savedEnv)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		for (const key of [
			"WT_TEST_CAPTURE", "WT_TEST_PANE", "WT_TEST_PATH", "WT_TEST_BRANCH",
			"WT_TEST_OPEN_PANE", "WT_TEST_OPEN_PATH", "WT_TEST_FAIL_CREATE", "WT_TEST_FAIL_PANE",
			"WT_REX_CAPTURE", "WT_REX_LIST", "WT_REX_INSPECT", "WT_REX_NEW",
			"WT_REX_BLOCK_INFO", "WT_REX_BLOCK_FAIL",
		]) {
			delete process.env[key];
		}
		delete globalThis.__pi_interactive_subagents;
	}
} finally {
	rmSync(root, { recursive: true, force: true });
}
