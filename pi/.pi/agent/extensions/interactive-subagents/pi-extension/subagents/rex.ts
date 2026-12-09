import { execFile, execFileSync } from "node:child_process";
import { promisify } from "node:util";
import { existsSync, mkdirSync, realpathSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import {
  getSubagentPollBounds,
  interpretExitSidecar,
  isPiForegroundProcess,
  readExitSidecar,
  updateAgentLiveness,
  type PollResult,
} from "./tmux.ts";

const execFileAsync = promisify(execFile);

const commandAvailability = new Map<string, boolean>();

function hasCommand(command: string): boolean {
  if (commandAvailability.has(command)) {
    return commandAvailability.get(command)!;
  }

  let available = false;
  try {
    execFileSync("sh", ["-c", `command -v ${command}`], { stdio: "ignore" });
    available = true;
  } catch {
    available = false;
  }

  commandAvailability.set(command, available);
  return available;
}

type RexInputCheck = {
  env?: Record<string, string | undefined>;
  commandAvailable?: (command: string) => boolean;
};

export function missingRexInputs(options: RexInputCheck = {}): string[] {
  const env = options.env ?? process.env;
  if (options.env === undefined) ensureRexSession(env);
  const present = options.commandAvailable ?? hasCommand;
  const missing: string[] = [];
  if (!env.REX_SESSION) missing.push("REX_SESSION");
  if (!env.REX_BLOCK) missing.push("REX_BLOCK");
  if (!present("rex")) missing.push("rex on PATH");
  return missing;
}

function listInputs(inputs: string[]): string {
  if (inputs.length <= 1) return inputs.join("");
  return `${inputs.slice(0, -1).join(", ")} and ${inputs[inputs.length - 1]}`;
}

export function rexRefusalDetail(options: RexInputCheck = {}): string | null {
  const env = options.env ?? process.env;
  if (!env.REX_SESSION && !env.REX_BLOCK) return null;
  const missing = missingRexInputs(options);
  if (missing.length === 0) return null;
  return `Rex is not fully available: missing ${listInputs(missing)}.`;
}

export function isRexAvailable(): boolean {
  return missingRexInputs().length === 0;
}

export function isMuxAvailable(): boolean {
  return isRexAvailable();
}

export function muxSetupHint(): string {
  return "Start pi inside Rex (`rex new pi -- pi`).";
}

function requireRex(): void {
  const missing = missingRexInputs();
  if (missing.length === 0) return;
  throw new Error(
    `rex is required for subagents; missing ${listInputs(missing)}. ${muxSetupHint()}`,
  );
}

export function shellEscape(s: string): string {
  return "'" + s.replace(/'/g, "'\\''") + "'";
}

async function rexAsync(args: string[]): Promise<string> {
  const { stdout } = await execFileAsync("rex", args, {
    encoding: "utf8",
    maxBuffer: 32 * 1024 * 1024,
  });
  return stdout;
}

function rexSync(args: string[]): string {
  return execFileSync("rex", args, {
    encoding: "utf8",
    stdio: ["pipe", "pipe", "pipe"],
    maxBuffer: 32 * 1024 * 1024,
  });
}

function rexJsonOrNull<T>(args: string[]): T | null {
  try {
    const out = rexSync(args);
    const trimmed = out.trim();
    if (!trimmed) return null;
    return JSON.parse(trimmed) as T;
  } catch {
    return null;
  }
}

function sessionArgs(): string[] {
  const session = process.env.REX_SESSION;
  return session ? ["-s", session] : [];
}

let derivedSession: string | null | undefined;

function sessionFromBlock(blockId: string): string | null {
  if (!blockId) return null;
  try {
    const out = rexSync(["block", "inspect", blockId.replace(/^block:/, "")]);
    const match = out.match(/^session:\s*(session:\S+)/m);
    return match ? match[1] : null;
  } catch {
    return null;
  }
}

function ensureRexSession(env: NodeJS.ProcessEnv): void {
  if (env.REX_SESSION || !env.REX_BLOCK) return;
  if (derivedSession === undefined) derivedSession = sessionFromBlock(env.REX_BLOCK);
  if (derivedSession) env.REX_SESSION = derivedSession;
}

function resolveRoutedSession(want: string): string | null {
  if (want.startsWith("session:")) return want;
  return findSessionByLabel(want);
}

function routingWant(): string | null {
  return process.env.PI_SUBAGENT_REX_SESSION?.trim() || null;
}

function sessionLabels(): string {
  const listed = rexJsonOrNull<{ sessions?: Array<{ label?: string }> }>(["ls", "--json"]);
  const labels = (listed?.sessions ?? []).map((s) => s.label).filter(Boolean);
  return labels.length ? labels.join(", ") : "none";
}

function requireSession(want: string): string {
  if (want.startsWith("session:")) return want;
  const found = findSessionByLabel(want);
  if (found) return found;
  throw new Error(`unknown session "${want}"; live sessions: ${sessionLabels()}`);
}

let childSession: string | null = null;

function childSessionId(explicit?: string): string | null {
  if (explicit) return requireSession(explicit.trim());
  const want = routingWant();
  if (!want) return process.env.REX_SESSION?.trim() || null;
  if (childSession) return childSession;
  childSession = resolveRoutedSession(want);
  return childSession ?? (process.env.REX_SESSION?.trim() || null);
}

function childSessionArgs(explicit?: string): string[] {
  const session = childSessionId(explicit);
  return session ? ["-s", session] : [];
}

function childCwd(explicit?: string): string | null {
  return explicit?.trim() || process.env.PI_SUBAGENT_CWD?.trim() || process.cwd() || null;
}

const blockSessions = new Map<string, string>();

function scopeArgs(blockId: string): string[] {
  const session = blockSessions.get(blockId) ?? process.env.REX_SESSION;
  return session ? ["-s", session] : [];
}

function blockArgs(blockId: string): string[] {
  return [...scopeArgs(blockId), "-b", blockId];
}

export function rememberBlock(blockId: string, sessionId: string): void {
  if (blockId && sessionId) blockSessions.set(blockId, sessionId);
}

function findSessionByLabel(label: string): string | null {
  const list = rexJsonOrNull<{
    sessions?: Array<{ session_id?: unknown; label?: unknown }>;
  }>(["ls", "--json"]);
  const hit = list?.sessions?.find(
    (entry) => entry?.label === label && typeof entry.session_id === "string" && entry.session_id,
  );
  return typeof hit?.session_id === "string" ? hit.session_id : null;
}

function rootBlockOf(sessionId: string): string | null {
  const info = rexJsonOrNull<{
    windows?: Array<{ layers?: Array<{ blocks?: Array<{ block_id?: unknown }> }> }>;
  }>(["session", "inspect", sessionId, "--json"]);
  const block = info?.windows?.[0]?.layers?.[0]?.blocks?.[0]?.block_id;
  return typeof block === "string" && block !== "" ? block : null;
}

export function createSession(
  label: string,
  cwd: string,
): { session: string; pane: string } | null {
  requireRex();
  const name = sanitizeLabel(label);

  const existing = findSessionByLabel(name);
  if (existing) {
    const pane = rootBlockOf(existing);
    if (pane) {
      rememberBlock(pane, existing);
      return { session: existing, pane };
    }
  }

  const out = rexSync(["new", name, "-c", cwd, "--window", name, "--json"]);
  let parsed: { session_id?: unknown; initial_windows?: Array<{ block_ids?: unknown }> };
  try {
    parsed = JSON.parse(out);
  } catch {
    return null;
  }
  const session = parsed?.session_id;
  const blocks = parsed?.initial_windows?.[0]?.block_ids;
  const pane = Array.isArray(blocks) ? blocks[0] : undefined;
  if (
    typeof session !== "string" ||
    session === "" ||
    typeof pane !== "string" ||
    pane === ""
  ) {
    return null;
  }
  rememberBlock(pane, session);
  return { session, pane };
}

const LAYER_W = 0.8;
const LAYER_H = 0.8;
const LAYER_BASE = 0.1;
const LAYER_STEP = 0;
const LAYER_STEPS = 6;

export type LayerMode = "minimized" | "normal" | "off";

function layerMode(explicit?: LayerMode): LayerMode {
  if (explicit) return explicit;
  const raw = process.env.PI_SUBAGENT_LAYER?.trim().toLowerCase();
  if (raw === "off" || raw === "none" || raw === "tab") return "off";
  if (raw === "normal" || raw === "open" || raw === "visible") return "normal";
  return "minimized";
}

function layerBoundsOverride(): { x: number; y: number; w: number; h: number } | null {
  const raw = process.env.PI_SUBAGENT_LAYER_BOUNDS?.trim();
  if (!raw) return null;
  const parts = raw.split(",").map((part) => Number(part.trim()));
  if (parts.length !== 4 || parts.some((part) => !Number.isFinite(part))) return null;
  const [x, y, w, h] = parts;
  if (x < 0 || y < 0 || w <= 0 || h <= 0 || x + w > 1 || y + h > 1) return null;
  return { x, y, w, h };
}

function layerStep(): number {
  const raw = Number(process.env.PI_SUBAGENT_LAYER_STEP?.trim());
  return Number.isFinite(raw) && raw >= 0 && raw < 1 ? raw : LAYER_STEP;
}

interface RexLayer {
  layer_id?: unknown;
  kind?: unknown;
  state?: unknown;
  bounds?: unknown;
  blocks?: Array<{ block_id?: unknown }>;
}

interface RexWindow {
  window_id?: unknown;
  layers?: RexLayer[];
}

interface RexView {
  active_window_id?: unknown;
  windows?: RexWindow[];
}

function viewOf(sessionId: string): RexView | null {
  return rexJsonOrNull<RexView>(["session", "inspect", sessionId, "--json"]);
}

function windowById(view: RexView | null, windowId: string): RexWindow | null {
  return (view?.windows ?? []).find((w) => w.window_id === windowId) ?? null;
}

function windowOfBlock(blockId: string): string | null {
  const session = blockSessions.get(blockId) ?? process.env.REX_SESSION?.trim();
  if (!session) return null;
  return windowHoldingBlock(session, blockId);
}

function windowHoldingBlock(session: string, blockId: string): string | null {
  for (const window of viewOf(session)?.windows ?? []) {
    for (const layer of window.layers ?? []) {
      if ((layer.blocks ?? []).some((block) => block.block_id === blockId)) {
        const id = window.window_id;
        return typeof id === "string" && id !== "" ? id : null;
      }
    }
  }
  return null;
}

function nextLayerBounds(view: RexView | null, windowId: string): {
  x: number;
  y: number;
  w: number;
  h: number;
} {
  const layers = windowById(view, windowId)?.layers ?? [];
  const floating = layers.filter((layer) => layer.kind === "floating").length;
  const step = layerStep() * (floating % LAYER_STEPS);
  return { x: LAYER_BASE + step, y: LAYER_BASE + step, w: LAYER_W, h: LAYER_H };
}

function layerOfBlock(
  blockId: string,
): { session: string; layerId: string; kind: string } | null {
  const session = blockSessions.get(blockId) ?? process.env.REX_SESSION?.trim();
  if (!session) return null;
  const windowId = windowHoldingBlock(session, blockId);
  if (!windowId) return null;
  const view = viewOf(session);
  for (const layer of windowById(view, windowId)?.layers ?? []) {
    const holds = (layer.blocks ?? []).some((block) => block.block_id === blockId);
    if (holds && typeof layer.layer_id === "string" && layer.layer_id !== "") {
      return {
        session,
        layerId: layer.layer_id,
        kind: typeof layer.kind === "string" ? layer.kind : "",
      };
    }
  }
  return null;
}

function closeFloatingLayer(blockId: string): boolean {
  const layer = layerOfBlock(blockId);
  if (!layer || layer.kind !== "floating") return false;
  try {
    rexSync([
      "api",
      "call",
      "session.close_layer",
      JSON.stringify({ session_id: layer.session, layer_id: layer.layerId }),
    ]);
    return true;
  } catch {
    return false;
  }
}

function floatingWindowFor(session: string, anchor: string | null): string | null {
  if (anchor) {
    const anchorSession = blockSessions.get(anchor) ?? process.env.REX_SESSION?.trim();
    if (anchorSession === session) {
      const windowId = windowHoldingBlock(session, anchor);
      if (windowId) return windowId;
    }
  }
  const first = (viewOf(session)?.windows ?? [])[0];
  const id = first?.window_id;
  return typeof id === "string" && id !== "" ? id : null;
}

function createFloatingLayer(
  session: string,
  windowId: string,
  label: string,
  cwd: string | null,
  mode: LayerMode,
  fixedBounds: { x: number; y: number; w: number; h: number } | null,
): string | null {
  const bounds = fixedBounds ?? nextLayerBounds(viewOf(session), windowId);
  const block: Record<string, unknown> = {
    flavor: "com.superlogical.terminal.shell",
    label,
  };
  if (cwd) block.options = { cwd };
  try {
    const out = rexSync([
      "api",
      "call",
      "session.new_layer",
      JSON.stringify({
        session_id: session,
        window_id: windowId,
        bounds,
        focus: false,
        layout: { block },
      }),
    ]);
    const parsed = JSON.parse(out) as { block_ids?: unknown; layer_id?: unknown };
    const created = Array.isArray(parsed.block_ids) ? parsed.block_ids[0] : undefined;
    if (typeof created !== "string" || created === "") return null;
    const layerId = parsed.layer_id;
    if (mode === "minimized" && typeof layerId === "string" && layerId !== "") {
      try {
        rexSync([
          "api",
          "call",
          "session.set_layer_state",
          JSON.stringify({ session_id: session, layer_id: layerId, state: "minimized" }),
        ]);
      } catch {
      }
    }
    return created;
  } catch {
    return null;
  }
}

function createTabSurface(name: string, options?: SurfaceOptions): string {
  const label = `π ${sanitizeLabel(name)}`;
  const session = childSessionId(options?.session);
  const cwd = childCwd(options?.cwd);
  const args = ["window", "new"];
  if (session) args.push("-s", session);
  args.push(label, "--focus=false", "--json");
  if (cwd) args.push("-c", cwd);
  const out = rexSync(args);
  const created = parseCreated(out);
  if (!created) {
    throw new Error(`Unexpected rex window new output: ${out.slice(0, 200)}`);
  }
  if (session) rememberBlock(created, session);
  return created;
}

export function createSurface(name: string, options?: SurfaceOptions): string {
  requireRex();
  const label = `π ${sanitizeLabel(name)}`;
  const session = childSessionId(options?.session);
  const cwd = childCwd(options?.cwd);
  const anchor = options?.anchor ?? process.env.REX_BLOCK?.trim() ?? null;
  const mode = layerMode(options?.layer);
  const fixedBounds = options?.bounds ?? layerBoundsOverride();

  if (session && mode !== "off") {
    const windowId = floatingWindowFor(session, anchor && anchor !== "" ? anchor : null);
    if (windowId) {
      const created = createFloatingLayer(session, windowId, label, cwd, mode, fixedBounds);
      if (created) {
        rememberBlock(created, session);
        return created;
      }
    }
  }

  return createTabSurface(name, options);
}

export function createSurfaceSplit(
  name: string,
  direction: "left" | "right" | "up" | "down",
  fromSurface?: string,
  options?: SurfaceOptions,
): string {
  void name;
  requireRex();
  const anchor = fromSurface ?? process.env.REX_BLOCK;
  const scope = anchor ? scopeArgs(anchor) : childSessionArgs(options?.session);
  const args = ["split", ...scope];
  if (anchor) args.push("-b", anchor);
  args.push(`--split=${direction}`, "--focus=false", "--json");
  const out = rexSync(args);
  const created = parseCreated(out);
  if (!created) {
    throw new Error(`Unexpected rex split output: ${out.slice(0, 200)}`);
  }
  const session = scope[1];
  if (session) rememberBlock(created, session);
  return created;
}

function parseCreated(out: string): string | null {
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

function sanitizeLabel(name: string): string {
  const cleaned = name.replace(/[\u0000-\u001f\u007f]+/g, " ").trim();
  if (!cleaned) return "subagent";
  return cleaned.length > 60 ? cleaned.slice(0, 60) : cleaned;
}

export function sendCommand(surface: string, command: string): void {
  requireRex();
  rexSync(["send", ...blockArgs(surface), "--", command]);
  rexSync(["send-key", ...blockArgs(surface), "enter"]);
}

export function sendLongCommand(
  surface: string,
  command: string,
  options?: { scriptPath?: string; scriptPreamble?: string },
): string {
  const scriptPath =
    options?.scriptPath ??
    join(
      tmpdir(),
      "pi-subagent-scripts",
      `cmd-${Date.now()}-${Math.random().toString(16).slice(2, 8)}.sh`,
    );
  mkdirSync(dirname(scriptPath), { recursive: true });

  const scriptParts = ["#!/bin/bash"];
  if (options?.scriptPreamble) {
    scriptParts.push(options.scriptPreamble.trimEnd());
  }
  scriptParts.push(command);

  writeFileSync(scriptPath, scriptParts.join("\n") + "\n", { mode: 0o755 });
  sendCommand(surface, `bash --norc --noprofile -i -c ${shellEscape(`. ${scriptPath}`)}`);
  return scriptPath;
}

function tailLines(text: string, lines: number): string {
  const all = text.split("\n");
  const keep = Math.max(1, lines);
  return all.slice(Math.max(0, all.length - keep)).join("\n");
}

export function readScreen(surface: string, lines = 50): string {
  requireRex();
  const out = rexSync(["capture", ...blockArgs(surface), "--trim", "--unwrap"]);
  return tailLines(out, lines);
}

export async function readScreenAsync(surface: string, lines = 50): Promise<string> {
  requireRex();
  const out = await rexAsync(["capture", ...blockArgs(surface), "--trim", "--unwrap"]);
  return tailLines(out, lines);
}

async function readProgramState(
  blockId: string,
  signal?: AbortSignal,
): Promise<string | null> {
  try {
    const { stdout } = await execFileAsync(
      "rex",
      ["block", "call", ...blockArgs(blockId), "program_status"],
      { encoding: "utf8", signal, maxBuffer: 8 * 1024 * 1024 },
    );
    const trimmed = stdout.trim();
    if (!trimmed) return null;
    const records =
      (JSON.parse(trimmed) as { records?: Array<{ app?: string; state?: string }> })
        .records ?? [];
    return records.find((record) => record.app === "pi")?.state ?? null;
  } catch {
    return null;
  }
}

export async function waitForAgentReady(
  surface: string,
  signal?: AbortSignal,
  timeoutMs = 30_000,
): Promise<void> {
  requireRex();
  const deadline = Date.now() + timeoutMs;

  while (Date.now() < deadline) {
    signal?.throwIfAborted();
    const state = await readProgramState(surface, signal);
    if (state === "idle" || state === "done") return;
    if (state === "blocked") {
      throw new Error(`Subagent in ${surface} was blocked during startup`);
    }
    const screen = await readScreenAsync(surface, 5);
    const exited = screen.match(/__SUBAGENT_DONE_(\d+)__/);
    if (exited) {
      throw new Error(
        `Subagent in ${surface} exited with code ${exited[1]} before becoming ready`,
      );
    }
    await new Promise((resolve) => setTimeout(resolve, 150));
  }

  throw new Error(`Timed out waiting for subagent in ${surface} to become ready`);
}

export function sendAgentPrompt(surface: string, prompt: string): void {
  requireRex();
  const pasted = `\u001b[200~${prompt.replaceAll("\u001b[201~", "")}\u001b[201~`;
  rexSync(["send", ...blockArgs(surface), "--", pasted]);
  rexSync(["send-key", ...blockArgs(surface), "enter"]);
}

export function closeSurface(surface: string): void {
  requireRex();
  if (closeFloatingLayer(surface)) return;
  rexSync(["block", "close", ...scopeArgs(surface), surface]);
}

function isTiledRoot(blockId: string): boolean {
  const session = blockSessions.get(blockId) ?? process.env.REX_SESSION?.trim();
  if (!session) return false;
  const windowId = windowOfBlock(blockId);
  if (!windowId) return false;
  const tiled = (windowById(viewOf(session), windowId)?.layers ?? []).find(
    (layer) => layer.kind === "tiled",
  );
  const blocks = tiled?.blocks ?? [];
  return blocks.length === 1 && blocks[0]?.block_id === blockId;
}

export function closeTabForPane(blockId: string): void {
  const layer = layerOfBlock(blockId);
  if (layer?.kind === "floating") {
    if (closeFloatingLayer(blockId)) return;
    try {
      rexSync(["block", "close", ...scopeArgs(blockId), blockId]);
    } catch {}
    return;
  }
  const inspected = rexJsonOrNull<{ block?: { window_id?: string } }>([
    "block",
    "inspect",
    ...scopeArgs(blockId),
    blockId,
    "--json",
  ]);
  const windowId = inspected?.block?.window_id;
  if (typeof windowId === "string" && windowId !== "" && isTiledRoot(blockId)) {
    try {
      rexSync(["window", "close", ...scopeArgs(blockId), windowId]);
      return;
    } catch {}
  }
  try {
    rexSync(["block", "close", ...scopeArgs(blockId), blockId]);
  } catch {}
}

export interface PaneAgentProbe {
  paneExists: boolean;
  agentAlive: boolean | null;
}

interface RexProcessInfo {
  foreground?: { name?: string; argv0?: string; path?: string; cwd?: string } | null;
  ancestors?: Array<{ name?: string; argv0?: string; path?: string; cwd?: string }>;
  last_exit?: number | null;
}

async function readProcessInfo(
  blockId: string,
  signal?: AbortSignal,
): Promise<RexProcessInfo | null> {
  try {
    const { stdout } = await execFileAsync(
      "rex",
      ["block", "call", ...blockArgs(blockId), "process"],
      { encoding: "utf8", signal, maxBuffer: 8 * 1024 * 1024 },
    );
    const trimmed = stdout.trim();
    if (!trimmed) return null;
    return JSON.parse(trimmed) as RexProcessInfo;
  } catch {
    return null;
  }
}

function toProcessList(info: RexProcessInfo): Array<{ name?: string; argv?: string[] }> {
  const entries = [info.foreground, ...(info.ancestors ?? [])].filter(
    (entry): entry is { name?: string; argv0?: string; path?: string } => !!entry,
  );
  return entries.map((entry) => {
    const program = entry.argv0 ?? entry.path ?? entry.name ?? "";
    return { name: entry.name, argv: program ? [program] : [] };
  });
}

async function blockExists(blockId: string, signal?: AbortSignal): Promise<boolean> {
  try {
    await execFileAsync("rex", ["block", "inspect", ...scopeArgs(blockId), blockId, "--json"], {
      encoding: "utf8",
      signal,
      maxBuffer: 8 * 1024 * 1024,
    });
    return true;
  } catch {
    return false;
  }
}

export async function probePaneAgent(
  blockId: string,
  signal?: AbortSignal,
): Promise<PaneAgentProbe> {
  const info = await readProcessInfo(blockId, signal);
  if (info === null) {
    const exists = await blockExists(blockId, signal);
    return { paneExists: exists, agentAlive: null };
  }
  const processes = toProcessList(info);
  if (processes.length === 0) return { paneExists: true, agentAlive: null };
  return { paneExists: true, agentAlive: processes.some(isPiForegroundProcess) };
}

function realDir(path: string): string | null {
  try {
    return realpathSync(path);
  } catch {
    return null;
  }
}

export function assertAdoptablePane(paneId: string, expectCwd: string): void {
  requireRex();
  if (paneId === process.env.REX_BLOCK) {
    throw new Error("Refusing to adopt the parent session's own block as a subagent surface");
  }
  const info = rexJsonOrNull<RexProcessInfo>([
    "block",
    "call",
    ...blockArgs(paneId),
    "process",
  ]);
  if (!info) {
    throw new Error(`Pane ${paneId} does not exist (rex block call returned no process)`);
  }
  const foreground = info.foreground;
  const program = foreground?.argv0 ?? foreground?.name ?? "";
  if (program === "pi") {
    throw new Error(`Refusing to adopt ${paneId}: pi is already running there`);
  }
  const cwd = foreground?.cwd;
  if (typeof cwd === "string" && cwd !== "" && expectCwd) {
    const actual = realDir(cwd);
    const expected = realDir(expectCwd);
    if (actual && expected && actual !== expected) {
      throw new Error(
        `Refusing to adopt ${paneId}: its shell runs in ${actual}, not ${expected}`,
      );
    }
  }
}

async function blockForegroundProcessesAsync(
  blockId: string,
  signal?: AbortSignal,
): Promise<Array<{ name?: string; argv?: string[] }> | null> {
  const info = await readProcessInfo(blockId, signal);
  if (info === null) return null;
  const processes = toProcessList(info);
  return processes.length > 0 ? processes : null;
}

export const __pollForExitTest__ = {
  interpretExitSidecar,
  updateAgentLiveness,
  isPiForegroundProcess,
  tailLines,
  toProcessList,
};

export async function pollForExit(
  surface: string,
  signal: AbortSignal,
  options: {
    interval?: number;
    sessionFile?: string;
    sentinelFile?: string;
    onTick?: (elapsed: number) => void;
    maxWaitMs?: number;
    startupGraceMs?: number;
    processInfoFailLimit?: number;
  },
): Promise<PollResult> {
  const start = Date.now();
  const bounds = getSubagentPollBounds({
    pollMs: options.interval,
    maxWaitMs: options.maxWaitMs,
    startupGraceMs: options.startupGraceMs,
    processInfoFailLimit: options.processInfoFailLimit,
  });
  const deadline = start + bounds.maxWaitMs;
  let seenAgentProcess = false;
  let consecutiveReadFails = 0;

  for (;;) {
    if (signal.aborted) {
      throw new Error("Aborted while waiting for subagent to finish");
    }

    if (Date.now() >= deadline) {
      const sidecar = readExitSidecar(options.sessionFile);
      if (sidecar) return sidecar;
      if (options.sentinelFile) {
        try {
          if (existsSync(options.sentinelFile)) return { reason: "sentinel", exitCode: 0 };
        } catch {}
      }
      try {
        const screen = await readScreenAsync(surface, 5);
        const match = screen.match(/__SUBAGENT_DONE_(\d+)__/);
        if (match) return { reason: "sentinel", exitCode: parseInt(match[1], 10) };
      } catch {
        return { reason: "killed", exitCode: 130 };
      }
      return { reason: "timeout", exitCode: null };
    }

    const sidecar = readExitSidecar(options.sessionFile);
    if (sidecar) return sidecar;

    if (options.sentinelFile) {
      try {
        if (existsSync(options.sentinelFile)) {
          return { reason: "sentinel", exitCode: 0 };
        }
      } catch {}
    }

    try {
      const screen = await readScreenAsync(surface, 5);
      const match = screen.match(/__SUBAGENT_DONE_(\d+)__/);
      if (match) {
        return { reason: "sentinel", exitCode: parseInt(match[1], 10) };
      }
    } catch {
      return readExitSidecar(options.sessionFile) ?? { reason: "killed", exitCode: 130 };
    }

    const processes = await blockForegroundProcessesAsync(surface, signal);
    if (processes === null) {
      consecutiveReadFails++;
      if (consecutiveReadFails >= bounds.processInfoFailLimit) {
        if (!(await blockExists(surface, signal))) {
          return readExitSidecar(options.sessionFile) ?? { reason: "killed", exitCode: 130 };
        }
      }
    } else {
      consecutiveReadFails = 0;
      const liveness = updateAgentLiveness(seenAgentProcess, processes);
      seenAgentProcess = liveness.seenAgent;
      if (liveness.agentGone) {
        return { reason: "agent-gone", exitCode: 0 };
      }
      if (!seenAgentProcess && Date.now() - start >= bounds.startupGraceMs) {
        return { reason: "no-agent", exitCode: null };
      }
    }

    const elapsed = Math.floor((Date.now() - start) / 1000);
    options.onTick?.(elapsed);

    await new Promise<void>((resolve, reject) => {
      if (signal.aborted) return reject(new Error("Aborted"));
      const timer = setTimeout(() => {
        signal.removeEventListener("abort", onAbort);
        resolve();
      }, bounds.pollMs);
      function onAbort() {
        clearTimeout(timer);
        reject(new Error("Aborted"));
      }
      signal.addEventListener("abort", onAbort, { once: true });
    });
  }
}
