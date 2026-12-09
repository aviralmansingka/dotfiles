import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { nvimServerAlive } from "./nvim-open";

const RPC_TIMEOUT_MS = 4000;

export interface FocusBufferResult {
	ok: boolean;
	message: string;
}

export function editorSocketPath(pid: number): string | undefined {
	try {
		const cmdline = readFileSync(`/proc/${pid}/cmdline`);
		const args = cmdline.toString("utf-8").split("\0").filter(Boolean);
		for (let i = 0; i < args.length - 1; i++) {
			if (args[i] === "--listen") return args[i + 1];
		}
	} catch {
	}
	if (process.platform === "darwin" && process.env.USER) {
		const root = join(tmpdir(), `nvim.${process.env.USER}`);
		try {
			for (const entry of readdirSync(root)) {
				const socket = join(root, entry, `nvim.${pid}.0`);
				if (existsSync(socket) && nvimServerAlive(socket)) return socket;
			}
		} catch {
		}
	}
	const uid = process.getuid?.();
	if (uid === undefined) return undefined;
	const fallback = `/run/user/${uid}/nvim.${pid}.0`;
	return existsSync(fallback) ? fallback : undefined;
}

function safeKey(key: string): string {
	return key.replace(/[^A-Za-z0-9._-]/g, "-").slice(0, 64) || "session";
}

export function nodeSlug(node: string): string {
	const slug = node
		.trim()
		.replace(/[^A-Za-z0-9._-]+/g, "-")
		.replace(/^-+|-+$/g, "")
		.slice(0, 64)
		.toLowerCase();
	return slug || "node";
}

export function nodeBufferName(key: string, node: string): string {
	return `pi-focus://${safeKey(key)}/${nodeSlug(node)}`;
}

export function overviewBufferName(key: string): string {
	return `pi-focus://${safeKey(key)}/overview`;
}

interface EditorTarget {
	socket: string;
}

function resolveEditor(): EditorTarget | { error: string } {
	if (process.env.PI_DISABLE_FOCUS_BUFFER === "1") {
		return { error: "focus buffer disabled (PI_DISABLE_FOCUS_BUFFER=1)" };
	}
	const socket = process.env.NVIM_LISTEN_ADDRESS;
	if (!socket) return { error: "no editor pane found (NVIM_LISTEN_ADDRESS is not set)" };
	if (!nvimServerAlive(socket)) {
		return { error: "no live nvim RPC socket for the editor pane" };
	}
	return { socket };
}

export function isEditorMissing(message: string): boolean {
	return (
		message.includes("no editor pane found") ||
		message.includes("editor pane is not nvim") ||
		message.includes("no live nvim RPC socket") ||
		message.includes("focus buffer disabled")
	);
}

export async function ensureEditorReady(timeoutMs = 4000): Promise<boolean> {
	const deadline = Date.now() + timeoutMs;
	for (;;) {
		if (!("error" in resolveEditor())) return true;
		if (Date.now() >= deadline) return false;
		await new Promise((sleep) => setTimeout(sleep, 250));
	}
}

function runLua(socket: string, lua: string[]): string {
	const dir = mkdtempSync(join(tmpdir(), "pi-focus-"));
	const luaPath = join(dir, "node.lua");
	try {
		writeFileSync(luaPath, lua.join("\n"), "utf-8");
		const expr = `luaeval("load(...)()", join(readfile(${JSON.stringify(luaPath)}), "\\n"))`;
		const out = execFileSync("nvim", ["--server", socket, "--remote-expr", expr], {
			timeout: RPC_TIMEOUT_MS,
			stdio: ["pipe", "pipe", "ignore"],
		});
		return out.toString("utf-8").trim();
	} finally {
		rmSync(dir, { recursive: true, force: true });
	}
}

function bufferOpenLua(name: string): string[] {
	return [
		`local name = ${JSON.stringify(name)}`,
		"local buf",
		"for _, b in ipairs(vim.api.nvim_list_bufs()) do",
		"  if vim.api.nvim_buf_get_name(b) == name then buf = b break end",
		"end",
		"if not buf then",
		"  buf = vim.api.nvim_create_buf(false, true)",
		"  pcall(vim.api.nvim_buf_set_name, buf, name)",
		"end",
		"local win",
		"for _, w in ipairs(vim.api.nvim_list_wins()) do",
		"  if vim.api.nvim_win_get_buf(w) == buf then win = w break end",
		"end",
		"if not win then",
		"  -- A fresh launch opens with ONE window on an unnamed, unmodified",
		"  -- buffer (empty or start screen). Reuse that window so the node",
		"  -- buffer is the ONLY view — no dashboard left beside it. Otherwise",
		"  -- split, preserving whatever the learner already has open.",
		"  local wins = vim.api.nvim_list_wins()",
		"  local reused = false",
		"  if #wins == 1 then",
		"    local ob = vim.api.nvim_win_get_buf(wins[1])",
		"    if vim.api.nvim_buf_get_name(ob) == \"\" and not vim.bo[ob].modified then",
		"      win = wins[1]",
		"      vim.api.nvim_win_set_buf(win, buf)",
		"      reused = true",
		"    end",
		"  end",
		"  if not reused then",
		'    vim.cmd("rightbelow vertical split")',
		"    win = vim.api.nvim_get_current_win()",
		"    vim.api.nvim_win_set_buf(win, buf)",
		"  end",
		"end",
	];
}

function bufferOptionsLua(): string[] {
	return [
		'vim.bo[buf].buftype = "nofile"',
		'vim.bo[buf].filetype = "markdown"',
		'vim.bo[buf].bufhidden = "hide"',
		"vim.bo[buf].swapfile = false",
		"vim.bo[buf].modifiable = true",
	];
}

function showBuffer(
	key: string,
	name: string,
	what: string,
	title: string,
	body: string,
): FocusBufferResult {
	const target = resolveEditor();
	if ("error" in target) return { ok: false, message: target.error };

	const dir = mkdtempSync(join(tmpdir(), "pi-focus-"));
	const contentPath = join(dir, "node.md");
	try {
		const heading = `# ${title.trim()}`;
		writeFileSync(contentPath, `${heading}\n\n${body.trim()}\n`, "utf-8");
		const result = runLua(target.socket, [
			...bufferOpenLua(name),
			"local lines = {}",
			`local f = io.open(${JSON.stringify(contentPath)}, "r")`,
			"if f then",
			"  for line in f:lines() do lines[#lines + 1] = line end",
			"  f:close()",
			"end",
			'if #lines == 0 then lines = { "" } end',
			...bufferOptionsLua(),
			"vim.api.nvim_buf_set_lines(buf, 0, -1, false, lines)",
			"vim.bo[buf].modified = false",
			"vim.api.nvim_win_set_cursor(win, { 1, 0 })",
			'return "ok"',
		]);
		if (result === "ok") {
			return { ok: true, message: `${what} buffer "${title.trim()}" updated` };
		}
		return { ok: false, message: `${what} buffer update failed: ${result || "no result"}` };
	} catch (err: any) {
		return { ok: false, message: `${what} buffer update failed: ${err?.message ?? String(err)}` };
	} finally {
		rmSync(dir, { recursive: true, force: true });
	}
}

function focusExisting(key: string, name: string, what: string): FocusBufferResult {
	const target = resolveEditor();
	if ("error" in target) return { ok: false, message: target.error };
	try {
		const result = runLua(target.socket, [
			`local name = ${JSON.stringify(name)}`,
			"local buf",
			"for _, b in ipairs(vim.api.nvim_list_bufs()) do",
			"  if vim.api.nvim_buf_get_name(b) == name then buf = b break end",
			"end",
			'if not buf then return "missing" end',
			"local win",
			"for _, w in ipairs(vim.api.nvim_list_wins()) do",
			"  if vim.api.nvim_win_get_buf(w) == buf then win = w break end",
			"end",
			"if not win then",
			"  -- Same reuse rule as bufferOpenLua: a lone unnamed, unmodified",
			"  -- window becomes the node view instead of a second split.",
			"  local wins = vim.api.nvim_list_wins()",
			"  local reused = false",
			"  if #wins == 1 then",
			"    local ob = vim.api.nvim_win_get_buf(wins[1])",
			"    if vim.api.nvim_buf_get_name(ob) == \"\" and not vim.bo[ob].modified then",
			"      win = wins[1]",
			"      vim.api.nvim_win_set_buf(win, buf)",
		"      reused = true",
			"    end",
			"  end",
			"  if not reused then",
			'    vim.cmd("rightbelow vertical split")',
			"    win = vim.api.nvim_get_current_win()",
			"    vim.api.nvim_win_set_buf(win, buf)",
			"  end",
			"end",
			"vim.api.nvim_win_set_cursor(win, { 1, 0 })",
			'return "ok"',
		]);
		if (result === "ok") {
			return { ok: true, message: `${what} buffer focused` };
		}
		return { ok: false, message: `no ${what} buffer yet` };
	} catch (err: any) {
		return { ok: false, message: `${what} buffer focus failed: ${err?.message ?? String(err)}` };
	}
}

export function showNodeBuffer(
	key: string,
	node: string,
	title: string,
	body: string,
): FocusBufferResult {
	return showBuffer(key, nodeBufferName(key, node), `node "${node.trim()}"`, title, body);
}

export function focusNodeBuffer(key: string, node: string): FocusBufferResult {
	return focusExisting(key, nodeBufferName(key, node), `node "${node.trim()}"`);
}

export function showOverviewBuffer(key: string, title: string, content: string): FocusBufferResult {
	return showBuffer(key, overviewBufferName(key), "overview", title, content);
}

export default function focusBuffer(_pi: ExtensionAPI) {
}
