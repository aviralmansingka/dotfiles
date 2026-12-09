import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { defineTool, keyHint } from "@earendil-works/pi-coding-agent";
import { Type, type Static } from "@earendil-works/pi-ai";
import { Box, Text, truncateToWidth, visibleWidth } from "@earendil-works/pi-tui";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  readdirSync,
  readFileSync,
  writeFileSync,
  existsSync,
  mkdirSync,
  copyFileSync,
  unlinkSync,
  statSync,
} from "node:fs";
import { homedir } from "node:os";
import { setTimeout as sleep } from "node:timers/promises";
import {
  isMuxAvailable,
  muxSetupHint,
  activeSurface,
  withNewSurface,
  sendCommand,
  sendLongCommand,
  pollForExit,
  getSubagentPollBounds,
  getSubagentStallMs,
  closeSurface,
  closeTabForPane,
  assertAdoptablePane,
  createWorktreeSession,
  probePaneAgent,
  shellEscape,
  readScreen,
  type PollResult,
} from "./surface.ts";

import {
  countSessionEntryLines,
  findLastAssistantMessage,
  getNewEntries,
  getSessionId,
  readNameRegistry,
  readSubagentLoadout,
  registerName,
  resolveNameInRegistry,
  updateNameRegistryEntry,
  seedSubagentSessionFile,
  summarizeSessionStats,
  uniqueSubagentName,
  writeSubagentLoadout,
  type SessionStats,
  type SubagentLoadout,
} from "./session.ts";
import {
  type StatusSnapshot,
  type SubagentStatusState,
  advanceStatusState,
  capStatusLines,
  classifyStatus,
  createStatusState,
  forceStatusAfterInterrupt,
  formatStatusAggregate,
  formatTransitionLine,
  observeStatus,
  loadStatusConfig,
} from "./status.ts";
import {
  getSubagentActivityFile,
  readSubagentActivityFile,
  type ActivityReadResult,
  type SubagentActivityState,
} from "./activity.ts";
import {
  agentIsolationArgs,
  loadAgentDefaultsFromPaths,
  parseAgentDefinition,
} from "./agent-definitions.mjs";
import { encodeSubagentInitialPrompt } from "./initial-prompt.ts";
import { missionLaunchConfig } from "./mission-launch.mjs";
import {
  configuredMcpServerNames,
  isMcpAdapterEnabled,
  liveMcpConfigPaths,
  mcpAdapterToolNames,
} from "./mcp-tool-names.mjs";

const SUBAGENTS_DIR = dirname(fileURLToPath(import.meta.url));

const WIDGET_INTERVAL_KEY = Symbol.for("pi-subagents/widget-interval");
const STATUS_INTERVAL_KEY = Symbol.for("pi-subagents/status-interval");
const POLL_ABORT_KEY = Symbol.for("pi-subagents/poll-abort-controller");
const WATCHDOG_INTERVAL_KEY = Symbol.for("pi-subagents/watchdog-interval");

{
  const prevInterval = (globalThis as any)[WIDGET_INTERVAL_KEY];
  if (prevInterval) {
    clearInterval(prevInterval);
    (globalThis as any)[WIDGET_INTERVAL_KEY] = null;
  }
  const prevStatusInterval = (globalThis as any)[STATUS_INTERVAL_KEY];
  if (prevStatusInterval) {
    clearInterval(prevStatusInterval);
    (globalThis as any)[STATUS_INTERVAL_KEY] = null;
  }
  const prevWatchdogInterval = (globalThis as any)[WATCHDOG_INTERVAL_KEY];
  if (prevWatchdogInterval) {
    clearInterval(prevWatchdogInterval);
    (globalThis as any)[WATCHDOG_INTERVAL_KEY] = null;
  }
  const prevAbort = (globalThis as any)[POLL_ABORT_KEY] as AbortController | undefined;
  if (prevAbort) prevAbort.abort();
  (globalThis as any)[POLL_ABORT_KEY] = new AbortController();
}

function getModuleAbortSignal(): AbortSignal {
  return ((globalThis as any)[POLL_ABORT_KEY] as AbortController).signal;
}

function withModuleAbort(signal?: AbortSignal): AbortSignal {
  const moduleSignal = getModuleAbortSignal();
  return signal ? AbortSignal.any([signal, moduleSignal]) : moduleSignal;
}

const SubagentParams = Type.Object({
  agent: Type.String({
    description:
      "Which agent to spawn (e.g. 'worker', 'scout', 'researcher'). This loads the agent's " +
      "fixed profile — its model, tool loadout, and system prompt. Must be one of the available agents.",
  }),
  task: Type.String({ description: "Task/prompt for the sub-agent" }),
  name: Type.Optional(
    Type.String({
      description:
        "Optional cosmetic label for the subagent's Rex tab or tmux pane and widget row. Defaults to the agent name. " +
        "Has no effect on which agent runs — use `agent` for that.",
    }),
  ),
  model: Type.Optional(Type.String({ description: "Model override (overrides agent default)" })),
  cwd: Type.Optional(
    Type.String({
      description:
        "Working directory for the sub-agent. The agent starts in this folder and picks up its local .pi/ config, CLAUDE.md, skills, and extensions. Use for role-specific subfolders.",
    }),
  ),
  session: Type.Optional(
    Type.String({
      description:
        "Rex session label or id for the child surface. Defaults to this session, which keeps a mission captain's troopers floating in its own window. Pass it only to put children in a different session.",
    }),
  ),
});

type SubagentSessionMode = "standalone" | "lineage-only" | "fork";

interface AgentDefaults {
  model?: string;
  tools?: string;
  skills?: string;
  thinking?: string;
  subagentAgents?: string[];
  autoExit?: boolean;
  interactive?: boolean;
  systemPromptMode?: "append" | "replace";
  sessionMode?: SubagentSessionMode;
  agentDir?: "parent";
  cwd?: string;
  cli?: string;
  body?: string;
  disableModelInvocation?: boolean;
}

type AgentSource = "package" | "global" | "project";

interface AgentDefinition extends AgentDefaults {
  name: string;
  description?: string;
  disableModelInvocation: boolean;
}

interface ListedAgentDefinition extends AgentDefinition {
  source: AgentSource;
}

const SPAWNING_TOOLS = [
  "subagent",
  "subagent_message",
  "subagents_list",
] as const;

const BUILTIN_TOOLS = new Set(["read", "write", "edit", "bash", "grep", "find", "ls", "codemode"]);

function getAgentConfigDir(): string {
  return process.env.PI_CODING_AGENT_DIR ?? join(homedir(), ".pi", "agent");
}

const EXTRA_TOOL_EXTENSIONS = new Map<string, string>();

export function registerToolExtension(name: string, extensionPath: string): void {
  if (BUILTIN_TOOLS.has(name)) {
    throw new Error(`Cannot register custom tool "${name}": shadows a built-in pi tool`);
  }
  if ((SPAWNING_TOOLS as readonly string[]).includes(name)) {
    throw new Error(`Cannot register custom tool "${name}": shadows a spawning tool`);
  }
  const existing = EXTRA_TOOL_EXTENSIONS.get(name);
  if (existing === extensionPath) return;
  if (existing !== undefined) {
    throw new Error(
      `Tool extension already registered for "${name}": ${existing} (refusing to overwrite with ${extensionPath})`,
    );
  }
  EXTRA_TOOL_EXTENSIONS.set(name, extensionPath);
}

(globalThis as any).__pi_interactive_subagents = {
  registerToolExtension,
};

function getToolExtensionPath(tool: string): string | undefined {
  if (BUILTIN_TOOLS.has(tool)) return undefined;
  if ((SPAWNING_TOOLS as readonly string[]).includes(tool)) {
    return fileURLToPath(import.meta.url);
  }
  const registered = latestPi?.getAllTools().find((info) => info.name === tool);
  const registeredPath = registered && !registered.sourceInfo.path.startsWith("builtin:")
    ? registered.sourceInfo.path
    : undefined;
  if (registeredPath && existsSync(registeredPath)) return registeredPath;
  const extBase = join(getAgentConfigDir(), "extensions");
  const map: Record<string, string> = {
    web_search: join(extBase, "web-search", "index.ts"),
    web_fetch: join(extBase, "web-fetch", "index.ts"),
    video_extract: join(extBase, "video-extract", "index.ts"),
    youtube_search: join(extBase, "youtube-search", "index.ts"),
    google_image_search: join(extBase, "google-image-search", "index.ts"),
    tuicr: join(extBase, "tuicr.ts"),
    tuicr_reply: join(extBase, "tuicr.ts"),
  };
  const builtin = map[tool];
  if (builtin && existsSync(builtin)) return builtin;
  return EXTRA_TOOL_EXTENSIONS.get(tool);
}

function discoverableExtensionToolNames(agentDir: string): Set<string> {
  const names = new Set<string>();
  const walk = (dir: string) => {
    let entries;
    try {
      entries = readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const entry of entries) {
      if (entry.isDirectory()) {
        names.add(entry.name);
        names.add(entry.name.replace(/-/g, "_"));
        walk(join(dir, entry.name));
      } else if (entry.name.endsWith(".ts")) {
        const base = entry.name.replace(/\.ts$/, "");
        names.add(base);
        names.add(base.replace(/-/g, "_"));
      }
    }
  };
  walk(join(agentDir, "extensions"));
  return names;
}

function mcpAdapterProfileToolNames(agentDirs: string[]): Set<string> {
  const adapterEnabled = agentDirs.some((dir) => isMcpAdapterEnabled(dir));
  const configPaths = agentDirs.flatMap((dir) => liveMcpConfigPaths(dir));
  return mcpAdapterToolNames({
    adapterEnabled,
    serverNames: configuredMcpServerNames(configPaths),
  });
}

export function findUnknownProfileTools(
  toolsCsv: string | undefined,
  discoverableDirs: string[] = [getAgentConfigDir()],
): string[] {
  if (!toolsCsv) return [];
  const discoverable = new Set<string>();
  for (const dir of discoverableDirs) {
    for (const name of discoverableExtensionToolNames(dir)) discoverable.add(name);
  }
  for (const name of mcpAdapterProfileToolNames(discoverableDirs)) discoverable.add(name);
  const unknown: string[] = [];
  for (const tool of toolsCsv.split(",").map((t) => t.trim()).filter(Boolean)) {
    if (BUILTIN_TOOLS.has(tool)) continue;
    if ((SPAWNING_TOOLS as readonly string[]).includes(tool)) continue;
    if ((SUBAGENT_CONTROL_TOOLS as readonly string[]).includes(tool)) continue;
    if (EXTRA_TOOL_EXTENSIONS.has(tool)) continue;
    if (getToolExtensionPath(tool)) continue;
    if (discoverable.has(tool)) continue;
    unknown.push(tool);
  }
  return unknown;
}

const SUBAGENT_ALLOWLIST: Set<string> | null = (() => {
  const raw = process.env.PI_SUBAGENT_ALLOWED;
  if (!raw) return null;
  const list = raw.split(",").map((s) => s.trim()).filter(Boolean);
  return list.length > 0 ? new Set(list) : null;
})();

function getBundledAgentsDir(): string {
  return join(SUBAGENTS_DIR, "../../agents");
}

function discoverAgentDefinitions(): ListedAgentDefinition[] {
  const agents = new Map<string, ListedAgentDefinition>();
  const dirs: Array<{ path: string; source: AgentSource }> = [
    { path: getBundledAgentsDir(), source: "package" },
    { path: join(getAgentConfigDir(), "agents"), source: "global" },
    { path: join(process.cwd(), ".pi", "agents"), source: "project" },
  ];

  for (const { path: dir, source } of dirs) {
    if (!existsSync(dir)) continue;
    for (const file of readdirSync(dir).filter((entry) => entry.endsWith(".md"))) {
      const parsed = parseAgentDefinition(
        readFileSync(join(dir, file), "utf8"),
        file.replace(/\.md$/, ""),
      ) as AgentDefinition | null;
      if (!parsed) continue;
      agents.set(parsed.name, { ...parsed, source });
    }
  }

  const all = [...agents.values()];
  return SUBAGENT_ALLOWLIST ? all.filter((a) => SUBAGENT_ALLOWLIST.has(a.name)) : all;
}

function resolveSubagentAgentDir(
  localAgentDir: string | null,
  agentDefs: AgentDefaults | null,
  fallback: string,
): string {
  if (agentDefs?.agentDir === "parent") return getAgentConfigDir();
  return localAgentDir && existsSync(localAgentDir) ? localAgentDir : fallback;
}

function resolveSubagentPaths(
  params: Static<typeof SubagentParams>,
  agentDefs: AgentDefaults | null,
): { effectiveCwd: string | null; localAgentDir: string | null; effectiveAgentDir: string } {
  const rawCwd = params.cwd ?? agentDefs?.cwd ?? null;
  const cwdIsFromAgent = !params.cwd && agentDefs?.cwd != null;
  const cwdBase = cwdIsFromAgent ? getAgentConfigDir() : process.cwd();
  const effectiveCwd = rawCwd
    ? rawCwd.startsWith("/")
      ? rawCwd
      : join(cwdBase, rawCwd)
    : null;
  const localAgentDir = effectiveCwd ? join(effectiveCwd, ".pi", "agent") : null;
  const effectiveAgentDir = resolveSubagentAgentDir(localAgentDir, agentDefs, getAgentConfigDir());
  return { effectiveCwd, localAgentDir, effectiveAgentDir };
}

function getDefaultSessionDirFor(cwd: string, agentDir: string): string {
  const safePath = `--${cwd.replace(/^[/\\]/, "").replace(/[/\\:]/g, "-")}--`;
  const sessionDir = join(agentDir, "sessions", safePath);
  if (!existsSync(sessionDir)) {
    mkdirSync(sessionDir, { recursive: true });
  }
  return sessionDir;
}

function resolveEffectiveSessionMode(
  params: Static<typeof SubagentParams>,
  agentDefs: AgentDefaults | null,
): SubagentSessionMode {
  return agentDefs?.sessionMode ?? "standalone";
}

function resolveLaunchBehavior(
  params: Static<typeof SubagentParams>,
  agentDefs: AgentDefaults | null,
): {
  sessionMode: SubagentSessionMode;
  seededSessionMode: "lineage-only" | "fork" | null;
  inheritsConversationContext: boolean;
  taskDelivery: "direct" | "artifact";
} {
  const sessionMode = resolveEffectiveSessionMode(params, agentDefs);
  const inheritsConversationContext = sessionMode === "fork";
  return {
    sessionMode,
    seededSessionMode: sessionMode === "standalone" ? null : sessionMode,
    inheritsConversationContext,
    taskDelivery: inheritsConversationContext ? "direct" : "artifact",
  };
}

function resolveEffectiveInteractive(
  _params: Static<typeof SubagentParams>,
  agentDefs: AgentDefaults | null,
): boolean {
  if (agentDefs?.interactive != null) return agentDefs.interactive;
  return !(agentDefs?.autoExit ?? false);
}

function loadAgentDefaults(agentName: string): AgentDefaults | null {
  return loadAgentDefaultsFromPaths(agentName, {
    cwd: process.cwd(),
    configDir: getAgentConfigDir(),
    bundledDir: getBundledAgentsDir(),
  }) as AgentDefaults | null;
}

function formatElapsed(seconds: number): string {
  if (seconds < 60) return `${seconds}s`;
  const m = Math.floor(seconds / 60);
  const s = seconds % 60;
  return `${m}m ${s}s`;
}

function formatTokens(n: number): string {
  return n < 1000 ? String(n) : n < 10000 ? `${(n / 1000).toFixed(1)}k` : `${Math.round(n / 1000)}k`;
}

function contextWindowFor(model: string | null | undefined): number | undefined {
  if (!model) return undefined;
  const m = model.toLowerCase();
  if (m.includes("claude")) return 200_000;
  if (m.includes("gpt-4.1") || m.includes("gpt-4o")) return 128_000;
  if (m.includes("gemini")) return 1_000_000;
  return undefined;
}

function formatContextUsage(tokens: number, contextWindow: number | undefined): string {
  if (!contextWindow) return `${formatTokens(tokens)} ctx`;
  const pct = (tokens / contextWindow) * 100;
  const maxStr =
    contextWindow >= 1_000_000
      ? `${(contextWindow / 1_000_000).toFixed(1)}M`
      : `${Math.round(contextWindow / 1000)}k`;
  return `${pct.toFixed(1)}%/${maxStr}`;
}

function formatUsageSegments(stats: SessionStats): string[] {
  const segs: string[] = [];
  if (stats.inputTokens) segs.push(`↑${formatTokens(stats.inputTokens)}`);
  if (stats.outputTokens) segs.push(`↓${formatTokens(stats.outputTokens)}`);
  if (stats.cacheReadTokens) segs.push(`R${formatTokens(stats.cacheReadTokens)}`);
  if (stats.cacheWriteTokens) segs.push(`W${formatTokens(stats.cacheWriteTokens)}`);
  if (stats.cost) segs.push(`$${stats.cost.toFixed(3)}`);
  return segs;
}

const SUBAGENT_BACKGROUND_UPDATE_EVENT = "subagent:background-update";

interface SubagentRecentTool {
  name: string;
  status: "running" | "completed" | "failed";
  preview?: string;
}

function toolCallPreview(name: string, args: unknown): string | undefined {
  if (!args || typeof args !== "object") return undefined;
  const a = args as Record<string, unknown>;
  try {
    if (name === "bash" || name === "shell") {
      const c = typeof a.command === "string" ? a.command : undefined;
      if (c) return c.split("\n")[0].slice(0, 80);
    } else if (name === "read" || name === "read_file") {
      const p = typeof a.path === "string" ? a.path : undefined;
      if (p) return p;
    } else if (name === "edit" || name === "write") {
      const p = typeof a.path === "string" ? a.path : undefined;
      if (p) return p;
    } else if (name === "web_search" || name === "web_fetch") {
      const q =
        typeof a.query === "string" ? a.query :
        typeof a.url === "string" ? a.url : undefined;
      if (q) return q.slice(0, 80);
    }
  } catch {}
  return undefined;
}

function buildLiveRecentTools(running: RunningSubagent): SubagentRecentTool[] {
  const act = running.activity;
  if (!act || !act.toolName) return [];
  const status: SubagentRecentTool["status"] = act.toolActive ? "running" : "completed";
  return [{ name: act.toolName, status }];
}

function buildFinalRecentTools(sessionFile: string): SubagentRecentTool[] {
  let entries: ReturnType<typeof getNewEntries>;
  try {
    entries = getNewEntries(sessionFile, 0);
  } catch {
    return [];
  }
  const failedIds = new Set<string>();
  for (const entry of entries) {
    if (entry?.type !== "message") continue;
    const msg = (entry as { message?: any }).message;
    if (!msg || msg.role !== "toolResult" || !msg.isError) continue;
    const id = typeof msg.toolCallId === "string" ? msg.toolCallId : null;
    if (id) failedIds.add(id);
  }
  const tools: SubagentRecentTool[] = [];
  for (const entry of entries) {
    if (entry?.type !== "message") continue;
    const msg = (entry as { message?: any }).message;
    if (!msg || msg.role !== "assistant") continue;
    const content = Array.isArray(msg.content) ? msg.content : [];
    for (const block of content) {
      if (block?.type !== "toolCall") continue;
      const id = typeof block.id === "string" ? block.id : undefined;
      const name = typeof block.name === "string" ? block.name : "(tool)";
      const status: SubagentRecentTool["status"] =
        id && failedIds.has(id) ? "failed" : "completed";
      const preview = toolCallPreview(name, block.arguments);
      tools.push({ name, status, ...(preview ? { preview } : {}) });
    }
  }
  return tools;
}

function liveStatusLine(snapshot: StatusSnapshot): string {
  switch (snapshot.kind) {
    case "active": {
      const label = snapshot.activityLabel ?? snapshot.activeScope ?? "active";
      const dur = snapshot.activeDurationText ? ` ${snapshot.activeDurationText}` : "";
      return `active · ${label}${dur}`;
    }
    case "waiting": {
      const dur = snapshot.waitingDurationText ? ` ${snapshot.waitingDurationText}` : "";
      return `waiting${dur}`;
    }
    case "stalled": {
      const label = snapshot.snapshotProblemText ?? snapshot.snapshotState ?? "stalled";
      return `stalled · ${label}`;
    }
    case "starting":
      return "starting";
    case "running":
      return `running ${snapshot.elapsedText}`.trim();
    default:
      return snapshot.kind;
  }
}

function emitSubagentBackgroundUpdate(
  pi: ExtensionAPI,
  running: RunningSubagent,
  opts: {
    done: boolean;
    status: "running" | "completed" | "failed";
    completedAt?: number;
    error?: string;
    output: string;
    stats?: SessionStats | null;
    recentTools: SubagentRecentTool[];
    exitCode?: number;
  },
): void {
  if (!running.toolCallId) return;
  pi.events.emit(SUBAGENT_BACKGROUND_UPDATE_EVENT, {
    toolCallId: running.toolCallId,
    result: {
      progress: {
        status: opts.status,
        startedAt: running.startTime,
        ...(opts.completedAt != null ? { completedAt: opts.completedAt } : {}),
        recentTools: opts.recentTools,
        ...(opts.error ? { error: opts.error } : {}),
      },
      output: opts.output,
      ...(opts.exitCode != null ? { exitCode: opts.exitCode } : {}),
      ...(opts.stats ? { stats: opts.stats } : {}),
    },
    done: opts.done,
  });
}

const ICON_GREEN = "\x1b[38;2;126;186;103m";
const ICON_YELLOW = "\x1b[38;2;214;181;94m";
const ICON_RED = "\x1b[38;2;224;108;117m";
const ICON_DIM = "\x1b[38;2;128;128;128m";

function widgetIcon(kind: StatusSnapshot["kind"]): string {
  switch (kind) {
    case "active":
    case "running":
      return `${ICON_YELLOW}⟳${RST}`;
    case "stalled":
      return `${ICON_RED}⟳${RST}`;
    case "waiting":
    case "starting":
    default:
      return `${ICON_DIM}○${RST}`;
  }
}

function getShellReadyDelayMs(): number {
  const raw = process.env.PI_SUBAGENT_SHELL_READY_DELAY_MS?.trim();
  const parsed = raw ? Number.parseInt(raw, 10) : Number.NaN;
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : 500;
}

function muxUnavailableResult() {
  return {
    content: [
      {
        type: "text" as const,
        text: `Subagents require a terminal multiplexer (Rex or tmux). ${muxSetupHint()}`,
      },
    ],
    details: { error: "no multiplexer surface available" },
  };
}

function getArtifactDir(sessionDir: string, sessionId: string): string {
  return join(sessionDir, "artifacts", sessionId);
}

const statusConfig = loadStatusConfig();

function formatWidgetRightLabel(snapshot: StatusSnapshot): string {
  if (snapshot.kind === "starting") return " starting… ";
  if (snapshot.kind === "running") return ` running ${snapshot.elapsedText} `;
  if (snapshot.kind === "active") {
    const label = snapshot.activityLabel ?? snapshot.activeScope;
    const duration = snapshot.activeDurationText ? ` ${snapshot.activeDurationText}` : "";
    return label ? ` active · ${label}${duration} ` : " active ";
  }
  if (snapshot.kind === "waiting") {
    const duration = snapshot.waitingDurationText ? ` ${snapshot.waitingDurationText}` : "";
    const detail = snapshot.statusLabel ? ` · ${snapshot.statusLabel}` : "";
    return ` waiting${duration}${detail} `;
  }

  const detail = snapshot.statusLabel ? ` · ${snapshot.statusLabel}` : "";
  const duration = snapshot.snapshotProblemText ? ` ${snapshot.snapshotProblemText}` : "";
  return ` stalled${detail}${duration} `;
}

function resolveResultPresentation(
  result: Pick<
    SubagentResult,
    "exitCode" | "elapsed" | "summary" | "sessionFile" | "sessionId" | "errorMessage" | "killed" | "reason"
  >,
  name: string,
): string {
  const sessionRef = `\n\nFollow up with subagent_message({ name: "${name}", message: "…" })`;

  if (result.reason === "timeout") {
    return (
      `Sub-agent "${name}" timed out after ${formatElapsed(result.elapsed)} and its pane was closed ` +
      `at the PI_SUBAGENT_MAX_WAIT_MS deadline.` +
      (result.summary && !result.summary.startsWith("Sub-agent timed out")
        ? ` Partial results attached:\n\n${result.summary}`
        : `\n\n${result.summary}`) +
      `\n\nDo not wait further: resume the session with subagent_message (it replays\nwhat was already written) or spawn a fresh subagent.${sessionRef}`
    );
  }

  if (result.reason === "no-agent") {
    return (
      `Sub-agent "${name}" never started — no pi process appeared in its pane within ` +
      `the PI_SUBAGENT_STARTUP_GRACE_MS window (the launch itself died; the pane held only a shell).` +
      `\n\n${result.summary}` +
      `\n\nNothing ran, so there is nothing to resume: spawn a fresh subagent instead.${sessionRef}`
    );
  }

  if (result.reason === "stalled") {
    return (
      `Sub-agent "${name}" stalled after ${formatElapsed(result.elapsed)} — no transcript growth at all ` +
      `within the PI_SUBAGENT_STALL_MS window.` +
      `\n\nIt is still alive and still owns its tab, pane, and CLI attempt: nothing failed` +
      ` and nothing was released.` +
      (result.summary && !result.summary.startsWith("Sub-agent stalled")
        ? ` Last harvest:\n\n${result.summary}`
        : `\n\n${result.summary}`) +
      `\n\nDo not treat this as an error, a timeout, or a completion. Steer it with` +
      ` subagent_message({ name: "${name}" }); if the attempt must be released, that is the` +
      ` human's decision (\`mission reclaim\`), never a settle.`
    );
  }

  if (result.killed) {
    return (
      `Sub-agent "${name}" pane was closed/killed after ${formatElapsed(result.elapsed)} ` +
      `before it reported completion.\n\n${result.summary}\n\n` +
      `Ask the user what to do next: resume it with subagent_message, launch a ` +
      `fresh subagent, or ignore it. Do not infer the missing result.${sessionRef}`
    );
  }

  if (result.errorMessage) {
    return (
      `Sub-agent "${name}" failed after ${formatElapsed(result.elapsed)} ` +
      `(provider/agent error — auto-retry exhausted).\n\n` +
      `Error: ${result.errorMessage}\n\n` +
      `The subagent did not produce a result. You can retry by spawning a new ` +
      `subagent or resume the session with subagent_message.${sessionRef}`
    );
  }

  return result.exitCode !== 0
    ? `Sub-agent "${name}" failed (exit code ${result.exitCode}).\n\n${result.summary}${sessionRef}`
    : `Sub-agent "${name}" completed (${formatElapsed(result.elapsed)}).\n\n${result.summary}${sessionRef}`;
}

interface SubagentResult {
  name: string;
  task: string;
  summary: string;
  reason?: string;
  sessionFile?: string;
  sessionId?: string;
  claudeSessionId?: string;
  exitCode: number;
  elapsed: number;
  error?: string;
  killed?: boolean;
  errorMessage?: string;
  partial?: boolean;
  stats?: SessionStats;
}

interface RunningSubagent {
  id: string;
  toolCallId: string;
  name: string;
  task: string;
  agent?: string;
  surface: string;
  startTime: number;
  sessionFile: string;
  transcriptBaseline?: number;
  launchScriptFile?: string;
  activityFile?: string;
  activity?: SubagentActivityState;
  activityRead?: {
    ok: boolean;
    reason?: "missing" | "invalid" | "wrong-id";
    error?: string;
  };
  abortController?: AbortController;
  cli?: string;
  sentinelFile?: string;
  statusState: SubagentStatusState;
  interactive: boolean;
  canSpawnChildren?: boolean;
  parentArtifactDir?: string;
  durable?: boolean;
}

const runningSubagents = new Map<string, RunningSubagent>();

interface ActiveWatcher {
  surface: string;
  deadline: number;
  abort: AbortController;
}
const activeWatchers = new Map<string, ActiveWatcher>();
let watchdogInterval: ReturnType<typeof setInterval> | null = null;

function registerActiveWatcher(running: RunningSubagent, deadline: number): void {
  if (running.durable) return;
  activeWatchers.set(running.id, {
    surface: running.surface,
    deadline,
    abort: running.abortController ?? new AbortController(),
  });
  startWatchdog();
}

function unregisterActiveWatcher(id: string): void {
  activeWatchers.delete(id);
  if (activeWatchers.size === 0 && watchdogInterval) {
    clearInterval(watchdogInterval);
    watchdogInterval = null;
    (globalThis as any)[WATCHDOG_INTERVAL_KEY] = null;
  }
}

export function sweepExpiredSubagents(now = Date.now()): number {
  let swept = 0;
  for (const watcher of activeWatchers.values()) {
    if (now >= watcher.deadline) {
      watcher.abort.abort();
      swept++;
    }
  }
  return swept;
}

function startWatchdog(): void {
  if (watchdogInterval) return;
  const pollMs = getSubagentPollBounds().pollMs;
  const sweepMs = Math.max(50, Math.min(pollMs, 5000));
  watchdogInterval = setInterval(() => sweepExpiredSubagents(), sweepMs);
  (globalThis as any)[WATCHDOG_INTERVAL_KEY] = watchdogInterval;
}

function emitFinishedSubagentBackgroundUpdate(
  pi: ExtensionAPI,
  running: RunningSubagent,
  result: SubagentResult,
): void {
  const stalled = result.reason === "stalled";
  const failed =
    !stalled && (result.killed || result.exitCode !== 0 || !!result.errorMessage || !!result.error);
  const sessionFile = result.sessionFile ?? running.sessionFile;
  const error = stalled
    ? undefined
    : result.killed
      ? "pane killed"
      : result.errorMessage ?? result.error ?? (result.exitCode !== 0 ? `exit code ${result.exitCode}` : undefined);
  emitSubagentBackgroundUpdate(pi, running, {
    done: true,
    status: stalled ? "stalled" : failed ? "failed" : "completed",
    completedAt: Date.now(),
    output: result.summary,
    exitCode: result.exitCode,
    ...(error ? { error } : {}),
    ...(result.stats ? { stats: result.stats } : {}),
    recentTools: !result.killed && sessionFile && existsSync(sessionFile) ? buildFinalRecentTools(sessionFile) : [],
  });
}

const RUNNING_CHILDREN_COUNT_KEY = Symbol.for("pi-subagents/running-children-count");
(globalThis as any)[RUNNING_CHILDREN_COUNT_KEY] = () => runningSubagents.size;

let latestCtx: ExtensionContext | null = null;
let latestPi: ExtensionAPI | null = null;

let widgetInterval: ReturnType<typeof setInterval> | null = null;

let statusInterval: ReturnType<typeof setInterval> | null = null;

let widgetMinimized = false;

function toggleWidgetMinimized(): boolean {
  widgetMinimized = !widgetMinimized;
  return widgetMinimized;
}

function formatElapsedMMSS(startTime: number): string {
  const seconds = Math.floor((Date.now() - startTime) / 1000);
  const m = Math.floor(seconds / 60);
  const s = seconds % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

const ACCENT = "\x1b[38;2;77;163;255m";
const RST = "\x1b[0m";

function borderLine(left: string, right: string, width: number): string {
  if (width <= 0) return "";
  if (width === 1) return `${ACCENT}│${RST}`;

  const contentWidth = Math.max(0, width - 2);
  const rightVis = visibleWidth(right);

  if (rightVis >= contentWidth) {
    const truncRight = truncateToWidth(right, contentWidth);
    const rightPad = Math.max(0, contentWidth - visibleWidth(truncRight));
    return `${ACCENT}│${RST}${truncRight}${" ".repeat(rightPad)}${ACCENT}│${RST}`;
  }

  const maxLeft = Math.max(0, contentWidth - rightVis);
  const truncLeft = truncateToWidth(left, maxLeft);
  const leftVis = visibleWidth(truncLeft);
  const pad = Math.max(0, contentWidth - leftVis - rightVis);
  return `${ACCENT}│${RST}${truncLeft}${" ".repeat(pad)}${right}${ACCENT}│${RST}`;
}

function borderTop(title: string, info: string, width: number): string {
  if (width <= 0) return "";
  if (width === 1) return `${ACCENT}╭${RST}`;

  const inner = Math.max(0, width - 2);
  const titlePart = `─ ${title} `;
  const infoPart = ` ${info} ─`;
  const fillLen = Math.max(0, inner - titlePart.length - infoPart.length);
  const fill = "─".repeat(fillLen);
  const content = `${titlePart}${fill}${infoPart}`.slice(0, inner).padEnd(inner, "─");
  return `${ACCENT}╭${content}╮${RST}`;
}

function borderBottom(width: number): string {
  if (width <= 0) return "";
  if (width === 1) return `${ACCENT}╰${RST}`;

  const inner = Math.max(0, width - 2);
  return `${ACCENT}╰${"─".repeat(inner)}╯${RST}`;
}

function minimizedWidgetInfo(
  agents: RunningSubagent[],
  count: number,
): string {
  const counts = new Map<StatusSnapshot["kind"], number>();
  const bump = (kind: StatusSnapshot["kind"]) => counts.set(kind, (counts.get(kind) ?? 0) + 1);
  for (const agent of agents) {
    bump(classifyStatus(agent.statusState, Date.now()).kind);
  }

  const order: StatusSnapshot["kind"][] = ["active", "running", "waiting", "stalled", "starting"];
  const parts = order
    .filter((kind) => counts.get(kind))
    .map((kind) => `${counts.get(kind)} ${kind}`);
  return parts.length > 0 ? `${count} running: ${parts.join(" · ")}` : `${count} running`;
}

function renderSubagentWidgetLines(
  agents: RunningSubagent[],
  width: number,
  minimized = false,
): string[] {
  const count = agents.length;
  const title = "Subagents";

  if (minimized) {
    return [borderTop(title, minimizedWidgetInfo(agents, count), width)];
  }

  const info = `${count} running`;
  const lines: string[] = [borderTop(title, info, width)];

  for (const agent of agents) {
    const elapsed = formatElapsedMMSS(agent.startTime);
    const agentTag = agent.agent ? ` (${agent.agent})` : "";
    const snapshot = classifyStatus(agent.statusState, Date.now());
    const icon = widgetIcon(snapshot.kind);
    const left = ` ${icon} ${elapsed}  ${agent.name}${agentTag} `;
    const right = statusConfig.enabled
      ? formatWidgetRightLabel(snapshot)
      : agent.cli === "claude"
        ? " running… "
        : " starting… ";

    lines.push(borderLine(left, right, width));
  }

  lines.push(borderBottom(width));
  return lines;
}

function updateWidget() {
  if (!latestCtx?.hasUI) return;

  if (runningSubagents.size === 0) {
    latestCtx.ui.setWidget("subagent-status", undefined);
    if (widgetInterval) {
      clearInterval(widgetInterval);
      widgetInterval = null;
      (globalThis as any)[WIDGET_INTERVAL_KEY] = null;
    }
    return;
  }

  latestCtx.ui.setWidget(
    "subagent-status",
    (_tui: any, _theme: any) => {
      return {
        invalidate() {},
        render(width: number) {
          return renderSubagentWidgetLines(
            Array.from(runningSubagents.values()),
            width,
            widgetMinimized,
          );
        },
      };
    },
    { placement: "aboveEditor" },
  );
}

const SUBAGENT_CONTROL_TOOLS = ["ask_question"] as const;

function buildSubagentToolAllowlist(
  effectiveTools?: string,
  opts?: { grantSpawning?: boolean },
): string | null {
  const requested = (effectiveTools ?? "")
    .split(",")
    .map((tool) => tool.trim())
    .filter(Boolean);

  const grantSpawning = opts?.grantSpawning ?? false;

  if (requested.length === 0 && !grantSpawning) return null;

  const allow = new Set(requested);
  if (grantSpawning) {
    for (const tool of SPAWNING_TOOLS) allow.add(tool);
  }
  for (const tool of SUBAGENT_CONTROL_TOOLS) {
    allow.add(tool);
  }

  return [...allow].join(",");
}

function baselineSubagentExtensionArgs(agentDir: string): string[] {
  const rendererPath = resolve(agentDir, "extensions", "tool-call-renderer-public.ts");
  return existsSync(rendererPath) ? ["-e", shellEscape(rendererPath)] : [];
}

function applySandboxToParts(
  parts: string[],
  loadout: SubagentLoadout,
  opts: { artifactDir: string; name: string },
): void {
  parts.push(...baselineSubagentExtensionArgs(getAgentConfigDir()));
  parts.push(...agentIsolationArgs(loadout.agent));
  if (loadout.missionEnv) {
    parts.push("-e", shellEscape(join(SUBAGENTS_DIR, "../../../missions/index.ts")));
    parts.push("--skill", shellEscape(join(SUBAGENTS_DIR, "../../../../../../../agents/.agents/skills/missions/SKILL.md")));
  }

  if (loadout.model) {
    const model = loadout.thinking ? `${loadout.model}:${loadout.thinking}` : loadout.model;
    parts.push("--model", shellEscape(model));
  } else if (loadout.thinking) {
    parts.push("--thinking", shellEscape(loadout.thinking));
  }

  if (loadout.identity) {
    const flag = loadout.systemPromptMode === "replace" ? "--system-prompt" : "--append-system-prompt";
    const spTimestamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
    const spSafeName = opts.name
      .toLowerCase()
      .replace(/[^a-z0-9\s-]/g, "")
      .replace(/\s+/g, "-")
      .replace(/-+/g, "-")
      .replace(/^-|-$/g, "");
    const spPath = join(opts.artifactDir, `context/${spSafeName || "subagent"}-sysprompt-${spTimestamp}.md`);
    mkdirSync(dirname(spPath), { recursive: true });
    writeFileSync(spPath, loadout.identity, "utf8");
    parts.push(flag, shellEscape(spPath));
  }

  if (loadout.toolAllowlist) {
    parts.push("--tools", shellEscape(loadout.toolAllowlist));

    const extPaths = new Set<string>();
    for (const tool of loadout.toolAllowlist.split(",")) {
      const extPath = getToolExtensionPath(tool);
      if (extPath && existsSync(extPath)) extPaths.add(extPath);
    }
    for (const extPath of extPaths) {
      parts.push("-e", shellEscape(extPath));
    }
  }
}

function buildPiPromptArgs(params: {
  effectiveSkills?: string;
  taskDelivery: "direct" | "artifact";
  taskArg: string;
}): string[] {
  const skillPrompts = (params.effectiveSkills ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .map((skill) => `/skill:${skill}`);

  const needsSeparator = params.taskDelivery === "artifact" && skillPrompts.length > 0;

  return [
    ...(needsSeparator ? [""] : []),
    ...skillPrompts,
    params.taskArg,
  ];
}

function activityLabel(activity: SubagentActivityState): string | undefined {
  if (activity.phase !== "active") return undefined;
  if (activity.activeScope === "tool") return activity.toolName ?? "tool";
  if (activity.activeScope === "provider") return "provider";
  if (activity.activeScope === "streaming") return "streaming";
  return activity.activeScope;
}

function observeRunningSubagent(running: RunningSubagent, observedAt = Date.now()) {
  if (running.cli === "claude") return;

  const activityFile = running.activityFile;
  const read: ActivityReadResult = activityFile
    ? readSubagentActivityFile(activityFile, running.id)
    : { ok: false, reason: "missing" };

  running.activityRead = read.ok
    ? { ok: true }
    : { ok: false, reason: read.reason, error: read.error };

  if (read.ok) {
    running.activity = read.activity;
    running.statusState = observeStatus(running.statusState, {
      snapshot: "present",
      updatedAt: read.activity.updatedAt,
      sequence: read.activity.sequence,
      phase: read.activity.phase,
      active: read.activity.phase === "active",
      activeScope: read.activity.activeScope,
      activeSince: read.activity.activeSince,
      waitingSince: read.activity.waitingSince,
      latestEvent: read.activity.latestEvent,
      activityLabel: activityLabel(read.activity),
    }, observedAt);
    return;
  }

  running.statusState = observeStatus(running.statusState, {
    snapshot: read.reason,
    snapshotError: read.error,
  }, observedAt);
}

const reservedNames = new Set<string>();

function uniqueRunningName(base: string, registryNames?: Set<string>): string {
  const taken = new Set(Array.from(runningSubagents.values()).map((r) => r.name));
  for (const reserved of reservedNames) taken.add(reserved);
  if (registryNames) for (const n of registryNames) taken.add(n);
  return uniqueSubagentName(base, taken);
}

function resolveRunningByName(name: string):
  | { running: RunningSubagent }
  | { error: string } {
  const requestedName = name.trim();
  if (!requestedName) {
    return { error: "Provide the exact display name of a running subagent." };
  }

  const matches = Array.from(runningSubagents.values()).filter((running) => running.name === requestedName);
  if (matches.length === 1) return { running: matches[0] };
  if (matches.length === 0) {
    const names = Array.from(runningSubagents.values()).map((r) => r.name);
    const hint = names.length
      ? ` Currently running: ${[...new Set(names)].join(", ")}.`
      : " No subagents are currently running.";
    return { error: `No running subagent named "${requestedName}".${hint}` };
  }

  const candidates = matches.map((running) => `${running.name} [${running.id}]`).join(", ");
  return { error: `Ambiguous subagent name "${requestedName}". Matches: ${candidates}` };
}

function steerSubagent(
  running: RunningSubagent,
  message: string,
  send: (surface: string, command: string) => void = sendCommand,
): { ok: true } | { error: string } {
  const flattened = message.replace(/\s*\n\s*/g, " ").trim();
  try {
    send(running.surface, flattened);
    return { ok: true };
  } catch (error: any) {
    return {
      error:
        `Failed to deliver message to subagent "${running.name}" via tmux: ` +
        `${error?.message ?? String(error)}`,
    };
  }
}

function handleSubagentSteer(
  params: { name?: string; message?: string },
  send: (surface: string, command: string) => void = sendCommand,
) {
  const message = params.message?.trim();
  if (!message) {
    const err = "`message` is required to steer a running subagent.";
    return { content: [{ type: "text" as const, text: err }], details: { error: err } };
  }

  const resolved = resolveRunningByName(params.name ?? "");
  if ("error" in resolved) {
    return {
      content: [{ type: "text" as const, text: resolved.error }],
      details: { error: resolved.error },
    };
  }

  const running = resolved.running;
  const now = Date.now();
  observeRunningSubagent(running, now);

  const steer = steerSubagent(running, message, send);
  if ("error" in steer) {
    return {
      content: [{ type: "text" as const, text: steer.error }],
      details: { error: steer.error, id: running.id, name: running.name },
    };
  }

  running.statusState = forceStatusAfterInterrupt(running.statusState, now);
  updateWidget();

  return {
    content: [{
      type: "text" as const,
      text:
        `Message delivered to running subagent "${running.name}". It picks this up at its next ` +
        `turn boundary. If it exits, its result still arrives as a steer message.`,
    }],
    details: { id: running.id, name: running.name, status: "steered" },
  };
}

function startStatusRefresh(pi: ExtensionAPI) {
  if (!statusConfig.enabled || statusInterval) return;

  statusInterval = setInterval(() => {
    if (runningSubagents.size === 0) {
      if (statusInterval) {
        clearInterval(statusInterval);
        statusInterval = null;
        (globalThis as any)[STATUS_INTERVAL_KEY] = null;
      }
      return;
    }

    const transitionLines: string[] = [];
    const now = Date.now();
    let shouldRefreshWidget = false;

    for (const running of runningSubagents.values()) {
      observeRunningSubagent(running, now);
      const { nextState, snapshot, transition } = advanceStatusState(running.statusState, now);
      if (nextState.currentKind !== running.statusState.currentKind) {
        shouldRefreshWidget = true;
      }
      running.statusState = nextState;

      emitSubagentBackgroundUpdate(pi, running, {
        done: false,
        status: "running",
        output: liveStatusLine(snapshot),
        recentTools: buildLiveRecentTools(running),
      });

      if (transition && !running.interactive) {
        transitionLines.push(formatTransitionLine(running.name, snapshot, transition));
      }
    }

    if (shouldRefreshWidget) updateWidget();

    if (transitionLines.length > 0) {
      const capped = capStatusLines(transitionLines, statusConfig.lineLimit);
      pi.sendMessage(
        {
          customType: "subagent_status",
          content: formatStatusAggregate(transitionLines, statusConfig.lineLimit),
          display: true,
          details: { lines: capped.visibleLines, overflow: capped.overflow },
        },
        { triggerTurn: true, deliverAs: "steer" },
      );
    }
  }, 1000);

  (globalThis as any)[STATUS_INTERVAL_KEY] = statusInterval;
}

function resolveResumeLaunchBehavior(): { autoExit: boolean; interactive: boolean } {
  return { autoExit: true, interactive: false };
}

function rexRoutingEnvParts(env: Record<string, string | undefined> = process.env): string[] {
  const session = env.PI_SUBAGENT_REX_SESSION?.trim();
  if (!session) return [];
  return [`PI_SUBAGENT_REX_SESSION=${shellEscape(session)}`];
}

export const __test__ = {
  rexRoutingEnvParts,
  borderLine,
  getShellReadyDelayMs,
  renderSubagentWidgetLines,
  loadAgentDefaults,
  discoverAgentDefinitions,
  resolveEffectiveSessionMode,
  resolveLaunchBehavior,
  resolveEffectiveInteractive,
  buildSubagentToolAllowlist,
  findUnknownProfileTools,
  baselineSubagentExtensionArgs,
  applySandboxToParts,
  buildPiPromptArgs,
  formatWidgetRightLabel,
  observeRunningSubagent,
  getToolExtensionPath,
  resolveRunningByName,
  uniqueRunningName,
  reservedNames,
  steerSubagent,
  handleSubagentSteer,
  resolveResultPresentation,
  resolveResumeLaunchBehavior,
  shouldCloseSubagentTab,
  adoptOrphanedSubagents,
  adoptSubagentIntoWatchers,
  finalizeOrphanedSubagent,
  registryEntryOwned,
  runningSubagents,
  registerActiveWatcher,
  unregisterActiveWatcher,
  sweepExpiredSubagents,
  activeWatchers,
  formatElapsed,
  formatTokens,
  formatContextUsage,
  contextWindowFor,
  formatUsageSegments,
  widgetIcon,
  minimizedWidgetInfo,
  toggleWidgetMinimized,
};

function startWidgetRefresh() {
  if (widgetInterval) return;
  updateWidget();
  widgetInterval = setInterval(() => {
    updateWidget();
  }, 1000);
  (globalThis as any)[WIDGET_INTERVAL_KEY] = widgetInterval;
}

async function launchSubagent(
  params: typeof SubagentParams.static & { pane?: unknown },
  ctx: { sessionManager: { getSessionFile(): string | null; getSessionId(): string; getSessionDir(): string }; cwd: string },
  signal: AbortSignal,
): Promise<RunningSubagent> {
  const adoptPane = typeof params.pane === "string" ? params.pane.trim() : "";
  if (adoptPane) {
    if (activeSurface() !== "rex") {
      throw new Error("Pane adoption requires Rex; this session runs on another surface");
    }
    const adoptDefs = params.agent ? loadAgentDefaults(params.agent) : null;
    const { effectiveCwd } = resolveSubagentPaths(params, adoptDefs);
    assertAdoptablePane(adoptPane, effectiveCwd ?? ctx.cwd);
    return launchSubagentOnSurface(params, ctx, adoptPane, signal);
  }
  return withNewSurface(
    params.name,
    (surface) => launchSubagentOnSurface(params, ctx, surface, signal),
    { session: params.session, cwd: params.cwd },
  );
}

async function launchSubagentOnSurface(
  params: typeof SubagentParams.static,
  ctx: { sessionManager: { getSessionFile(): string | null; getSessionId(): string; getSessionDir(): string }; cwd: string },
  surface: string,
  signal: AbortSignal,
): Promise<RunningSubagent> {
  const startTime = Date.now();
  const id = Math.random().toString(16).slice(2, 10);

  const agentDefs = params.agent ? loadAgentDefaults(params.agent) : null;
  const effectiveModel = params.model ?? agentDefs?.model;
  const effectiveTools = agentDefs?.tools;
  const effectiveSkills = agentDefs?.skills;
  const effectiveThinking = agentDefs?.thinking;
  const effectiveInteractive = resolveEffectiveInteractive(params, agentDefs);
  const durable = (agentDefs?.autoExit ?? false) === false;

  const sessionFile = ctx.sessionManager.getSessionFile();
  if (!sessionFile) throw new Error("No session file");
  const sessionId = ctx.sessionManager.getSessionId();
  const artifactDir = getArtifactDir(ctx.sessionManager.getSessionDir(), sessionId);

  const { effectiveCwd, localAgentDir, effectiveAgentDir } = resolveSubagentPaths(params, agentDefs);
  const targetCwdForSession = effectiveCwd ?? ctx.cwd;
  const sessionDir = getDefaultSessionDirFor(targetCwdForSession, effectiveAgentDir);

  const timestamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 23) + "Z";
  const uuid = [
    id,
    Math.random().toString(16).slice(2, 10),
    Math.random().toString(16).slice(2, 10),
    Math.random().toString(16).slice(2, 6),
  ].join("-");
  const subagentSessionFile = join(sessionDir, `${timestamp}_${uuid}.jsonl`);

  await sleep(getShellReadyDelayMs());

  const launchBehavior = resolveLaunchBehavior(params, agentDefs);

  if (launchBehavior.seededSessionMode) {
    seedSubagentSessionFile({
      mode: launchBehavior.seededSessionMode,
      parentSessionFile: sessionFile,
      childSessionFile: subagentSessionFile,
      childCwd: targetCwdForSession,
    });
  }
  const transcriptBaseline =
    existsSync(subagentSessionFile) ? statSync(subagentSessionFile).size : 0;

  const activityFile = getSubagentActivityFile(artifactDir, id);
  mkdirSync(dirname(activityFile), { recursive: true });
  const { inheritsConversationContext } = launchBehavior;

  const modeHint = agentDefs?.autoExit
    ? "Complete your task autonomously. When you are finished, simply stop — your session ends automatically."
    : "Complete your task. The user can interact with you at any time, and the session ends when the user exits the tab or pane.";
  const summaryInstruction = agentDefs?.autoExit
    ? "Your FINAL assistant message should summarize what you accomplished."
    : "Your FINAL assistant message (before the user exits) should summarize what you accomplished.";
  const grantSpawning = !!(agentDefs?.subagentAgents && agentDefs.subagentAgents.length > 0);
  const identity = agentDefs?.body ?? null;
  const systemPromptMode = agentDefs?.systemPromptMode;
  const identityInSystemPrompt = systemPromptMode && identity;
  const roleBlock = identity && !identityInSystemPrompt ? `\n\n${identity}` : "";
  const fullTask = inheritsConversationContext
    ? params.task
    : `${roleBlock}\n\n${modeHint}\n\n${params.task}\n\n${summaryInstruction}`;
  if (agentDefs?.cli === "claude") {
    const sentinelFile = `/tmp/pi-claude-${id}-done`;
    const pluginDir = join(SUBAGENTS_DIR, "plugin");

    const cmdParts: string[] = [];
    cmdParts.push(`PI_CLAUDE_SENTINEL=${shellEscape(sentinelFile)}`);
    cmdParts.push("claude");
    cmdParts.push("--dangerously-skip-permissions");

    if (existsSync(pluginDir)) {
      cmdParts.push("--plugin-dir", shellEscape(pluginDir));
    }

    if (effectiveModel) {
      cmdParts.push("--model", shellEscape(effectiveModel));
    }

    const sp = agentDefs.body;
    if (sp) {
      cmdParts.push("--append-system-prompt", shellEscape(sp));
    }

    cmdParts.push(shellEscape(params.task));

    const cdPrefix = effectiveCwd ? `cd ${shellEscape(effectiveCwd)} && ` : "";
    const command = `${cdPrefix}${cmdParts.join(" ")}; echo '__SUBAGENT_DONE_'$?'__'`;

    const launchScriptName = `${(params.name || "subagent")
      .toLowerCase()
      .replace(/[^a-z0-9\s-]/g, "")
      .replace(/\s+/g, "-")
      .replace(/-+/g, "-")
      .replace(/^-|-$/g, "") || "subagent"}-${id}.sh`;
    const launchScriptFile = join(artifactDir, "subagent-scripts", launchScriptName);

    sendLongCommand(surface, command, {
      scriptPath: launchScriptFile,
      scriptPreamble: [
        `# Claude Code subagent launch script for ${params.name}`,
        `# Generated: ${new Date().toISOString()}`,
        `# Surface: ${surface}`,
      ].join("\n"),
    });
    const running: RunningSubagent = {
      id,
      toolCallId: "",
      name: params.name,
      task: params.task,
      agent: params.agent,
      surface,
      startTime,
      sessionFile: subagentSessionFile,
      transcriptBaseline,
      launchScriptFile,
      cli: "claude",
      sentinelFile,
      interactive: effectiveInteractive,
      durable,
      canSpawnChildren: false,
      statusState: createStatusState({
        source: "claude",
        startTimeMs: startTime,
      }),
    };

    runningSubagents.set(id, running);
    return running;
  }

  const parts: string[] = ["pi"];
  parts.push("--session", shellEscape(subagentSessionFile));

  const subagentDonePath = join(SUBAGENTS_DIR, "subagent-done.ts");
  parts.push("-e", shellEscape(subagentDonePath));

  const resolvedAgentDir = resolveSubagentAgentDir(
    localAgentDir,
    agentDefs,
    process.env.PI_CODING_AGENT_DIR ?? null,
  );

  const toolAllowlist = buildSubagentToolAllowlist(effectiveTools, { grantSpawning });

  const loadout: SubagentLoadout = {
    agent: params.agent ?? null,
    toolAllowlist,
    model: effectiveModel ?? null,
    thinking: effectiveThinking ?? null,
    systemPromptMode: systemPromptMode ?? null,
    identity: identityInSystemPrompt ? identity : null,
    spawnable: agentDefs?.subagentAgents ?? null,
    autoExit: agentDefs?.autoExit ?? false,
    cwd: effectiveCwd ?? null,
    agentDir: resolvedAgentDir,
    missionEnv: missionLaunchConfig(params),
  };
  writeSubagentLoadout(subagentSessionFile, loadout);

  applySandboxToParts(parts, loadout, { artifactDir, name: params.name });

  const envParts: string[] = [];
  for (const [key, value] of Object.entries(loadout.missionEnv ?? {})) {
    envParts.push(`${key}=${shellEscape(value)}`);
  }

  if (resolvedAgentDir) {
    envParts.push(`PI_CODING_AGENT_DIR=${shellEscape(resolvedAgentDir)}`);
  }

  if (grantSpawning && agentDefs?.subagentAgents) {
    envParts.push(`PI_SUBAGENT_ALLOWED=${shellEscape(agentDefs.subagentAgents.join(","))}`);
  }
  envParts.push(`PI_SUBAGENT_NAME=${shellEscape(params.name)}`);
  if (params.agent) {
    envParts.push(`PI_SUBAGENT_AGENT=${shellEscape(params.agent)}`);
  }
  if (agentDefs?.autoExit) {
    envParts.push(`PI_SUBAGENT_AUTO_EXIT=1`);
  }
  envParts.push(`PI_SUBAGENT_SESSION=${shellEscape(subagentSessionFile)}`);
  envParts.push(...rexRoutingEnvParts());
  envParts.push(`PI_SUBAGENT_ID=${shellEscape(id)}`);
  envParts.push(`PI_SUBAGENT_ACTIVITY_FILE=${shellEscape(activityFile)}`);
  envParts.push(`PI_SUBAGENT_SURFACE=${shellEscape(surface)}`);
  const envPrefix = envParts.join(" ") + " ";

  let taskArg: string;
  if (launchBehavior.taskDelivery === "direct") {
    taskArg = fullTask;
  } else {
    const timestamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
    const safeName = params.name
      .toLowerCase()
      .replace(/[^a-z0-9\s-]/g, "")
      .replace(/\s+/g, "-")
      .replace(/-+/g, "-")
      .replace(/^-|-$/g, "");
    const artifactName = `context/${safeName || "subagent"}-${timestamp}.md`;
    const artifactPath = join(artifactDir, artifactName);
    mkdirSync(dirname(artifactPath), { recursive: true });
    writeFileSync(artifactPath, fullTask, "utf8");
    taskArg = `@${artifactPath}`;
  }

  const promptArgs = buildPiPromptArgs({
    effectiveSkills,
    taskDelivery: launchBehavior.taskDelivery,
    taskArg,
  });
  for (const promptArg of promptArgs) parts.push(shellEscape(promptArg));

  const cdPrefix = effectiveCwd ? `cd ${shellEscape(effectiveCwd)} && ` : "";

  const piCommand = cdPrefix + envPrefix + parts.join(" ");
  const command = `${piCommand}; echo '__SUBAGENT_DONE_'$?'__'`;
  const launchScriptName = `${(params.name || "subagent")
    .toLowerCase()
    .replace(/[^a-z0-9\s-]/g, "")
    .replace(/\s+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^-|-$/g, "") || "subagent"}-${id}.sh`;
  const launchScriptFile = join(artifactDir, "subagent-scripts", launchScriptName);
  sendLongCommand(surface, command, {
    scriptPath: launchScriptFile,
    scriptPreamble: [
      `# Subagent launch script for ${params.name}`,
      `# Generated: ${new Date().toISOString()}`,
      `# Session: ${subagentSessionFile}`,
      `# Surface: ${surface}`,
    ].join("\n"),
  });
  const running: RunningSubagent = {
    id,
    toolCallId: "",
    name: params.name,
    task: params.task,
    agent: params.agent,
    surface,
    startTime,
    sessionFile: subagentSessionFile,
    transcriptBaseline,
    launchScriptFile,
    activityFile,
    interactive: effectiveInteractive,
    durable,
    canSpawnChildren: grantSpawning,
    statusState: createStatusState({
      source: "pi",
      startTimeMs: startTime,
    }),
  };

  runningSubagents.set(id, running);
  return running;
}

export function shouldCloseSubagentTab(
  interactive: boolean,
  result: { killed?: boolean; exitCode: number | null; errorMessage?: string; reason?: string },
): boolean {
  if (!interactive && (result.reason === "timeout" || result.reason === "no-agent")) {
    return true;
  }
  if (result.reason === "stalled") return false;
  return !interactive && !result.killed && result.exitCode === 0 && !result.errorMessage;
}

function closeFinishedSubagentSurface(
  running: RunningSubagent,
  result: { killed?: boolean; exitCode: number | null; errorMessage?: string; reason?: string },
): void {
  if (result.reason === "stalled") return;
  try {
    if (shouldCloseSubagentTab(running.interactive, result)) {
      closeTabForPane(running.surface);
    } else {
      closeSurface(running.surface);
    }
  } catch {}
}

function registryEntryOwned(sessionFile: string, name: string): boolean {
  return Array.from(runningSubagents.values()).some(
    (r) => r.name === name || (r.sessionFile && resolve(r.sessionFile) === resolve(sessionFile)),
  );
}

function adoptSubagentIntoWatchers(
  pi: ExtensionAPI,
  opts: { artifactDir: string; name: string; entry: { sessionFile: string; interactive?: boolean | null; canSpawnChildren?: boolean | null; autoExit?: boolean | null } },
  paneId: string,
): RunningSubagent {
  const id = Math.random().toString(16).slice(2, 10);
  const now = Date.now();
  const running: RunningSubagent = {
    id,
    toolCallId: "",
    name: opts.name,
    task: "(adopted at parent restart — see its session file)",
    surface: paneId,
    startTime: now,
    sessionFile: opts.entry.sessionFile,
    transcriptBaseline: existsSync(opts.entry.sessionFile) ? statSync(opts.entry.sessionFile).size : 0,
    interactive: opts.entry.interactive ?? false,
    durable: opts.entry.autoExit === false,
    canSpawnChildren: opts.entry.canSpawnChildren ?? false,
    parentArtifactDir: opts.artifactDir,
    statusState: createStatusState({ source: "pi", startTimeMs: now }),
  };
  runningSubagents.set(id, running);
  startWidgetRefresh();
  startStatusRefresh(pi);

  const watcherAbort = new AbortController();
  running.abortController = watcherAbort;
  watchSubagent(running, watcherAbort.signal)
    .then((result) => {
      updateWidget();
      emitFinishedSubagentBackgroundUpdate(pi, running, result);
      const presentation = resolveResultPresentation(result, running.name);
      pi.sendMessage(
        {
          customType: "subagent_result",
          content: presentation,
          display: true,
          details: {
            name: running.name,
            task: running.task,
            status: result.reason ??
              (result.killed ? "killed" : result.exitCode === 0 ? "done" : "error"),
            exitCode: result.exitCode,
            elapsed: result.elapsed,
            sessionFile: result.sessionFile,
            adopted: true,
            ...(result.sessionId ? { sessionId: result.sessionId } : {}),
            ...(result.errorMessage ? { errorMessage: result.errorMessage } : {}),
            ...(result.killed ? { killed: true } : {}),
            ...(result.stats ? { stats: result.stats } : {}),
          },
        },
        { triggerTurn: true, deliverAs: "steer" },
      );
      if (result.reason !== "stalled") {
        updateNameRegistryEntry(opts.artifactDir, running.name, {
          running: false,
          resultDeliveredAt: Date.now(),
        });
      }
    })
    .catch((err) => {
      updateWidget();
      pi.sendMessage(
        {
          customType: "subagent_result",
          content: `Adopted sub-agent "${opts.name}" error: ${err?.message ?? String(err)}`,
          display: true,
          details: { name: opts.name, error: err?.message, adopted: true },
        },
        { triggerTurn: true, deliverAs: "steer" },
      );
      updateNameRegistryEntry(opts.artifactDir, opts.name, {
        running: false,
        resultDeliveredAt: Date.now(),
      });
    });
  return running;
}

function finalizeOrphanedSubagent(
  pi: ExtensionAPI,
  opts: {
    artifactDir: string;
    name: string;
    entry: { sessionFile: string; spawnedAt?: number | null; sessionId?: string | null };
    paneId: string;
    paneExists: boolean;
  },
): void {
  const name = opts.name;
  const sessionFile = opts.entry.sessionFile;
  let ran = false;
  let summary: string | null = null;
  let sessionId: string | null = opts.entry.sessionId ?? null;
  try {
    const entries = getNewEntries(sessionFile, 0);
    ran = entries.some(
      (e) => e.type === "message" && (e as { message?: { role?: string } }).message?.role === "assistant",
    );
    summary = findLastAssistantMessage(entries);
    if (sessionId === null) sessionId = getSessionId(sessionFile);
  } catch {}

  if (opts.paneExists) {
    try {
      closeTabForPane(opts.paneId);
    } catch {}
  }
  updateNameRegistryEntry(opts.artifactDir, name, {
    running: false,
    resultDeliveredAt: Date.now(),
  });

  const elapsed =
    typeof opts.entry.spawnedAt === "number"
      ? Math.max(0, Math.floor((Date.now() - opts.entry.spawnedAt) / 1000))
      : 0;
  const reason = ran ? "agent-gone" : opts.paneExists ? "no-agent" : "killed";
  const result = {
    name,
    reason,
    exitCode: ran ? 0 : 1,
    elapsed,
    killed: !ran && !opts.paneExists,
    summary:
      summary ??
      (ran
        ? "The subagent finished without a harvestable assistant message."
        : opts.paneExists
          ? "The subagent never started — no pi process was ever seen in its pane. No result was saved."
          : "The pane was closed before the subagent reported completion. No result was saved."),
    sessionFile,
    ...(sessionId ? { sessionId } : {}),
  };
  const presentation = resolveResultPresentation(result, name);
  pi.sendMessage(
    {
      customType: "subagent_result",
      content:
        `Recovered at parent restart — this sub-agent's original watcher died with its parent process; ` +
        `its tab has been closed.\n\n${presentation}`,
      display: true,
      details: {
        name,
        status: reason,
        exitCode: result.exitCode,
        elapsed,
        sessionFile,
        adopted: true,
        ...(sessionId ? { sessionId } : {}),
        ...(result.killed ? { killed: true } : {}),
      },
    },
    { triggerTurn: true, deliverAs: "steer" },
  );
}

async function adoptOrphanedSubagents(pi: ExtensionAPI, ctx: unknown): Promise<void> {
  if (!isMuxAvailable()) return;
  const sm = (ctx as { sessionManager?: any } | undefined)?.sessionManager;
  if (!sm || typeof sm.getSessionFile !== "function" || !sm.getSessionFile()) return;
  if (typeof sm.getSessionDir !== "function" || typeof sm.getSessionId !== "function") return;

  const artifactDir = getArtifactDir(sm.getSessionDir(), sm.getSessionId());
  const registry = readNameRegistry(artifactDir);
  for (const [name, entry] of Object.entries(registry)) {
    if (entry.running !== true) continue;
    if (typeof entry.sessionFile !== "string" || !existsSync(entry.sessionFile)) continue;
    if (entry.cli && entry.cli !== "pi") continue;
    if (typeof entry.paneId !== "string" || entry.paneId.length === 0) continue;
    if (registryEntryOwned(entry.sessionFile, name)) continue;

    const probe = await probePaneAgent(entry.paneId);
    if (probe.paneExists && (probe.agentAlive === true || probe.agentAlive === null)) {
      adoptSubagentIntoWatchers(pi, { artifactDir, name, entry }, entry.paneId);
    } else {
      finalizeOrphanedSubagent(pi, { artifactDir, name, entry, paneId: entry.paneId, paneExists: probe.paneExists });
    }
  }
}

const CLAUDE_SESSIONS_DIR = join(
  process.env.HOME ?? "/tmp",
  ".pi", "agent", "sessions", "claude-code",
);

function copyClaudeSession(sentinelFile: string): string | null {
  try {
    const transcriptFile = sentinelFile + ".transcript";
    if (!existsSync(transcriptFile)) return null;
    const transcriptPath = readFileSync(transcriptFile, "utf-8").trim();
    if (!transcriptPath || !existsSync(transcriptPath)) return null;
    mkdirSync(CLAUDE_SESSIONS_DIR, { recursive: true });
    const filename = transcriptPath.split("/").pop() ?? `claude-${Date.now()}.jsonl`;
    const dest = join(CLAUDE_SESSIONS_DIR, filename);
    copyFileSync(transcriptPath, dest);
    return filename;
  } catch {
    return null;
  }
}

function deliverPendingQuestion(running: RunningSubagent): void {
  const askFile = `${running.sessionFile}.ask`;
  let payload: any = null;
  try {
    if (!existsSync(askFile)) return;
    payload = JSON.parse(readFileSync(askFile, "utf-8"));
  } catch {
  }
  try {
    unlinkSync(askFile);
  } catch {}
  if (!payload?.question) return;

  const name = running.name;
  const sessionId = existsSync(running.sessionFile) ? getSessionId(running.sessionFile) : null;
  const elapsed = Math.floor((Date.now() - running.startTime) / 1000);
  const replyHint = `\n\nReply with subagent_message({ name: "${name}", message: "…" }) — the same name works whether it is still running or has since exited. It stays open until you reply.`;

  latestPi?.sendMessage(
    {
      customType: "subagent_question",
      content: `Sub-agent "${name}" asks (${formatElapsed(elapsed)}):\n\n${payload.question}${replyHint}`,
      display: true,
      details: {
        name,
        agent: running.agent,
        question: payload.question,
        ...(sessionId ? { sessionId } : {}),
      },
    },
    { triggerTurn: true, deliverAs: "steer" },
  );
}

async function watchSubagent(
  running: RunningSubagent,
  signal: AbortSignal,
): Promise<SubagentResult> {
  const { name, task, surface, startTime, sessionFile } = running;
  const bounds = getSubagentPollBounds();
  const deadline = running.durable ? Number.POSITIVE_INFINITY : startTime + bounds.maxWaitMs;
  registerActiveWatcher(running, deadline);

  try {
    let result: PollResult;
    try {
      result = await pollForExit(surface, AbortSignal.any([signal, getModuleAbortSignal()]), {
        interval: bounds.pollMs,
        sessionFile,
        transcriptBaseline: running.transcriptBaseline,
        sentinelFile: running.sentinelFile,
        ...(running.durable
          ? { maxWaitMs: Number.POSITIVE_INFINITY, stallMs: getSubagentStallMs() }
          : {}),
        onTick() {
          observeRunningSubagent(running);
          deliverPendingQuestion(running);
        },
      });
    } catch (err) {
      if (signal.aborted && Date.now() >= deadline) {
        result = { reason: "timeout", exitCode: null };
      } else {
        throw err;
      }
    }

    const elapsed = Math.floor((Date.now() - startTime) / 1000);
    const killed = result.reason === "killed";
    const stalled = result.reason === "stalled";
    const exitCode = result.exitCode ?? 1;
    const deathReason = result.reason === "timeout" || result.reason === "no-agent";

    if (running.cli === "claude") {
      let summary = killed ? "Pane was closed before Claude Code reported completion." : "";

      if (!killed && running.sentinelFile) {
        try {
          summary = readFileSync(running.sentinelFile, "utf-8").trim();
        } catch {}
      }

      if (!killed && !summary) {
        summary = readScreen(surface, 200)
          .replace(/__SUBAGENT_DONE_\d+__/, "")
          .trimEnd();
      }

      if (!summary) {
        summary = exitCode !== 0
          ? `Claude Code exited with code ${exitCode}`
          : "Claude Code exited without output";
      }

      let sessionId: string | null = null;
      if (running.sentinelFile) {
        sessionId = copyClaudeSession(running.sentinelFile);
        try { unlinkSync(running.sentinelFile); } catch {}
        try { unlinkSync(running.sentinelFile + ".transcript"); } catch {}
      }

      closeFinishedSubagentSurface(running, { killed, exitCode, reason: result.reason });
      runningSubagents.delete(running.id);
      unregisterActiveWatcher(running.id);

      return { name, task, summary, exitCode, elapsed, reason: result.reason, ...(killed ? { killed: true, error: "pane killed" } : {}), ...(sessionId ? { claudeSessionId: sessionId } : {}) };
    }

    let partial: string | null = null;
    if (!killed && existsSync(sessionFile)) {
      try {
        partial = findLastAssistantMessage(getNewEntries(sessionFile, 0));
      } catch {
        partial = null;
      }
    }
    const partialAttached = (deathReason || stalled) && partial != null;

    let summary: string;
    if (killed) {
      summary = "Pane was closed before the subagent reported completion. No result was saved.";
    } else if (stalled) {
      summary = partial ??
        `Sub-agent stalled: no transcript growth within the PI_SUBAGENT_STALL_MS window ` +
        `after ${formatElapsed(elapsed)}. Its tab and pane stay open.`;
    } else if (deathReason) {
      summary = partial ??
        (result.reason === "timeout"
          ? `Sub-agent timed out after ${formatElapsed(elapsed)}; no output was harvested from its session file.`
          : "Sub-agent never started — no pi process ever appeared in its pane. No result was saved.");
    } else {
      summary = partial ??
        (result.errorMessage
          ? `Subagent error: ${result.errorMessage}`
          : exitCode !== 0
            ? `Sub-agent exited with code ${exitCode}`
            : "Sub-agent exited without output");
    }

    const stats = !killed && existsSync(sessionFile) ? summarizeSessionStats(sessionFile) : null;
    const subagentSessionId = !killed && existsSync(sessionFile) ? getSessionId(sessionFile) : null;

    closeFinishedSubagentSurface(running, {
      killed,
      exitCode,
      errorMessage: result.errorMessage,
      reason: result.reason,
    });
    runningSubagents.delete(running.id);
    unregisterActiveWatcher(running.id);

    return {
      name,
      task,
      summary,
      sessionFile,
      ...(subagentSessionId ? { sessionId: subagentSessionId } : {}),
      exitCode,
      elapsed,
      reason: result.reason,
      ...(partialAttached ? { partial: true } : {}),
      ...(killed ? { killed: true, error: "pane killed" } : {}),
      ...(deathReason ? { error: result.reason } : {}),
      ...(result.errorMessage ? { errorMessage: result.errorMessage } : {}),
      ...(stats ? { stats } : {}),
    };
  } catch (err: any) {
    try {
      closeSurface(surface);
    } catch {}
    runningSubagents.delete(running.id);
    unregisterActiveWatcher(running.id);

    if (signal.aborted) {
      return {
        name,
        task,
        summary: "Subagent cancelled.",
        exitCode: 1,
        elapsed: Math.floor((Date.now() - startTime) / 1000),
        error: "cancelled",
        sessionFile,
      };
    }
    return {
      name,
      task,
      summary: `Subagent error: ${err?.message ?? String(err)}`,
      exitCode: 1,
      elapsed: Math.floor((Date.now() - startTime) / 1000),
      error: err?.message ?? String(err),
    };
  }
}

export default function subagentsExtension(pi: ExtensionAPI) {
  latestPi = pi;
  pi.on("session_start", (_event, ctx) => {
    latestCtx = ctx;
    const prevAbort = (globalThis as any)[POLL_ABORT_KEY] as AbortController | undefined;
    if (!prevAbort || prevAbort.signal.aborted) {
      (globalThis as any)[POLL_ABORT_KEY] = new AbortController();
    }
    adoptOrphanedSubagents(pi, ctx).catch(() => {});
  });

  pi.on("session_shutdown", (_event, _ctx) => {
    if (widgetInterval) {
      clearInterval(widgetInterval);
      widgetInterval = null;
      (globalThis as any)[WIDGET_INTERVAL_KEY] = null;
    }
    if (statusInterval) {
      clearInterval(statusInterval);
      statusInterval = null;
      (globalThis as any)[STATUS_INTERVAL_KEY] = null;
    }
    const moduleAbort = (globalThis as any)[POLL_ABORT_KEY] as AbortController | undefined;
    if (moduleAbort) moduleAbort.abort();
    for (const [_id, agent] of runningSubagents) {
      agent.abortController?.abort();
    }
    runningSubagents.clear();
    activeWatchers.clear();
    if (watchdogInterval) {
      clearInterval(watchdogInterval);
      watchdogInterval = null;
      (globalThis as any)[WATCHDOG_INTERVAL_KEY] = null;
    }
    widgetMinimized = false;
  });

  const subagentTool = defineTool({
      name: "subagent",
      label: "Subagent",
      description:
        "Spawn a sub-agent in a dedicated Rex tab, or a tmux pane. " +
        "Pass `session` to put its tab in another Rex session, such as mission-<slug>. " +
        "This is a fire-and-forget async tool: Rex returns after the child is ready and its task is submitted; tmux returns after dispatch. The result is only an acknowledgement. " +
        "When the sub-agent finishes, the harness AUTOMATICALLY delivers its result as a steer message that wakes you up and starts a new turn — you do not need to do anything to receive it. " +
        "DO NOT write polling loops, sleep/wait commands, tail/watch scripts, or repeatedly read session/log files to detect completion. DO NOT call subagents_list or any other tool to 'check' status. All of that is wasted work — the harness handles delivery for you. " +
        "DO NOT fabricate, assume, or summarize results after calling this tool. " +
        "After spawning, either end your turn immediately, or work on other independent tasks (including spawning more subagents in parallel). The harness will wake you with the result when it is ready.",
      promptSnippet:
        "Spawn a sub-agent in a dedicated Rex tab, or a tmux pane. " +
        "Pass `session` to put its tab in another Rex session, such as mission-<slug>. " +
        "This is a fire-and-forget async tool: Rex returns after the child is ready and its task is submitted; tmux returns after dispatch. The result is only an acknowledgement. " +
        "When the sub-agent finishes, the harness AUTOMATICALLY delivers its result as a steer message that wakes you up and starts a new turn — you do not need to do anything to receive it. " +
        "DO NOT write polling loops, sleep/wait commands, tail/watch scripts, or repeatedly read session/log files to detect completion. DO NOT call subagents_list or any other tool to 'check' status. All of that is wasted work — the harness handles delivery for you. " +
        "DO NOT fabricate, assume, or summarize results after calling this tool. " +
        "After spawning, either end your turn immediately, or work on other independent tasks (including spawning more subagents in parallel). The harness will wake you with the result when it is ready.",
      parameters: SubagentParams,

      async execute(toolCallId, params, signal, _onUpdate, ctx) {
        const currentAgent = process.env.PI_SUBAGENT_AGENT;
        if (params.agent && currentAgent && params.agent === currentAgent) {
          return {
            content: [
              {
                type: "text",
                text: `You are the ${currentAgent} agent — do not start another ${currentAgent}. You were spawned to do this work yourself. Complete the task directly.`,
              },
            ],
            details: { error: "self-spawn blocked" },
          };
        }

        const permittedAgents = SUBAGENT_ALLOWLIST
          ? [...SUBAGENT_ALLOWLIST]
          : discoverAgentDefinitions().map((a) => a.name);
        const permittedSet = new Set(permittedAgents);
        const permittedList = permittedAgents.join(", ") || "(none)";

        if (!params.agent) {
          return {
            content: [
              {
                type: "text",
                text:
                  `You must specify which agent to spawn via the "agent" field. ` +
                  `Available agents: ${permittedList}.`,
              },
            ],
            details: { error: "agent required" },
          };
        } else if (!permittedSet.has(params.agent)) {
          return {
            content: [
              {
                type: "text",
                text:
                  `You may not spawn the "${params.agent}" agent — it is not ` +
                  `${SUBAGENT_ALLOWLIST ? "in your allowlist" : "a known agent"}. ` +
                  `Available agents: ${permittedList}.`,
              },
            ],
            details: {
              error: SUBAGENT_ALLOWLIST ? "agent not in allowlist" : "unknown agent",
            },
          };
        }

        const gateDefs = loadAgentDefaults(params.agent);
        if (gateDefs?.tools) {
          const gatePaths = resolveSubagentPaths(params, gateDefs);
          const unknownTools = findUnknownProfileTools(gateDefs.tools, [
            getAgentConfigDir(),
            gatePaths.effectiveAgentDir,
          ]);
          if (unknownTools.length > 0) {
            return {
              content: [
                {
                  type: "text",
                  text:
                    `Error: the agent profile "${params.agent}" names a nonexistent tool: ` +
                    `${unknownTools.map((tool) => `"${tool}"`).join(", ")}. ` +
                    `The spawn was refused — a --tools allowlist that silently runs without a named tool is worse than failing. ` +
                    `Fix the profile's tools list (pi built-ins: read, write, edit, bash, grep, find, ls; ` +
                    `extension tools resolve by their extension file or directory name).`,
                },
              ],
              details: {
                error: "unknown tool in profile",
                agent: params.agent,
                tools: unknownTools,
              },
            };
          }
        }

        if (!isMuxAvailable()) {
          return muxUnavailableResult();
        }

        if (!ctx.sessionManager.getSessionFile()) {
          return {
            content: [
              {
                type: "text",
                text: "Error: no session file. Start pi with a persistent session to use subagents.",
              },
            ],
            details: { error: "no session file" },
          };
        }

        const parentArtifactDir = getArtifactDir(
          ctx.sessionManager.getSessionDir(),
          ctx.sessionManager.getSessionId(),
        );

        const registryNames = new Set(Object.keys(readNameRegistry(parentArtifactDir)));
        params.name = uniqueRunningName(params.name?.trim() || params.agent, registryNames);
        const reservedName = params.name;
        reservedNames.add(reservedName);

        let running;
        try {
          running = await launchSubagent(params, ctx, withModuleAbort(signal));
        } finally {
          reservedNames.delete(reservedName);
        }

        registerName(parentArtifactDir, running.name, {
          sessionFile: running.sessionFile,
          sessionId: getSessionId(running.sessionFile),
          paneId: running.surface,
          running: true,
          spawnedAt: running.startTime,
          interactive: running.interactive,
          autoExit: !running.durable,
          canSpawnChildren: running.canSpawnChildren ?? false,
          ...(running.cli ? { cli: running.cli } : {}),
        });

        const watcherAbort = new AbortController();
        running.abortController = watcherAbort;
        running.toolCallId = typeof toolCallId === "string" ? toolCallId : "";

        startWidgetRefresh();
        startStatusRefresh(pi);

        watchSubagent(running, watcherAbort.signal)
          .then((result) => {
            updateWidget();
            emitFinishedSubagentBackgroundUpdate(pi, running, result);

            const presentation = resolveResultPresentation(result, running.name);

            pi.sendMessage(
              {
                customType: "subagent_result",
                content: presentation,
                display: true,
                details: {
                  name: running.name,
                  task: running.task,
                  agent: running.agent,
                  status: result.reason ??
                    (result.killed ? "killed" : result.exitCode === 0 ? "done" : "error"),
                  exitCode: result.exitCode,
                  elapsed: result.elapsed,
                  sessionFile: result.sessionFile,
                  ...(result.partial ? { partial: true } : {}),
                  ...(result.sessionId ? { sessionId: result.sessionId } : {}),
                  ...(result.errorMessage ? { errorMessage: result.errorMessage } : {}),
                  ...(result.killed ? { killed: true } : {}),
                  ...(result.claudeSessionId ? { claudeSessionId: result.claudeSessionId } : {}),
                  ...(result.stats ? { stats: result.stats } : {}),
                },
              },
              { triggerTurn: true, deliverAs: "steer" },
            );
            if (result.reason !== "stalled") {
              updateNameRegistryEntry(parentArtifactDir, running.name, {
                running: false,
                resultDeliveredAt: Date.now(),
              });
            }
          })
          .catch((err) => {
            updateWidget();
            emitSubagentBackgroundUpdate(pi, running, {
              done: true,
              status: "failed",
              completedAt: Date.now(),
              output: `Sub-agent "${running.name}" error: ${err?.message ?? String(err)}`,
              exitCode: 1,
              recentTools: [],
              error: err?.message ?? String(err),
            });
            pi.sendMessage(
              {
                customType: "subagent_result",
                content: `Sub-agent "${running.name}" error: ${err?.message ?? String(err)}`,
                display: true,
                details: { name: running.name, task: running.task, error: err?.message },
              },
              { triggerTurn: true, deliverAs: "steer" },
            );
            updateNameRegistryEntry(parentArtifactDir, running.name, {
              running: false,
              resultDeliveredAt: Date.now(),
            });
          });

        emitSubagentBackgroundUpdate(pi, running, {
          done: false,
          status: "running",
          output: "running",
          recentTools: [],
        });

        return {
          content: [
            {
              type: "text",
              text:
                `Sub-agent "${params.name}" launched and is now running in the background. ` +
                `Do NOT generate or assume any results — you have no idea what the sub-agent will do or produce. ` +
                `The results will be delivered to you automatically as a steer message when the sub-agent finishes. ` +
                `Until then, move on to other work or tell the user you're waiting.`,
            },
          ],
          details: {
            id: running.id,
            name: params.name,
            task: params.task,
            agent: params.agent,
            sessionFile: running.sessionFile,
            launchScriptFile: running.launchScriptFile,
            status: "started",
          },
        };
      },

      renderCall(args, theme) {
        const partialArgs = args as Record<string, unknown>;
        const agentName =
          typeof partialArgs.agent === "string" && partialArgs.agent ? partialArgs.agent : "";
        const name =
          typeof partialArgs.name === "string" && partialArgs.name
            ? partialArgs.name
            : agentName || "(unnamed)";
        const task = typeof partialArgs.task === "string" ? partialArgs.task : "";
        const agent =
          agentName && name !== agentName ? theme.fg("dim", ` (${agentName})`) : "";
        const cwdHint = typeof partialArgs.cwd === "string" && partialArgs.cwd
          ? theme.fg("dim", ` in ${partialArgs.cwd}`)
          : "";
        let text =
          "○ " +
          theme.fg("toolTitle", theme.bold(name)) +
          agent +
          cwdHint;

        if (task) {
          const firstLine = task.split("\n").find((l: string) => l.trim()) ?? "";
          const preview = firstLine.length > 100 ? firstLine.slice(0, 100) + "…" : firstLine;
          if (preview) {
            text += "\n" + theme.fg("toolOutput", preview);
          }
          const totalLines = task.split("\n").length;
          if (totalLines > 1) {
            text += theme.fg("muted", ` (${totalLines} lines)`);
          }
        }

        return new Text(text, 0, 0);
      },

      renderResult(result, _opts, theme) {
        const details = result.details as any;
        const name = details?.name ?? "(unnamed)";

        if (details?.status === "started") {
          return new Text(
            theme.fg("accent", "⟳") +
              " " +
              theme.fg("toolTitle", theme.bold(name)) +
              theme.fg("dim", " — started"),
            0,
            0,
          );
        }

        const text = typeof result.content[0]?.text === "string" ? result.content[0].text : "";
        return new Text(theme.fg("dim", text), 0, 0);
      },
    });
  pi.registerTool(subagentTool);

  pi.registerTool({
      name: "subagents_list",
      label: "List Subagents",
      description:
        "List all available subagent definitions. " +
        "Scans project-local .pi/agents/ and global ~/.pi/agent/agents/. " +
        "Project-local agents override global ones with the same name.",
      promptSnippet:
        "List all available subagent definitions. " +
        "Scans project-local .pi/agents/ and global ~/.pi/agent/agents/. " +
        "Project-local agents override global ones with the same name.",
      parameters: Type.Object({}),

      async execute() {
        const list = discoverAgentDefinitions().filter((agent) => !agent.disableModelInvocation);

        if (list.length === 0) {
          return {
            content: [{ type: "text", text: "No subagent definitions found." }],
            details: { agents: [] },
          };
        }

        const lines = list.map((a) => {
          const badge = a.source === "project" ? " (project)" : "";
          const desc = a.description ? ` — ${a.description}` : "";
          const model = a.model ? ` [${a.model}]` : "";
          return `• ${a.name}${badge}${model}${desc}`;
        });

        return {
          content: [{ type: "text", text: lines.join("\n") }],
          details: { agents: list },
        };
      },

      renderResult(result, _opts, theme) {
        const details = result.details as any;
        const agents = details?.agents ?? [];
        if (agents.length === 0) {
          return new Text(theme.fg("dim", "No subagent definitions found."), 0, 0);
        }
        const lines = ["project", "global", "package"].flatMap((source) => {
          const group = agents.filter((a: any) => a.source === source);
          if (group.length === 0) return [];
          return [theme.fg("dim", source), ...group.map((a: any) => {
            const badge = a.source === "project" ? theme.fg("accent", " (project)") : "";
            const desc = a.description ? theme.fg("dim", ` — ${a.description}`) : "";
            const model = a.model ? theme.fg("dim", ` [${a.model}]`) : "";
            return ` • ${theme.fg("toolTitle", theme.bold(a.name))}${badge}${model}${desc}`;
          })];
        });
        return new Text(lines.join("\n"), 0, 0);
      },
    });



  pi.registerTool({
      name: "subagent_message",
      label: "Message Subagent",
      description:
        "Send a message to a subagent by name. Names are unique within your session and persist after a subagent finishes, " +
        "so the SAME name works whether the subagent is running or finished: if it is still running, your message steers its live session; " +
        "if it has finished, your message resumes that session and continues it. " +
        "`name` and `message` are both required. " +
        "Steering a running subagent returns immediately with a local acknowledgement and does NOT, by itself, emit a new result. " +
        "On Rex, resuming waits for the child to become ready and submit the follow-up; on tmux, it returns after dispatch. When the resumed sub-agent finishes, the harness AUTOMATICALLY delivers its result as a steer message that wakes you up. " +
        "DO NOT poll, sleep, tail logs, or read session files to detect completion — the harness handles delivery. " +
        "DO NOT fabricate or assume results. After calling, either end your turn or work on other independent tasks.",
      promptSnippet:
        "Message a subagent by name: steers it if running, resumes it if finished (same name either way). " +
        "`name` and `message` are required. Steering returns immediately; Rex resumes after readiness, while tmux resumes after dispatch. The result arrives later as a steer message. " +
        "Do not poll or fabricate results.",
      parameters: Type.Object({
        name: Type.String({
          description:
            "Exact display name of the subagent. Steers it if it is still running; resumes its session if it has finished.",
        }),
        message: Type.String({
          description:
            "The message to deliver: a follow-up instruction for a running subagent, or the next task for a resumed session.",
        }),
      }),

      renderCall(args, theme) {
        const target = args.name ?? "(unknown)";
        return new Text(
          "○ " + theme.fg("toolTitle", theme.bold(target)) + theme.fg("dim", " — message"),
          0,
          0,
        );
      },

      renderResult(result, _opts, theme) {
        const details = result.details as any;

        if (details?.status === "steered") {
          return new Text(
            theme.fg("success", "✓") +
              " " +
              theme.fg("toolTitle", theme.bold(details.name ?? "subagent")) +
              theme.fg("dim", " — message delivered"),
            0,
            0,
          );
        }

        if (details?.status === "started") {
          return new Text(
            theme.fg("accent", "⟳") +
              " " +
              theme.fg("toolTitle", theme.bold(details.name ?? "Resume")) +
              theme.fg("dim", " — resumed"),
            0,
            0,
          );
        }

        const text = typeof result.content[0]?.text === "string" ? result.content[0].text : "";
        return new Text(theme.fg("dim", text), 0, 0);
      },

      async execute(toolCallId, params, signal, _onUpdate, ctx) {
        const requestedName = params.name?.trim();
        if (!requestedName) {
          const err = "Provide the subagent's `name` to steer (if running) or resume (if finished).";
          return { content: [{ type: "text" as const, text: err }], details: { error: err } };
        }

        if (!isMuxAvailable()) {
          return muxUnavailableResult();
        }

        const runningMatch = Array.from(runningSubagents.values()).find((r) => r.name === requestedName);
        if (runningMatch) {
          return handleSubagentSteer({ name: requestedName, message: params.message });
        }

        const message = params.message;
        const name = requestedName;
        const { autoExit, interactive } = resolveResumeLaunchBehavior();
        const startTime = Date.now();
        const id = Math.random().toString(16).slice(2, 10);

        const parentArtifactDir = getArtifactDir(
          ctx.sessionManager.getSessionDir(),
          ctx.sessionManager.getSessionId(),
        );
        const entry = resolveNameInRegistry(parentArtifactDir, requestedName);
        if (!entry) {
          const known = Object.keys(readNameRegistry(parentArtifactDir));
          const err =
            `No subagent named "${requestedName}" in this session. ` +
            (known.length > 0
              ? `Known subagents: ${known.join(", ")}.`
              : "No subagents have been spawned in this session yet.");
          return { content: [{ type: "text" as const, text: err }], details: { error: err } };
        }

        const sessionPath = entry.sessionFile;
        if (!sessionPath || !existsSync(sessionPath)) {
          const err =
            `Subagent "${requestedName}" is registered but its session file is gone ` +
            `(${sessionPath}). It cannot be resumed. Spawn a fresh subagent instead.`;
          return { content: [{ type: "text" as const, text: err }], details: { error: err } };
        }

        for (const r of runningSubagents.values()) {
          if (resolve(r.sessionFile) === resolve(sessionPath)) {
            const err = `Subagent "${requestedName}" is still running as "${r.name}". Your message will steer it; resending as a steer.`;
            return handleSubagentSteer({ name: r.name, message: params.message });
          }
        }

        if (entry.running === true && typeof entry.paneId === "string" && entry.paneId.length > 0) {
          if (!registryEntryOwned(sessionPath, requestedName)) {
            const probe = await probePaneAgent(entry.paneId);
            if (probe.paneExists && (probe.agentAlive === true || probe.agentAlive === null)) {
              adoptSubagentIntoWatchers(pi, { artifactDir: parentArtifactDir, name: requestedName, entry }, entry.paneId);
              return handleSubagentSteer({ name: requestedName, message: params.message });
            }
          }
        }

        const loadout = readSubagentLoadout(sessionPath);
        if (!loadout) {
          const err =
            `Cannot safely resume "${requestedName}": no sandbox snapshot found for this session ` +
            `(it predates sandboxed resume, or its .loadout.json sidecar was removed). ` +
            `Resuming would relaunch without the original tool/model restrictions, so this is refused. ` +
            `Re-run the task as a fresh subagent instead.`;
          return { content: [{ type: "text" as const, text: err }], details: { error: err } };
        }

        if (loadout.missionEnv) {
          const err = "Resume this durable mission in its existing worktree through Rex/Sidekick, using the same Pi session file and the MISSION_* paths saved in its .loadout.json. Then /mission attach to recover its attempt. Automatic disposable subagent resume is refused.";
          return { content: [{ type: "text" as const, text: err }], details: { error: err } };
        }

        const resumedSessionId = entry.sessionId ?? getSessionId(sessionPath) ?? requestedName;

        const entryCountBefore = countSessionEntryLines(sessionPath);
        const launchSignal = withModuleAbort(signal);

        return withNewSurface(name, async (surface) => {
        await sleep(getShellReadyDelayMs());

        const parts = ["pi", "--session", shellEscape(sessionPath)];

        const subagentDonePath = join(SUBAGENTS_DIR, "subagent-done.ts");
        parts.push("-e", shellEscape(subagentDonePath));

        const sessionId = ctx.sessionManager.getSessionId();
        const artifactDir = getArtifactDir(ctx.sessionManager.getSessionDir(), sessionId);
        const activityFile = getSubagentActivityFile(artifactDir, id);
        mkdirSync(dirname(activityFile), { recursive: true });

        applySandboxToParts(parts, loadout, { artifactDir, name });

        let resumeMsgFile: string | undefined;
        if (params.message) {
          const msgTimestamp = new Date().toISOString().replace(/[:.]/g, "-").slice(0, 19);
          resumeMsgFile = join(
            artifactDir,
            "subagent-resume",
            `${name
              .toLowerCase()
              .replace(/[^a-z0-9\s-]/g, "")
              .replace(/\s+/g, "-")
              .replace(/-+/g, "-")
              .replace(/^-|-$/g, "") || "resume"}-${msgTimestamp}.md`,
          );
          mkdirSync(dirname(resumeMsgFile), { recursive: true });
          writeFileSync(resumeMsgFile, message, "utf8");
          parts.push(shellEscape(`@${resumeMsgFile}`));
        }

        const resumeEnvParts: string[] = [];
        const resumeAgentDir = loadout.agentDir ?? process.env.PI_CODING_AGENT_DIR ?? null;
        if (resumeAgentDir) {
          resumeEnvParts.push(`PI_CODING_AGENT_DIR=${shellEscape(resumeAgentDir)}`);
        }
        if (loadout.spawnable && loadout.spawnable.length > 0) {
          resumeEnvParts.push(`PI_SUBAGENT_ALLOWED=${shellEscape(loadout.spawnable.join(","))}`);
        }
        if (loadout.agent) {
          resumeEnvParts.push(`PI_SUBAGENT_AGENT=${shellEscape(loadout.agent)}`);
        }
        resumeEnvParts.push(`PI_SUBAGENT_NAME=${shellEscape(name)}`);
        resumeEnvParts.push(`PI_SUBAGENT_SESSION=${shellEscape(sessionPath)}`);
        resumeEnvParts.push(...rexRoutingEnvParts());
        resumeEnvParts.push(`PI_SUBAGENT_ID=${shellEscape(id)}`);
        resumeEnvParts.push(`PI_SUBAGENT_ACTIVITY_FILE=${shellEscape(activityFile)}`);
        if (autoExit) {
          resumeEnvParts.push(`PI_SUBAGENT_AUTO_EXIT=1`);
        }
        const resumeEnvPrefix = resumeEnvParts.join(" ") + " ";

        const resumeCdPrefix = loadout.cwd ? `cd ${shellEscape(loadout.cwd)} && ` : "";

        const command = `${resumeCdPrefix}${resumeEnvPrefix}${parts.join(" ")}; echo '__SUBAGENT_DONE_'$?'__'`;
        const launchScriptFile = join(
          artifactDir,
          "subagent-scripts",
          `${name
            .toLowerCase()
            .replace(/[^a-z0-9\s-]/g, "")
            .replace(/\s+/g, "-")
            .replace(/-+/g, "-")
            .replace(/^-|-$/g, "") || "resume"}-resume-${Date.now()}.sh`,
        );
        sendLongCommand(surface, command, {
          scriptPath: launchScriptFile,
          scriptPreamble: [
            `# Subagent resume script for ${name}`,
            `# Generated: ${new Date().toISOString()}`,
            `# Session: ${sessionPath}`,
            `# Surface: ${surface}`,
            ...(resumeMsgFile ? [`# Resume message file: ${resumeMsgFile}`] : []),
          ].join("\n"),
        });
        const running: RunningSubagent = {
          id,
          toolCallId: typeof toolCallId === "string" ? toolCallId : "",
          name,
          task: message,
          surface,
          startTime,
          sessionFile: sessionPath,
          transcriptBaseline: existsSync(sessionPath) ? statSync(sessionPath).size : 0,
          launchScriptFile,
          activityFile,
          interactive,
          canSpawnChildren: !!(loadout.spawnable && loadout.spawnable.length > 0),
          parentArtifactDir,
          statusState: createStatusState({
            source: "pi",
            startTimeMs: startTime,
          }),
        };
        runningSubagents.set(id, running);
        updateNameRegistryEntry(parentArtifactDir, name, {
          paneId: surface,
          running: true,
          spawnedAt: startTime,
          interactive,
          autoExit: true,
          canSpawnChildren: !!(loadout.spawnable && loadout.spawnable.length > 0),
          resultDeliveredAt: null,
        });
        startWidgetRefresh();
        startStatusRefresh(pi);

        const watcherAbort = new AbortController();
        running.abortController = watcherAbort;

        watchSubagent(running, watcherAbort.signal)
          .then((result) => {
            updateWidget();

            let summary: string;
            if (result.killed) {
              summary = "Pane was closed before the resumed subagent reported completion. No result was saved.";
            } else {
              let newOutput: string | null = null;
              try {
                newOutput = findLastAssistantMessage(getNewEntries(sessionPath, entryCountBefore));
              } catch {}
              summary = newOutput ??
                (result.reason === "timeout"
                  ? `Resumed session timed out after ${formatElapsed(result.elapsed)}; no new output was harvested.`
                  : result.reason === "stalled"
                    ? `Resumed session stalled: no transcript growth within the PI_SUBAGENT_STALL_MS window after ${formatElapsed(result.elapsed)}. Its tab and pane stay open.`
                  : result.reason === "no-agent"
                    ? "Resumed session never started — no pi process ever appeared in its pane. No result was saved."
                    : result.errorMessage
                      ? `Subagent error: ${result.errorMessage}`
                      : result.exitCode !== 0
                        ? `Resumed session exited with code ${result.exitCode}`
                        : "Resumed session exited without new output");
            }
            const displayedResult = { ...result, summary, sessionFile: sessionPath, sessionId: resumedSessionId };
            emitFinishedSubagentBackgroundUpdate(pi, running, displayedResult);
            const presentation = resolveResultPresentation(displayedResult, name);

            pi.sendMessage(
              {
                customType: "subagent_result",
                content: presentation,
                display: true,
                details: {
                  name,
                  task: message,
                  status: result.reason ??
                    (result.killed ? "killed" : result.exitCode === 0 ? "done" : "error"),
                  exitCode: result.exitCode,
                  elapsed: result.elapsed,
                  sessionFile: sessionPath,
                  sessionId: resumedSessionId,
                  ...(result.partial ? { partial: true } : {}),
                  ...(result.errorMessage ? { errorMessage: result.errorMessage } : {}),
                  ...(result.killed ? { killed: true } : {}),
                },
              },
              { triggerTurn: true, deliverAs: "steer" },
            );
            updateNameRegistryEntry(parentArtifactDir, name, {
              running: false,
              resultDeliveredAt: Date.now(),
            });
          })
          .catch((err) => {
            updateWidget();
            pi.sendMessage(
              {
                customType: "subagent_result",
                content: `Resume error: ${err?.message ?? String(err)}`,
                display: true,
                details: { name, error: err?.message },
              },
              { triggerTurn: true, deliverAs: "steer" },
            );
            updateNameRegistryEntry(parentArtifactDir, name, {
              running: false,
              resultDeliveredAt: Date.now(),
            });
          });

        return {
          content: [{ type: "text", text: `Session "${name}" resumed.` }],
          details: {
            id,
            name,
            sessionId: resumedSessionId,
            sessionFile: sessionPath,
            launchScriptFile,
            status: "started",
          },
        };
        });
      },
    });

  const subagentsGlobal = (globalThis as any).__pi_interactive_subagents;
  if (subagentsGlobal && typeof subagentsGlobal.executeSubagent !== "function") {
    subagentsGlobal.executeSubagent = (params: any, ctx: any) =>
      subagentTool.execute("", params, undefined, undefined, ctx);
  }
  if (subagentsGlobal && typeof subagentsGlobal.createWorktreeSession !== "function") {
    subagentsGlobal.createWorktreeSession = (label: string, cwd: string) =>
      createWorktreeSession(label, cwd);
  }
  if (subagentsGlobal && typeof subagentsGlobal.isSubagentRunning !== "function") {
    subagentsGlobal.isSubagentRunning = (name: string) =>
      Array.from(runningSubagents.values()).some((running) => running.name === name);
  }

  pi.registerCommand("subagent", {
    description: "Spawn a subagent: /subagent <agent> <task>",
    handler: async (args, ctx) => {
      const trimmed = args.trim();
      if (!trimmed) {
        ctx.ui.notify("Usage: /subagent <agent> [task]", "warning");
        return;
      }

      const spaceIdx = trimmed.indexOf(" ");
      const agentName = spaceIdx === -1 ? trimmed : trimmed.slice(0, spaceIdx);
      const task = spaceIdx === -1 ? "" : trimmed.slice(spaceIdx + 1).trim();

      const defs = loadAgentDefaults(agentName);
      if (!defs) {
        ctx.ui.notify(
          `Agent "${agentName}" not found in ~/.pi/agent/agents/ or .pi/agents/`,
          "error",
        );
        return;
      }

      const taskText = task || `You are the ${agentName} agent. Wait for instructions.`;
      const displayName = agentName[0].toUpperCase() + agentName.slice(1);
      const toolCall = `Use subagent with agent: "${agentName}", name: "${displayName}", task: ${JSON.stringify(taskText)}`;
      pi.sendUserMessage(toolCall);
    },
  });

  pi.registerMessageRenderer("subagent_result", (_message, _options, _theme) => {
    return undefined;
  });

  pi.registerMessageRenderer("subagent_status", (message, options, theme) => {
    const details = message.details as any;
    const lines = Array.isArray(details?.lines) ? details.lines : [];
    const overflow = typeof details?.overflow === "number" ? details.overflow : 0;
    if (lines.length === 0 && overflow === 0) return undefined;

    return {
      render(width: number): string[] {
        const lineWidth = Math.max(0, width - 6);
        const contentLines = [
          `${theme.fg("accent", "•")} ${theme.fg("toolTitle", theme.bold("Subagent status"))}`,
          ...lines.map((line: string) => theme.fg("dim", truncateToWidth(line, lineWidth))),
        ];

        if (overflow > 0) {
          contentLines.push(theme.fg("muted", `+${overflow} more running.`));
        }
        if (!options.expanded) {
          contentLines.push(theme.fg("muted", keyHint("app.tools.expand", "to expand")));
        }

        const box = new Box(1, 1, (text: string) => theme.bg("customMessageBg", text));
        box.addChild(new Text(contentLines.join("\n"), 0, 0));
        return ["", ...box.render(width)];
      },
    };
  });

  pi.registerMessageRenderer("subagent_question", (message, options, theme) => {
    const details = message.details as any;
    if (!details) return undefined;

    return {
      render(width: number): string[] {
        const name = details.name ?? "subagent";
        const agentTag = details.agent ? theme.fg("dim", ` (${details.agent})`) : "";
        const bgFn = (text: string) => theme.bg("toolSuccessBg", text);

        const icon = theme.fg("accent", "?");
        const header = `${icon} ${theme.fg("toolTitle", theme.bold(name))}${agentTag} ${theme.fg("dim", "— asks a question")}`;

        const contentLines = [header];

        if (options.expanded) {
          contentLines.push("");
          contentLines.push(details.question ?? "");
          contentLines.push("");
          contentLines.push(
            theme.fg("dim", `Reply: subagent_message({ name: "${name}", message: "…" })`),
          );
        } else {
          const preview = (details.question ?? "").split("\n")[0].slice(0, width - 10);
          contentLines.push(theme.fg("dim", preview));
          contentLines.push(theme.fg("muted", keyHint("app.tools.expand", "to expand")));
        }

        const box = new Box(1, 1, bgFn);
        box.addChild(new Text(contentLines.join("\n"), 0, 0));
        return ["", ...box.render(width)];
      },
    };
  });

}
