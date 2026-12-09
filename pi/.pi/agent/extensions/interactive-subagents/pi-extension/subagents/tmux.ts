import { execFile, execFileSync } from "node:child_process";
import { promisify } from "node:util";
import { existsSync, readFileSync, rmSync, writeFileSync, mkdirSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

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

export function isTmuxAvailable(): boolean {
  return !!process.env.TMUX && hasCommand("tmux");
}

export function isMuxAvailable(): boolean {
  return isTmuxAvailable();
}

export function muxSetupHint(): string {
  return "Start pi inside tmux (`tmux new -A -s pi 'pi'`).";
}

function requireTmux(): void {
  if (!isTmuxAvailable()) {
    throw new Error(`tmux is required for subagents. ${muxSetupHint()}`);
  }
}

export function shellEscape(s: string): string {
  return "'" + s.replace(/'/g, "'\\''") + "'";
}

const SUBAGENT_TMUX_LAYOUT = "even-horizontal";

let rebalanceTimer: ReturnType<typeof setTimeout> | null = null;

function rebalanceSurfaces(hintPane?: string): void {
  const target = process.env.TMUX_PANE ?? hintPane;
  if (!target) return;
  if (rebalanceTimer) clearTimeout(rebalanceTimer);
  rebalanceTimer = setTimeout(() => {
    rebalanceTimer = null;
    try {
      execFileSync("tmux", ["select-layout", "-t", target, SUBAGENT_TMUX_LAYOUT], {
        encoding: "utf8",
        stdio: ["pipe", "pipe", "pipe"],
      });
    } catch {
    }
  }, 120);
}

export interface SurfaceOptions {
  session?: string;
  cwd?: string;
  anchor?: string;
  layer?: "minimized" | "normal" | "off";
  bounds?: { x: number; y: number; w: number; h: number };
}

export function createSurface(name: string, options?: SurfaceOptions): string {
  void name;
  void options;
  return createSurfaceSplit(name, "right", process.env.TMUX_PANE);
}

export function createSurfaceSplit(
  name: string,
  direction: "left" | "right" | "up" | "down",
  fromSurface?: string,
  options?: SurfaceOptions,
): string {
  void name;
  void options;
  requireTmux();

  const args = ["split-window", "-d"];
  if (direction === "left" || direction === "right") {
    args.push("-h");
  } else {
    args.push("-v");
  }
  if (direction === "left" || direction === "up") {
    args.push("-b");
  }
  if (fromSurface) {
    args.push("-t", fromSurface);
  }
  args.push("-P", "-F", "#{pane_id}");

  const pane = execFileSync("tmux", args, {
    encoding: "utf8",
    stdio: ["pipe", "pipe", "pipe"],
  }).trim();
  if (!pane.startsWith("%")) {
    throw new Error(`Unexpected tmux split-window output: ${pane}`);
  }

  rebalanceSurfaces(pane);
  return pane;
}

export function sendCommand(surface: string, command: string): void {
  requireTmux();
  execFileSync("tmux", ["send-keys", "-t", surface, "-l", command], {
    encoding: "utf8",
    stdio: ["pipe", "pipe", "pipe"],
  });
  execFileSync("tmux", ["send-keys", "-t", surface, "Enter"], {
    encoding: "utf8",
    stdio: ["pipe", "pipe", "pipe"],
  });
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

  writeFileSync(scriptPath, scriptParts.join("\n") + "\n", {
    mode: 0o755,
  });
  sendCommand(surface, `bash ${shellEscape(scriptPath)}`);
  return scriptPath;
}

export function readScreen(surface: string, lines = 50): string {
  requireTmux();
  return execFileSync(
    "tmux",
    ["capture-pane", "-p", "-t", surface, "-S", `-${Math.max(1, lines)}`],
    {
      encoding: "utf8",
      stdio: ["pipe", "pipe", "pipe"],
    },
  );
}

export async function readScreenAsync(surface: string, lines = 50): Promise<string> {
  requireTmux();
  const { stdout } = await execFileAsync(
    "tmux",
    ["capture-pane", "-p", "-t", surface, "-S", `-${Math.max(1, lines)}`],
    { encoding: "utf8" },
  );
  return stdout;
}

export function closeSurface(surface: string): void {
  requireTmux();
  execFileSync("tmux", ["kill-pane", "-t", surface], {
    encoding: "utf8",
    stdio: ["pipe", "pipe", "pipe"],
  });
  rebalanceSurfaces();
}

export function closeTabForPane(paneId: string): void {
  try {
    const windowId = execFileSync(
      "tmux",
      ["list-panes", "-t", paneId, "-F", "#{window_id}"],
      { encoding: "utf8", stdio: ["pipe", "pipe", "pipe"] },
    ).trim();
    if (windowId) {
      execFileSync("tmux", ["kill-window", "-t", windowId], {
        encoding: "utf8",
        stdio: ["pipe", "pipe", "pipe"],
      });
      return;
    }
  } catch {}
  try {
    execFileSync("tmux", ["kill-pane", "-t", paneId], {
      encoding: "utf8",
      stdio: ["pipe", "pipe", "pipe"],
    });
  } catch {}
}

export const DEFAULT_SUBAGENT_POLL_MS = 1000;
export const DEFAULT_SUBAGENT_MAX_WAIT_MS = 30 * 60_000;
export const DEFAULT_SUBAGENT_STALL_MS = 20 * 60_000;
export const DEFAULT_SUBAGENT_STARTUP_GRACE_MS = 60_000;
export const DEFAULT_SUBAGENT_PROCINFO_FAIL_LIMIT = 3;

function envMs(name: string, fallback: number): number {
  const raw = process.env[name]?.trim();
  const parsed = raw ? Number.parseInt(raw, 10) : Number.NaN;
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

export function getSubagentStallMs(override?: number): number {
  return override ?? envMs("PI_SUBAGENT_STALL_MS", DEFAULT_SUBAGENT_STALL_MS);
}

export interface PollResult {
  reason:
    | "done"
    | "sentinel"
    | "error"
    | "killed"
    | "agent-gone"
    | "no-agent"
    | "timeout"
    | "stalled";
  exitCode: number | null;
  errorMessage?: string;
}

export interface SubagentPollBounds {
  pollMs: number;
  maxWaitMs: number;
  startupGraceMs: number;
  processInfoFailLimit: number;
}

export function getSubagentPollBounds(
  overrides?: Partial<SubagentPollBounds>,
): SubagentPollBounds {
  return {
    pollMs: overrides?.pollMs ?? envMs("PI_SUBAGENT_POLL_MS", DEFAULT_SUBAGENT_POLL_MS),
    maxWaitMs:
      overrides?.maxWaitMs ?? envMs("PI_SUBAGENT_MAX_WAIT_MS", DEFAULT_SUBAGENT_MAX_WAIT_MS),
    startupGraceMs:
      overrides?.startupGraceMs ??
      envMs("PI_SUBAGENT_STARTUP_GRACE_MS", DEFAULT_SUBAGENT_STARTUP_GRACE_MS),
    processInfoFailLimit:
      overrides?.processInfoFailLimit ??
      envMs("PI_SUBAGENT_PROCINFO_FAIL_LIMIT", DEFAULT_SUBAGENT_PROCINFO_FAIL_LIMIT),
  };
}

export function interpretExitSidecar(data: any): PollResult {
  if (data?.type === "error") {
    const errorMessage =
      typeof data.errorMessage === "string" && data.errorMessage.trim() !== ""
        ? data.errorMessage
        : "Subagent exited with stopReason=error (no errorMessage in sidecar).";
    return { reason: "error", exitCode: 1, errorMessage };
  }
  return { reason: "done", exitCode: 0 };
}

export function readExitSidecar(sessionFile?: string): PollResult | null {
  if (!sessionFile) return null;
  try {
    const exitFile = `${sessionFile}.exit`;
    if (!existsSync(exitFile)) return null;
    const data = JSON.parse(readFileSync(exitFile, "utf-8"));
    rmSync(exitFile, { force: true });
    return interpretExitSidecar(data);
  } catch {
    return null;
  }
}

function paneKilledResult(): PollResult {
  return { reason: "killed", exitCode: 130 };
}

function agentGoneResult(): PollResult {
  return { reason: "agent-gone", exitCode: 0 };
}

function noAgentResult(): PollResult {
  return { reason: "no-agent", exitCode: null };
}

function timeoutResult(): PollResult {
  return { reason: "timeout", exitCode: null };
}

function stallResult(): PollResult {
  return { reason: "stalled", exitCode: null };
}

export interface PaneAgentProbe {
  paneExists: boolean;
  agentAlive: boolean | null;
}

export async function probePaneAgent(
  paneId: string,
  signal?: AbortSignal,
): Promise<PaneAgentProbe> {
  let panePid = 0;
  try {
    const { stdout } = await execFileAsync(
      "tmux",
      ["display-message", "-p", "-t", paneId, "#{pane_pid}"],
      { encoding: "utf8", signal },
    );
    panePid = Number.parseInt(stdout.trim(), 10);
  } catch {
    return { paneExists: false, agentAlive: null };
  }
  if (!Number.isFinite(panePid) || panePid <= 0) {
    return { paneExists: false, agentAlive: null };
  }
  const processes = await paneForegroundProcessesAsync(paneId, signal);
  if (processes === null) return { paneExists: true, agentAlive: null };
  return { paneExists: true, agentAlive: processes.some(isPiForegroundProcess) };
}

export function isPiForegroundProcess(proc: { name?: string; argv?: string[] }): boolean {
  const argv0 = proc?.argv?.[0];
  const base = typeof argv0 === "string" ? argv0.replace(/^.*[\/\\]/, "") : "";
  return proc?.name === "pi" || base === "pi";
}

export function updateAgentLiveness(
  seenAgent: boolean,
  processes: Array<{ name?: string; argv?: string[] }> | null,
): { seenAgent: boolean; agentGone: boolean } {
  if (processes === null) return { seenAgent, agentGone: false };
  if (processes.some((proc) => isPiForegroundProcess(proc))) {
    return { seenAgent: true, agentGone: false };
  }
  return { seenAgent, agentGone: seenAgent };
}

async function paneForegroundProcessesAsync(
  paneId: string,
  signal?: AbortSignal,
): Promise<Array<{ name?: string; argv?: string[] }> | null> {
  try {
    const { stdout } = await execFileAsync(
      "tmux",
      ["display-message", "-p", "-t", paneId, "#{pane_pid}"],
      { encoding: "utf8", signal },
    );
    const panePid = Number.parseInt(stdout.trim(), 10);
    if (!Number.isFinite(panePid) || panePid <= 0) return null;
    const { stdout: psOut } = await execFileAsync(
      "ps",
      ["-eo", "pid=,ppid=,args="],
      { encoding: "utf8", signal },
    );
    interface PsProc {
      pid: number;
      ppid: number;
      argv: string[];
    }
    const procs: PsProc[] = [];
    for (const line of psOut.split("\n")) {
      const trimmed = line.trim();
      if (!trimmed) continue;
      const pid = Number.parseInt(trimmed, 10);
      if (!Number.isFinite(pid)) continue;
      const afterPid = trimmed.slice(String(pid).length).trimStart();
      const ppid = Number.parseInt(afterPid, 10);
      if (!Number.isFinite(ppid)) continue;
      const args = afterPid.slice(String(ppid).length).trim();
      if (!args) continue;
      procs.push({ pid, ppid, argv: args.split(/\s+/) });
    }
    const byParent = new Map<number, PsProc[]>();
    for (const proc of procs) {
      const siblings = byParent.get(proc.ppid);
      if (siblings) siblings.push(proc);
      else byParent.set(proc.ppid, [proc]);
    }
    const foreground: Array<{ name?: string; argv?: string[] }> = [];
    const queue: PsProc[] = procs.filter((proc) => proc.pid === panePid);
    while (queue.length > 0) {
      const proc = queue.shift()!;
      foreground.push({ name: proc.argv[0]?.replace(/^.*[\/\\]/, ""), argv: proc.argv });
      queue.push(...(byParent.get(proc.pid) ?? []));
    }
    return foreground.length > 0 ? foreground : null;
  } catch {
    return null;
  }
}

async function paneExistsAsync(paneId: string, signal?: AbortSignal): Promise<boolean> {
  try {
    await execFileAsync(
      "tmux",
      ["display-message", "-p", "-t", paneId, "#{pane_id}"],
      { encoding: "utf8", signal },
    );
    return true;
  } catch {
    return false;
  }
}

export const __pollForExitTest__ = {
  interpretExitSidecar,
  paneKilledResult,
  agentGoneResult,
  noAgentResult,
  timeoutResult,
  stallResult,
  updateAgentLiveness,
  isPiForegroundProcess,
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
    stallMs?: number;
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

  const stallMs =
    options.stallMs === undefined ? null : Math.max(0, getSubagentStallMs(options.stallMs));
  let stallSize = -1;
  let stallMtimeMs = -1;
  let lastTranscriptChangeAt = start;
  const readTranscriptChange = () => {
    if (!options.sessionFile) return;
    try {
      const st = statSync(options.sessionFile);
      if (st.size !== stallSize || st.mtimeMs !== stallMtimeMs) {
        stallSize = st.size;
        stallMtimeMs = st.mtimeMs;
        lastTranscriptChangeAt = Date.now();
      }
    } catch {}
  };

  for (;;) {
    if (signal.aborted) {
      throw new Error("Aborted while waiting for subagent to finish");
    }

    if (stallMs !== null) readTranscriptChange();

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
        return paneKilledResult();
      }
      return timeoutResult();
    }

    if (stallMs !== null && Date.now() - lastTranscriptChangeAt >= stallMs) {
      return stallResult();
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
      return readExitSidecar(options.sessionFile) ?? paneKilledResult();
    }

    const processes = await paneForegroundProcessesAsync(surface, signal);
    if (processes === null) {
      consecutiveReadFails++;
      if (consecutiveReadFails >= bounds.processInfoFailLimit) {
        if (!(await paneExistsAsync(surface, signal))) {
          return readExitSidecar(options.sessionFile) ?? paneKilledResult();
        }
      }
    } else {
      consecutiveReadFails = 0;
      const liveness = updateAgentLiveness(seenAgentProcess, processes);
      seenAgentProcess = liveness.seenAgent;
      if (liveness.agentGone) {
        return agentGoneResult();
      }
      if (
        !seenAgentProcess &&
        Date.now() - start >= bounds.startupGraceMs
      ) {
        return noAgentResult();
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
