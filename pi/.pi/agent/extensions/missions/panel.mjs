import { missionContinues } from "./core.mjs";

export const LABEL_COLUMN = 7;

export const PANEL_KEYS = [
  { key: "a", action: "accept", label: "accept" },
  { key: "v", action: "revise", label: "revise" },
  { key: "s", action: "start", label: "start" },
  { key: "t", action: "retry", label: "retry" },
  { key: "o", action: "open", label: "open in desk" },
  { key: "esc", action: "close", label: "close" },
];

const STEP_LABELS = {
  pending: "pending",
  running: "in progress",
  verifying: "verifying",
  passed: "passed",
  failed: "failed",
  needs_changes: "needs changes",
};

const REVIEW_LABELS = {
  pending: "waiting",
  accepted: "accepted",
  not_reached: "not reached",
};

const ATTEMPT_LABELS = { running: "running", reported: "reported", succeeded: "succeeded", failed: "failed" };

const STATUS_TONES = {
  ready: "accent",
  running: "accent",
  waiting: "warning",
  review: "warning",
  done: "success",
  failed: "error",
};

const words = (map, value) => map[value] || String(value || "").replaceAll("_", " ");

export function actionForKey(key) {
  return PANEL_KEYS.find(entry => entry.key === key)?.action;
}

export function actionBlockReason(action, record) {
  const state = record?.state;
  if (action === "close") return undefined;
  if (!state) return "no mission record";
  if (action === "open") return undefined;
  if (action === "accept" || action === "revise") {
    const id = state.pending_checkpoint;
    if (!id) return "no pending review";
    if (state.checkpoints?.[id]?.status !== "pending") return "review is not pending";
    return undefined;
  }
  if (action === "start") {
    if (state.active_attempt) return "attempt is running";
    if (state.pending_checkpoint) return "review is waiting";
    return missionContinues(state) ? undefined : "no step to start";
  }
  if (action === "retry") {
    if (state.active_attempt) return "attempt is running";
    return state.steps?.[state.current_step]?.status === "failed" ? undefined : "current step is not failed";
  }
  return "unknown action";
}

export function panelActions(record) {
  return PANEL_KEYS.map(entry => {
    const reason = actionBlockReason(entry.action, record);
    return reason ? { ...entry, enabled: false, reason } : { ...entry, enabled: true };
  });
}

export function shortAttempt(id) {
  const text = String(id || "");
  const suffix = text.replace(/^attempt-/, "");
  return suffix.length > 4 ? "attempt-" + suffix.slice(0, 4) : text;
}

export function formatElapsed(ms) {
  if (!Number.isFinite(ms) || ms < 0) return "";
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 ? `${hours}h ${minutes % 60}m` : `${hours}h`;
}

export function elapsedSince(startedAt, now = Date.now()) {
  const start = Date.parse(startedAt || "");
  return Number.isFinite(start) ? formatElapsed(now - start) : "";
}

const has = value => typeof value === "string" && value.trim().length > 0;

function currentStep(mission, state) {
  const steps = mission.steps || [];
  const id = state.current_step || steps.find(step => state.steps?.[step.id]?.status !== "passed")?.id;
  if (!id) return undefined;
  return { id, def: steps.find(step => step.id === id), state: state.steps?.[id] };
}

function recordRows(record, now) {
  const mission = record.mission || {};
  const state = record.state || {};
  const rows = [];
  const add = (label, value, status = "", tone = "text") => {
    if (!has(value)) return;
    rows.push({ label, value: String(value), status: status || "", tone });
  };
  add("Goal", mission.goal);
  const step = currentStep(mission, state);
  if (step) add("Step", has(step.def?.title) ? `${step.id} · ${step.def.title}` : step.id,
    words(STEP_LABELS, step.state?.status), step.state?.status === "failed" ? "error" : "text");
  const attempts = state.attempts || [];
  const attempt = (state.active_attempt && attempts.find(a => a.id === state.active_attempt)) || attempts.at(-1);
  if (attempt?.id) {
    const elapsed = attempt.status === "running" ? elapsedSince(attempt.started_at, now) : "";
    const status = words(ATTEMPT_LABELS, attempt.status) + (elapsed ? " " + elapsed : "");
    add("Attempt", `${shortAttempt(attempt.id)}${has(attempt.agent) ? " · " + attempt.agent : ""}`, status,
      attempt.status === "failed" ? "error" : "accent");
  }
  const pending = state.pending_checkpoint;
  if (pending) {
    const definition = (mission.checkpoints || []).find(checkpoint => checkpoint.id === pending);
    add("Review", has(definition?.question) ? `${pending} · ${definition.question}` : pending,
      words(REVIEW_LABELS, state.checkpoints?.[pending]?.status), "warning");
  }
  const asks = record.pending_asks;
  if (Number.isInteger(asks) && asks > 0) {
    add("Asks", `${asks} waiting for a human`, "", "warning");
  }
  const progress = attempt?.progress || [];
  const blocker = [...progress].reverse().find(entry => has(entry.blocker))?.blocker;
  rows.push({ label: "Blocker", value: blocker || "none", status: "", tone: blocker ? "error" : "dim" });
  return rows;
}

export function buildPanelModel(input = {}) {
  const { record, handle, error, now = Date.now() } = input;
  const name = record?.handle || handle || "";
  if (!record) {
    const reason = error || (name ? `No record found for ${name}.` : "A mission handle is required.");
    return { handle: name, status: "", statusLine: "", tone: "error", rows: [], keys: panelActions(undefined), error: reason };
  }
  const state = record.state || {};
  const status = state.status || "unknown";
  const tone = STATUS_TONES[status] || "text";
  const revision = Number.isInteger(state.revision) ? `rev ${state.revision}` : "";
  const statusLine = [status, revision].filter(Boolean).join(" · ");
  return { handle: name, status, statusLine, tone, rows: recordRows(record, now), keys: panelActions(record), error };
}

export function checkpointArgs(handle, record, options = {}) {
  const { decision, note } = options;
  if (!has(handle)) throw new Error("Choose a mission handle first.");
  if (decision !== "accept" && decision !== "revise") throw new Error("A review decision is accept or revise.");
  const id = record?.state?.pending_checkpoint;
  if (!id) throw new Error("This mission has no pending review.");
  const fallback = decision === "accept" ? "Accepted in the Pi mission panel" : "Revision requested in the Pi mission panel";
  return ["review", handle, id, decision, "--note", has(note) ? note : fallback];
}
