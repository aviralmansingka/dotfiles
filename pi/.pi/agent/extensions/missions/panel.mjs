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
  { key: "?", action: "help", label: "help" },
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
  if (action === "close" || action === "help") return undefined;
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
const STEP_TONES = { passed: "success", running: "accent", verifying: "accent", failed: "error", needs_changes: "warning" };

/** The plan as colored parts: a dim count, then one colored mark per step with
 *  the current step bracketed and bold. The renderer paints parts; the tests
 *  read them as text. */
export function stepsParts(mission, state) {
  const steps = mission.steps || [];
  if (!steps.length) return [];
  const done = steps.filter(step => state.steps?.[step.id]?.status === "passed").length;
  const parts = [{ text: `${done}/${steps.length} passed  `, tone: "dim" }];
  steps.forEach((step, index) => {
    const status = state.steps?.[step.id]?.status;
    const mark = STEP_MARKS[status] || "·";
    const current = step.id === state.current_step;
    const text = (current ? `[${step.id} ${mark}]` : `${step.id} ${mark}`) + (index === steps.length - 1 ? "" : " ");
    parts.push({ text, tone: STEP_TONES[status] || "dim", bold: current });
  });
  return parts;
}

/** One line for the whole plan: a mark per step, the current one in brackets. */
export function stepsLine(mission, state) {
  return stepsParts(mission, state).map(part => part.text).join("").trimEnd();
}

/** The current step's checks with their newest verdicts, as colored parts. */
export function checksParts(def, attempt) {
  const names = [...new Set([...(def?.checks || []), ...(has(def?.check) ? [def.check] : [])])];
  const results = attempt?.verifications?.at(-1)?.results || [];
  const verdict = name => results.find(r => r.check === name)?.verdict;
  const parts = names.map((name, index) => {
    const found = verdict(name);
    const tone = /^pass/.test(found || "") ? "success" : /^fail/.test(found || "") ? "error" : "dim";
    const glyph = /^pass/.test(found || "") ? "✓" : /^fail/.test(found || "") ? "✗" : "";
    // A command preset is a shell line, not a name: the panel names the kind and
    // leaves the exact command to `mission step show`.
    const label = name.startsWith("cmd:") ? "cmd check" : name;
    return { text: (index ? "  " : "") + label + (glyph ? " " + glyph : ""), tone };
  });
  const verdicts = results.map(result => result.verdict);
  const passed = verdicts.filter(value => /^pass/.test(value || "")).length;
  const failed = verdicts.some(value => /^fail/.test(value || ""));
  const status = !results.length ? "" : `${failed ? "✗" : "✓"} ${passed}/${results.length}`;
  const tone = !results.length ? "text" : failed ? "error" : "success";
  return { parts, status, tone };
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
  const add = (label, value, status = "", tone = "text", parts) => {
    if (!has(value)) return;
    rows.push({ label, value: String(value), status: status || "", tone, ...(parts ? { parts } : {}) });
  };
  add("Goal", mission.goal);
  add("Steps", stepsLine(mission, state), "", "text", stepsParts(mission, state));
  const step = currentStep(mission, state);
  if (step) add("Step", has(step.def?.title) ? `${step.id} · ${step.def.title}` : step.id,
    words(STEP_LABELS, step.state?.status), step.state?.status === "failed" ? "error" : "text",
    [{ text: step.id + "  ", tone: "accent", bold: true }, { text: has(step.def?.title) ? step.def.title : "", tone: "text" }]);
  const attempts = state.attempts || [];
  const attempt = (state.active_attempt && attempts.find(a => a.id === state.active_attempt)) || attempts.at(-1);
  if (step) {
    const sameStep = attempt?.step === step.id ? attempt : undefined;
    const checks = checksParts(sameStep?.step_definition || step.def, sameStep);
    add("Checks", checks.parts.map(part => part.text).join(""), checks.status, checks.tone, checks.parts);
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
  if (latest) add("Latest", latest.text, latest.who, "dim");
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
  // A blocker is the one row that exists only when it says something. An empty
  // blocker is the normal case, so it is not a row.
  const progress = attempt?.progress || [];
  const blocker = [...progress].reverse().find(entry => has(entry.blocker))?.blocker;
  if (blocker) rows.push({ label: "Blocker", value: blocker, status: "", tone: "error" });
  return rows;
}

/** The whole panel as data: header, rows, keys, and one optional reason line. */
export function buildPanelModel(input = {}) {
  const { record, handle, error, now = Date.now(), seat = {} } = input;
  const name = record?.handle || handle || "";
  if (!record) {
    const reason = error || (name ? `No record found for ${name}.` : "A mission handle is required.");
    return { handle: name || "mission", status: "", statusLine: "", tone: "error", rows: [], keys: panelActions(undefined, seat), error: reason, captain: false };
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

/** The panel never runs wider than this: a wide pane keeps the eye on one block
 *  instead of pushing statuses to the far edge. */
export const PANEL_WIDTH = 96;

/** Reading order inside the box: what the mission is, what runs now, what is
 *  new or waiting. A blank line separates the groups. */
const PANEL_GROUPS = [["Goal", "Steps"], ["Step", "Checks", "Attempt", "Owner"], ["Latest", "Review", "Asks", "Blocker"]];

/** The whole panel as lines. Pure: `tools` supplies pi-tui's width helpers and
 *  `theme` supplies the colors, so the test suite renders it without a TUI. */
export function renderPanel(model, width, theme, tools = {}, options = {}) {
  const visible = tools.visibleWidth || (text => String(text).length);
  const truncate = tools.truncateToWidth || ((text, size) => text);
  const { help = false } = options;
  const box = Math.max(32, Math.min(PANEL_WIDTH, width));
  const inner = box - 4;
  const paint = parts => parts.map(part => {
    const text = part.bold ? theme.bold(part.text) : part.text;
    return part.tone ? theme.fg(part.tone, text) : text;
  }).join("");
  const plainWidth = parts => parts.reduce((total, part) => total + visible(part.text), 0);
  const fill = size => " ".repeat(Math.max(0, size));
  const edge = text => theme.fg("dim", text);
  const body = parts => edge("│ ") + paint(parts) + fill(inner - plainWidth(parts)) + edge(" │");
  const blank = () => edge("│ ") + fill(inner) + edge(" │");

  // A part list clipped to a budget: the last part that overflows is cut, and
  // the rest is dropped, so a colored run never leaks past the border.
  const clip = (parts, budget) => {
    const out = [];
    let left = budget;
    for (const part of parts) {
      const size = visible(part.text);
      if (size <= left) { out.push(part); left -= size; continue; }
      if (left > 1) out.push({ ...part, text: truncate(part.text, left) });
      break;
    }
    return out;
  };

  const title = model.handle || "mission";
  const status = model.statusLine || "";
  const topFill = Math.max(0, box - 8 - visible(title) - visible(status));
  const lines = [
    edge("╭─ ") + theme.fg("accent", theme.bold(title)) + edge(" " + "─".repeat(topFill) + " ") +
      (status ? theme.fg(model.tone || "text", status) : "") + edge(" ─╮"),
  ];

  if (help) {
    lines.push(blank());
    for (const entry of model.keys) {
      // A key that works needs no reason: the blank space says it is ready.
      const reason = entry.enabled ? "" : entry.reason || "";
      const key = [{ text: entry.key.padEnd(4), tone: entry.enabled ? "accent" : "dim", bold: entry.enabled }];
      const label = [{ text: entry.label.padEnd(15), tone: entry.enabled ? "text" : "dim" }];
      lines.push(body([...key, ...label, { text: reason, tone: entry.enabled ? "success" : "dim" }]));
    }
    lines.push(blank());
  } else if (model.error) {
    lines.push(body([{ text: model.error, tone: "error" }]));
  } else {
    const shown = new Set();
    PANEL_GROUPS.forEach((group, index) => {
      const rows = group.flatMap(label => model.rows.filter(row => row.label === label));
      if (!rows.length) return;
      if (index) lines.push(blank());
      rows.forEach(showing => shown.add(showing));
      for (const row of rows) {
        const parts = row.parts?.length ? row.parts : [{ text: row.value, tone: row.tone }];
        const statusParts = row.status ? [{ text: row.status, tone: row.tone }] : [];
        const room = Math.max(6, inner - LABEL_COLUMN - 1 - (row.status ? visible(row.status) + 2 : 0));
        const value = clip(parts, room);
        const gap = Math.max(1, inner - LABEL_COLUMN - 1 - plainWidth(value) - (row.status ? visible(row.status) : 0));
        lines.push(body([
          { text: row.label.padEnd(LABEL_COLUMN), tone: "dim" }, { text: " " },
          ...value, { text: fill(gap) }, ...statusParts,
        ]));
      }
    });
    // A row outside the declared groups still shows: a new fact must not vanish.
    const extra = model.rows.filter(row => !shown.has(row));
    for (const row of extra) {
      lines.push(body([{ text: row.label.padEnd(LABEL_COLUMN), tone: "dim" }, { text: " " }, { text: row.value, tone: row.tone }]));
    }
  }

  // Only the keys that work now, plus help and close: the row always fits, and
  // `?` explains every dimmed key with its reason.
  const keys = help
    ? [{ key: "?", label: "back" }, { key: "esc", label: "close" }]
    : [...model.keys.filter(entry => entry.enabled && entry.action !== "close" && entry.action !== "help"), { key: "?", label: "help" }, { key: "esc", label: "close" }];
  const footerParts = [];
  keys.forEach((entry, index) => {
    if (index) footerParts.push({ text: "   " });
    footerParts.push({ text: entry.key, tone: "accent", bold: true }, { text: " " + entry.label, tone: "text" });
  });
  const footerFill = Math.max(0, box - 5 - plainWidth(footerParts));
  lines.push(edge("╰─ ") + paint(footerParts) + edge(" " + "─".repeat(footerFill) + "╯"));
  return lines;
}
