// Paths: pi/.pi/agent/extensions/cleanup.ts
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import {
	chmodSync,
	existsSync,
	mkdirSync,
	mkdtempSync,
	realpathSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { resolveJiti } from "./test-lib/jiti.mjs";

const require = createRequire(import.meta.url);
const { jitiPath } = resolveJiti();
const { createJiti } = require(jitiPath);
const stubAgent = "exports.registerCommand = () => {};\n";
const tempRoot = mkdtempSync(join(tmpdir(), "cleanup-test-"));
const stubPi = join(tempRoot, "pi-agent.cjs");
writeFileSync(stubPi, stubAgent);
const jiti = createJiti(import.meta.url, {
	alias: { "@earendil-works/pi-coding-agent": stubPi },
});

const gitRun = (cwd, args) =>
	execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim();

const tempRepo = (prefix, worktreeName) => {
	const repo = mkdtempSync(join(tempRoot, prefix));
	gitRun(repo, ["init", "-q", "-b", "main"]);
	gitRun(repo, ["config", "user.email", "test@test"]);
	gitRun(repo, ["config", "user.name", "test"]);
	writeFileSync(join(repo, "f.txt"), "x");
	gitRun(repo, ["add", "."]);
	gitRun(repo, ["commit", "-q", "-m", "init"]);
	const branch = `feat-${worktreeName}`;
	const wt = join(repo, worktreeName);
	gitRun(repo, ["worktree", "add", "-q", "-b", branch, wt]);
	return { repo, wt, branch };
};

try {
	const ext = jiti("./cleanup.ts");

	{
		const { repo, wt, branch } = tempRepo("cleanup-guard-", "wt-guard");
		const stubDir = mkdtempSync(join(tempRoot, "guard-bin-"));
		writeFileSync(join(stubDir, "mission"), '#!/bin/sh\nprintf \'%s\' \'{"ok":true,"data":[]}\'\n');
		chmodSync(join(stubDir, "mission"), 0o755);
		const saved = {
			path: process.env.PATH,
			missionBin: process.env.MISSION_BIN,
			rex: process.env.REX_SESSION,
			rexBin: process.env.REX_BIN,
			subagentSession: process.env.PI_SUBAGENT_SESSION,
			subagentName: process.env.PI_SUBAGENT_NAME,
		};
		const runHandler = async (cwd) => {
			const commands = new Map();
			ext.default({ registerCommand: (name, command) => commands.set(name, command) });
			const events = [];
			const notifications = [];
			let confirmed = false;
			await commands.get("cleanup").handler("", {
				cwd,
				ui: {
					notify: (message, level) => {
						events.push("notify");
						notifications.push([message, level]);
					},
					confirm: async () => {
						events.push("confirm");
						confirmed = true;
						return true;
					},
				},
				shutdown: () => events.push("shutdown"),
			});
			await new Promise((resolveDelay) => setTimeout(resolveDelay, 900));
			return { events, notifications, confirmed };
		};
		try {
			process.env.PATH = `${stubDir}:${saved.path}`;
			delete process.env.MISSION_BIN;
			delete process.env.REX_SESSION;
			delete process.env.REX_BIN;

			process.env.PI_SUBAGENT_NAME = "trooper-s03";
			process.env.PI_SUBAGENT_SESSION = "/tmp/trooper-s03.jsonl";
			const refused = await runHandler(wt);
			assert.deepEqual(refused.notifications, [
				[
					'Cleanup runs in the session that owns this worktree; this session is the subagent "trooper-s03".',
					"error",
				],
			]);
			assert.deepEqual(refused.events, ["notify"]);
			assert.equal(refused.confirmed, false);
			assert.equal(existsSync(wt), true);

			delete process.env.PI_SUBAGENT_NAME;
			process.env.PI_SUBAGENT_SESSION = "/tmp/captain.jsonl";
			const allowed = await runHandler(wt);
			assert.equal(allowed.confirmed, true);
			assert.equal(allowed.events.filter((event) => event === "shutdown").length, 1);
			assert.equal(allowed.events.at(-1), "shutdown");
			assert.equal(allowed.notifications[0][1], "info");
			assert.match(allowed.notifications[0][0], /Cleanup done: worktree, local branch\./);
			assert.doesNotMatch(allowed.notifications[0][0], /Rex/);
			assert.equal(existsSync(wt), false);
			assert.equal(gitRun(repo, ["branch", "--list", branch]), "");
		} finally {
			if (saved.path === undefined) delete process.env.PATH;
			else process.env.PATH = saved.path;
			if (saved.missionBin === undefined) delete process.env.MISSION_BIN;
			else process.env.MISSION_BIN = saved.missionBin;
			if (saved.rex === undefined) delete process.env.REX_SESSION;
			else process.env.REX_SESSION = saved.rex;
			if (saved.rexBin === undefined) delete process.env.REX_BIN;
			else process.env.REX_BIN = saved.rexBin;
			if (saved.subagentSession === undefined) delete process.env.PI_SUBAGENT_SESSION;
			else process.env.PI_SUBAGENT_SESSION = saved.subagentSession;
			if (saved.subagentName === undefined) delete process.env.PI_SUBAGENT_NAME;
			else process.env.PI_SUBAGENT_NAME = saved.subagentName;
			rmSync(repo, { recursive: true, force: true });
		}
	}

	{
		const porcelain = [
			"worktree /home/user/dotfiles",
			"HEAD abc123",
			"branch refs/heads/main",
			"",
			"worktree /home/user/.herdr/worktrees/dotfiles/fix-x",
			"HEAD def456",
			"branch refs/heads/fix-x",
			"",
			"worktree /srv/bare.git",
			"HEAD 000000",
			"bare",
			"",
		].join("\n");
		const entries = ext.parseWorktreeList(porcelain);
		assert.equal(entries.length, 3);
		assert.equal(entries[0].path, "/home/user/dotfiles");
		assert.equal(entries[0].branch, "main");
		assert.equal(entries[1].branch, "fix-x");
		assert.equal(entries[2].bare, true);
	}

	{
		const message = ext.buildConfirmMessage(
			{
				worktreePath: "/wt/fix-x",
				mainPath: "/repo",
				branch: "fix-x",
				remote: "team/origin",
				remoteBranch: "release",
				dirtyCount: 3,
				aheadCount: 2,
				upstreamGone: false,
			},
		);
		assert.match(message, /Worktree:  \/wt\/fix-x/);
		assert.match(message, /Remote:    team\/origin branch release/);
		assert.match(message, /3 uncommitted file/);
		assert.match(message, /2 commit\(s\) not on team\/origin\/release/);
		assert.match(message, /session closes/);
		assert.doesNotMatch(message, /already gone/);
		assert.doesNotMatch(message, /remote branch is still deleted/);
	}

	{
		const message = ext.buildConfirmMessage(
			{
				worktreePath: "/wt/fix-x",
				mainPath: "/repo",
				branch: "fix-x",
				remote: null,
				remoteBranch: null,
				dirtyCount: 0,
				aheadCount: null,
				upstreamGone: false,
			},
		);
		assert.match(message, /local only, never pushed/);
		assert.doesNotMatch(message, /Warning/);
	}

	{
		const message = ext.buildConfirmMessage({
			worktreePath: "/wt/fix-x",
			mainPath: "/repo",
			branch: "fix-x",
			remote: "team/origin",
			remoteBranch: "release",
			dirtyCount: 0,
			aheadCount: null,
			upstreamGone: true,
		});
		assert.match(message, /Remote branch is already gone; local teardown only\./);
		assert.doesNotMatch(message, /still deleted/);
	}

	{
		const message = ext.buildConfirmMessage(
			{
				worktreePath: "/wt/fix-x",
				mainPath: "/repo",
				branch: "fix-x",
				remote: null,
				remoteBranch: null,
				dirtyCount: 0,
				aheadCount: null,
				upstreamGone: false,
			},
			{ handle: "dotfiles/nix-fleet", unfinished: ["S02", "S03"] },
		);
		assert.match(message, /Mission:   dotfiles\/nix-fleet closes too/);
		assert.match(message, /mission steps not passed: S02, S03/);

		const finishedFacts = {
			worktreePath: "/wt/fix-x",
			mainPath: "/repo",
			branch: "fix-x",
			remote: null,
			remoteBranch: null,
			dirtyCount: 0,
			aheadCount: null,
			upstreamGone: false,
		};
		const done = ext.buildConfirmMessage(finishedFacts, {
			handle: "dotfiles/nix-fleet",
			unfinished: [],
		});
		assert.match(done, /Mission:   dotfiles\/nix-fleet closes too/);
		assert.doesNotMatch(done, /steps not passed/);
		assert.doesNotMatch(ext.buildConfirmMessage(finishedFacts), /Mission:/);
	}

	const stepOrderFacts = {
		worktreePath: "/wt/fix-x",
		mainPath: "/repo",
		branch: "fix-x",
		remote: "team/origin",
		remoteBranch: "release",
		dirtyCount: 0,
		aheadCount: 0,
		upstreamGone: false,
	};

	{
		const entries = ext.parseWorktreeList([
			"worktree /wt/fix-x\nbranch refs/heads/fix-x",
			"worktree /wt/fix-x-S01\ndetached",
			"worktree /wt/fix-x-S02\nbranch refs/heads/fix-x-S02",
			"worktree /wt/fix-x-S01-S01-revive\ndetached",
			"worktree /wt/fix-x-sortie-2-S01\ndetached",
			"worktree /wt/fix-x-other\ndetached",
		].join("\n\n"));
		const stepPaths = ext.mergedStepPaths(entries, "/wt/fix-x");
		assert.deepEqual(stepPaths, ["/wt/fix-x-S01", "/wt/fix-x-S01-S01-revive", "/wt/fix-x-sortie-2-S01"]);
		const calls = [];
		const report = ext.executeCleanup({ ...stepOrderFacts, stepPaths }, (cwd, args) => {
			calls.push(args.join(" "));
			if (args.includes("/wt/fix-x-S01")) throw new Error("contains modified or untracked files");
		});
		assert.deepEqual(calls.slice(1, 5), [...stepPaths, "/wt/fix-x"].map((path) => `worktree remove ${path}`));
		assert.equal(report.worktreeRemoved, true);
		assert.match(ext.buildConfirmMessage({ ...stepOrderFacts, stepPaths }), /3 merged step worktree/);
	}

	{
		const calls = [];
		const report = ext.executeCleanup(
			stepOrderFacts,
			(cwd, args) => calls.push([cwd, args.join(" ")]),
		);
		assert.deepEqual(
			calls.map(([, cmd]) => cmd),
			[
				"push team/origin --delete release",
				"worktree remove /wt/fix-x",
				"branch -D fix-x",
			],
		);
		assert.equal(report.remoteDeleted, true);
		assert.equal(report.worktreeRemoved, true);
		assert.equal(report.localBranchDeleted, true);
		assert.deepEqual(report.steps, {
			mission: { ok: true, already: false, skipped: true },
			remote: { ok: true, already: false },
			worktree: { ok: true, already: false },
			branch: { ok: true, already: false },
		});
		assert.match(
			ext.describeCleanupReport(report),
			/Cleanup done: remote branch, worktree, local branch\.$/,
		);
	}

	{
		const calls = [];
		const report = ext.executeCleanup(
			{
				worktreePath: "/wt/fix-x",
				mainPath: "/repo",
				branch: "fix-x",
				remote: null,
				remoteBranch: null,
				dirtyCount: 2,
				aheadCount: null,
				upstreamGone: false,
			},
			(cwd, args) => calls.push([cwd, args.join(" ")]),
		);
		assert.deepEqual(
			calls.map(([, cmd]) => cmd),
			["worktree remove --force /wt/fix-x", "branch -D fix-x"],
		);
		assert.equal(report.remoteDeleted, false);
		assert.equal(report.worktreeRemoved, true);
		assert.equal(report.localBranchDeleted, true);
	}

	{
		const calls = [];
		const report = ext.executeCleanup(stepOrderFacts, (cwd, args) => {
			calls.push(args.join(" "));
			if (args[0] === "push") {
				throw new Error(
					"error: unable to delete 'release': remote ref does not exist",
				);
			}
		});
		assert.deepEqual(calls, [
			"push team/origin --delete release",
			"worktree remove /wt/fix-x",
			"branch -D fix-x",
		]);
		assert.equal(report.remoteDeleted, true);
		assert.equal(report.steps.remote.already, true);
		assert.equal(report.steps.remote.ok, true);
		assert.equal(report.steps.remote.error, undefined);
		assert.equal(report.worktreeRemoved, true);
		assert.equal(report.localBranchDeleted, true);
		assert.match(ext.describeCleanupReport(report), /remote branch was already gone/);
	}

	{
		const calls = [];
		const report = ext.executeCleanup(stepOrderFacts, (cwd, args) => {
			calls.push(args.join(" "));
			if (args[0] === "worktree") {
				throw new Error(`fatal: '${args[2]}' is not a working tree`);
			}
		});
		assert.deepEqual(calls, [
			"push team/origin --delete release",
			"worktree remove /wt/fix-x",
			"branch -D fix-x",
		]);
		assert.equal(report.steps.worktree.already, true);
		assert.equal(report.worktreeRemoved, true);
		assert.equal(report.localBranchDeleted, true);
	}

	{
		const calls = [];
		const report = ext.executeCleanup(stepOrderFacts, (cwd, args) => {
			calls.push(args.join(" "));
			if (args[0] === "push") throw new Error("fatal: permission denied");
		});
		assert.deepEqual(calls, [
			"push team/origin --delete release",
			"worktree remove /wt/fix-x",
			"branch -D fix-x",
		]);
		assert.equal(report.steps.remote.ok, false);
		assert.equal(report.steps.remote.already, false);
		assert.match(report.steps.remote.error, /permission denied/);
		assert.equal(report.remoteDeleted, false);
		assert.equal(report.worktreeRemoved, true);
		assert.equal(report.localBranchDeleted, true);
		assert.match(
			ext.describeCleanupReport(report),
			/remote branch failed: fatal: permission denied/,
		);
	}

	const missionDir = mkdtempSync(join(tempRoot, "mission-wt-"));
	const otherDir = mkdtempSync(join(tempRoot, "mission-other-"));
	const listedRecord = (cwd, handle = "dotfiles/nix-fleet", stepStatus = { S01: "passed", S02: "pending" }) => ({
		handle,
		mission: { steps: [{ id: "S01" }, { id: "S02" }] },
		state: {
			status: "running",
			steps: Object.fromEntries(Object.entries(stepStatus).map(([id, status]) => [id, { status }])),
			runtime: { cwd },
		},
	});
	const listed = (records) => JSON.stringify({ ok: true, data: records });

	{
		const calls = [];
		const binding = ext.detectMissionBinding(missionDir, (args) => {
			calls.push(args.join(" "));
			return listed([
				listedRecord(otherDir),
				listedRecord(missionDir),
				{ handle: "dotfiles/unbound", mission: { steps: [] }, state: { status: "ready" } },
			]);
		});
		assert.deepEqual(calls, ["--json steps --record"]);
		assert.deepEqual(binding, { handle: "dotfiles/nix-fleet", unfinished: ["S02"] });
	}

	{
		assert.equal(ext.detectMissionBinding(missionDir, () => listed([listedRecord(otherDir)])), null);
		assert.equal(
			ext.detectMissionBinding(missionDir, () => {
				throw new Error("spawnSync mission ENOENT");
			}),
			null,
		);
		assert.equal(ext.detectMissionBinding(missionDir, () => "not json"), null);
		assert.equal(ext.detectMissionBinding(missionDir, () => listed("nope")), null);
	}

	{
		const calls = [];
		const result = ext.closeMission({ handle: "dotfiles/nix-fleet", unfinished: ["S02"] }, (args) => {
			calls.push(args.join(" "));
			return JSON.stringify({ ok: true, data: { handle: "dotfiles/nix-fleet", status: "closed" } });
		});
		assert.deepEqual(calls, [
			`--json cancel dotfiles/nix-fleet --note ${ext.MISSION_CLOSE_NOTE}`,
		]);
		assert.deepEqual(result, { ok: true, already: false });
	}

	{
		const result = ext.closeMission({ handle: "dotfiles/nix-fleet", unfinished: [] }, () =>
			JSON.stringify({ ok: true, data: { handle: "dotfiles/nix-fleet", status: "closed", already: true } }),
		);
		assert.deepEqual(result, { ok: true, already: true });
	}

	{
		const thrown = ext.closeMission({ handle: "dotfiles/nix-fleet", unfinished: [] }, () => {
			throw new Error("Error: mission close dotfiles/nix-fleet: vault is locked");
		});
		assert.equal(thrown.ok, false);
		assert.match(thrown.error, /vault is locked/);
		const refused = ext.closeMission({ handle: "dotfiles/nix-fleet", unfinished: [] }, () =>
			JSON.stringify({ ok: false, error: { code: "unfinished", message: "still open" } }),
		);
		assert.equal(refused.ok, false);
		assert.match(refused.error, /still open/);
	}

	{
		const timeline = [];
		const report = ext.executeCleanup(
			stepOrderFacts,
			(cwd, args) => timeline.push(args.join(" ")),
			{
				binding: { handle: "dotfiles/nix-fleet", unfinished: [] },
				run: (args) => {
					timeline.push(args.join(" "));
					return JSON.stringify({ ok: true, data: { status: "closed" } });
				},
			},
		);
		assert.deepEqual(timeline, [
			`--json cancel dotfiles/nix-fleet --note ${ext.MISSION_CLOSE_NOTE}`,
			"push team/origin --delete release",
			"worktree remove /wt/fix-x",
			"branch -D fix-x",
		]);
		assert.deepEqual(report.steps.mission, { ok: true, already: false });
		assert.equal(report.missionClosed, true);
		assert.equal(report.missionHandle, "dotfiles/nix-fleet");
		assert.match(
			ext.describeCleanupReport(report),
			/Mission record dotfiles\/nix-fleet closed\.$/,
		);
	}

	{
		const timeline = [];
		const report = ext.executeCleanup(
			stepOrderFacts,
			(cwd, args) => timeline.push(args.join(" ")),
			{ binding: null, run: () => assert.fail("skipped mission must not run") },
		);
		assert.deepEqual(report.steps.mission, { ok: true, already: false, skipped: true });
		assert.equal(report.missionClosed, false);
		assert.equal(report.missionHandle, null);
		assert.doesNotMatch(ext.describeCleanupReport(report), /[Mm]ission/);
		const plain = ext.executeCleanup(stepOrderFacts, () => {});
		assert.deepEqual(plain.steps.mission, { ok: true, already: false, skipped: true });
		assert.doesNotMatch(ext.describeCleanupReport(plain), /[Mm]ission/);
	}

	{
		const timeline = [];
		const report = ext.executeCleanup(
			stepOrderFacts,
			(cwd, args) => timeline.push(args.join(" ")),
			{
				binding: { handle: "dotfiles/nix-fleet", unfinished: ["S02"] },
				run: () => {
					throw new Error("mission close failed: vault is read-only");
				},
			},
		);
		assert.equal(report.steps.mission.ok, false);
		assert.equal(report.missionClosed, false);
		assert.equal(report.worktreeRemoved, true);
		assert.deepEqual(timeline, [
			"push team/origin --delete release",
			"worktree remove /wt/fix-x",
			"branch -D fix-x",
		]);
		assert.match(
			ext.describeCleanupReport(report),
			/Mission record dotfiles\/nix-fleet not closed: mission close failed: vault is read-only/,
		);
	}

	{
		const rexRoot = mkdtempSync(join(tempRoot, "rex-wt-"));
		const rexWt = join(rexRoot, "mission-fix-x");
		const nested = join(rexWt, "sub");
		mkdirSync(nested, { recursive: true });
		const rexFacts = { ...stepOrderFacts, worktreePath: rexWt, mainPath: rexRoot };
		const bound = { handle: "dotfiles/fix-x", unfinished: [] };

		assert.equal(ext.missionSessionLabel("dotfiles/cleanup-rex-sessions"), "mission-cleanup-rex-sessions");
		assert.equal(ext.missionSessionLabel("dotfiles/Fix X"), "mission-fix-x");
		assert.equal(ext.missionSessionLabel("dotfiles/..."), null);
		assert.equal(ext.missionSessionLabel(""), null);
		assert.notEqual(ext.missionSessionLabel("dotfiles/army"), "army");

		assert.deepEqual(ext.rexTarget(rexFacts, null), {
			ok: false,
			reason: "no mission record is bound to this worktree, so no session label is known",
		});
		assert.deepEqual(ext.rexTarget(rexFacts, bound), { ok: true, label: "mission-fix-x" });
		assert.deepEqual(ext.rexTarget(rexFacts, { handle: "dotfiles/other", unfinished: [] }), {
			ok: false,
			reason: "session mission-other does not match worktree mission-fix-x",
		});

		const fromEnv = ext.rexContext({ REX_SESSION: "mission-fix-x", REX_BIN: "/opt/rex" });
		assert.equal(fromEnv.session, "mission-fix-x");
		assert.equal(fromEnv.bin, "/opt/rex");
		const outsideRex = ext.rexContext({});
		assert.equal(outsideRex.session, null);
		assert.equal(outsideRex.bin, "rex");

		const inspected = (overrides = {}) =>
			JSON.stringify({
				session_id: "rex-1",
				label: "mission-fix-x",
				windows: [{ layers: [{ blocks: [{ block_id: "b1" }, { block_id: "b2" }] }] }],
				...overrides,
			});
		const blockProcess = (cwd, ancestors = []) =>
			JSON.stringify({ foreground: { cwd }, ancestors: ancestors.map((dir) => ({ cwd: dir })) });
		const rexStub = (answers) => {
			const calls = [];
			const run = (bin, args) => {
				calls.push([bin, args.join(" ")]);
				const answer = answers(args);
				if (answer instanceof Error) throw answer;
				return answer;
			};
			return {
				calls,
				ctx: (extra = {}) => ({ session: "mission-fix-x", bin: "rex", run, ...extra }),
			};
		};
		const kills = (calls) => calls.filter(([, cmd]) => cmd.startsWith("session kill")).length;

		{
			const stub = rexStub((args) =>
				args[0] === "session" ? inspected() : blockProcess(nested),
			);
			const result = ext.closeRexSession(rexFacts, bound, stub.ctx());
			assert.deepEqual(result, { ok: true, already: false });
			assert.deepEqual(stub.calls, [
				["rex", "session inspect mission-fix-x --json"],
				["rex", "block call -b b1 process"],
				["rex", "block call -b b2 process"],
				["rex", "session kill rex-1"],
			]);
			assert.equal(ext.describeRexStep(result), "Rex session destroyed");
		}

		{
			const stub = rexStub((args) =>
				args[0] === "session" ? inspected({ label: "army", session_id: "army-1" }) : blockProcess(nested),
			);
			const result = ext.closeRexSession(rexFacts, bound, stub.ctx({ session: "army" }));
			assert.equal(result.ok, false);
			assert.equal(result.error, 'session army is labelled "army", not "mission-fix-x"');
			assert.equal(kills(stub.calls), 0);
			assert.deepEqual(stub.calls, [["rex", "session inspect army --json"]]);
			assert.match(ext.describeRexStep(result), /^Rex session not destroyed: session army is labelled/);
		}

		{
			const stub = rexStub((args) =>
				args[0] === "session" ? inspected() : blockProcess(otherDir),
			);
			const result = ext.closeRexSession(rexFacts, bound, stub.ctx());
			assert.equal(result.ok, false);
			assert.equal(
				result.error,
				`the session holds a block running in ${otherDir}, outside ${rexWt}`,
			);
			assert.equal(kills(stub.calls), 0);
		}

		{
			const stub = rexStub(() => {
				const error = new Error("spawnSync rex ENOENT");
				error.code = "ENOENT";
				return error;
			});
			const result = ext.closeRexSession(rexFacts, bound, stub.ctx());
			assert.deepEqual(result, { ok: false, already: false, error: "rex not found" });
			assert.equal(kills(stub.calls), 0);
			assert.equal(ext.describeRexStep(result), "Rex session not destroyed: rex not found");
		}

		{
			const gone = rexStub(
				() => new Error('rex session inspect mission-fix-x --json: {"error":{"message":"session mission-fix-x not found"}}'),
			);
			assert.deepEqual(ext.closeRexSession(rexFacts, bound, gone.ctx()), {
				ok: true,
				already: true,
			});
			assert.equal(ext.describeRexStep({ ok: true, already: true }), "Rex session was already gone");

			const garbage = rexStub(() => "not json");
			assert.deepEqual(ext.closeRexSession(rexFacts, bound, garbage.ctx()), {
				ok: false,
				already: false,
				error: "rex session inspect printed no JSON",
			});

			const unreadable = rexStub((args) => {
				if (args[0] === "session") return inspected();
				return new Error("rex block call -b b1 process: boom");
			});
			const unreadableResult = ext.closeRexSession(rexFacts, bound, unreadable.ctx());
			assert.equal(unreadableResult.ok, false);
			assert.match(unreadableResult.error, /the session holds block b1, which cannot be checked/);
			assert.equal(kills(unreadable.calls), 0);
		}

		{
			const noSession = rexStub(() => assert.fail("no session must not run rex"));
			assert.deepEqual(ext.closeRexSession(rexFacts, bound, noSession.ctx({ session: null })), {
				ok: true,
				already: false,
				skipped: true,
			});
			assert.deepEqual(noSession.calls, []);
			assert.equal(ext.describeRexStep({ ok: true, already: false, skipped: true }), "");
			assert.deepEqual(
				ext.closeRexSession({ ...rexFacts, worktreePath: rexRoot, mainPath: rexRoot }, bound, noSession.ctx()),
				{ ok: true, already: false, reason: "the session hosts the main checkout" },
			);
		}

		{
			const stub = rexStub(() => assert.fail("a deferred rex close must not run"));
			const report = ext.executeCleanup(
				rexFacts,
				() => {},
				{ binding: bound, run: () => JSON.stringify({ ok: true, data: {} }) },
				stub.ctx({ deferClose: true }),
			);
			assert.deepEqual(stub.calls, []);
			assert.deepEqual(report.rex, { ok: true, already: false, pending: true });
			assert.equal(report.rexSessionDestroyed, false);
			assert.match(ext.describeCleanupReport(report), /Rex session closes next\.$/);

			const plain = ext.executeCleanup(rexFacts, () => {});
			assert.deepEqual(plain.rex, { ok: true, already: false, skipped: true });
			assert.doesNotMatch(ext.describeCleanupReport(plain), /\bRex\b/);
		}
	}

	{
		const run = (cwd, args) =>
			execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim();

		const repo = mkdtempSync(join(tmpdir(), "cleanup-repo-"));
		try {
			run(repo, ["init", "-q", "-b", "main"]);
			run(repo, ["config", "user.email", "test@test"]);
			run(repo, ["config", "user.name", "test"]);
			writeFileSync(join(repo, "f.txt"), "x");
			writeFileSync(join(repo, ".gitignore"), ".env\n");
			run(repo, ["add", "."]);
			run(repo, ["commit", "-q", "-m", "init"]);

			const wt = join(repo, "wt");
			run(repo, ["worktree", "add", "-q", "-b", "feature-x", wt]);

			const mainResult = ext.collectCleanupFacts(repo);
			assert.equal(mainResult.ok, false);
			assert.match(mainResult.reason, /main checkout/);
			const mainSubdir = join(repo, "main-subdir");
			mkdirSync(mainSubdir);
			const mainSubdirResult = ext.collectCleanupFacts(mainSubdir);
			assert.equal(mainSubdirResult.ok, false);
			assert.match(mainSubdirResult.reason, /main checkout/);

			const wtSubdir = join(wt, "subdir");
			mkdirSync(wtSubdir);
			const wtResult = ext.collectCleanupFacts(wtSubdir);
			assert.equal(wtResult.ok, true);
			assert.equal(wtResult.facts.worktreePath, realpathSync(wt));
			assert.equal(wtResult.facts.branch, "feature-x");
			assert.equal(wtResult.facts.mainPath, realpathSync(repo));
			assert.equal(wtResult.facts.remote, null);
			assert.equal(wtResult.facts.remoteBranch, null);
			assert.equal(wtResult.facts.dirtyCount, 0);

			for (const failedCommand of ["for-each-ref", "status"]) {
				const failedResult = ext.collectCleanupFacts(wt, (cwd, args) => {
					if (args[0] === failedCommand) throw new Error("lookup failed");
					return run(cwd, args);
				});
				assert.equal(failedResult.ok, false);
			}

			const remoteRepo = join(tempRoot, "remote.git");
			mkdirSync(remoteRepo);
			run(remoteRepo, ["init", "-q", "--bare"]);
			run(repo, ["remote", "add", "team/origin", remoteRepo]);
			run(repo, ["push", "-q", "team/origin", "main:main"]);
			run(wt, ["push", "-q", "-u", "team/origin", "HEAD:release"]);
			const upstreamResult = ext.collectCleanupFacts(wt);
			assert.equal(upstreamResult.ok, true);
			assert.equal(upstreamResult.facts.remote, "team/origin");
			assert.equal(upstreamResult.facts.remoteBranch, "release");
			assert.equal(upstreamResult.facts.aheadCount, 0);
			assert.equal(upstreamResult.facts.upstreamGone, false);

			const revListFailure = ext.collectCleanupFacts(wt, (cwd, args) => {
				if (args[0] === "rev-list") {
					throw new Error("fatal: bad revision 'refs/remotes/team/origin/release..HEAD'");
				}
				return run(cwd, args);
			});
			assert.equal(revListFailure.ok, true);
			assert.equal(revListFailure.facts.aheadCount, null);
			assert.equal(revListFailure.facts.upstreamGone, true);
			assert.match(
				ext.buildConfirmMessage(revListFailure.facts),
				/already gone; local teardown only/,
			);
			assert.equal(revListFailure.facts.dirtyCount, upstreamResult.facts.dirtyCount);

			const revListGarbage = ext.collectCleanupFacts(wt, (cwd, args) => {
				if (args[0] === "rev-list") return "not-a-number";
				return run(cwd, args);
			});
			assert.equal(revListGarbage.ok, false);
			assert.match(revListGarbage.reason, /upstream comparison is invalid/);

			run(wt, ["branch", "--set-upstream-to", "team/origin/main", "feature-x"]);
			const protectedRemoteResult = ext.collectCleanupFacts(wt);
			assert.equal(protectedRemoteResult.ok, false);
			assert.match(protectedRemoteResult.reason, /protected remote branch/);

			run(repo, ["remote", "add", "self", "."]);
			run(repo, ["update-ref", "refs/remotes/self/safe", "HEAD"]);
			run(wt, ["config", "branch.feature-x.remote", "self"]);
			run(wt, ["config", "branch.feature-x.merge", "refs/heads/safe"]);
			const localRemoteResult = ext.collectCleanupFacts(wt);
			assert.equal(localRemoteResult.ok, false);
			assert.match(localRemoteResult.reason, /points to this repository/);

			run(wt, ["branch", "--set-upstream-to", "team/origin/release", "feature-x"]);
			run(wt, ["config", "--add", "remote.team/origin.pushurl", remoteRepo]);
			run(wt, ["config", "--add", "remote.team/origin.pushurl", "."]);
			const mixedRemoteResult = ext.collectCleanupFacts(wt);
			assert.equal(mixedRemoteResult.ok, false);
			assert.match(mixedRemoteResult.reason, /points to this repository/);
			run(wt, ["config", "--unset-all", "remote.team/origin.pushurl"]);

			writeFileSync(join(wt, "f.txt"), "changed");
			writeFileSync(join(wt, ".env"), "secret");
			const dirtyResult = ext.collectCleanupFacts(wt);
			assert.equal(dirtyResult.ok, true);
			assert.equal(dirtyResult.facts.dirtyCount, 2);

		} finally {
			rmSync(repo, { recursive: true, force: true });
		}
	}

	{
		const gitRun = (cwd, args) =>
			execFileSync("git", args, { cwd, encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] }).trim();
		const handlerRepo = () => {
			const repo = mkdtempSync(join(tmpdir(), "cleanup-mission-"));
			gitRun(repo, ["init", "-q", "-b", "main"]);
			gitRun(repo, ["config", "user.email", "test@test"]);
			gitRun(repo, ["config", "user.name", "test"]);
			writeFileSync(join(repo, "f.txt"), "x");
			gitRun(repo, ["add", "."]);
			gitRun(repo, ["commit", "-q", "-m", "init"]);
			const wt = join(repo, "wt-mission");
			gitRun(repo, ["worktree", "add", "-q", "-b", "feat-mission", wt]);
			return { repo, wt };
		};
		const stubMission = (name, { records, closeFails = false }) => {
			const dir = mkdtempSync(join(tempRoot, `mission-bin-${name}-`));
			const log = join(dir, "mission-calls.log");
			const list = join(dir, "mission-list.json");
			writeFileSync(list, JSON.stringify({ ok: true, data: records }));
			const body = JSON.stringify({ ok: true, data: { handle: "dotfiles/nix-fleet", status: "closed" } });
			const tail = closeFails
				? `printf '%s' '${body}' >&2\nexit 1\n`
				: `printf '%s' '${body}'\n`;
			writeFileSync(
				join(dir, "mission"),
				`#!/bin/sh\nprintf '%s\\n' "$*" >> "${log}"\nif [ "$2" = "steps" ]; then cat "${list}"; exit 0; fi\n${tail}`,
			);
			chmodSync(join(dir, "mission"), 0o755);
			return { dir, log };
		};
		const runHandler = async (wt) => {
			const commands = new Map();
			ext.default({ registerCommand: (name, command) => commands.set(name, command) });
			const events = [];
			const notifications = [];
			const confirms = [];
			await commands.get("cleanup").handler("", {
				cwd: wt,
				ui: {
					notify: (message, level) => {
						events.push("notify");
						notifications.push([message, level]);
					},
					confirm: async (_title, message) => {
						events.push("confirm");
						confirms.push(message);
						return true;
					},
				},
				shutdown: () => events.push("shutdown"),
			});
			await new Promise((resolveDelay) => setTimeout(resolveDelay, 900));
			return { events, notifications, confirms };
		};
		const saved = {
			path: process.env.PATH,
			missionBin: process.env.MISSION_BIN,
			subagent: process.env.PI_SUBAGENT_SESSION,
			name: process.env.PI_SUBAGENT_NAME,
			rex: process.env.REX_SESSION,
		};
		try {
			delete process.env.MISSION_BIN;
			delete process.env.PI_SUBAGENT_SESSION;
			delete process.env.PI_SUBAGENT_NAME;
			delete process.env.REX_SESSION;

			{
				const { repo, wt } = handlerRepo();
				const stub = stubMission("bound", {
					records: [listedRecord(realpathSync(wt), "dotfiles/nix-fleet")],
				});
				process.env.PATH = `${stub.dir}:${saved.path}`;
				try {
					const { notifications, confirms } = await runHandler(wt);
					assert.match(confirms[0], /Mission:   dotfiles\/nix-fleet closes too/);
					assert.match(confirms[0], /mission steps not passed: S02/);
					assert.match(notifications[0][0], /Mission record dotfiles\/nix-fleet closed/);
					assert.match(notifications[0][0], /Cleanup done: worktree, local branch\./);
					assert.equal(notifications[0][1], "info");
					const calls = readFileSync(stub.log, "utf8").trim().split("\n");
					assert.deepEqual(calls, [
						"--json steps --record",
						`--json cancel dotfiles/nix-fleet --note ${ext.MISSION_CLOSE_NOTE}`,
					]);
					assert.equal(existsSync(wt), false);
					assert.equal(gitRun(repo, ["branch", "--list", "feat-mission"]), "");
				} finally {
					rmSync(repo, { recursive: true, force: true });
				}
			}

			{
				const { repo, wt } = handlerRepo();
				const stub = stubMission("failing", {
					records: [listedRecord(realpathSync(wt), "dotfiles/nix-fleet")],
					closeFails: true,
				});
				process.env.PATH = `${stub.dir}:${saved.path}`;
				try {
					const { notifications } = await runHandler(wt);
					assert.equal(notifications[0][1], "warning");
					assert.match(
						notifications[0][0],
						/Mission record dotfiles\/nix-fleet not closed: .*dotfiles\/nix-fleet/,
					);
					assert.deepEqual(readFileSync(stub.log, "utf8").trim().split("\n"), [
						"--json steps --record",
						`--json cancel dotfiles/nix-fleet --note ${ext.MISSION_CLOSE_NOTE}`,
					]);
					assert.equal(existsSync(wt), false);
					assert.equal(gitRun(repo, ["branch", "--list", "feat-mission"]), "");
				} finally {
					rmSync(repo, { recursive: true, force: true });
				}
			}

			{
				const { repo, wt } = handlerRepo();
				const stub = stubMission("unbound", { records: [listedRecord(otherDir)] });
				process.env.PATH = `${stub.dir}:${saved.path}`;
				try {
					const { notifications, confirms } = await runHandler(wt);
					assert.doesNotMatch(confirms[0], /Mission:/);
					assert.doesNotMatch(notifications[0][0], /[Mm]ission/);
					assert.deepEqual(readFileSync(stub.log, "utf8").trim().split("\n"), ["--json steps --record"]);
					assert.equal(existsSync(wt), false);
				} finally {
					rmSync(repo, { recursive: true, force: true });
				}
			}
		} finally {
			if (saved.path === undefined) delete process.env.PATH;
			else process.env.PATH = saved.path;
			if (saved.missionBin === undefined) delete process.env.MISSION_BIN;
			else process.env.MISSION_BIN = saved.missionBin;
			if (saved.subagent === undefined) delete process.env.PI_SUBAGENT_SESSION;
			else process.env.PI_SUBAGENT_SESSION = saved.subagent;
			if (saved.name === undefined) delete process.env.PI_SUBAGENT_NAME;
			else process.env.PI_SUBAGENT_NAME = saved.name;
			if (saved.rex === undefined) delete process.env.REX_SESSION;
			else process.env.REX_SESSION = saved.rex;
		}
	}

	{
		const stubRex = ({ inspect, blockCwd, worktree }) => {
			const dir = mkdtempSync(join(tempRoot, "rex-bin-"));
			const log = join(dir, "rex-calls.log");
			const inspectFile = join(dir, "inspect.json");
			const blockFile = join(dir, "block.json");
			writeFileSync(inspectFile, JSON.stringify(inspect));
			writeFileSync(blockFile, JSON.stringify({ foreground: { cwd: blockCwd }, ancestors: [] }));
			writeFileSync(
				join(dir, "rex"),
				[
					"#!/bin/sh",
					`printf '%s\\n' "$*" >> "${log}"`,
					`if [ "$1" = "session" ] && [ "$2" = "inspect" ]; then cat "${inspectFile}"; exit 0; fi`,
					`if [ "$1" = "block" ] && [ "$2" = "call" ]; then cat "${blockFile}"; exit 0; fi`,
					`if [ "$1" = "session" ] && [ "$2" = "kill" ]; then`,
					`  if [ -d "${worktree}" ]; then printf 'worktree=present\\n' >> "${log}"; else printf 'worktree=gone\\n' >> "${log}"; fi`,
					"  exit 0",
					"fi",
					"exit 0",
					"",
				].join("\n"),
			);
			chmodSync(join(dir, "rex"), 0o755);
			return { dir, log };
		};
		const stubMission = (records) => {
			const dir = mkdtempSync(join(tempRoot, "rex-mission-bin-"));
			const log = join(dir, "mission-calls.log");
			const listFile = join(dir, "mission-list.json");
			writeFileSync(listFile, JSON.stringify({ ok: true, data: records }));
			writeFileSync(
				join(dir, "mission"),
				[
					"#!/bin/sh",
					`printf '%s\\n' "$*" >> "${log}"`,
					`if [ "$2" = "steps" ]; then cat "${listFile}"; exit 0; fi`,
					`printf '%s' '{"ok":true,"data":{"status":"closed"}}'`,
					"",
				].join("\n"),
			);
			chmodSync(join(dir, "mission"), 0o755);
			return { dir, log };
		};
		const runHandler = async (wt) => {
			const commands = new Map();
			ext.default({ registerCommand: (name, command) => commands.set(name, command) });
			const events = [];
			const notifications = [];
			await commands.get("cleanup").handler("", {
				cwd: wt,
				ui: {
					notify: (message, level) => {
						events.push("notify");
						notifications.push([message, level]);
					},
					confirm: async () => {
						events.push("confirm");
						return true;
					},
				},
				shutdown: () => events.push("shutdown"),
			});
			await new Promise((resolveDelay) => setTimeout(resolveDelay, 1000));
			return { events, notifications };
		};
		const saved = {
			path: process.env.PATH,
			missionBin: process.env.MISSION_BIN,
			rex: process.env.REX_SESSION,
			rexBin: process.env.REX_BIN,
			subagent: process.env.PI_SUBAGENT_SESSION,
			name: process.env.PI_SUBAGENT_NAME,
		};
		const restorePath = () => {
			if (saved.path === undefined) delete process.env.PATH;
			else process.env.PATH = saved.path;
		};
		try {
			delete process.env.MISSION_BIN;
			delete process.env.PI_SUBAGENT_SESSION;
			delete process.env.PI_SUBAGENT_NAME;

			{
				const { repo, wt, branch } = tempRepo("cleanup-rex-", "mission-fix-x");
				const missionStub = stubMission([listedRecord(realpathSync(wt), "dotfiles/fix-x")]);
				const rex = stubRex({
					inspect: {
						session_id: "rex-42",
						label: "mission-fix-x",
						windows: [{ layers: [{ blocks: [{ block_id: "b1" }] }] }],
					},
					blockCwd: realpathSync(wt),
					worktree: wt,
				});
				process.env.PATH = `${rex.dir}:${missionStub.dir}:${saved.path}`;
				delete process.env.REX_BIN;
				process.env.REX_SESSION = "mission-fix-x";
				try {
					const { events, notifications } = await runHandler(wt);
					assert.equal(events.at(-1), "shutdown");
					assert.equal(notifications[0][1], "info");
					assert.match(notifications[0][0], /Mission record dotfiles\/fix-x closed/);
					assert.match(notifications[0][0], /Rex session closes next\./);
					assert.equal(
						notifications.some(([message]) => /Rex session not destroyed/.test(message)),
						false,
					);
					assert.deepEqual(readFileSync(rex.log, "utf8").trim().split("\n"), [
						"session inspect mission-fix-x --json",
						"block call -b b1 process",
						"session kill rex-42",
						"worktree=gone",
					]);
					assert.equal(existsSync(wt), false);
					assert.equal(gitRun(repo, ["branch", "--list", branch]), "");
				} finally {
					restorePath();
					rmSync(repo, { recursive: true, force: true });
				}
			}

			{
				const { repo, wt } = tempRepo("cleanup-rex-army-", "mission-fix-x");
				const missionStub = stubMission([listedRecord(realpathSync(wt), "dotfiles/fix-x")]);
				const rex = stubRex({
					inspect: {
						session_id: "army-1",
						label: "army",
						windows: [{ layers: [{ blocks: [{ block_id: "b1" }] }] }],
					},
					blockCwd: realpathSync(wt),
					worktree: wt,
				});
				process.env.PATH = `${rex.dir}:${missionStub.dir}:${saved.path}`;
				delete process.env.REX_BIN;
				process.env.REX_SESSION = "army";
				try {
					const { events, notifications } = await runHandler(wt);
					assert.equal(events.at(-1), "shutdown");
					const calls = readFileSync(rex.log, "utf8").trim().split("\n");
					assert.deepEqual(calls, ["session inspect army --json"]);
					assert.equal(calls.filter((call) => call.startsWith("session kill")).length, 0);
					assert.equal(
						notifications.some(
							([message, level]) =>
								level === "warning" &&
								message ===
									'Rex session not destroyed: session army is labelled "army", not "mission-fix-x"',
						),
						true,
					);
					assert.equal(existsSync(wt), false);
				} finally {
					restorePath();
					rmSync(repo, { recursive: true, force: true });
				}
			}

			{
				const { repo, wt } = tempRepo("cleanup-rex-missing-", "mission-fix-x");
				const missionStub = stubMission([listedRecord(realpathSync(wt), "dotfiles/fix-x")]);
				const missing = join(mkdtempSync(join(tempRoot, "rex-missing-")), "rex-does-not-exist");
				process.env.PATH = `${missionStub.dir}:${saved.path}`;
				process.env.REX_SESSION = "mission-fix-x";
				process.env.REX_BIN = missing;
				try {
					const { events, notifications } = await runHandler(wt);
					assert.equal(events.at(-1), "shutdown");
					assert.equal(
						notifications.some(([message, level]) => level === "warning" && message === `Rex session not destroyed: ${missing} not found`),
						true,
					);
					assert.equal(existsSync(wt), false);
				} finally {
					restorePath();
					rmSync(repo, { recursive: true, force: true });
				}
			}
		} finally {
			restorePath();
			if (saved.missionBin === undefined) delete process.env.MISSION_BIN;
			else process.env.MISSION_BIN = saved.missionBin;
			if (saved.rex === undefined) delete process.env.REX_SESSION;
			else process.env.REX_SESSION = saved.rex;
			if (saved.rexBin === undefined) delete process.env.REX_BIN;
			else process.env.REX_BIN = saved.rexBin;
			if (saved.subagent === undefined) delete process.env.PI_SUBAGENT_SESSION;
			else process.env.PI_SUBAGENT_SESSION = saved.subagent;
			if (saved.name === undefined) delete process.env.PI_SUBAGENT_NAME;
			else process.env.PI_SUBAGENT_NAME = saved.name;
		}
	}

	console.log("cleanup.test.mjs: all assertions passed");
} finally {
	rmSync(tempRoot, { recursive: true, force: true });
}
