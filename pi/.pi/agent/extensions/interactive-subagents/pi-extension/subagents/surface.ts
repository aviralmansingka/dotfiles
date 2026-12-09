import * as tmux from "./tmux.ts";
import type { SurfaceOptions } from "./tmux.ts";
import * as rex from "./rex.ts";

export type PollResult = tmux.PollResult;

export type SurfaceKind = "rex" | "tmux" | "none";

function termIsTmux(): boolean {
  return /^(tmux|screen)/.test(process.env.TERM ?? "");
}

export function selectSurface(): SurfaceKind {
  if (termIsTmux() && tmux.isTmuxAvailable()) return "tmux";
  if (rex.isRexAvailable()) return "rex";
  if (tmux.isTmuxAvailable()) return "tmux";
  return "none";
}

function currentSurface(): typeof tmux {
  const kind = selectSurface();
  return (kind === "rex" ? rex : tmux) as unknown as typeof tmux;
}

export const isMuxAvailable = (): boolean => selectSurface() !== "none";

export function muxSetupHint(): string {
  const kind = selectSurface();
  if (kind === "tmux") return tmux.muxSetupHint();
  if (kind === "rex") return rex.muxSetupHint();
  const rexDetail = rex.rexRefusalDetail();
  if (rexDetail) return `${rexDetail} ${rex.muxSetupHint()}`;
  return `${rex.muxSetupHint()} Or start pi inside tmux (\`tmux new -A -s pi 'pi'\`).`;
}

export const createSurface = (name: string, options?: SurfaceOptions): string =>
  currentSurface().createSurface(name, options);
export const createSurfaceSplit = (
  name: string,
  direction: "left" | "right" | "up" | "down",
  fromSurface?: string,
  options?: SurfaceOptions,
): string => currentSurface().createSurfaceSplit(name, direction, fromSurface, options);
export const sendCommand = (surface: string, command: string): void =>
  currentSurface().sendCommand(surface, command);
export const sendLongCommand = (
  surface: string,
  command: string,
  options?: { scriptPath?: string; scriptPreamble?: string },
): string => currentSurface().sendLongCommand(surface, command, options);
export const readScreen = (surface: string, lines?: number): string =>
  currentSurface().readScreen(surface, lines);
export const readScreenAsync = (surface: string, lines?: number): Promise<string> =>
  currentSurface().readScreenAsync(surface, lines);
export const closeSurface = (surface: string): void => currentSurface().closeSurface(surface);
export const closeTabForPane = (paneId: string): void => currentSurface().closeTabForPane(paneId);
export const pollForExit = (
  surface: string,
  signal: AbortSignal,
  options: Parameters<typeof tmux.pollForExit>[2],
): Promise<PollResult> => currentSurface().pollForExit(surface, signal, options);
export const probePaneAgent = (
  paneId: string,
  signal?: AbortSignal,
): Promise<tmux.PaneAgentProbe> => currentSurface().probePaneAgent(paneId, signal);

export const shellEscape = tmux.shellEscape;

export const waitForAgentReady = (
  surface: string,
  signal?: AbortSignal,
  timeoutMs?: number,
): Promise<void> => rex.waitForAgentReady(surface, signal, timeoutMs);
export const sendAgentPrompt = (surface: string, prompt: string): void =>
  rex.sendAgentPrompt(surface, prompt);

export function assertAdoptablePane(paneId: string, expectCwd: string): void {
  if (selectSurface() === "rex") return rex.assertAdoptablePane(paneId, expectCwd);
  throw new Error("Pane adoption requires Rex; this session runs on another surface");
}

export function createWorktreeSession(
  label: string,
  cwd: string,
): { session: string; pane: string } | null {
  return selectSurface() === "rex" ? rex.createSession(label, cwd) : null;
}

export async function withNewSurface<T>(
  name: string,
  use: (surface: string) => Promise<T>,
  options?: SurfaceOptions,
): Promise<T> {
  const created = createSurface(name, options);
  try {
    return await use(created);
  } catch (error) {
    try { closeSurface(created); } catch {}
    throw error;
  }
}

export const __pollForExitTest__ = tmux.__pollForExitTest__;

export const getSubagentPollBounds = tmux.getSubagentPollBounds;
export type SubagentPollBounds = tmux.SubagentPollBounds;
export const getSubagentStallMs = tmux.getSubagentStallMs;

export const activeSurface = (): SurfaceKind => selectSurface();
