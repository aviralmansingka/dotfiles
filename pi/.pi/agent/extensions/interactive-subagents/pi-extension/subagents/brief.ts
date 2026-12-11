import { stripVTControlCharacters } from "node:util";
import type { MessageRenderer } from "@earendil-works/pi-coding-agent";
import { truncateToWidth, wrapTextWithAnsi } from "@earendil-works/pi-tui";
import type { SessionStats } from "./session.ts";

interface BriefDetails {
  name?: string;
  agent?: string;
  status?: string;
  task?: string;
  question?: string;
  elapsed?: number;
  exitCode?: number;
  errorMessage?: string;
  error?: string;
  partial?: boolean;
  killed?: boolean;
  stats?: SessionStats;
  lines?: string[];
  remaining?: string[];
  overflow?: number;
}

export function formatElapsed(seconds: number): string {
  if (seconds < 60) return `${seconds}s`;
  return `${Math.floor(seconds / 60)}m ${seconds % 60}s`;
}

function plain(value: unknown): string {
  return typeof value === "string" ? stripVTControlCharacters(value).replace(/\r\n?/g, "\n")
    .replace(/\t/g, "  ").replace(/[\x00-\x09\x0b-\x1f\x7f-\x9f]/g, "") : "";
}

function outcome(d: BriefDetails): ["error" | "warning" | "success" | "muted", string] {
  if (d.status === "stalled") return ["warning", "! stalled · still running"];
  if (d.status === "timeout") return ["error", "× timed out"];
  if (d.status === "no-agent") return ["error", "× not started"];
  if (d.status === "killed" || d.killed) return ["warning", "! interrupted"];
  if (d.status === "agent-gone") return ["warning", "! agent gone · unconfirmed"];
  if (d.errorMessage || d.error || d.exitCode || d.status === "error" || d.status === "failed") {
    return ["error", d.exitCode ? `× failed · exit ${d.exitCode}` : "× failed"];
  }
  if (d.partial) return ["warning", "! partial report"];
  if (d.exitCode === 0 || d.status === "done" || d.status === "completed") return ["success", "✓ completed"];
  return ["muted", "report"];
}

function preview(body: string, question: boolean): string {
  const lines = body.split("\n").map(line => line.trim()).filter(line => line && !/^(?:#{1,6} |```|---$)/.test(line));
  const choice = question ? lines.find(line => line.includes("?")) : undefined;
  const line = choice?.match(/(?:^|[.!]\s+)([^.!?]+\?)/)?.[1] || choice || lines[0] || body.trim().split("\n")[0];
  return line.replace(/^[-*+]\s+/, "").replace(/\*\*|`/g, "");
}

export const renderBrief: MessageRenderer<BriefDetails> = (message, options, theme) => {
  const d = message.details ?? {};
  const name = plain(d.name).replace(/\s+/g, " ");
  const role = plain(d.agent).replace(/\s+/g, " ");
  const question = message.customType === "subagent_question";
  const status = message.customType === "subagent_status";
  const content = plain(Array.isArray(message.content) ? message.content
    .filter(block => block.type === "text").map(block => block.text).join("\n") : message.content);
  let body = content.replace(/^Recovered at parent restart[^\n]*\n\n/, "")
    .replace(/^Sub-agent "[^\n]+" (?:completed|failed|asks|timed out|never started|pane was closed|stalled)[^\n]*\n\n/, "")
    .replace(/\n\n(?:Follow up|Reply) with subagent_message\([^\n]+$/, "");
  let [color, label] = outcome(d);
  if (question) {
    body = plain(d.question) || body;
    color = "warning";
    label = "? needs reply";
  } else if (status) {
    const lines = Array.isArray(d.lines) ? d.lines.map(plain) : [];
    const rest = Array.isArray(d.remaining) ? d.remaining.map(plain) : [];
    const overflow = Math.max(0, (d.overflow ?? 0) - rest.length);
    const count = lines.length + rest.length + overflow;
    if (count) body = [...lines, ...rest, ...(overflow ? [`+${overflow} more running.`] : [])].join("\n");
    color = /\bstalled\b/.test(body) ? "warning" : "muted";
    label = count ? `${count} status update${count === 1 ? "" : "s"}` : "status";
  }
  const error = plain(d.errorMessage) || plain(d.error);
  if (!body && !error) return undefined;
  const summary = preview(error || body, question);
  const elapsed = typeof d.elapsed === "number" ? ` · ${formatElapsed(d.elapsed)}` : "";
  const partial = d.partial && !label.includes("partial") ? " · partial" : "";
  let expanded = options.expanded;
  let cache: { width: number; lines: string[] } | undefined;
  return {
    handleMouse(event) {
      if (event.type !== "click" || event.button !== "left") return;
      expanded = !expanded;
      cache = undefined;
      return { handled: true, render: true };
    },
    invalidate() { cache = undefined; },
    render(width) {
      if (cache?.width === width) return cache.lines;
      const glyph = color === "error" ? "×" : question ? "?" : status ? "◇" : "◆";
      const title = ` ${theme.fg(color, glyph)} ${theme.fg("text", theme.bold(message.customType))}`;
      const lines = [title + (name ? ` ${theme.fg("mdLink", name)}` : "") + (role && role !== name ? theme.fg("dim", ` · ${role}`) : "")];
      const branch = (text: string) => ` ${theme.fg("borderMuted", "├─")} ${text}`;
      if (expanded) {
        const field = (heading: string, text: string) => {
          lines.push(branch(theme.fg("accent", heading)));
          for (const line of wrapTextWithAnsi(text, Math.max(1, width - 4))) {
            lines.push(` ${theme.fg("borderMuted", "│")}  ${theme.fg("toolOutput", line)}`);
          }
        };
        field(status ? "Activity" : question ? "Question" : "Report", status || question ? body : content || error);
        if (question && name) field("Reply", `subagent_message({ name: ${JSON.stringify(name)}, message: "…" })`);
        if (d.task) field("Assignment", plain(d.task));
        if (d.stats) {
          const { model, toolCount } = d.stats;
          const tools = typeof toolCount === "number" ? `${toolCount} tool${toolCount === 1 ? "" : "s"}` : "";
          const run = [plain(model), tools].filter(Boolean).join(" · ");
          if (run) field("Run", run);
        }
      } else {
        lines.push(branch(theme.fg("text", summary)));
      }
      const hint = expanded ? "" : `  ${options.keyHint("app.tools.expand", "to expand")}`;
      lines.push(` ${theme.fg("borderMuted", "└─")} ${theme.fg(color, label + partial)}${theme.fg("dim", elapsed + hint)}`);
      cache = { width, lines: lines.map(line => truncateToWidth(line, Math.max(0, width))) };
      return cache.lines;
    },
  };
};
