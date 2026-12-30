import { NO_TIME } from "@earendil-works/pi-roam/v1";
import type { SessionId } from "@earendil-works/pi-roam/v1";
import type { ConversationKey } from "@earendil-works/pi-roam/v1/harness";
import type { SubagentRow } from "@earendil-works/pi-roam/v1/sessions";
import { Popover, usePopup } from "@earendil-works/pi-roam/v1/web";
import { useSessionAgent } from "@earendil-works/pi-roam/v1/web/sessions";
import { useOpenConversation } from "@earendil-works/pi-roam/v1/web/transcript";
import { useEffect, useMemo, useRef, useState } from "react";

const MS_MINUTE = 60_000;
const STALL_MS = 60_000;

function mmss(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  const m = Math.floor(seconds / 60);
  const s = seconds % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}

function duration(ms: number) {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (hours > 0) return `${hours}h ${minutes}m`;
  return `${minutes}m`;
}

function isRunning(row: SubagentRow) {
  return row.run.kind === "busy" || (row.run.kind === "idle" && row.lastActivityAt === NO_TIME);
}

function toolNames(names: string[]) {
  if (!names.length) return "tools";
  if (names.length <= 2) return names.join(", ");
  return `${names.slice(0, 2).join(", ")} +${names.length - 2}`;
}

function describe(row: SubagentRow, now: number, stepStart: number) {
  const run = row.run;
  if (run.kind === "failed") return { kind: "failed", icon: "✕", color: "#e06c75", text: `failed · ${(run.detail || run.reason || "error").slice(0, 80)}` };
  if (run.kind === "stopped") return { kind: "waiting", icon: "○", color: "#808080", text: "stopped" };
  if (run.kind === "idle") {
    if (row.lastActivityAt === NO_TIME) return { kind: "starting", icon: "○", color: "#808080", text: "starting" };
    return { kind: "waiting", icon: "○", color: "#808080", text: `waiting ${duration(now - row.lastActivityAt)}` };
  }
  const work = run.work;
  if (!work) return { kind: "starting", icon: "○", color: "#808080", text: "starting" };
  if (row.lastActivityAt !== NO_TIME && now - row.lastActivityAt > STALL_MS) {
    return { kind: "stalled", icon: "⟳", color: "#e06c75", text: `stalled ${duration(now - row.lastActivityAt)}` };
  }
  const active = duration(now - stepStart);
  if (work.step.kind === "tools") return { kind: "active", icon: "⟳", color: "#d6b55e", text: `active · ${toolNames(work.step.names)} ${active}` };
  if (work.step.kind === "thinking") return { kind: "active", icon: "⟳", color: "#d6b55e", text: `active · thinking ${active}` };
  if (work.step.kind === "compacting") return { kind: "active", icon: "⟳", color: "#d6b55e", text: `active · compacting ${active}` };
  return { kind: "active", icon: "⟳", color: "#d6b55e", text: `active ${active}` };
}

function useStarts(session: SessionId, rows: readonly SubagentRow[]) {
  const key = `rex-agents:starts:${session}`;
  const [starts, setStarts] = useState<Record<string, number>>(() => {
    try { return JSON.parse(localStorage.getItem(key) || "{}"); } catch { return {}; }
  });
  useEffect(() => {
    let changed = false;
    const next = { ...starts };
    const now = Date.now();
    for (const row of rows) {
      const id = String(row.conversation);
      if (next[id] === undefined) { next[id] = now; changed = true; }
    }
    if (changed) {
      setStarts(next);
      try { localStorage.setItem(key, JSON.stringify(next)); } catch {}
    }
  }, [rows, key, starts]);
  return starts;
}

function useNow() {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return now;
}

function groupOf(row: SubagentRow) {
  if (row.run.kind === "failed") return "failed";
  if (isRunning(row)) return "running";
  return "done";
}

export function LiveSubagentsBar({ session }: { readonly session: SessionId }) {
  const hold = useSessionAgent(session, ["subagents"]);
  const open = useOpenConversation();
  if (hold.kind !== "ready" || open === undefined) return null;
  const rows = hold.held.data.subagents.rows;
  if (rows.length === 0) return null;
  return <Bar session={session} rows={rows} open={open} />;
}

function Bar({ session, rows, open }: { readonly session: SessionId; readonly rows: readonly SubagentRow[]; readonly open: (conversation: ConversationKey) => void }) {
  const popup = usePopup();
  const now = useNow();
  const starts = useStarts(session, rows);
  const stepStarts = useRef(new Map<string, number>());
  const ordered = useMemo(() => {
    const weight = (row: SubagentRow) => groupOf(row) === "running" ? 0 : groupOf(row) === "failed" ? 1 : 2;
    return [...rows].sort((a, b) => weight(a) - weight(b) || b.lastActivityAt - a.lastActivityAt);
  }, [rows]);
  const running = ordered.filter(isRunning);
  const failed = ordered.filter((row) => row.run.kind === "failed").length;
  const info = running.length > 0
    ? `${running.length} running${failed ? ` · ${failed} failed` : ""}`
    : `${rows.length} total${failed ? ` · ${failed} failed` : ""}`;

  const stepStartOf = (row: SubagentRow) => {
    const work = row.run.kind === "busy" ? row.run.work : undefined;
    const step = work?.step;
    const sig = step ? `${row.conversation}:${step.kind}:${step.kind === "tools" ? step.names.join(",") : ""}` : `${row.conversation}:starting`;
    let at = stepStarts.current.get(sig);
    if (at === undefined) {
      at = work?.startedAt ?? now;
      stepStarts.current.set(sig, at);
    }
    return at;
  };

  const openRow = (row: SubagentRow) => {
    popup.onOpenChange(false);
    open(row.conversation);
  };

  const list = (
    <div style={{ width: "min(28rem, 86vw)", maxHeight: "60vh", overflow: "auto", padding: 10 }}>
      <strong style={{ display: "block", marginBottom: 6 }}>Subagents</strong>
      {ordered.map((row) => {
        const start = starts[String(row.conversation)] ?? now;
        const status = describe(row, now, stepStartOf(row));
        return (
          <button
            key={row.conversation}
            type="button"
            onClick={() => openRow(row)}
            style={{ display: "flex", gap: 8, alignItems: "center", width: "100%", padding: "6px 4px", border: "none", background: "transparent", color: "inherit", cursor: "pointer", textAlign: "left", borderBottom: "1px solid color-mix(in srgb, currentColor 10%, transparent)" }}
          >
            <span style={{ color: status.color, width: "1em" }}>{status.icon}</span>
            <span style={{ fontVariantNumeric: "tabular-nums", opacity: 0.7, fontFamily: "ui-monospace, monospace" }}>{mmss(now - start)}</span>
            <span style={{ fontWeight: 600 }}>{row.name}</span>
            <span style={{ marginLeft: "auto", opacity: 0.8, fontSize: "0.88em" }}>{status.text}</span>
          </button>
        );
      })}
    </div>
  );

  return (
    <div data-rex-subagents-status={running.length > 0 ? "running" : "resting"} style={{ margin: "0 0 6px", fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace", fontSize: 12 }}>
      <Popover.Root popup={popup}>
        {running.length > 0 ? (
          <div style={{ border: "1px solid #4da3ff", borderRadius: 8, overflow: "hidden", background: "color-mix(in srgb, Canvas 88%, #4da3ff)" }}>
            <Popover.Trigger style={{ display: "flex", width: "100%", gap: 8, padding: "5px 10px", border: "none", background: "transparent", color: "inherit", cursor: "pointer", font: "inherit", fontWeight: 600 }}>
              <span style={{ color: "#4da3ff" }}>─ Subagents</span>
              <span style={{ marginLeft: "auto" }}>{info} ─</span>
            </Popover.Trigger>
            {running.map((row) => {
              const start = starts[String(row.conversation)] ?? now;
              const status = describe(row, now, stepStartOf(row));
              return (
                <button
                  key={row.conversation}
                  type="button"
                  onClick={() => openRow(row)}
                  style={{ display: "flex", alignItems: "center", gap: 8, width: "100%", padding: "4px 10px", border: "none", background: "transparent", color: "inherit", cursor: "pointer", font: "inherit", textAlign: "left" }}
                >
                  <span style={{ color: status.color }}>{status.icon}</span>
                  <span style={{ fontVariantNumeric: "tabular-nums", opacity: 0.85 }}>{mmss(now - start)}</span>
                  <span style={{ fontWeight: 600 }}>{row.name}</span>
                  <span style={{ marginLeft: "auto", opacity: 0.85 }}>{status.text}</span>
                </button>
              );
            })}
          </div>
        ) : (
          <Popover.Trigger style={{ display: "inline-flex", alignItems: "center", gap: 8, padding: "4px 10px", border: "1px solid color-mix(in srgb, currentColor 20%, transparent)", borderRadius: 999, background: "transparent", color: "inherit", cursor: "pointer", font: "inherit" }}>
            <span>Subagents</span>
            <span style={{ opacity: 0.7 }}>{info}</span>
          </Popover.Trigger>
        )}
        <Popover.Portal>
          <Popover.Positioner side="top" sideOffset={6}>
            <Popover.Popup>{list}</Popover.Popup>
          </Popover.Positioner>
        </Popover.Portal>
      </Popover.Root>
    </div>
  );
}
