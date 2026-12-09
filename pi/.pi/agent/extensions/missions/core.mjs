import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { createHash, randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync, renameSync, existsSync, realpathSync, readdirSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, resolve } from "node:path";

const exec = promisify(execFile);
const hash = text => createHash("sha256").update(text).digest("hex");
export const slug = title => title.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "").slice(0, 64).replace(/-$/, "");
const active = a => a && ["running", "reported"].includes(a.status);

export const CAPTAIN_AGENT = "mission-captain";
export const WORKER_AGENT = "mission-worker";

export function driverTask(handle, launchID) {
  return [
    `You are the driver for mission ${handle}, not its worker. You hold the claim on this work request.`,
    ...(launchID ? [`Attach first: call mission with action=attach, handle=${handle}, launch_id=${launchID}. Its returned step brief and the missions skill describe the work, but you send that work out.`] : []),
    "Duty 1 — hold the claim: this session owns the attempt and keeps the mission tool. Report structured progress, and call mission action=verify and mission action=finish only after a judge records a pass.",
    "Duty 2 — subagents do all step work: you never edit repository code and you never write a step artifact. For each step, spawn one work subagent (agent=worker) with the step brief, its artifact path, and the acceptance criteria, then wait for its result.",
    "Duty 3 — subagents judge: after the work subagent reports, call mission action=judge and spawn one judge subagent (agent=worker, name=judge-<step>) with the returned task verbatim. Never judge your own work and never reuse the work subagent's session. The judge reads the artifact, runs the CLI checks itself through mission verify, and records its verdict with reasons as progress. When the step's checks include a cmd: check, the passed check is the verdict, so spawn no judge.",
    "Duty 4 — advance in the same turn: after a judge records a pass, spawn the next step's work subagent in that same turn instead of ending it. A pending checkpoint is the only reason to stop between steps.",
    "Touchpoint — you answer the human's status and admin prompts in this session. Status: call mission action=status and report what is running, what passed, and what is next, plus any review or blocker, in plain words. Admin: run the change through an existing command — mission action=edit (with the revision you reported), mission action=retry, mission action=fail, or a checkpoint decision the human explicitly gives — then confirm the result. A stale edit is refused, never forced. Stop at human checkpoints and never approve one yourself.",
    "Keep the mission worktree as this session's cwd and keep the mission tool available for later steps. Do not launch another mission owner.",
  ].join("\n");
}

export function judgeTask({ handle, attempt, step, artifact, evidence, acceptance, checks, vault, binary = "mission", cwd }) {
  const cli = `"${binary}" --json --vault "${vault}"`;
  return [
    `You are the judge for step ${step} of mission ${handle}. You are independent of the work subagent that produced the artifact. You edit no file and you write no step artifact.`,
    "",
    `Artifact: ${artifact}`,
    `Acceptance criteria: ${acceptance}`,
    `Check list: ${checks.join(", ")}`,
    "",
    "1. Read the artifact in full. Judge it against the acceptance criteria, not against the subagent's summary.",
    "2. Run the CLI checks yourself:",
    `   ${cli} verify ${handle} --attempt ${attempt}`,
    "3. Read the verification it returns: every check verdict, its summary, and the evidence paths under the attempt's artifacts directory.",
    "4. Record your verdict with reasons as the attempt's progress, citing the artifact and the check logs you read:",
    `   ${cli} progress ${handle} --attempt ${attempt} --event-id judge-${attempt} --status ready --summary "verdict: pass — <reasons>" --evidence ${evidence}`,
    "   A failed verdict records --status blocked --blocker \"<what must change>\" instead of --status ready. A passing verdict must still name what you checked.",
    "5. Return the same verdict as your final message: the decision, the reasons, and the check evidence you relied on. Report no progress on the step's behalf otherwise, do not call finish, and change no repository file.",
    "",
    `Work in ${cwd}.`,
  ].join("\n");
}

export function pendingCount(symbol) {
  const fn = globalThis[Symbol.for(symbol)];
  if (typeof fn !== "function") return 0;
  try { const n = fn(); return Number.isFinite(n) && n >= 0 ? n : Infinity; } catch { return Infinity; }
}
export function quiescent(event, ctx) {
  return event.aborted === false && event.outcome === "completed" && ctx.isIdle() && !ctx.hasPendingMessages() &&
    pendingCount("pi-subagents/running-children-count") === 0 && pendingCount("pi-subagents/keep-open-count") === 0;
}

export const INSPECTION_TOOLS = new Set(["read", "grep", "find", "ls", "tool_search", "mission", "mermaid"]);

export const TRACKING_SAFE_TOOLS = new Set([...INSPECTION_TOOLS, "bash"]);

export function trackingFailureBlock(toolName, error) {
  if (TRACKING_SAFE_TOOLS.has(toolName)) return undefined;
  return "Mission tracking must recover before work continues: " + error;
}

export const CLOSED_MISSION_STATUSES = new Set(["waiting", "review", "done", "failed", "closed"]);

const CONTINUABLE_STEP_STATUSES = new Set(["pending", "needs_changes"]);

export function driverStatus(record) {
  const state = record?.state;
  if (!state) return ["No mission record to report."];
  const steps = record.mission?.steps || [];
  const title = id => steps.find(s => s.id === id)?.title || id;
  const status = id => state.steps?.[id]?.status || "pending";
  const lines = [`Mission ${record.handle} is ${state.status}.`];
  const attempts = state.attempts || [];
  const running = attempts.find(a => a.id === state.active_attempt);
  const report = running?.progress?.at(-1);
  if (running) {
    lines.push(`Running step ${running.step} (${title(running.step)}) under attempt ${running.id}${report ? `; last report: ${report.summary}` : ""}.`);
  } else if (state.current_step && status(state.current_step) !== "passed") {
    lines.push(`Current step ${state.current_step} (${title(state.current_step)}) is ${status(state.current_step)}.`);
  }
  const passed = steps.filter(s => status(s.id) === "passed").map(s => `${s.id} (${s.title})`);
  lines.push(passed.length ? `Passed: ${passed.join(", ")}.` : "Nothing has passed yet.");
  if (state.pending_checkpoint) {
    const def = (record.mission?.checkpoints || []).find(c => c.id === state.pending_checkpoint);
    lines.push(`Review ${state.pending_checkpoint} waits${def?.after ? ` after ${def.after}` : ""}: ${def?.question || "decide the checkpoint"}`);
  }
  const next = steps.find(s => CONTINUABLE_STEP_STATUSES.has(status(s.id)));
  lines.push(next ? `Next: ${next.id} (${next.title}).` : "Next: no step is left to run.");
  const stalled = [...attempts].reverse().map(a => a.progress?.at(-1)).find(p => p?.blocker);
  if (stalled) lines.push(`Blocker: ${stalled.blocker}`);
  return lines;
}

export function pendingReviewOf(record) {
  if (!record) return null;
  if (record.pending_review) return record.pending_review;
  const state = record.state;
  const id = state?.pending_checkpoint;
  if (!id) return null;
  const cs = state.checkpoints?.[id];
  if (!cs || cs.status !== "pending") return null;
  const def = (record.mission?.checkpoints || []).find(c => c.id === id);
  return { id, question: def?.question || "", evidence: cs.evidence || "" };
}

export function missionToolBlock({ toolName, action, current = null, tracked = true, expectedAttachment = false }) {
  const record = current?.record;
  const review = pendingReviewOf(record);
  if (review && toolName === "mission" && action === "finish") {
    const next = record?.next_command || `mission review ${record?.handle} ${review.id} accept --note "Reviewed the evidence"`;
    return `Review ${review.id} is waiting. Decide with: ${next}`;
  }
  if (INSPECTION_TOOLS.has(toolName)) return undefined;
  if (!tracked) return expectedAttachment ? "Restore the mission credential cache before changing repository files." : undefined;
  const status = record?.state?.status;
  if (CLOSED_MISSION_STATUSES.has(status)) return undefined;
  if (current?.attempt) return undefined;
  return "No active mission step. Inspect the review or explicitly pick up next.";
}

export function missionContinues(state) {
  if (state?.status !== "ready" || state.pending_checkpoint) return false;
  return Object.values(state.steps ?? {}).some(step => CONTINUABLE_STEP_STATUSES.has(step.status));
}

export function trooperStatus(status) {
  const value = String(status ?? "").trim().toLowerCase();
  if (["done", "completed", "succeeded", "sentinel", "agent-gone"].includes(value)) return "ready";
  if (value === "stalled") return "needs-input";
  return "blocked";
}

export function trooperName(completion) {
  const name = completion?.details?.name;
  return typeof name === "string" ? name.trim().replace(/\s+/g, " ").slice(0, 64) : "";
}

const PRESENTATION_NOISE = [
  /^Sub-agent ".*" (completed|failed|timed out|never started|stalled|pane was closed)/,
  /^Adopted sub-agent ".*" error:/,
  /^Recovered at parent restart/,
  /^Do not wait further:/,
  /^Nothing ran, so there is nothing to resume/,
  /^Do not treat this as an error/,
  /^It is still alive and still owns its tab/,
  /^Ask the user what to do next:/,
  /^The subagent did not produce a result\./,
  /^Follow up with subagent_message/,
];
const PRESENTATION_LABELS = [/Partial results attached:$/, /Last harvest:$/];

export function trooperLine(content, limit = 160) {
  const text = Array.isArray(content)
    ? content.map(part => (typeof part === "string" ? part : part?.text ?? "")).join("\n\n")
    : String(content ?? "");
  const paragraphs = text.replace(/\r\n/g, "\n").split(/\n\s*\n/)
    .map(part => PRESENTATION_LABELS.reduce((line, label) => line.replace(label, ""), part.replace(/\s+/g, " ").trim()).trim())
    .filter(Boolean);
  const body = paragraphs.find(part => !PRESENTATION_NOISE.some(noise => noise.test(part))) ?? "";
  return body.length > limit ? body.slice(0, limit - 1).trimEnd() + "…" : body;
}

export function trooperReport(message) {
  if (message?.customType !== "subagent_result") return null;
  const details = message.details ?? {};
  const trooper = trooperName(message);
  if (!trooper) return null;
  const status = trooperStatus(details.status);
  const summary = trooperLine(message.content) || `${trooper} finished`;
  const follow = `subagent_message({ name: "${trooper}" })`;
  const next = status === "ready" ? "Read the result in this session"
    : status === "needs-input" ? `Steer it with ${follow}` : `Resume or replace it with ${follow}`;
  const session = String(details.sessionFile || details.sessionId || trooper);
  const report = { id: "trooper-" + hash([session, status, summary].join("\u0000")).slice(0, 24), trooper, status, summary, next };
  const sessionID = String(details.sessionId ?? "").trim();
  const sessionFile = String(details.sessionFile ?? "").trim();
  if (sessionID) report.session = sessionID;
  if (sessionFile) report.session_file = sessionFile;
  if (status !== "ready") report.blocker = trooperLine(details.errorMessage ?? details.error ?? "", 160) || summary;
  return report;
}

export const DROPPABLE_EVENT_CODES = new Set(["event_conflict", "stale_attempt", "claim_lost", "attempt_terminal", "closed", "not_found", "invalid_handle"]);
export function droppableEventError(message) {
  return DROPPABLE_EVENT_CODES.has(/^([a-z_]+): /.exec(String(message ?? ""))?.[1] ?? "");
}

export function isJudge(trooper) {
  return String(trooper ?? "").trim().toLowerCase().startsWith("judge");
}

export const OUTBOX_FAILURE_LIMIT = 3;

export const FAILED_OUTBOX_LIMIT = 20;

export const OUTBOX_NOTICE_LIMIT = 20;

export function outboxErrorCode(message) {
  const text = String(message ?? "").trim();
  return /^([a-z_]+): /.exec(text)?.[1] ?? (text.split("\n")[0].slice(0, 60) || "unknown");
}

export function setAsideNotice(item, error) {
  const code = outboxErrorCode(error);
  return item.report
    ? `1 report could not be recorded: ${item.report.trooper} (${code})`
    : `1 hook could not be recorded: ${item.event?.type || "unknown"} (${code})`;
}

export const DROPPABLE_REPORT_CODES = DROPPABLE_EVENT_CODES;
export function droppableReportError(message) {
  return droppableEventError(message);
}

function pwdPath(answer) {
  const text = String(answer ?? "").trim();
  if (!text) return null;
  const path = text.startsWith("file://") ? text.replace(/^file:\/\/[^/]*/, "") : text;
  if (!path.startsWith("/")) return null;
  try { return decodeURIComponent(path); } catch { return path; }
}

function seatRefusal({ blockID, blockCwd, cwd }) {
  if (blockCwd === undefined) {
    return `No mission seat: no Rex block (REX_BLOCK empty). Start this session in a Rex block in the mission worktree.`;
  }
  return blockCwd === null
    ? `Rex block ${blockID} reports no cwd, and this session runs in ${cwd}. Check the block still runs a shell in the mission worktree, or resume this session there.`
    : `Rex block ${blockID} reports ${blockCwd} but this session runs in ${cwd}. Resume this session in ${blockCwd}.`;
}

export class MissionBridge {
  constructor(options = {}) {
    this.env = options.env || process.env;
    this.vault = resolve((this.env.MISSION_VAULT || join(homedir(), "vault")).replace(/^~(?=\/|$)/, homedir()));
    if (existsSync(this.vault)) this.vault = realpathSync(this.vault);
    this.binary = this.env.MISSION_BIN || "mission";
    this.cacheDir = this.env.MISSION_STATE_DIR || join(this.env.XDG_STATE_HOME || join(homedir(), ".local/state"), "pi-missions");
    this.run = options.run || (async (bin, args, options = {}) => {
      const r = await exec(bin, args, { encoding: "utf8", timeout: 180000, maxBuffer: 32 << 20, ...options });
      return r.stdout;
    });
    this.hint = null;
    this.error = null;
    this.notices = [];
    this.warned = new Set();
    this.contractAttempt = null;
    this.ledgerAttempt = null;
    this.surfaceSession = null;
    this.surface = null;
    this.expectedAttachment = false;
  }
  key(ctx) { return join(this.cacheDir, hash(this.vault + "\0" + ctx.sessionManager.getSessionId()) + ".json"); }
  save(ctx) {
    mkdirSync(this.cacheDir, { recursive: true, mode: 0o700 });
    const file = this.key(ctx), temp = file + "." + randomUUID();
    writeFileSync(temp, JSON.stringify(this.hint), { mode: 0o600 }); renameSync(temp, file);
  }
  briefFile(definition, body) {
    const file = join(mkdtempSync(join(tmpdir(), "mission-brief-")), "brief.md");
    writeFileSync(file, "---\n" + JSON.stringify(definition) + "\n---\n" + body, { mode: 0o600 });
    return file;
  }
  writeJSON(file, value) {
    mkdirSync(join(file, ".."), { recursive: true, mode: 0o700 });
    const temp = file + "." + randomUUID();
    writeFileSync(temp, JSON.stringify(value, null, 2) + "\n", { mode: 0o600 });
    renameSync(temp, file);
  }
  async call(args) {
    const env = { ...this.env };
    for (const key of Object.keys(env)) if (key.startsWith("MISSION_")) delete env[key];
    let stdout;
    try { stdout = await this.run(this.binary, ["--json", "--vault", this.vault, ...args], { env }); }
    catch (e) { stdout = e.stdout; if (!stdout) throw new Error("Mission CLI unavailable: " + e.message); }
    let r;
    try { r = JSON.parse(stdout); } catch { throw new Error("Mission CLI returned invalid JSON"); }
    if (!r.ok) throw new Error(`${r.error?.code}: ${r.error?.message}`);
    if (existsSync(this.vault)) this.vault = realpathSync(this.vault);
    return r.data;
  }
  async openDesk() {
    const out = await this.run(
      "rex",
      ["split", "--split=right", "--json", "--", this.binary, "--vault", this.vault, "ui"],
      { env: this.env },
    );
    const created = JSON.parse(out);
    const block = Array.isArray(created?.block_ids) ? created.block_ids[0] : undefined;
    if (!block) throw new Error("rex split returned no block for the mission desk.");
    return block;
  }
  async common(cwd) { return realpathSync((await this.run("git", ["-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir"])).trim()); }
  async assertSurface(ctx) {
    const cwd = realpathSync(ctx.cwd);
    const blockID = this.env.REX_BLOCK || "";
    if (blockID) {
      const info = await this.seatCwd();
      const here = info ? realpathSync(info) : null;
      if (here === cwd) {
        this.surfaceSession = ctx.sessionManager.getSessionId();
        this.surface = { workspace: this.env.REX_SESSION, pane: blockID };
        return this.surface;
      }
      throw new Error(seatRefusal({ blockID, blockCwd: here, cwd }));
    }
    throw new Error(seatRefusal({ blockID, cwd }));
  }
  async restore(ctx) {
    this.hint = null; this.error = null; this.surfaceSession = null; this.expectedAttachment = false;
    this.contractAttempt = null;
    this.ledgerAttempt = null;
    const file = this.key(ctx);
    if (!existsSync(file)) return;
    this.expectedAttachment = true;
    this.hint = JSON.parse(readFileSync(file, "utf8"));
    if (this.hint.session !== ctx.sessionManager.getSessionId() || this.hint.vault !== this.vault)
      throw new Error("Mission credential cache identity mismatch");
    await this.assertSurface(ctx);
    await this.flush(ctx);
    return this.current(ctx);
  }
  async current(ctx) {
    if (!this.hint) return null;
    if (this.surfaceSession !== ctx.sessionManager.getSessionId()) throw new Error("Restore the mission's attachment before continuing.");
    const r = await this.call(["steps", this.hint.handle, "--record"]);
    const b = r.state.runtime;
    if (!b || b.session_id !== ctx.sessionManager.getSessionId() || b.cwd !== realpathSync(ctx.cwd) || b.session_file !== realpathSync(ctx.sessionManager.getSessionFile() || ""))
      throw new Error("Mission owner differs from this session; tracking is suspended.");
    const a = (r.state.attempts || []).find(x => x.id === r.state.active_attempt) || null;
    const mine = Boolean(a?.session_id) && a.session_id === ctx.sessionManager.getSessionId();
    if (mine && this.hint.attempt !== a.id) { this.hint.attempt = a.id; this.save(ctx); }
    if (active(a) && !mine) throw new Error("Mission attempt changed; explicitly attach before continuing.");
    this.ledgerAttempt = a?.id ?? null;
    return { record: r, attempt: a };
  }
  async attach(ctx, handle, launchID, agent) {
    if (this.hint && this.hint.handle !== handle) throw new Error("This session already tracks another mission.");
    const surface = await this.assertSurface(ctx);
    const record = await this.call(["steps", handle, "--record"]);
    const binding = record.state.runtime;
    if (binding && binding.cwd !== realpathSync(ctx.cwd)) throw new Error("This mission is bound to another worktree: " + binding.cwd);
    if (binding?.session_id && binding.session_id !== ctx.sessionManager.getSessionId()) throw new Error("Resume the existing Pi owner: " + binding.session_id);
    const previous = this.hint;
    this.hint ||= { handle, session: ctx.sessionManager.getSessionId(), vault: this.vault, outbox: [],
      autoContinue: Boolean(launchID) || this.env.PI_SUBAGENT_AGENT === "mission-worker" };
    this.save(ctx);
    try {
      const args = ["attach", handle, "--session-id", ctx.sessionManager.getSessionId(), "--session-file", ctx.sessionManager.getSessionFile() || "",
        "--cwd", ctx.cwd, "--workspace", surface.workspace, "--pane", surface.pane,
        "--agent", agent || (launchID ? CAPTAIN_AGENT : WORKER_AGENT)];
      if (this.env.MISSION_RUN) args.push("--attempt", this.env.MISSION_RUN);
      if (launchID) args.push("--launch-id", launchID);
      const c = await this.call(args);
      this.expectedAttachment = true;
      this.hint.attempt = c.attempt.id; this.hint.launchID = launchID;
      this.ledgerAttempt = c.attempt.id;
      const own = !binding?.session_id || binding.session_id === ctx.sessionManager.getSessionId();
      if (own) this.hint.autoContinue = true;
      this.save(ctx);
      await this.record(ctx, { type: "session-start", summary: "Pi session attached" });
      return this.publicClaim(c);
    } catch (e) { if (previous) this.hint = previous; throw e; }
  }
  contractTurn(attempt) {
    if (!attempt?.id || this.contractAttempt === attempt.id) return false;
    this.contractAttempt = attempt.id;
    return true;
  }
  publicClaim(c) {
    return { handle: c.handle, step: c.step, attempt: c.attempt.id, context: c.context || "", driver: c.driver || [],
      artifact: c.environment.MISSION_ARTIFACT, brief_file: c.environment.MISSION_BRIEF, cwd: c.attempt.cwd };
  }
  async flush(ctx) {
    const previous = this.flushing || Promise.resolve();
    const pending = previous.catch(() => {}).then(() => this.flushOutbox(ctx));
    this.flushing = pending;
    try { await pending; } finally { if (this.flushing === pending) this.flushing = null; }
  }
  async flushOutbox(ctx) {
    if (!this.hint?.attempt) return;
    while (this.hint.outbox.length) {
      const item = this.hint.outbox[0];
      try { await this.deliver(item); }
      catch (e) {
        if (droppableEventError(e.message)) { }
        else {
          item.failures = (item.failures || 0) + 1;
          if (item.failures < OUTBOX_FAILURE_LIMIT) { this.save(ctx); throw e; }
          this.setAside(item, e.message);
          this.hint.outbox.shift(); this.save(ctx);
          continue;
        }
      }
      this.hint.outbox.shift(); this.save(ctx);
    }
    this.error = null;
  }
  setAside(item, message) {
    const entry = { at: new Date().toISOString(), attempt: item.attempt, failures: item.failures,
      error: String(message ?? ""), ...(item.report ? { report: item.report } : { event: item.event }) };
    this.hint.failed = [...(this.hint.failed || []), entry].slice(-FAILED_OUTBOX_LIMIT);
    this.notice(setAsideNotice(item, message));
  }
  notice(text) { this.notices = [...this.notices, text].slice(-OUTBOX_NOTICE_LIMIT); }
  takeNotices() { const notes = this.notices; this.notices = []; return notes; }
  async deliver(item) {
    if (item.report) {
      const r = item.report;
      const args = ["progress", this.hint.handle, "--attempt", item.attempt, "--event-id", r.id,
        "--actor", r.trooper];
      if (isJudge(r.trooper)) {
        if (!r.session) throw new Error("usage: a judge progress needs --session-id naming the judge session");
        args.push("--session-id", r.session);
        if (r.session_file) args.push("--session-file", r.session_file);
      }
      args.push("--status", r.status, "--summary", r.summary);
      if (r.next) args.push("--next", r.next);
      if (r.blocker) args.push("--blocker", r.blocker);
      return this.call(args);
    }
    const e = item.event;
    const args = ["hook", e.type, "--handle", this.hint.handle, "--attempt", item.attempt, "--event-id", e.id,
      "--session-id", e.session_id, "--session-file", e.session_file, "--pane", e.pane_id || "", "--workspace", e.workspace_id || "", "--message", e.summary || ""];
    if (e.tool) args.push("--tool", e.tool);
    if (e.model) args.push("--model", e.model);
    if (e.quiescent) args.push("--quiescent");
    return this.call(args);
  }
  async report(ctx, message) {
    const attempt = this.ledgerAttempt;
    if (!attempt) return;
    const report = trooperReport(message);
    if (!report) return;
    if (isJudge(report.trooper) && !report.session) {
      if (!this.warned.has(report.id)) {
        if (this.warned.size >= 256) this.warned.clear();
        this.warned.add(report.id);
        this.notice(setAsideNotice({ report }, "usage: a judge progress needs --session-id naming the judge session"));
      }
      return;
    }
    if (this.hint.outbox.some(item => item.report?.id === report.id)) return;
    if (this.hint.outbox.length >= 128) throw new Error("Mission hook outbox full; restore CLI recording before continuing.");
    this.hint.outbox.push({ attempt, report });
    this.save(ctx); await this.flush(ctx);
  }
  async record(ctx, event) {
    const attempt = this.ledgerAttempt;
    if (!attempt) return;
    if (this.hint.outbox.length >= 128) throw new Error("Mission hook outbox full; restore CLI recording before continuing.");
    const seat = this.eventSeat();
    this.hint.outbox.push({ attempt, event: { id: randomUUID(), session_id: ctx.sessionManager.getSessionId(),
      session_file: ctx.sessionManager.getSessionFile(), pane_id: seat.pane, workspace_id: seat.workspace,
      model:ctx.model ? `${ctx.model.provider}/${ctx.model.id}` : undefined, ...event } });
    this.save(ctx); await this.flush(ctx);
  }
  async end(ctx, event) {
    await this.record(ctx, { type: "agent-end", summary: "Pi turn ended; automatic continuations may still run" });
  }
  async settled(ctx, event) {
    await this.record(ctx, { type: "agent-settled", summary: "Pi run settled", quiescent: quiescent(event, ctx) });
  }
  mux() { return "rex"; }
  async start(ctx, handle) {
    if (this.env.PI_SUBAGENT_NAME) throw new Error("Launch missions from the captain; workers own only their assigned mission.");
    const initial = await this.call(["steps", handle, "--record"]);
    const repos = await this.call(["repo", "list"]);
    const repo = repos.find(r => r.slug === initial.mission.repo);
    const checkout = repo?.checkouts?.[(await import("node:os")).hostname()];
    if (!checkout) throw new Error("Register a local repository checkout first.");
    await this.call(["workspace", handle]);
    const deployment = await this.call(["deploy", handle, "--mux", this.mux()]);
    const runtime = (await this.call(["steps", handle, "--record"])).state.runtime;
    if (deployment.focused) {
      return { launched: false, reason: "The captain seat is already live; it was focused instead of seated again.", runtime };
    }
    return { launched: true, runtime, session_file: deployment.session_file || runtime.session_file,
      pane: deployment.pane || runtime.pane, workspace: runtime.workspace };
  }
  launchDir() { return join(this.cacheDir, "launches"); }
  pendingLaunches() {
    const dir = this.launchDir();
    if (!existsSync(dir)) return [];
    const out = [];
    for (const name of readdirSync(dir)) {
      if (!name.endsWith(".json")) continue;
      const file = join(dir, name);
      try {
        const request = JSON.parse(readFileSync(file, "utf8"));
        if (request?.state === "pending" && request.handle) out.push({ ...request, file });
      } catch { }
    }
    return out;
  }
  claimLaunch(request, sessionID) {
    let live;
    try { live = JSON.parse(readFileSync(request.file, "utf8")); } catch { return false; }
    if (live?.state !== "pending") return false;
    this.writeJSON(request.file, { ...live, state: "claimed", claimed_by: sessionID,
      updated_at: new Date().toISOString() });
    return true;
  }
  settleLaunch(request, patch) {
    let live;
    try { live = JSON.parse(readFileSync(request.file, "utf8")); } catch { live = request; }
    const { file, ...rest } = live;
    this.writeJSON(request.file, { ...rest, ...patch, updated_at: new Date().toISOString() });
  }
  async sessionRepo(ctx) {
    const common = await this.common(ctx.cwd);
    for (const repo of await this.call(["repo", "list"])) {
      for (const path of Object.values(repo.checkouts || {})) {
        try { if (await this.common(path) === common) return repo.slug; } catch { }
      }
    }
    return null;
  }
  seat() { return { workspace: this.env.REX_SESSION || "", label: this.env.REX_BLOCK || "" }; }
  eventSeat() {
    if (this.surface) return this.surface;
    return { workspace: this.env.REX_SESSION, pane: this.env.REX_BLOCK };
  }
  async procCwd(pid) {
    try {
      return process.platform === "darwin"
        ? String(await this.run("lsof", ["-a", "-p", String(pid), "-d", "cwd", "-Fn"], { env: this.env }))
          .split("\n").find(line => line.startsWith("n/"))?.slice(1) || null
        : String(await this.run("readlink", [`/proc/${pid}/cwd`], { env: this.env })).trim() || null;
    } catch { return null; }
  }
  async blockCwd() {
    try {
      const out = String(await this.run("rex", ["block", "call", "-b", this.env.REX_BLOCK, "pwd"], { env: this.env }));
      let answer = out;
      try { answer = JSON.parse(out)?.pwd ?? out; } catch { }
      return pwdPath(answer);
    } catch { return null; }
  }
  async seatCwd() {
    const own = await this.blockCwd();
    if (own) return own;
    try {
      const out = await this.run("rex", ["block", "call", "-b", this.env.REX_BLOCK, "process"], { env: this.env });
      const info = JSON.parse(out);
      const known = info?.foreground?.cwd || info?.child?.cwd;
      if (known) return known;
      let pid = info?.foreground?.pid ?? info?.child?.pid;
      for (let depth = 0; pid && depth < 3; depth++) {
        let child = null;
        try { child = String(await this.run("pgrep", ["-P", String(pid)], { env: this.env })).trim().split("\n")[0] || null; }
        catch { child = null; }
        if (!child || !/^\d+$/.test(child)) return null;
        const cwd = await this.procCwd(child);
        if (cwd) return cwd;
        pid = child;
      }
      return null;
    } catch { return null; }
  }
  async workspaceLive(_workspace) { return false; }
  async mayClaim(request, repo, seat, common) {
    if (request.repo !== repo) return false;
    if (request.owner_common && common && request.owner_common !== common) return false;
    if (!request.owner_workspace || request.owner_workspace === seat.workspace) return true;
    return !(await this.workspaceLive(request.owner_workspace));
  }
  claimRank(request, seat) {
    if (request.owner_workspace && request.owner_workspace === seat.workspace) return 0;
    return request.owner_workspace ? 2 : 1;
  }
  async sweepLaunches(ctx) {
    if (this.sweeping) return this.sweeping;
    this.sweeping = (async () => {
      if (this.env.PI_SUBAGENT_NAME) return;
      const pending = this.pendingLaunches();
      if (!pending.length) return;
      if (!ctx.isIdle() || ctx.hasPendingMessages()) return;
      const repo = await this.sessionRepo(ctx);
      if (!repo) return;
      const seat = this.seat();
      let common = null;
      try { common = await this.common(ctx.cwd); } catch { }
      const candidates = [];
      for (const request of pending) if (await this.mayClaim(request, repo, seat, common)) candidates.push(request);
      candidates.sort((a, b) => this.claimRank(a, seat) - this.claimRank(b, seat));
      const request = candidates[0];
      if (!request || !this.claimLaunch(request, ctx.sessionManager.getSessionId())) return;
      try {
        const result = await this.start(ctx, request.handle);
        const launched = result?.launched === true;
        this.settleLaunch(request, { state: launched ? "started" : "failed", launch_id: result?.runtime?.launch_id,
          ...(launched ? { workspace: result?.workspace, pane: result?.pane, session_file: result?.session_file }
            : { error: result?.reason || "the launch was not acknowledged" }) });
      } catch (e) {
        this.settleLaunch(request, { state: "failed", error: e.message });
      }
    })();
    try { await this.sweeping; } finally { this.sweeping = null; }
  }
  async action(ctx, p, eventID = randomUUID()) {
    const handle = p.handle || this.hint?.handle;
    if (p.action === "list") return (await this.call(["steps", "--record"])).map(r => ({handle:r.handle,title:r.mission.title,status:r.state.status,step:r.state.current_step,checkpoint:r.state.pending_checkpoint}));
    if (p.action === "create") {
      if (!p.repo || !p.title || !p.goal || !p.steps?.length) throw new Error("Create needs repo, title, goal, and step titles.");
      const brief = { title: p.title, goal: p.goal, kind: p.kind || "implementation", steps: p.steps.map(title => ({ title })) };
      return this.call(["create", p.handle || `${p.repo}/${slug(p.title)}`, "--file", this.briefFile(brief, "")]);
    }
    if (!handle) throw new Error("Choose a mission handle first.");
    if (p.action === "start") return this.start(ctx, handle);
    if (p.action === "attach" || p.action === "next") return this.attach(ctx, handle, p.launch_id || this.hint?.launchID, p.agent);
    if (p.action === "status") {
      const record = await this.call(["steps", handle, "--record"]);
      return { ...record, summary: driverStatus(record) };
    }
    if (p.action === "steps") return this.call(["steps", handle]);
    if (p.action === "retry") return this.call(["reopen", handle]);
    if (p.action === "edit") {
      if (!p.step) throw new Error("Edit needs a step id.");
      const record = await this.call(["steps", handle, "--record"]);
      const steps = record.mission.steps.map(st => st.id !== p.step ? st : {
        ...st, ...Object.fromEntries(["instructions", "acceptance", "output", "checks"].filter(k => p[k] !== undefined).map(k => [k, p[k]])) });
      if (!steps.some(st => st.id === p.step)) throw new Error(`Step ${p.step} not found.`);
      const revision = Number.isInteger(p.revision) && p.revision > 0 ? p.revision : record.state.revision;
      const { title, goal, kind, checkpoints } = record.mission;
      return this.call(["create", handle, "--file", this.briefFile({ title, goal, kind, steps, checkpoints }, record.mission.brief || ""), "--revision", String(revision)]);
    }
    if (!this.hint?.attempt || handle !== this.hint.handle) throw new Error("Attach this session before reporting progress.");
    await this.flush(ctx);
    const current = await this.current(ctx);
    if (!active(current?.attempt)) throw new Error("No active step; inspect checkpoints or explicitly pick up next.");
    const attempt = current.attempt.id;
    if (p.action === "judge") {
      const a = current.attempt;
      const st = a.Definition || (current.record.mission.steps || []).find(s => s.id === a.step) || {};
      const checks = [...new Set(["nonempty-artifact", ...(st.checks || [])])];
      const artifact = join(this.vault, "6_missions", handle, a.artifact);
      const task = judgeTask({ handle, attempt, step: a.step, artifact, evidence: a.artifact,
        acceptance: st.acceptance || "", checks, vault: this.vault, binary: this.binary, cwd: a.cwd });
      return { handle, attempt, step: a.step, artifact, acceptance: st.acceptance || "", checks,
        agent: "worker", name: "judge-" + a.step, task };
    }
    const args = [p.action === "finish" ? "complete" : p.action, handle, "--attempt", attempt];
    if (p.action === "progress") {
      args.push("--status", p.status || "working", "--summary", p.summary || "", "--event-id", p.event_id || eventID);
      if (p.actor) args.push("--actor", p.actor);
      if (p.next) args.push("--next", p.next);
      if (p.blocker) args.push("--blocker", p.blocker);
      for (const evidence of p.evidence || []) args.push("--evidence", evidence);
    } else if (p.action === "finish" || p.action === "fail") { if (p.summary) args.push("--note", p.summary); }
    else if (p.action !== "verify") throw new Error("Unknown mission action");
    const r = await this.call(args);
    if (!r.state) return r;
    const a = (r.state.attempts || []).find(x => x.id === attempt) || current.attempt;
    return { handle, status:r.state.status, attempt: attempt, attempt_status:a.status, step:a.step, checkpoint:r.state.pending_checkpoint,
      progress:a.progress?.at(-1), verification:a.verifications?.at(-1),
      message: p.action === "finish" ? "Checks passed; the step is complete." : p.action === "fail" ? "The step is failed and the claim released." : undefined };
  }
}

export const COMMANDER_WINDOW = "commander";

export const COMMANDER_RECHECK_MS = 60_000;

export const ASKS_PER_DRAIN = 5;

export function askLine(ask) {
  return `[mission ${[ask.handle, ask.step, ask.kind].filter(Boolean).join(" · ")}] ${ask.text}`;
}

export function askAnswer(ask) {
  return ask.kind === "decision"
    ? `Answer with: mission review ${ask.handle} ${ask.step} accept|revise --note "…"`
    : null;
}

export function askMessage(asks) {
  return asks.flatMap(ask => [askLine(ask), askAnswer(ask)].filter(Boolean)).join("\n");
}

export class CommanderInbox {
  constructor({ vault, env = process.env, run, send, now = () => new Date().toISOString() }) {
    this.vault = vault;
    this.env = env;
    this.run = run;
    this.send = send;
    this.now = now;
    this.asksPerDrain = ASKS_PER_DRAIN;
    this.role = undefined;
    this.roleAt = 0;
    this.draining = null;
  }

  reset() { this.role = undefined; this.roleAt = 0; }

  async isCommander(force = false) {
    const at = Date.now();
    if (!force && this.role !== undefined && at - this.roleAt < COMMANDER_RECHECK_MS) return this.role;
    this.role = await this.resolveCommander();
    this.roleAt = at;
    return this.role;
  }

  async resolveCommander() {
    const session = this.env.REX_SESSION || "";
    const block = this.env.REX_BLOCK || "";
    if (!session || !block) return false;
    try {
      const view = JSON.parse(await this.run("rex", ["block", "inspect", block, "--json"], { env: this.env }));
      const windowID = view?.block?.window_id;
      if (!windowID) return false;
      const windows = JSON.parse(await this.run("rex", ["window", "ls", "-s", session, "--json"], { env: this.env }))?.windows || [];
      return windows.some(window => window.window_id === windowID && window.label === COMMANDER_WINDOW);
    } catch { return false; }
  }

  pending() {
    const out = [];
    const entries = directory => {
      try { return readdirSync(directory, { withFileTypes: true }); } catch { return []; }
    };
    for (const repo of entries(join(this.vault, "6_missions"))) {
      if (!repo.isDirectory()) continue;
      for (const mission of entries(join(this.vault, "6_missions", repo.name))) {
        if (!mission.isDirectory()) continue;
        const dir = join(this.vault, "6_missions", repo.name, mission.name, "asks");
        for (const file of entries(dir)) {
          if (!file.isFile() || !file.name.endsWith(".json")) continue;
          const path = join(dir, file.name);
          try {
            const ask = JSON.parse(readFileSync(path, "utf8"));
            if (ask?.id && ask?.handle && !ask.delivered_at) out.push({ ask, path, name: file.name });
          } catch { }
        }
      }
    }
    return out.sort((a, b) => a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
  }

  async drain(sessionID) {
    if (!(await this.isCommander())) return [];
    if (this.draining) return this.draining;
    this.draining = (async () => {
      const batch = this.pending().slice(0, this.asksPerDrain);
      const delivered = [];
      for (let i = 0; i < batch.length;) {
        const handle = batch[i].ask.handle;
        const group = [];
        while (i < batch.length && batch[i].ask.handle === handle) group.push(batch[i++]);
        this.send({ customType: "mission-ask", content: askMessage(group.map(f => f.ask)), display: true },
          { deliverAs: "followUp", triggerTurn: true });
        for (const file of group) this.markDelivered(file, sessionID);
        delivered.push(...group.map(f => f.ask));
      }
      return delivered;
    })();
    try { return await this.draining; } finally { this.draining = null; }
  }

  markDelivered({ ask, path }, sessionID) {
    const delivered = { ...ask, delivered_at: this.now(), delivered_to: sessionID };
    const temp = path + "." + randomUUID();
    writeFileSync(temp, JSON.stringify(delivered, null, 2) + "\n", { mode: 0o600 });
    renameSync(temp, path);
  }
}
