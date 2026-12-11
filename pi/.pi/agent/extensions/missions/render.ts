import { createHash } from "node:crypto";
import type { ExtensionAPI, Theme } from "@earendil-works/pi-coding-agent";
import { truncateToWidth, visibleWidth, wrapTextWithAnsi } from "@earendil-works/pi-tui";
import { clean, safeLine } from "../render-text.mjs";
import { missionCommand } from "./command.mjs";
import { delivery, inboxView, missionResult, parseJSON } from "./presentation.mjs";

const colors = { "◇": "accent", "◆": "accent", "●": "accent", "○": "dim", "✓": "success", "!": "warning", "?": "warning", "×": "error", "↳": "mdLink" } as const;

type Detail = { label: string; body: string; tone?: "text" | "muted" | "accent" | "warning" | "success" | "error" };
type View = { mark: string; text: string; handle?: string; step?: string; notices?: string[]; details?: Detail[] };

export function missionArgs(tool: string, args: any) {
  if (tool === "mission") return args ?? {};
  if (tool === "bash") return missionCommand(args?.command);
}

function wrap(text: string, width: number, indent: number) {
  const pad = " ".repeat(Math.max(0, Math.min(indent, width - 4)));
  return wrapTextWithAnsi(text, Math.max(1, width - pad.length)).map(line => truncateToWidth(pad + line, width, ""));
}

function detailLines(rows: Detail[], theme: Theme, width: number, pad: number) {
  const column = rows.reduce((max, row) => Math.max(max, visibleWidth(row.label)), 0);
  const aligned = column <= 16 && width - pad - column >= 22;
  const lines: string[] = [];
  for (const [i, row] of rows.entries()) {
    const last = i === rows.length - 1;
    const label = theme.fg("muted", theme.bold(row.label));
    const tone = row.tone ?? "text";
    const space = aligned ? " ".repeat(column - visibleWidth(row.label) + 2) : "  ";
    const rail = width >= 20 ? 3 : 0;
    const indent = Math.min(pad, Math.max(0, width - 6));
    const room = Math.max(1, width - indent - rail - (aligned ? column + 2 : 0));
    const content = aligned ? row.body : label + space + row.body;
    const chunks = wrapTextWithAnsi(content, room);
    for (const [index, chunk] of chunks.entries()) {
      const branch = !rail ? "" : theme.fg("borderMuted", !index ? last ? "└─ " : "├─ " : last ? "   " : "│  ");
      const key = !aligned ? "" : index === 0 ? label + space : " ".repeat(column + 2);
      const line = " ".repeat(indent) + branch + key + theme.fg(tone, chunk);
      lines.push(truncateToWidth(line, width, ""));
    }
  }
  return lines;
}

export function missionLines(args: any, view: View, theme: Theme, width: number, pad = 1, elapsed = "", raw = "", hint = false) {
  const { mark, text, notices } = view;
  const color = colors[mark as keyof typeof colors];
  const label = args.label || (args.trial ? "trial" : "mission");
  const action = [args.action, args.subcommand, args.record && "--record"].map(clean).filter(Boolean).join(" ");
  const handle = clean(view.handle || args.handle || args.channel || args.repo);
  const step = clean(view.step || args.step || (!text && args.checkpoint));
  const head = [theme.fg(color, theme.bold(mark)), theme.fg("accent", theme.bold(clean(label))),
    action && theme.bold(action), handle && theme.fg("muted", handle), step && theme.bold(step)].filter(Boolean).join(" ");
  const limit = Math.max(96, width * (["!", "?", "×"].includes(mark) ? 4 : 2));
  const body = truncateToWidth(clean(text), limit, "…");
  const tone = ["!", "?", "×", "✓", "○"].includes(mark) ? color : "text";
  const summary = head + (body ? "  " + theme.fg(tone, body) : "") + (elapsed ? theme.fg("dim", ` · ${elapsed}`) : "");
  const lines = wrap(summary, width, pad);
  for (const notice of notices ?? []) lines.push(...wrap(theme.fg("warning", `! ${clean(notice)}`), width, pad + 2));
  if (view.details?.length) for (const line of detailLines(view.details, theme, width, pad)) lines.push(line);
  if (hint) lines.push(...wrap(theme.fg("dim", "Ctrl+Q · show raw details"), width, pad + 3));
  if (raw) for (const line of raw.split("\n")) lines.push(...wrap(theme.fg("toolOutput", safeLine(line)), width, pad + 2));
  return lines;
}

function messageText(content: any) {
  return typeof content === "string" ? content : Array.isArray(content)
    ? content.filter(c => c?.type === "text").map(c => c.text).join("\n") : "";
}

function fingerprint(args: any, result: any) {
  return createHash("sha256").update(JSON.stringify([args, result.content, result.details])).digest("hex");
}

export function missionHistory(pi: ExtensionAPI, invalidate: (id: string) => void) {
  const calls = new Map<string, any>();
  const repeats = new Map<string, string>();
  const sent = new Set<string>();
  const echoes = new Map<string, string>();
  let previous = "";

  function observe(message: any) {
    if (message?.role === "assistant" && Array.isArray(message.content)) {
      for (const block of message.content) {
        if (block?.type !== "toolCall") continue;
        const args = missionArgs(block.name, block.arguments);
        if (args) calls.set(block.id, args);
      }
    }
    if (message?.role === "user" || message?.role === "custom" && message.display) previous = "";
    if (message?.role !== "toolResult") return;
    const id = message.toolCallId;
    const args = calls.get(id);
    calls.delete(id);
    const prior = previous;
    previous = "";
    if (!args || message.isError || message.content?.length !== 1 || args.trial) return;
    if (["steps", "status"].includes(args.action)) {
      const view = missionResult(args, message);
      if (!["◆", "●"].includes(view.mark) || !view.handle) return;
      previous = fingerprint(args, message);
      if (previous === prior) repeats.set(id, previous);
    } else if (["post", "reply"].includes(args.action)) {
      const value = parseJSON(message.content[0]?.text) ?? message.details;
      const posted = value?.ok === true ? value.data : value;
      if (!value?.error && value?.ok !== false && posted?.message?.author && posted.message.text) sent.add(JSON.stringify(posted.message));
    }
  }

  function receive(message: any) {
    const token = message?.details?.missionBusDelivery;
    if (!token || message.customType !== "mission-bus" || !message.display) return;
    const data = delivery(messageText(message.content));
    if (data && sent.has(JSON.stringify(data))) echoes.set(token, JSON.stringify(data));
  }

  function restore(entries: readonly any[] = []) {
    calls.clear(); repeats.clear(); sent.clear(); echoes.clear(); previous = "";
    for (const entry of entries) {
      if (entry.type === "message") observe(entry.message);
      if (entry.type === "custom_message" && entry.display) {
        previous = "";
        receive(entry);
      }
    }
  }
  pi.on("session_tree", (_, ctx) => restore(ctx.sessionManager.buildContextEntries()));
  pi.on("session_compact", (_, ctx) => restore(ctx.sessionManager.buildContextEntries()));
  pi.on("message_start", event => receive(event.message));
  pi.on("message_end", ({ message }) => {
    observe(message);
    if (message.role === "toolResult" && repeats.has(message.toolCallId)) invalidate(message.toolCallId);
  });
  for (const type of ["mission-ask", "mission-bus"]) {
    pi.registerMessageRenderer(type, (message, options, theme) => {
      const content = messageText(message.content);
      const token = (message.details as any)?.missionBusDelivery;
      const bus = type === "mission-bus" && delivery(content);
      const echo = bus && !options.expanded && echoes.get(token) === JSON.stringify(bus);
      const asks = type === "mission-ask" ? content.split(/\n(?=\[mission )/).map(line => {
        const match = /^\[mission (\S+?)(?: · (S\d+))?(?: · (\w+))?\] (.+)/s.exec(line);
        const full = match?.[4] || line;
        const details = options.expanded ? [{ label: clean(match?.[3]) || "Question", body: full.split("\n").map(safeLine).join("\n") }] : [];
        return { mark: "?", handle: match?.[1], step: match?.[2], text: options.expanded ? "" : full, details };
      }) : [];
      const views = bus ? [inboxView(bus, echo, options.expanded)] : asks.length ? asks : [{ mark: "!", text: "unrecognized delivery · expand for details" }];
      const original = bus ? content.split("\n").filter((_, i) => i !== 1).join("\n") : asks.length ? "" : content;
      const args = { label: "inbox", action: type.slice(8) };
      return {
        invalidate() {},
        render: width => message.display === false ? [] : views.flatMap((view, i) => missionLines(args, view, theme, width,
          options.outputPad, "", options.expanded && i === views.length - 1 ? original : "")),
      };
    });
  }
  return { restore, repeated: (id: string, args: any, result: any) => repeats.has(id) && repeats.get(id) === fingerprint(args, result) };
}
