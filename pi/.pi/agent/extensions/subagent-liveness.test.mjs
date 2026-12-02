import assert from "node:assert/strict";
import { createRequire } from "node:module";
import {
	existsSync,
	mkdirSync,
	mkdtempSync,
	readFileSync,
	rmSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

// Subagent-liveness hardening — the two observed live failure classes:
//   (1) a pane where pi NEVER started (bare shell from a failed delegation
//       launch) used to wait forever, because the #294 liveness fallback
//       only fires after pi was seen once;
//   (2) a live-but-wedged pi used to wait forever, because pollForExit had
//       no deadline.
// Every wait is now bounded (hard deadline, no-sighting grace, read-failure
// threshold with a pane-existence probe) on BOTH surfaces, the index.ts
// watcher registers a module watchdog as belt-and-braces, and every death
// path funnels through one completion that harvests partial output, closes
// the pane cleanly, and steers the reason. Offline and deterministic: fake
// tmux/ps bins go on PATH before import, staged responses come from
// env + state files, and the wait bounds shrink to milliseconds through the
// PI_SUBAGENT_* / NM_* testability knobs (no sleep in any test exceeds the
// poll cadence the production code itself runs at).

const require = createRequire(import.meta.url);

// Shared jiti resolution (test-lib): the validated JITI_PATH / NODE_PATH
// contract, this file's historical macOS homebrew fallback, and pi's managed
// install (which covers the old hardcoded 1.1.0 release path).
const { HOMEBREW_JITI, resolveJiti } = await import("./test-lib/jiti.mjs");
const { jitiPath } = resolveJiti({ extraFallbacks: [HOMEBREW_JITI] });
const { createJiti } = require(jitiPath);
const jiti = createJiti(import.meta.url);
const freshJiti = () => createJiti(import.meta.url, { moduleCache: false });

const callsOf = (file) =>
	readFileSync(file, "utf8")
		.split("--call--\n")
		.filter(Boolean)
		.map((call) => call.trim().split("\n"));

const withTimeout = (promise, ms, label) =>
	Promise.race([
		promise,
		new Promise((_, reject) => {
			const timer = setTimeout(() => reject(new Error(`${label} never resolved`)), ms);
			timer.unref?.();
		}),
	]);

// ---------------------------------------------------------------------------
// Wait-bounds resolution: defaults unchanged, env knobs override.
// ---------------------------------------------------------------------------
{
	const tmux = freshJiti()("./interactive-subagents/pi-extension/subagents/tmux.ts");
	const saved = {
		PI_SUBAGENT_POLL_MS: process.env.PI_SUBAGENT_POLL_MS,
		PI_SUBAGENT_MAX_WAIT_MS: process.env.PI_SUBAGENT_MAX_WAIT_MS,
		PI_SUBAGENT_STALL_MS: process.env.PI_SUBAGENT_STALL_MS,
		PI_SUBAGENT_STARTUP_GRACE_MS: process.env.PI_SUBAGENT_STARTUP_GRACE_MS,
		PI_SUBAGENT_PROCINFO_FAIL_LIMIT: process.env.PI_SUBAGENT_PROCINFO_FAIL_LIMIT,
	};
	try {
		for (const mod of [tmux]) {
			assert.deepEqual(mod.getSubagentPollBounds(), {
				pollMs: 1000,
				maxWaitMs: 30 * 60_000,
				startupGraceMs: 60_000,
				processInfoFailLimit: 3,
			}, "default bounds are unchanged on both surfaces");
			assert.equal(
				mod.getSubagentStallMs(),
				20 * 60_000,
				"the durable stall bound defaults to 20 minutes on both surfaces",
			);
			assert.deepEqual(
				mod.getSubagentPollBounds({ pollMs: 5, maxWaitMs: 6, startupGraceMs: 7, processInfoFailLimit: 8 }),
				{ pollMs: 5, maxWaitMs: 6, startupGraceMs: 7, processInfoFailLimit: 8 },
				"explicit overrides win over env",
			);
		}
		process.env.PI_SUBAGENT_POLL_MS = "40";
		process.env.PI_SUBAGENT_MAX_WAIT_MS = "50";
		process.env.PI_SUBAGENT_STALL_MS = "45";
		process.env.PI_SUBAGENT_STARTUP_GRACE_MS = "60";
		process.env.PI_SUBAGENT_PROCINFO_FAIL_LIMIT = "70";
		for (const mod of [tmux]) {
			assert.deepEqual(mod.getSubagentPollBounds(), {
				pollMs: 40,
				maxWaitMs: 50,
				startupGraceMs: 60,
				processInfoFailLimit: 70,
			}, "env knobs override both surfaces identically");
			assert.equal(
				mod.getSubagentStallMs(),
				45,
				"PI_SUBAGENT_STALL_MS overrides the durable stall bound on both surfaces",
			);
			assert.equal(mod.getSubagentStallMs(7), 7, "an explicit stall override wins over env");
		}
		delete process.env.PI_SUBAGENT_STALL_MS;
		for (const mod of [tmux]) {
			assert.equal(
				mod.getSubagentStallMs(),
				20 * 60_000,
				"an unset PI_SUBAGENT_STALL_MS falls back to the 20-minute default",
			);
		}
	} finally {
		for (const [key, value] of Object.entries(saved)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
	}
}


// ---------------------------------------------------------------------------
// tmux twin — the same core matrix through fake tmux + fake ps bins (tmux
// has no process-info: the pane tree comes from pane_pid + ps).
// ---------------------------------------------------------------------------
{
	const root = mkdtempSync(join(tmpdir(), "subagent-liveness-tmux-"));
	const bin = join(root, "bin");
	mkdirSync(bin, { recursive: true });
	const capture = join(root, "calls");
	const psCapture = join(root, "ps-calls");
	const stageFile = join(root, "ps-stage");
	writeFileSync(
		join(bin, "tmux"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$LIV_TMUX_CAPTURE"
printf '%s\\n' --call-- >> "$LIV_TMUX_CAPTURE"
case "$1" in
	capture-pane) printf '%s\\n' "$LIV_SCREEN" ;;
	display-message)
		case "$5" in
			'#{pane_pid}')
				[ "$LIV_PANE_PID_FAIL" = 1 ] && exit 1
				printf '%s\\n' 4242
				;;
			'#{pane_id}')
				[ "$LIV_PANE_GONE" = 1 ] && exit 1
				printf '%s\\n' '%12'
				;;
		esac
		;;
	*) exit 0 ;;
esac
`,
		{ mode: 0o755 },
	);
	writeFileSync(
		join(bin, "ps"),
		`#!/bin/sh
printf '%s\\n' "$@" >> "$LIV_PS_CAPTURE"
printf '%s\\n' --call-- >> "$LIV_PS_CAPTURE"
if [ "$LIV_PS_FAIL" = 1 ]; then exit 1; fi
if [ "$LIV_PS_STAGED" = 1 ]; then
	stage=0
	[ -f "$LIV_PS_STAGE_FILE" ] && stage=$(cat "$LIV_PS_STAGE_FILE")
	stage=$((stage + 1))
	printf '%s' "$stage" > "$LIV_PS_STAGE_FILE"
	if [ "$stage" = 1 ]; then
		printf '%s\\n' "4242 1 zsh -l"
		printf '%s\\n' "5001 4242 bash /tmp/launch.sh"
		printf '%s\\n' "5002 5001 pi --session x.jsonl"
	else
		printf '%s\\n' "4242 1 zsh -l"
	fi
	exit 0
fi
case "$LIV_PS_MODE" in
	pi)
		printf '%s\\n' "4242 1 zsh -l"
		printf '%s\\n' "5001 4242 bash /tmp/launch.sh"
		printf '%s\\n' "5002 5001 pi --session x.jsonl"
		;;
	pi-child)
		printf '%s\\n' "4242 1 zsh -l"
		printf '%s\\n' "5001 4242 bash /tmp/launch.sh"
		printf '%s\\n' "5002 5001 pi --session x.jsonl"
		printf '%s\\n' "6001 5002 bash -c sleep 30"
		;;
	*)
		printf '%s\\n' "4242 1 zsh -l"
		;;
esac
`,
		{ mode: 0o755 },
	);
	const saved = {
		PATH: process.env.PATH,
		TMUX: process.env.TMUX,
		TMUX_PANE: process.env.TMUX_PANE,
	};
	try {
		process.env.PATH = `${bin}:${saved.PATH}`;
		process.env.TMUX = "/tmp/fake-liveness-socket,1,0";
		process.env.TMUX_PANE = "%5";
		process.env.LIV_TMUX_CAPTURE = capture;
		process.env.LIV_PS_CAPTURE = psCapture;
		process.env.LIV_PS_STAGE_FILE = stageFile;
		delete process.env.LIV_SCREEN;
		delete process.env.LIV_PANE_PID_FAIL;
		delete process.env.LIV_PANE_GONE;
		delete process.env.LIV_PS_FAIL;
		delete process.env.LIV_PS_STAGED;
		const tmux = freshJiti()("./interactive-subagents/pi-extension/subagents/tmux.ts");

		// The pure state machine matches the tmux contract exactly.
		assert.equal(tmux.isPiForegroundProcess({ name: "pi", argv: ["pi"] }), true);
		assert.equal(tmux.isPiForegroundProcess({ name: "bash", argv: ["/usr/local/bin/pi"] }), true);
		assert.equal(tmux.isPiForegroundProcess({ name: "nvim", argv: ["nvim"] }), false);
		assert.deepEqual(tmux.updateAgentLiveness(false, [{ name: "zsh", argv: ["zsh"] }]), {
			seenAgent: false,
			agentGone: false,
		}, "startup shell must never count as agent-gone");
		assert.deepEqual(
			tmux.updateAgentLiveness(true, [{ name: "zsh", argv: ["zsh"] }]),
			{ seenAgent: true, agentGone: true },
		);
		assert.deepEqual(tmux.updateAgentLiveness(true, null), {
			seenAgent: true,
			agentGone: false,
		}, "transient foreground-read failure keeps polling");

		// Failure class 1: bare pane (shell tree, no pi) + grace → no-agent.
		process.env.LIV_PS_MODE = "shell";
		const noAgent = await withTimeout(
			tmux.pollForExit("%12", new AbortController().signal, {
				interval: 20,
				startupGraceMs: 120,
				maxWaitMs: 60_000,
			}),
			4000,
			"tmux no-agent poll",
		);
		assert.deepEqual(noAgent, { reason: "no-agent", exitCode: null });

		// Seen-then-gone: the staged ps tree shows pi on tick 1, only the
		// shell afterwards → clean agent-gone completion.
		rmSync(stageFile, { force: true });
		process.env.LIV_PS_STAGED = "1";
		assert.deepEqual(
			await tmux.pollForExit("%12", new AbortController().signal, { interval: 20 }),
			{ reason: "agent-gone", exitCode: 0 },
		);
		delete process.env.LIV_PS_STAGED;

		// A tool child in pi's process tree is NOT gone (pgid members).
		process.env.LIV_PS_MODE = "pi-child";
		assert.deepEqual(
			await tmux.pollForExit("%12", new AbortController().signal, {
				interval: 20,
				startupGraceMs: 50,
				maxWaitMs: 160,
			}),
			{ reason: "timeout", exitCode: null },
			"a child alongside pi keeps the watcher waiting (until the deadline)",
		);

		// Failure class 2 + deadline harvest, deterministic at a zero deadline.
		process.env.LIV_PS_MODE = "pi";
		assert.deepEqual(
			await tmux.pollForExit("%12", new AbortController().signal, { interval: 20, maxWaitMs: 0 }),
			{ reason: "timeout", exitCode: null },
		);
		process.env.LIV_SCREEN = "__SUBAGENT_DONE_9__";
		assert.deepEqual(
			await tmux.pollForExit("%12", new AbortController().signal, { interval: 20, maxWaitMs: 0 }),
			{ reason: "sentinel", exitCode: 9 },
		);
		delete process.env.LIV_SCREEN;

		// Read-failure threshold with a gone pane → killed; with an alive
		// pane → keep polling past the threshold until the deadline.
		process.env.LIV_PS_MODE = "pi";
		process.env.LIV_PANE_PID_FAIL = "1";
		process.env.LIV_PANE_GONE = "1";
		assert.deepEqual(
			await withTimeout(
				tmux.pollForExit("%12", new AbortController().signal, {
					interval: 20,
					processInfoFailLimit: 3,
					maxWaitMs: 60_000,
				}),
				4000,
				"tmux killed poll",
			),
			{ reason: "killed", exitCode: 130 },
		);
		delete process.env.LIV_PANE_GONE;
		const aliveCallsBefore = callsOf(capture).length;
		assert.deepEqual(
			await tmux.pollForExit("%12", new AbortController().signal, {
				interval: 20,
				processInfoFailLimit: 3,
				maxWaitMs: 320,
			}),
			{ reason: "timeout", exitCode: null },
		);
		const keptCalls = callsOf(capture).slice(aliveCallsBefore);
		const pidReads = keptCalls.filter(
			(c) => c[0] === "display-message" && c[4] === "#{pane_pid}",
		).length;
		const probes = keptCalls.filter(
			(c) => c[0] === "display-message" && c[4] === "#{pane_id}",
		).length;
		assert.ok(pidReads >= 5, `kept polling past the failure threshold (${pidReads})`);
		assert.ok(probes >= 1, "the pane-existence probe ran after the threshold");
	} finally {
		for (const [key, value] of Object.entries(saved)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		delete process.env.LIV_TMUX_CAPTURE;
		delete process.env.LIV_PS_CAPTURE;
		delete process.env.LIV_PS_STAGE_FILE;
		delete process.env.LIV_SCREEN;
		delete process.env.LIV_PANE_PID_FAIL;
		delete process.env.LIV_PANE_GONE;
		delete process.env.LIV_PS_FAIL;
		delete process.env.LIV_PS_STAGED;
		delete process.env.LIV_PS_MODE;
		rmSync(root, { recursive: true, force: true });
	}
}


console.log("PASS subagent-liveness");
