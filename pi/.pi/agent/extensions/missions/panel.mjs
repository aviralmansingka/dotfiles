import { missionContinues } from "./core.mjs";

// The mission panel's pure part: it turns one CLI record into rows and keys.
// No TUI and no CLI call lives here, so the suite tests it directly.

/** The widest row label decides the label column: "Attempt" and "Blocker"
 *  are 7 columns. The panel adds one space before the value. */
export const LABEL_COLUMN = 7;

/** The key row, in display order. `esc` and `q` both close the panel. */
export const PANEL_KEYS = [
  { key: "a", action: "accept", label: "accept" },
  { key: "v", action: "revise", label: "revise" },
  { key: "s", action: "start", label: "start" },
  { key: "t", action: "retry", label: "retry" },
  { key: "o", action: "open", label: "open in desk" },
  { key: "e", action: "edit", label: "edit step" },
  { key: "n", action: "note", label: "note" },
  { key: "esc", action: "close", label: "close" },
];

/** Step states the CLI writes, in human words. */
const STEP_LABELS = {
  pending: "pending",
  running: "in progress",
  verifying: "verifying",
  passed: "passed",
  failed: "failed",
  needs_changes: "needs changes",
};

/** Review states the CLI writes, in human words. */
const REVIEW_LABELS = {
  pending: "waiting",
  accepted: "accepted",
  not_reached: "not reached",
};

const ATTEMPT_LABELS = { running: "running", reported: "reported", succeeded: "succeeded", failed: "failed" };

/** A mission status decides the header color. */
const STATUS_TONES = {
  ready: "accent",
  running: "accent",
  waiting: "warning",
  review: "warning",
  done: "success",
  failed: "error",
};

const words = (map, value) => map[value] || String(value || "").replaceAll("_", " ");

/** Map one key press to its action. Unknown keys have no action. */
export function actionForKey(key) {
  return PANEL_KEYS.find(entry => entry.key === key)?.action;
}

/** Edit keys belong to the captain alone. Everything else stays open to every
 *  session, so a commander still decides reviews from its own panel. */
export const CAPTAIN_ACTIONS = new Set(["edit", "note"]);

/** The one captain signal: the ledger's runtime claim names this Pi session.
 *  No environment fallback, and an unread ledger is never a captain. */
export function isCaptain(record, sessionID) {
  const claimed = record?.state?.runtime?.session_id;
  return Boolean(has(claimed) && has(sessionID) && claimed === sessionID);
}

/** Steps `mission step edit` accepts without --reset: the ones no attempt has
 *  touched. Reset stays a CLI-only decision. */
export function editableSteps(record) {
  const started = new Set((record?.state?.attempts || []).map(a => a.step));
  return (record?.mission?.steps || []).filter(step => !started.has(step.id));
}

/** Why an action cannot run now, or undefined when it can. `seat` says whether
 *  this session is the captain and whether it holds the attempt token. */
export function actionBlockReason(action, record, seat = {}) {
  const state = record?.state;
  if (action === "close") return undefined;
  if (!state) return "no mission record";
  if (action === "open") return undefined;
  if (CAPTAIN_ACTIONS.has(action)) {
    if (!seat.captain) return "captain only";
    if (state.status === "closed") return "mission closed";
    if (action === "note") {
      if (!state.active_attempt) return "no running attempt";
      return seat.attached ? undefined : "session not attached";
    }
    if (state.active_attempt) return "attempt is running";
    if (state.pending_checkpoint) return "review is waiting";
    return editableSteps(record).length ? undefined : "no unstarted step";
  }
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

/** Every key with its current state. A disabled key stays visible and dimmed. */
export function panelActions(record, seat = {}) {
  return PANEL_KEYS.map(entry => {
    const reason = actionBlockReason(entry.action, record, seat);
    return reason ? { ...entry, enabled: false, reason } : { ...entry, enabled: true };
  });
}

/** "attempt-1a2b3c…" as "attempt-1a2b": the panel names the attempt, not its hash. */
export function shortAttempt(id) {
  const text = String(id || "");
  const suffix = text.replace(/^attempt-/, "");
  return suffix.length > 4 ? "attempt-" + suffix.slice(0, 4) : text;
}

/** A compact duration: "12s", "3m", "2h 5m". */
export function formatElapsed(ms) {
  if (!Number.isFinite(ms) || ms < 0) return "";
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 ? `${hours}h ${minutes % 60}m` : `${hours}h`;
}

/** Run time of a started attempt, or "" when the start time is unusable. */
export function elapsedSince(startedAt, now = Date.now()) {
  const start = Date.parse(startedAt || "");
  return Number.isFinite(start) ? formatElapsed(now - start) : "";
}

const has = value => typeof value === "string" && value.trim().length > 0;

/** The current step: the recorded one, else the first step that has not passed. */
function currentStep(mission, state) {
  const steps = mission.steps || [];
  const id = state.current_step || steps.find(step => state.steps?.[step.id]?.status !== "passed")?.id;
  if (!id) return undefined;
  return { id, def: steps.find(step => step.id === id), state: state.steps?.[id] };
}

const STEP_MARKS = { passed: "✓", running: "▶", verifying: "▶", failed: "✗", needs_changes: "!" };

/** One line for the whole plan: a mark per step, the current one in brackets. */
export function stepsLine(mission, state) {
  const steps = mission.steps || [];
  if (!steps.length) return "";
  const done = steps.filter(step => state.steps?.[step.id]?.status === "passed").length;
  const marks = steps.map(step => {
    const mark = STEP_MARKS[state.steps?.[step.id]?.status] || "·";
    return step.id === state.current_step ? `[${step.id} ${mark}]` : `${step.id} ${mark}`;
  });
  return `${done}/${steps.length} passed  ${marks.join(" ")}`;
}

/** The current step's checks, each with its latest verdict when one exists. */
function checksLine(def, attempt) {
  const names = [...new Set([...(def?.checks || []), ...(has(def?.check) ? [def.check] : [])])];
  const results = attempt?.verifications?.at(-1)?.results || [];
  const verdict = name => results.find(r => r.check === name)?.verdict;
  const verdicts = results.map(r => r.verdict);
  const status = !results.length ? "" : verdicts.every(v => v === "pass" || v === "passed") ? "pass"
    : verdicts.some(v => v === "fail" || v === "failed") ? "fail" : verdicts.at(-1);
  const value = names.length ? names.map(n => verdict(n) ? `${n}:${verdict(n)}` : n).join(", ") : "";
  return { value, status };
}

/** The newest line on the attempt: a progress summary, a trooper report, or a
 *  captain note, with who wrote it. Entries without a time sort first. */
export function latestEntry(attempt) {
  if (!attempt) return undefined;
  const entries = [
    ...(attempt.progress || []).filter(p => has(p.summary)).map(p => ({ at: p.at, text: p.summary, who: "progress" })),
    ...(attempt.reports || []).filter(r => has(r.summary)).map(r => ({ at: r.at, text: r.summary, who: r.trooper || "report" })),
    ...(attempt.events || []).filter(e => e.type === "note" && has(e.summary)).map(e => ({ at: e.at, text: e.summary, who: "note" })),
  ];
  if (!entries.length) return undefined;
  return entries.reduce((best, e) => (String(e.at || "") >= String(best.at || "") ? e : best));
}

/** Who holds the claim: the attempt's agent plus the seat the ledger names. */
function ownerLine(state, attempt) {
  const runtime = state.runtime || {};
  const seat = [runtime.workspace_id, runtime.pane_id].filter(has).join(" ");
  const session = has(runtime.session_id) ? "session " + runtime.session_id.slice(0, 8) : "";
  return [has(attempt?.agent) ? attempt.agent : "", session, seat].filter(Boolean).join(" · ");
}

/** Rows the panel shows: Goal, Steps, Step, Checks, Attempt, Owner, Latest,
 *  Review, Asks, Blocker. An empty fact drops its row, except Blocker. */
function recordRows(record, now) {
  const mission = record.mission || {};
  const state = record.state || {};
  const rows = [];
  const add = (label, value, status = "", tone = "text") => {
    if (!has(value)) return;
    rows.push({ label, value: String(value), status: status || "", tone });
  };
  add("Goal", mission.goal);
  add("Steps", stepsLine(mission, state));
  const step = currentStep(mission, state);
  if (step) add("Step", has(step.def?.title) ? `${step.id} · ${step.def.title}` : step.id,
    words(STEP_LABELS, step.state?.status), step.state?.status === "failed" ? "error" : "text");
  const attempts = state.attempts || [];
  const attempt = (state.active_attempt && attempts.find(a => a.id === state.active_attempt)) || attempts.at(-1);
  if (step) {
    const sameStep = attempt?.step === step.id ? attempt : undefined;
    const checks = checksLine(sameStep?.step_definition || step.def, sameStep);
    add("Checks", checks.value, checks.status, checks.status === "fail" ? "error" : "text");
  }
  if (attempt?.id) {
    const elapsed = attempt.status === "running" ? elapsedSince(attempt.started_at, now) : "";
    const status = words(ATTEMPT_LABELS, attempt.status) + (elapsed ? " " + elapsed : "");
    const count = attempts.length > 1 ? ` (${attempts.length} total)` : "";
    add("Attempt", `${shortAttempt(attempt.id)} · ${attempt.step || "?"}${count}`, status,
      attempt.status === "failed" ? "error" : "accent");
  }
  add("Owner", ownerLine(state, attempt), "", "dim");
  const latest = latestEntry(attempt);
  if (latest) add("Latest", latest.text, latest.who, "text");
  const pending = state.pending_checkpoint;
  if (pending) {
    const definition = (mission.checkpoints || []).find(checkpoint => checkpoint.id === pending);
    add("Review", has(definition?.question) ? `${pending} · ${definition.question}` : pending,
      words(REVIEW_LABELS, state.checkpoints?.[pending]?.status), "warning");
  }
  // A waiting question is the owner's work, not the commander's: the row says
  // how many wait, so a busy commander cannot hide one.
  const asks = record.pending_asks;
  if (Number.isInteger(asks) && asks > 0) {
    add("Asks", `${asks} waiting for a human`, "", "warning");
  }
  // The blocker row always states something: "none" is a fact the human reads.
  const progress = attempt?.progress || [];
  const blocker = [...progress].reverse().find(entry => has(entry.blocker))?.blocker;
  rows.push({ label: "Blocker", value: blocker || "none", status: "", tone: blocker ? "error" : "dim" });
  return rows;
}

/** The whole panel as data: header, rows, keys, and one optional reason line. */
export function buildPanelModel(input = {}) {
  const { record, handle, error, now = Date.now(), seat = {} } = input;
  const name = record?.handle || handle || "";
  if (!record) {
    const reason = error || (name ? `No record found for ${name}.` : "A mission handle is required.");
    return { handle: name, status: "", statusLine: "", tone: "error", rows: [], keys: panelActions(undefined, seat), error: reason, captain: false };
  }
  const state = record.state || {};
  const status = state.status || "unknown";
  const tone = STATUS_TONES[status] || "text";
  const revision = Number.isInteger(state.revision) ? `rev ${state.revision}` : "";
  const role = seat.captain ? "captain" : "read-only";
  const statusLine = [status, revision, role].filter(Boolean).join(" · ");
  return { handle: name, status, statusLine, tone, rows: recordRows(record, now), keys: panelActions(record, seat), error, captain: Boolean(seat.captain) };
}

/** The CLI arguments for one human review decision. No revision: the CLI
 *  resolves the target from the pending review, and the actor from git. */
export function checkpointArgs(handle, record, options = {}) {
  const { decision, note } = options;
  if (!has(handle)) throw new Error("Choose a mission handle first.");
  if (decision !== "accept" && decision !== "revise") throw new Error("A review decision is accept or revise.");
  const id = record?.state?.pending_checkpoint;
  if (!id) throw new Error("This mission has no pending review.");
  const fallback = decision === "accept" ? "Accepted in the Pi mission panel" : "Revision requested in the Pi mission panel";
  return ["checkpoint", decision, handle, id, "--note", has(note) ? note : fallback];
}

/** The fields the panel edits, and the `mission step edit` flag behind each. */
export const EDIT_FIELDS = [
  { field: "instructions", label: "instructions", multiline: true },
  { field: "acceptance", label: "acceptance check", multiline: true },
  { field: "title", label: "title", multiline: false },
  { field: "checks", label: "check presets (comma list)", multiline: false },
];

/** The current text of one step field, as the editor prefills it. */
export function stepFieldValue(step, field) {
  if (field === "checks") return (step?.checks || []).join(", ");
  return String(step?.[field] ?? "");
}

/** The argv for one step edit. The revision is the one the panel read, so a
 *  write that landed in between is refused, never overwritten. */
export function stepEditArgs(handle, record, stepID, field, value) {
  if (!has(handle)) throw new Error("Choose a mission handle first.");
  if (!EDIT_FIELDS.some(f => f.field === field)) throw new Error("Unknown step field: " + field);
  if (!editableSteps(record).some(step => step.id === stepID)) throw new Error(`${stepID} is not an unstarted step.`);
  const revision = record?.state?.revision;
  if (!Number.isInteger(revision) || revision < 1) throw new Error("The record names no revision.");
  const text = field === "checks"
    ? String(value).split(",").map(name => name.trim()).filter(Boolean).join(",")
    : String(value).trim();
  if (field === "checks" ? !text : field === "title" && !text) throw new Error(`The ${field} cannot be empty.`);
  return ["step", "edit", handle, stepID, "--" + field, text, "--revision", String(revision)];
}

/** The argv for one captain note on the running attempt. The note rides the
 *  hook command, so the CLI checks the attempt token: the claim gates it. */
export function noteArgs(handle, attempt, text, eventID) {
  if (!has(handle) || !has(attempt)) throw new Error("A note needs a running attempt.");
  const message = String(text || "").trim();
  if (!message) throw new Error("The note is empty.");
  if (message.length > 4000) throw new Error("A note holds at most 4000 characters.");
  return ["hook", "note", "--handle", handle, "--attempt", attempt, "--event-id", eventID, "--message", message];
}

/** The confirmation text: what changes, from what, to what, and the command. */
export function editPreview({ handle, step, field, before, after, args }) {
  const show = text => (has(text) ? text : "(empty)");
  const lines = field === "note"
    ? [`Add a note to ${handle}:`, "", show(after)]
    : [`Edit ${step} ${field} in ${handle}`, "", "Before:", show(before), "", "After:", show(after)];
  return [...lines, "", "Runs: mission " + args.map(a => /\s/.test(a) ? JSON.stringify(a) : a).join(" ")].join("\n");
}
