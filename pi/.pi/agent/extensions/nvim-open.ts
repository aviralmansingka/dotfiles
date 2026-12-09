import { Type } from "@earendil-works/pi-ai";
import { defineTool, type ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { truncateToWidth, wrapTextWithAnsi } from "@earendil-works/pi-tui";
import { execFileSync, type ExecFileSyncOptions } from "node:child_process";
import { appendFileSync, existsSync, mkdirSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, dirname, resolve, isAbsolute } from "node:path";

const NVIM_TIMEOUT_MS = 5000;

export type SyncExecFn = (
	command: string,
	args: string[],
	options: ExecFileSyncOptions & { encoding: "utf-8" },
) => string;
const realSyncExec: SyncExecFn = (command, args, options) =>
	execFileSync(command, args, options);
let syncExecImpl: SyncExecFn = realSyncExec;

export function __setExecSyncForTests(impl: SyncExecFn | null): void {
	syncExecImpl = impl ?? realSyncExec;
}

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

export function launchLogPath(
	env: { [key: string]: string | undefined } = process.env,
): string {
	return env.PI_NVIM_LAUNCH_LOG ?? join(homedir(), ".cache", "pi", "nvim-open-launches.log");
}

export interface LaunchLogEvent {
	route: string;
	cwd: string;
	outcome: "split" | "failed";
	pane?: string;
	socket?: string;
	files: number;
}

function quoteLogValue(value: string): string {
	if (value === "" || /[\s'"\\=]/.test(value)) {
		return `'${value.replace(/'/g, "'\\''")}'`;
	}
	return value;
}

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

function logLaunch(event: LaunchLogEvent): void {
	try {
		const path = launchLogPath();
		mkdirSync(dirname(path), { recursive: true });
		appendFileSync(path, `${buildLaunchLogLine(event)}\n`, { encoding: "utf-8" });
	} catch {
	}
}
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
function resolveFilePaths(cwd: string, files: string[]): string[] {
	return files.map((f) => (isAbsolute(f) ? f : resolve(cwd, f)));
}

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

function shellQuote(value: string): string {
	return `'${value.replace(/'/g, "'\\''")}'`;
}

export function rexBlock(
	env: { [key: string]: string | undefined } = process.env,
): string | null {
	const block = env.REX_BLOCK?.trim();
	if (!block) return null;
	const marked = Boolean(env.REX_SESSION) || Boolean(env.REX_SERVER) || env.TERM_PROGRAM === "rex";
	return marked ? block : null;
}

function rexSplit(cwd: string, files: string[], block: string): string | null {
	const socketPath = join(tmpdir(), `pi-nvim-${process.pid}-${Date.now()}.sock`);
	const configHome = dotfilesConfigHome(cwd);
	const scope = process.env.REX_SESSION?.trim();
	const line = [
		"cd", shellQuote(cwd), "&&",
		...(configHome ? ["env", `XDG_CONFIG_HOME=${shellQuote(configHome)}`] : []),
		"nvim", "--listen", shellQuote(socketPath),
		...files.map(shellQuote),
	].join(" ");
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
