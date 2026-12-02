import { Type } from "@earendil-works/pi-ai";
import { defineTool, type ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { truncateToWidth, wrapTextWithAnsi } from "@earendil-works/pi-tui";
import { execFileSync, type ExecFileSyncOptions } from "node:child_process";
import { appendFileSync, existsSync, mkdirSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, dirname, resolve, isAbsolute } from "node:path";

const NVIM_TIMEOUT_MS = 5000;

// ---------------------------------------------------------------------------
// injectable exec seam
// ---------------------------------------------------------------------------
// Same pattern as tuicr-core.mjs postTuicRreply's execFile injection: every
// multiplexer call in this module goes through one injectable sync-exec
// primitive. Production always runs the real execFileSync; tests inject a
// fake that answers canned nvim/tmux responses, so the launch-race logic is
// exercised against real decision code with zero live panes.
export type SyncExecFn = (
	command: string,
	args: string[],
	options: ExecFileSyncOptions & { encoding: "utf-8" },
) => string;
const realSyncExec: SyncExecFn = (command, args, options) =>
	execFileSync(command, args, options);
let syncExecImpl: SyncExecFn = realSyncExec;

/** Test seam: swap the exec primitive used by every nvim/tmux call in
 *  this module. Pass null to restore the real execFileSync. */
export function __setExecSyncForTests(impl: SyncExecFn | null): void {
	syncExecImpl = impl ?? realSyncExec;
}

/** True when an nvim RPC server answers on `socket`. */
export function nvimServerAlive(socket: string): boolean {
	try {
		syncExecImpl("nvim", ["--server", socket, "--remote-expr", "1"], {
			encoding: "utf-8",
			timeout: NVIM_TIMEOUT_MS,
			stdio: ["pipe", "pipe", "ignore"],
		});
		return true;
	} catch {
		return false;
	}
}

// ---------------------------------------------------------------------------
// launch provenance log
// ---------------------------------------------------------------------------
// Two nvim panes once appeared in a subagent tab running the wrong
// worktree's config, and no pi session log held any trace of their
// launchers. Every editor launch from every route now appends one
// attributable line to a fixed log, so an orphan pane can always be
// traced back. Logging is debug state: a write failure must never fail
// or delay the launch it describes.

/** Fixed provenance log for editor launches; PI_NVIM_LAUNCH_LOG overrides. */
export function launchLogPath(
	env: { [key: string]: string | undefined } = process.env,
): string {
	return env.PI_NVIM_LAUNCH_LOG ?? join(homedir(), ".cache", "pi", "nvim-open-launches.log");
}

/** One provenance event, as known at the launch decision point. */
export interface LaunchLogEvent {
	route: string;
	cwd: string;
	outcome: "split" | "failed";
	/** New pane id / --listen socket — recorded for split and failed only. */
	pane?: string;
	socket?: string;
	files: number;
}

/** Quote a value that would otherwise break key=value token scanning:
 *  empty, or containing whitespace, quotes, backslash, or "=". */
function quoteLogValue(value: string): string {
	if (value === "" || /[\s'"\\=]/.test(value)) {
		return `'${value.replace(/'/g, "'\\''")}'`;
	}
	return value;
}

/** Build one grep-friendly provenance line: space-separated key=value
 *  pairs, values with spaces single-quoted (shell style). Pure, so it
 *  is unit-tested directly, mirroring tuicr-core.mjs. */
export function buildLaunchLogLine(
	event: LaunchLogEvent,
	env: { [key: string]: string | undefined } = process.env,
): string {
	const pairs: Array<[string, string]> = [
		["ts", new Date().toISOString()],
		["pid", String(process.pid)],
		["route", event.route],
		["session", env.PI_SUBAGENT_SESSION ?? env.PI_SESSION_FILE ?? "-"],
		["subagent", env.PI_SUBAGENT_NAME ?? "-"],
		["callerPane", env.REX_BLOCK ?? "-"],
		["cwd", event.cwd],
		["outcome", event.outcome],
	];
	if (event.outcome === "split" || event.outcome === "failed") {
		pairs.push(["pane", event.pane ?? "-"], ["socket", event.socket ?? "-"]);
	}
	pairs.push(["files", String(event.files)]);
	return pairs.map(([key, value]) => `${key}=${quoteLogValue(value)}`).join(" ");
}

/** Record one launch at its decision point (the outcome is now known).
 *  Best-effort: any failure is swallowed and never delays the launch. */
function logLaunch(event: LaunchLogEvent): void {
	try {
		const path = launchLogPath();
		mkdirSync(dirname(path), { recursive: true });
		appendFileSync(path, `${buildLaunchLogLine(event)}\n`, { encoding: "utf-8" });
	} catch {
		// Swallowed by design.
	}
}
// ---------------------------------------------------------------------------
// argument parsing (quote-aware)
// ---------------------------------------------------------------------------
/**
 * Parse a string into arguments, respecting single and double quotes.
 * Handles paths with spaces like: docs/"My Notes.md" or docs/'My Notes.md'
 */
function parseArgs(input: string): string[] {
	const args: string[] = [];
	let current = "";
	let inSingle = false;
	let inDouble = false;
	for (let i = 0; i < input.length; i++) {
		const ch = input[i];
		if (inSingle) {
			if (ch === "'") {
				inSingle = false;
			} else {
				current += ch;
			}
		} else if (inDouble) {
			if (ch === '"') {
				inDouble = false;
			} else if (ch === "\\" && i + 1 < input.length) {
				current += input[++i];
			} else {
				current += ch;
			}
		} else {
			if (ch === "'" && !inDouble) {
				inSingle = true;
			} else if (ch === '"' && !inSingle) {
				inDouble = true;
			} else if (ch === "\\") {
				if (i + 1 < input.length) {
					current += input[++i];
				}
			} else if (/\s/.test(ch)) {
				if (current) {
					args.push(current);
					current = "";
				}
			} else {
				current += ch;
			}
		}
	}
	if (current) args.push(current);
	return args;
}
/** Inside a dotfiles checkout, run the checkout's own nvim config. */
export function dotfilesConfigHome(cwd: string): string | null {
	let dir = cwd;
	for (let i = 0; i < 20; i++) {
		if (existsSync(join(dir, "nvim", ".config", "nvim", "init.lua"))) {
			return join(dir, "nvim", ".config");
		}
		const parent = dirname(dir);
		if (parent === dir) return null;
		dir = parent;
	}
	return null;
}
// ---------------------------------------------------------------------------
// core orchestration
// ---------------------------------------------------------------------------
function resolveFilePaths(cwd: string, files: string[]): string[] {
	return files.map((f) => (isAbsolute(f) ? f : resolve(cwd, f)));
}

/** Split a tmux pane to the right and run nvim there with an RPC socket, so
 *  focus-buffer can drive that pane too. Returns the socket, or null when the
 *  session is not inside tmux. */
function tmuxSplit(cwd: string, files: string[]): string | null {
	try {
		const socketPath = join(tmpdir(), `pi-nvim-${process.pid}-${Date.now()}.sock`);
		const configHome = dotfilesConfigHome(cwd);
		const shellCmd = [
			...(configHome ? ["env", `XDG_CONFIG_HOME='${configHome.replace(/'/g, "'\\''")}'`] : []),
			"nvim", `--listen ${socketPath}`, ...files.map((f) => `'${f.replace(/'/g, "'\\''")}'`),
		].join(" ");
		syncExecImpl("tmux", ["split-window", "-h", "-c", cwd, shellCmd], {
			encoding: "utf-8",
			timeout: NVIM_TIMEOUT_MS, stdio: "ignore",
		});
		return socketPath;
	} catch {
		return null;
	}
}

/** Quote one shell argument for the command a surface types into a pane. */
function shellQuote(value: string): string {
	return `'${value.replace(/'/g, "'\\''")}'`;
}

/** Whether this process runs inside a Rex block. REX_SESSION does not survive
 *  every way a Rex pane starts (an app re-attach, a wrapper launch), so the
 *  block beside any other Rex marker is what identifies the surface. */
export function rexBlock(
	env: { [key: string]: string | undefined } = process.env,
): string | null {
	const block = env.REX_BLOCK?.trim();
	if (!block) return null;
	const marked = Boolean(env.REX_SESSION) || Boolean(env.REX_SERVER) || env.TERM_PROGRAM === "rex";
	return marked ? block : null;
}

/** Split a Rex block to the right of this one and start nvim in it with an RPC
 *  socket, so focus-buffer can drive that block too. Returns the socket, or
 *  null when this session is not inside Rex or Rex refused the split. */
function rexSplit(cwd: string, files: string[], block: string): string | null {
	const socketPath = join(tmpdir(), `pi-nvim-${process.pid}-${Date.now()}.sock`);
	const configHome = dotfilesConfigHome(cwd);
	const scope = process.env.REX_SESSION?.trim();
	// `rex split` runs the command through the login shell, so one call places
	// the block and starts the editor: nothing can race the new block's shell.
	const line = [
		"cd", shellQuote(cwd), "&&",
		...(configHome ? ["env", `XDG_CONFIG_HOME=${shellQuote(configHome)}`] : []),
		"nvim", "--listen", shellQuote(socketPath),
		...files.map(shellQuote),
	].join(" ");
	// Rex runs the `--` remainder as argv, not through a shell, so the line
	// needs an explicit `sh -c`.
	const splitArgs = [
		"split", ...(scope ? ["-s", scope] : []), "-b", block,
		"--split=right", "--focus=false", "--json", "--", "sh", "-c", line,
	];
	let created = "";
	try {
		const out = syncExecImpl("rex", splitArgs, {
			encoding: "utf-8", timeout: NVIM_TIMEOUT_MS, stdio: ["pipe", "pipe", "pipe"],
		});
		created = parseRexBlock(out);
	} catch {
		return null;
	}
	if (!created) return null;
	return socketPath;
}

/** Read the block id out of a `rex split` / `rex window new` JSON answer. */
function parseRexBlock(out: string): string | null {
	try {
		const parsed = JSON.parse(out) as {
			block_ids?: unknown;
			initial_windows?: Array<{ block_ids?: unknown }>;
		};
		const direct = Array.isArray(parsed.block_ids) ? parsed.block_ids[0] : undefined;
		if (typeof direct === "string" && direct !== "") return direct;
		const initial = parsed.initial_windows?.[0]?.block_ids;
		if (Array.isArray(initial) && typeof initial[0] === "string" && initial[0] !== "") {
			return initial[0];
		}
		return null;
	} catch {
		return null;
	}
}

/**
 * Open vim for `cwd` and `rawArgs`. Rex and tmux are the surfaces this module
 * can drive; every other terminal gets the manual command, because a
 * multiplexer it cannot drive must not be guessed at.
 */
export async function openEditor(
	cwd: string,
	rawArgs: string[],
	route = "library:unknown",
): Promise<{ message: string; ok: boolean; launched: boolean }> {
	const finalFiles = resolveFilePaths(cwd, rawArgs);
	const block = rexBlock();
	if (block) {
		const rexSocket = rexSplit(cwd, finalFiles, block);
		if (rexSocket !== null) {
			logLaunch({ route, cwd, outcome: "split", pane: block, socket: rexSocket, files: finalFiles.length });
			return { message: `Launched vim in a Rex split beside ${block} at ${cwd}.`, ok: true, launched: true };
		}
	}
	const tmuxSocket = tmuxSplit(cwd, finalFiles);
	if (tmuxSocket !== null) {
		logLaunch({ route, cwd, outcome: "split", pane: "-", socket: tmuxSocket, files: finalFiles.length });
		return { message: `Launched vim in a tmux split at ${cwd}.`, ok: true, launched: true };
	}
	logLaunch({
		route, cwd, outcome: "failed",
		pane: "-", socket: "-",
		files: finalFiles.length,
	});
	return {
		message: `Could not launch vim automatically. Run manually: cd ${cwd} && vim ${finalFiles.join(" ")}`,
		ok: false,
		launched: false,
	};
}
// ---------------------------------------------------------------------------
// extension registration
// ---------------------------------------------------------------------------
const nvimOpenTool = defineTool({
	name: "nvim_open",
	label: "Open Editor",
	exposure: "deferred",
	description:
		"Open vim for the current workspace: split a Rex block or tmux pane to the right at the agent's cwd and start nvim there. With no files, opens the editor at the agent's cwd.",
	promptSnippet: "Open vim in a Rex or tmux split at the agent's cwd",
	promptGuidelines: [
		"Use nvim_open when the user wants to open an editor (vim) for editing, either at the current working directory or for specific files.",
		"Inside Rex it splits the block beside the agent and drives the new block over the Rex CLI; inside tmux it splits a pane. Outside both it prints the command to run instead of guessing at a layout.",
		"With no files provided, it opens the editor at the agent's cwd. With file paths, it opens those specific files.",
		"The split is vertical (to the right of the agent) and focus moves to the editor so the captain can see it.",
	],
	parameters: Type.Object({
		cwd: Type.String({
			description: "The working directory to open vim in. Defaults to the agent's cwd.",
		}),
		files: Type.Optional(
			Type.Array(Type.String(), {
				description: "Optional list of file paths to open in vim. Relative paths are resolved against cwd.",
			}),
		),
	}),
	async execute(_toolCallId, params) {
		const cwd = params.cwd ?? process.cwd();
		const files = params.files ?? [];
		const result = await openEditor(cwd, files, "tool");
		return { content: [{ type: "text", text: result.message }] };
	},
	renderResult(result, _options, theme, context) {
		const files = context.args?.files ?? [];
		const target = files.length ? `${files.length} ${files.length === 1 ? "file" : "files"}` : context.args?.cwd || context.cwd;
		const first = result.content.find((part) => part.type === "text")?.text.split("\n", 1)[0].trim() ?? "";
		// Older results have no details or error flag, even when opening failed.
		const failed = context.isError || first.startsWith("Could not");
		return {
			render(width) {
				const leaf = theme.fg("dim", " ├─ ⌨  nvim · ") + theme.fg("text", theme.bold(target));
				const banner = theme.fg("dim", " └─ ") + theme.fg(failed ? "error" : "success", failed ? `✗ ${first || "Could not open editor"}` : "✓ opened in editor pane");
				return [
					truncateToWidth(leaf, width),
					...files.flatMap((file) => wrapTextWithAnsi(file, Math.max(1, width - 4))
						.map((line) => truncateToWidth(theme.fg("dim", ` │  ${line}`), width))),
					truncateToWidth(banner, width),
				];
			},
			invalidate() {},
		};
	},
});
export default function (pi: ExtensionAPI) {
	pi.registerTool(nvimOpenTool);
	pi.registerCommand("nvim", {
		description: "Open vim in a Rex or tmux split at the agent's cwd",
		handler: async (args: unknown, ctx: { cwd?: string; ui: { notify: (msg: string, level: string) => void } }) => {
			const cwd = ctx?.cwd ?? process.cwd();
			const fileList: string[] = (() => {
				if (Array.isArray(args)) return args.map(String);
				if (typeof args === "string") return args.trim() ? parseArgs(args.trim()) : [];
				return [];
			})();
			const result = await openEditor(cwd, fileList, "command");
			ctx?.ui?.notify(result.message, "info");
		},
	});
}
