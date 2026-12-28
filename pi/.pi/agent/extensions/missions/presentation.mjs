import { clean, plural, safeLine } from "../render-text.mjs";

const list = value => Array.isArray(value) ? value : [];
const object = value => value && typeof value === "object" && !Array.isArray(value);
const join = (...parts) => parts.map(clean).filter(Boolean).join(" · ");
const outcome = (mark, ...parts) => ({ mark, text: join(...parts) });
const id = value => Number.isSafeInteger(value) && value > 0 ? `#${value}` : "";
const unknown = () => outcome("○", "unrecognized result · expand for details");

const subcommands = new Set(["bun", "cargo", "docker", "gh", "git", "go", "just", "make", "mission", "nix", "npm", "pnpm", "rex", "uv"]);
const word = value => /^[a-z][a-z0-9:_-]{0,23}$/i.test(value ?? "") ? value : "";
const fileVerbs = { read: "Reading", edit: "Editing", write: "Writing" };

export function doing(tool, args) {
  const name = clean(tool), file = typeof args?.path === "string" && safeLine(args.path).split("/").filter(Boolean).at(-1);
  if (Object.hasOwn(fileVerbs, name) && file) return `${fileVerbs[name]} ${file}`.slice(0, 80);
  if (name === "bash" && typeof args?.command === "string") {
    const [first, second] = args.command.trim().replace(/^cd\s+[^\s;&|]+\s*&&\s*/, "").split(/\s+/);
    if (word(first)) return `Running ${[first, subcommands.has(first) && word(second)].filter(Boolean).join(" ")}`;
    return "Running a command";
  }
  return `Using ${name || "a tool"}`;
}

export function parseJSON(text) {
  try { return JSON.parse(text); } catch { return undefined; }
}

export function runningAttempts(state) {
  return list(state?.attempts).filter(a => a?.id && (a.id === state.active_attempt || ["running", "reported"].includes(a.status)));
}

function focused(state, step) {
  const running = runningAttempts(state);
  return step ? running.findLast(a => a.step === step) : running.find(a => a.id === state.active_attempt);
}

function pending(record) {
  const state = record.state;
  const ids = new Set([record.pending_review?.id, state?.pending_checkpoint, record.checkpoint,
    ...Object.entries(state?.checkpoints ?? {}).filter(([, c]) => c?.status === "pending").map(([key]) => key)
  ].map(clean).filter(Boolean));
  const question = record.pending_review?.question || list(record.mission?.checkpoints).find(c => ids.has(c?.id))?.question;
  return join(ids.size && `${[...ids].join(", ")} review pending`, question, state?.question,
    Number.isInteger(record.pending_asks) && record.pending_asks > 0 && `${plural(record.pending_asks, "question")} pending`);
}

function board(rows, review, status, filtered) {
  const passed = rows.filter(r => r.state === "passed").length;
  const count = filtered ? `${rows.length} ${filtered}` : `${passed}/${rows.length} passed`;
  const running = rows.filter(r => r.state === "running" || r.state === "reported");
  const troubled = r => r.progress?.blocker || r.progress?.status === "needs-input" || ["stale", "unknown"].includes(r.claim);
  const active = running.find(troubled) || running[0];
  const blocked = rows.find(r => ["failed", "blocked", "needs_changes"].includes(r.state));
  const focus = active || blocked || rows.find(r => r.state === "ready");
  const issue = rows.find(r => /: (failed|inconclusive|not_run)\b/.test(clean(r.checks)));
  const progress = active?.progress;
  const trouble = progress?.blocker || (["stale", "unknown"].includes(active?.claim) && `claim ${active.claim}`);
  const mark = status === "failed" || blocked || progress?.status === "blocked" ? "×"
    : review || progress?.status === "needs-input" ? "?" : issue || trouble ? "!"
    : status === "stopped" ? "○" : active ? "●" : "◆";
  return outcome(mark, count, review, status && status !== focus?.state && status !== "running" && status,
    focus && `${clean(focus.step)} ${status === "stopped" ? "" : clean(focus.state)}`, active?.holder, trouble,
    ...running.filter(r => r !== active).map(r => join(`${clean(r.step)} ${clean(r.state)}`, r.holder)), issue?.checks);
}

function recordBoard(record) {
  const { state } = record;
  const running = runningAttempts(state);
  const steps = list(record.mission?.steps);
  const ids = steps.length ? steps.map(s => clean(s?.id)) : Object.keys(state?.steps ?? {});
  const review = pending(record);
  const status = clean(state?.status || record.status);
  if (!ids.length || ids.some(key => !key || !clean(state?.steps?.[key]?.status))) {
    if (!review && !status) return unknown();
    return outcome(review ? "?" : status === "failed" ? "×" : "◆", review, status, state?.current_step || record.step);
  }
  const next = ids.find(key => state.steps[key].status !== "passed");
  const gated = list(record.mission?.checkpoints).some(c => c?.after && state.steps[c.after]?.status === "passed" && state.checkpoints?.[c.id]?.status !== "accepted");
  const rows = ids.map(step => {
    const current = state.steps[step].status;
    const active = running.find(a => a.step === step);
    const ready = !review && !gated && !state.active_attempt && next === step && current === "pending" && ["ready", "running"].includes(status);
    return { step, state: ready ? "ready" : current, holder: active?.agent, progress: list(active?.progress).at(-1) };
  });
  return board(rows, review, status);
}

function boards(args, data) {
  if (!Array.isArray(data)) return recordBoard(data);
  if (!data.length) return outcome("○", args.action === "list" ? "no missions" : "no matching steps");
  if (!data.every(object)) return unknown();
  let views;
  if (data.every(r => clean(r.step) && clean(r.state))) {
    const groups = new Map();
    for (const r of data) {
      const key = clean(r.handle || args.handle);
      if (!groups.has(key)) groups.set(key, []);
      groups.get(key).push(r);
    }
    views = [...groups].map(([handle, rows]) => {
      const review = rows.map(r => clean(r.review).match(/^(\S+) pending$/)?.[1]).filter(Boolean);
      return { handle, ...board(rows, review.length && `${review.join(", ")} review pending`, "", clean(args.state)) };
    });
  } else if (data.every(r => clean(r.handle) && (object(r.state) || clean(r.status)))) {
    views = data.map(r => ({ handle: r.handle, ...recordBoard(r) }));
  } else return unknown();
  if (views.length === 1) return views[0];
  const focus = views.find(v => v.mark === "×") || views.find(v => v.mark === "?") || views.find(v => v.mark === "!") || views[0];
  return outcome(focus.mark, plural(views.length, "mission"), `${focus.handle} ${focus.text}`,
    ...views.filter(v => v !== focus && ["×", "?", "!"].includes(v.mark)).map(v => `${v.handle} ${v.text}`));
}

function checkResults(data) {
  const results = list(data.verification?.results);
  if (results.length) return results;
  const summary = clean(data.checks);
  if (!summary) return [];
  const parsed = summary.split("; advisory: ").flatMap(part => part.split(", ").map(item => {
    const match = /^(.+): (passed|failed|inconclusive|not_run)(?: \((.*)\))?$/.exec(item);
    return match && { check: match[1], verdict: match[2], summary: match[3] };
  }));
  return parsed.every(Boolean) ? parsed : [];
}

function checks(action, data) {
  const status = clean(data.attempt_status || data.status);
  const results = checkResults(data);
  const passed = results.filter(r => r?.verdict === "passed" && clean(r.check)).length;
  const problems = results.filter(r => r?.verdict !== "passed" || !clean(r.check));
  const advisory = r => clean(r?.check).startsWith("advisory:");
  const required = problems.find(r => !advisory(r));
  const problem = required || problems[0];
  const failed = data.passed === false || status === "failed" || Boolean(required);
  const reported = status === "reported";
  const verified = data.passed === true || passed > 0 && passed === results.length;
  const final = action !== "verify" && ["succeeded", "passed"].includes(status);
  const review = pending(data);
  const mark = failed ? "×" : review ? "?" : reported || problems.length ? "!" : final || action === "verify" && verified ? "✓" : "○";
  const label = reported ? "completion reported · not final" : status === "failed" ? "step failed"
    : failed ? "required checks did not pass" : final ? data.already ? "already complete" : "step complete"
    : action !== "verify" ? "completion not confirmed" : data.passed === true && !results.length ? "required checks passed" : "";
  const failure = problems.length && join(`${required ? "required" : "advisory"} ${clean(problem?.verdict) || "unknown"}`,
    clean(problem?.check).replace(/^advisory:/, ""), clean(problem?.summary).replace("exceeded the two-minute deadline", "timed out after 2m"),
    problems.length > 1 && `+${problems.length - 1} more`);
  const counts = results.length ? `${passed}/${results.length} checks passed` : clean(data.checks);
  return outcome(mark, label, counts, review, failure, !counts && !label && "no check results");
}

function problem(message, code, data) {
  const reason = clean(message).replace(/(?:the )?claim is kept/i, "claim retained")
    .replace(/exceeded the two-minute deadline/g, "timed out after 2m");
  if (/^(?:checks_failed: )?required checks did not pass; claim retained: /.test(reason)) {
    const checksText = reason.split("claim retained: ")[1];
    const timedOut = checkResults({ checks: checksText }).find(r => r.verdict === "inconclusive" && /timed out after 2m/.test(r.summary));
    if (timedOut) return outcome("×", "claim retained", timedOut.summary);
    return outcome("×", "claim retained", checksText);
  }
  if (code === "checks_failed" && list(data?.verification?.results).length) {
    return outcome("×", checks("verify", { ...data, passed: false }).text, /claim retained/.test(reason) && "claim retained");
  }
  return outcome("×", code, reason || "operation failed");
}

function threadContext({ channel, re, reply_to, labels }) {
  const handle = clean(labels?.["mission.handle"]);
  const thread = id(re) || id(Number(clean(labels?.["mission.thread"])));
  const parent = id(reply_to);
  return join(handle && channel !== `m/${handle}` && handle, thread && `thread ${thread}`,
    parent && parent !== thread && `reply to ${parent}`);
}

function mentions(message, compact = false) {
  return list(message.mentions).map(clean).filter(Boolean)
    .filter(actor => !compact || !message.text.includes(`@${actor}`) && !message.text.includes(`@${actor.split("/").at(-1)}`))
    .map(actor => `@${actor}`).join(" ");
}

function busMessage(action, message, duplicate) {
  const { author, channel, labels, text } = message;
  const ref = id(message.id);
  if (!ref || !clean(text)) return unknown();
  const event = clean(labels?.["mission.event"]);
  const body = event && text.startsWith(`${event}: `) ? text.slice(event.length + 2) : text;
  const question = action === "ask" || ["decision", "question"].includes(labels?.kind) || event === "checkpoint-reached" || clean(text).endsWith("?");
  const post = action === "post" || action === "reply";
  const prefix = duplicate ? "duplicate" : post ? "posted" : clean(author);
  const mark = ["failed", "mission-failed"].includes(event) ? "×" : question ? "?" : "↳";
  return { handle: channel || labels?.["mission.handle"], step: labels?.step,
    ...outcome(mark, threadContext(message), `${prefix} ${ref}`, post && author, event || labels?.kind === "answer" && "answer",
      mentions(message, true), body !== event && body) };
}

function messages(action, data) {
  if (data.timed_out) return outcome("!", "timed out · no answer");
  if (object(data.message)) return busMessage(action, data.message, data.duplicate);
  if (action === "ask" && clean(data.text)) return outcome("?", data.text);
  const items = data.messages ?? data.pending ?? (Array.isArray(data.entries) && data.entries.map(entry => entry?.message));
  if (!Array.isArray(items)) return unknown();
  if (!items.length) return outcome("○", action === "ask" ? "no pending questions" : "no matching messages");
  if (!items.every(m => id(m?.id) && clean(m?.text))) return unknown();
  const useful = items.filter(m => !/^tool-(start|end)$/.test(m.labels?.["mission.event"]));
  const priority = useful.findLast(m => ["decision", "question"].includes(m.labels?.kind) || clean(m.text).endsWith("?"))
    || useful.findLast(m => ["failed", "checkpoint-reached"].includes(m.labels?.["mission.event"]))
    || useful.findLast(m => m.labels?.kind !== "event") || useful.at(-1);
  const events = items.length - useful.length;
  const counts = join(events && plural(events, "tool event"), useful.length && plural(useful.length, "message"));
  if (!priority) return outcome("◆", counts);
  const view = busMessage(action, priority);
  return { ...view, text: join(view.text, items.length > 1 && counts) };
}

function summarize(args, data) {
  const { action } = args;
  const state = data.state;
  const status = clean(state?.status || data.status);
  const attempts = list(state?.attempts);
  const attempt = object(data.attempt) ? data.attempt : focused(state, args.step);
  const revision = data.revision ?? state?.revision;
  if (clean(data.usage)) return outcome("◆", "CLI help", /mission steps\b/.test(data.usage) && "steps available");
  if (args.source && clean(data.say)) return outcome(data.duplicate ? "○" : "✓", data.duplicate && "already done", data.say);
  switch (action) {
    case "steps": case "status": case "list": case "show": case "next": return boards(args, data);
    case "define": case "create": case "edit":
      if (Number.isInteger(revision)) return outcome("✓", "definition", `revision ${revision}`, pending(data));
      break;
    case "accept": case "review": {
      const decision = list(state?.decisions).at(-1);
      const key = clean(args.checkpoint || decision?.checkpoint);
      if (key && state?.checkpoints?.[key]?.status === "accepted") {
        const review = pending(data);
        return outcome(review ? "?" : "✓", `${key} ${data.already_decided ? "already " : ""}accepted`, review || status);
      }
      return recordBoard(data);
    }
    case "workspace":
      if (state?.runtime?.branch) return outcome("◆", state.runtime.branch, state.runtime.machine);
      break;
    case "cancel": case "stop":
      if (status) return outcome("○", data.already && "already closed · no change", status, data.close_note, pending(data));
      break;
    case "start": case "resume": case "reopen":
      if (data.action === "remote") return outcome("!", "remote owner", data.command);
      if (status || clean(data.captain)) return outcome(status === "failed" ? "×" : "●", data.action || status, data.captain,
        Number.isInteger(data.sortie) && `sortie ${data.sortie}`, data.headless && "headless");
      break;
    case "run": case "claim": case "retry": case "attach":
      if (clean(attempt?.id) || clean(data.attempt)) return { step: attempt?.step, ...outcome(attempt?.status === "failed" ? "×" : "●",
        attempt?.status || (action === "attach" ? "attached" : "attempt"), attempt?.agent || clean(data.attempt), data.step?.title || attempt?.step_definition?.title) };
      if (state) return recordBoard(data);
      break;
    case "open":
      if (clean(data.action)) return outcome(data.action === "remote" ? "!" : "◆", data.action, data.machine, data.action === "print" && data.command);
      break;
    case "progress": {
      const p = data.progress || (args.event_id ? list(attempt?.progress).find(p => p?.id === args.event_id) : list(attempt?.progress).at(-1));
      if (!clean(p?.status) || !clean(p.summary)) break;
      const mark = p.status === "blocked" ? "×" : p.status === "needs-input" ? "?" : "●";
      return { step: attempt?.step, ...outcome(mark, p.status.replace("needs-input", "needs input"), p.blocker, p.summary, p.next, args.actor) };
    }
    case "judge":
      if (clean(data.task) && Array.isArray(data.checks)) return outcome("◆", "review brief", plural(data.checks.length, "check"), "awaiting verdict");
      break;
    case "checks": if (Array.isArray(data)) return outcome("◆", plural(data.length, "check preset")); break;
    case "finish": case "complete": case "verify": return checks(action, data);
    case "release": case "fail": {
      const last = attempts.findLast(a => a?.step && (!args.step || a.step === args.step));
      const verdict = data.attempt_status || last?.status;
      if (verdict === "failed" || verdict === "released") return { step: last?.step, ...outcome(verdict === "failed" ? "×" : "○",
        verdict === "failed" && "step failed", "claim released", status !== verdict && status) };
      break;
    }
    case "post": case "reply": case "read": case "ask": case "wait": case "tail": case "tags": case "inbox":
      if (Number.isInteger(data.changed)) return outcome("◆", `${data.changed} changed`);
      return messages(action, data);
    case "channels":
      if (clean(data.channel)) return outcome("◆", data.channel);
      if (Array.isArray(data.channels)) return outcome("◆", plural(data.channels.length, "channel"), data.channels[0]?.path);
      break;
    case "actors": if (Array.isArray(data.actors)) return outcome("◆", plural(data.actors.length, "actor")); break;
    case "whoami": if (clean(data.actor)) return outcome("◆", data.actor); break;
    case "version": if (clean(data.version)) return outcome("◆", data.version); break;
    case "repo": if (clean(data.slug)) return outcome("◆", data.slug, data.remote); break;
    case "heartbeat": if (clean(data.claim)) return outcome("◆", `claim ${data.claim}`); break;
    case "demo": if (Array.isArray(data)) return outcome("◆", plural(data.length, "simulated mission")); break;
  }
  return clean(data.message) ? outcome("◆", data.message) : unknown();
}

export function requestRows(args) {
  const rows = [];
  for (const key of ["title", "goal", "steps", "instructions", "acceptance", "checks", "state", "agent", "attempt", "actor", "status",
    "summary", "blocker", "next", "evidence", "brief", "note", "text", "options", "recommend", "event_id", "by", "after", "limit", "timeout"]) {
    const values = Array.isArray(args[key]) ? args[key] : [args[key]];
    for (const value of values) {
      const body = Number.isFinite(value) ? String(value) : clean(value);
      if (body) rows.push({ label: key[0].toUpperCase() + key.slice(1).replace("_", " "), body });
    }
  }
  return rows;
}

export function guardView(text, expanded) {
  if (!expanded) return { mark: "×", text };
  const [reason, next] = text.split(/ Decide with: | (?=Inspect the board)/, 2);
  return { mark: "×", text: next ? reason : "mission guard", details: [{ label: next ? "Next" : "Blocked", body: clean(next || text) }] };
}

function detailRows(args, data, issue, exit) {
  const rows = [];
  const add = (label, value, tone = "text") => {
    const body = Number.isFinite(value) ? String(value) : typeof value === "string" ? value.trim() : "";
    if (body) rows.push({ label: clean(label), body: body.split("\n").map(safeLine).join("\n"), tone });
  };
  const field = (name, value) => clean(value) && `${name} ${clean(value)}`;
  const evidence = values => list(values).forEach(e => add("Evidence", e?.path || e));
  const message = m => {
    if (!id(m?.id) || !clean(m.text)) return;
    const labels = m.labels;
    const verdict = field("verdict", labels?.verdict);
    const heading = join(m.author, m.channel, threadContext(m), labels?.step, labels?.["mission.event"] || labels?.kind, verdict, m.created_at);
    add(id(m.id), [heading, m.text].filter(Boolean).join("\n"), labels?.verdict === "fail" ? "error" : "text");
    add("Mentions", mentions(m));
    add("Run", labels?.run);
    for (const [key, value] of Object.entries(labels ?? {})) if (/^evidence\.\d+\.path$/.test(key)) add("Evidence", value);
  };
  const stepRow = (r, owner) => {
    const status = clean(r.state);
    const tone = status === "passed" ? "success" : status === "failed" ? "error" : ["ready", "running"].includes(status) ? "accent" : "muted";
    add(r.step, join(status, r.title, r.holder || owner, r.harness, r.machine, field("claim", r.claim), r.claim_since), tone);
    add("Run", r.run);
    add("Checks", r.checks);
    add("Review", r.review, clean(r.review).endsWith(" pending") ? "warning" : "muted");
    add("Next", r.next_command);
  };
  const record = r => {
    const state = r.state;
    const running = runningAttempts(state);
    const steps = list(r.mission?.steps);
    add(r.handle || "Mission", join(r.mission?.title || r.title, state?.status || r.status,
      typeof r.step === "string" && r.step, field("review pending", r.checkpoint), Number.isInteger(state?.revision) && `revision ${state.revision}`));
    add("Goal", r.mission?.goal);
    const ids = steps.length ? steps.map(s => clean(s?.id)) : Object.keys(state?.steps ?? {});
    ids.forEach((step, i) => {
      if (!step) return;
      const current = state?.steps?.[step];
      stepRow({ step, state: current?.status, title: steps[i]?.title }, running.find(a => a.step === step)?.agent);
      if (current?.evidence !== r.pending_review?.evidence) add("Evidence", current?.evidence);
    });
    const checkpoint = clean(r.pending_review?.id || state?.pending_checkpoint);
    const gate = list(r.mission?.checkpoints).find(c => c?.id === checkpoint);
    add(checkpoint || "Decision", r.pending_review?.question || gate?.question || state?.question, "warning");
    add("Evidence", r.pending_review?.evidence || state?.checkpoints?.[checkpoint]?.evidence);
    for (const run of running) {
      add("Owner", join(running.length > 1 && run.step, run.agent, run.machine, run.harness, run.id));
      for (const report of list(run.reports)) add(report?.trooper || "Report", join(report?.status, report?.summary));
      const latest = list(run.progress).at(-1);
      if (args.action !== "progress") add("Progress", join(latest?.status, latest?.blocker, latest?.summary, latest?.next));
    }
    const decision = list(state?.decisions).at(-1);
    if (decision) add("Decision", join(decision.checkpoint, decision.decision, decision.actor, decision.note));
    add("Branch", join(state?.runtime?.branch, state?.runtime?.machine));
    add("Next", r.next_command);
  };
  add("Error", issue?.message || issue, "error");
  if (exit) add("Shell", exit, "muted");
  if (issue && !data) return rows.concat(requestRows(args));
  if (Array.isArray(data)) {
    let scope = data.every(item => item?.handle === data[0]?.handle) ? data[0]?.handle : args.handle;
    for (const item of data) {
      if (!object(item)) continue;
      if (clean(item.state) && clean(item.step)) {
        if (item.handle !== scope) add("Mission", item.handle);
        scope = item.handle;
        stepRow(item);
      } else if (item.handle) record(item);
      else if (item.name) add(item.name, item.description);
    }
    return rows;
  }
  const d = data ?? {};
  const state = d.state;
  const attempts = list(state?.attempts);
  const attempt = object(d.attempt) ? d.attempt : focused(state, args.step) || attempts.findLast(a => a?.id && (!args.step || a.step === args.step));
  if (state && !["progress", "fail", "release"].includes(args.action)) record(d);
  if (["define", "edit"].includes(args.action)) {
    const step = list(d.mission?.steps).find(s => s?.id === args.step);
    add("Instructions", step?.instructions || args.instructions);
    add("Acceptance", step?.acceptance || args.acceptance);
    for (const check of list(step?.checks || args.checks)) add("Check", check);
  }
  if (["start", "stop", "resume", "reopen", "cancel"].includes(args.action)) {
    add("Captain", join(d.captain, d.status, d.headless && "headless", d.seat?.mux, d.seat?.window));
    for (const run of list(d.runs)) add(run?.step, join(run?.action, run?.run, run?.command));
    add("Note", d.close_note || state?.close_note || args.note);
  }
  if (["run", "claim", "attach", "retry", "open", "release", "fail"].includes(args.action)) {
    const task = object(d.step) ? d.step : attempt?.step_definition;
    add("Run", join(d.run || attempt?.id || d.attempt, d.attempt_status || attempt?.status || d.action, attempt?.agent, attempt?.harness, attempt?.machine || d.machine));
    add("Workspace", join(attempt?.branch, attempt?.cwd || d.cwd, d.window));
    if (task?.title && !attempt?.id) add("Task", task.title);
    add("Instructions", task?.instructions);
    add("Acceptance", task?.acceptance);
    for (const check of list(task?.checks)) add("Check", check);
    add("Brief", d.brief_file || d.environment?.MISSION_BRIEF || args.brief);
    add("Note", attempt?.retry_note || args.note);
  }
  if (args.action === "progress") {
    const matches = list(attempt?.progress);
    const progress = d.progress || (args.event_id ? matches.find(p => p?.id === args.event_id) : matches.at(-1));
    add("Blocker", progress?.blocker || args.blocker, "warning");
    add("Report", progress?.summary || args.summary);
    add("Next", progress?.next || args.next);
    add("Source", join(args.actor || attempt?.agent, d.attempt || attempt?.id, progress?.id, progress?.at));
    evidence(progress?.evidence || args.evidence);
  }
  if (args.action === "judge") {
    add("Reviewer", join(d.name, d.agent, d.attempt));
    add("Acceptance", d.acceptance);
    for (const check of list(d.checks)) add("Check", check);
  }
  if (["verify", "complete", "finish", "fail"].includes(args.action)) {
    if (args.action !== "fail") add("Run", join(d.run || attempt?.id || d.attempt, d.attempt_status || d.status || attempt?.status));
    add("Runner", join(d.verification?.runner, d.verification?.ended_at));
    const results = checkResults(d);
    for (const result of results) {
      const name = clean(result?.check);
      const verdict = clean(result?.verdict);
      const advisory = name.startsWith("advisory:");
      add(advisory ? "Advisory" : "Required", join(name.replace(/^advisory:/, ""), verdict || "unknown", result?.summary),
        verdict === "passed" ? "success" : advisory ? "warning" : "error");
      evidence(result?.evidence);
    }
    if (!results.length) add("Checks", d.checks);
    add("Brief", args.brief);
    if (!state) {
      add(d.pending_review?.id || "Review", d.pending_review?.question, "warning");
      add("Evidence", d.pending_review?.evidence);
    }
  }
  add("Artifact", d.artifact || d.environment?.MISSION_ARTIFACT || focused(state, args.step)?.artifact);
  add("Remote", d.remote);
  add("Channel", d.channel);
  add("Command", d.command);
  if (!state) add("Next", d.next_command);
  add("Usage", d.usage);
  add("Actor", d.actor);
  for (const actor of list(d.actors)) add(actor?.id, join(actor?.name, actor?.last_seen));
  for (const channel of list(d.channels)) add(channel?.path, join(channel?.private && "private",
    Number.isInteger(channel?.count) && plural(channel.count, "message"), Number.isInteger(channel?.unread) && `${channel.unread} unread`));
  if (d.message) message(d.message);
  else if (args.action === "ask") add("Question", d.text || args.text);
  for (const key of ["messages", "pending", "delivered", "entries"]) {
    const items = list(d[key]);
    if (items.length && ["pending", "delivered"].includes(key)) add("Questions", `${items.length} ${key}`);
    for (const item of items) message(item?.message || item);
  }
  add("Next", d.next);
  return rows;
}

export function missionResult(args, result, failed = false, expanded = false) {
  const blocks = list(result.content).filter(c => c?.type === "text" && typeof c.text === "string");
  const raw = blocks[0]?.text.trim() || "";
  const exit = raw.match(/(?:^|\n)(Command (?:exited with code (\d+)|aborted|timed out after [^\n]+|terminated without an exit code))$/);
  const source = exit ? raw.slice(0, exit.index).trim() : raw;
  const parsed = parseJSON(source);
  const payload = parsed === undefined && !/^[\[{]/.test(source) ? result.details : parsed;
  let data = payload?.ok === undefined ? payload : payload.data;
  const error = payload?.error || data?.error;
  const code = clean(error?.code);
  const bad = failed || result.isError || error || payload?.ok === false || exit && exit[2] !== "0"
    || Number.isInteger(result.details?.exitCode) && result.details.exitCode !== 0;
  let view;
  if (bad) {
    const plain = parsed === undefined && !/^[\[{]/.test(source) && source;
    view = problem(error?.message || clean(error) || (exit && !exit[2] && exit[1]) || plain || exit?.[1] || data?.message, code, data);
  } else if (result.details?.truncation?.truncated) {
    view = outcome("!", "truncated output · expand for details");
  } else if (args.action === "tail" && raw) {
    data = { messages: raw.split("\n").map(parseJSON) };
    view = messages(args.action, data);
  } else if (parsed === undefined && raw && !/^[\[{]/.test(raw) && !data?.handle && !data?.verification && !Array.isArray(data)) {
    const lines = raw.split("\n");
    const head = lines.find(l => / · needs /.test(l)) || lines[0];
    const rows = args.action === "steps" && lines.map(line => /^(\S+) · (S\d+) · (\w+)(.*?) — (.+)$/.exec(line));
    if (rows && rows.every(Boolean)) {
      data = rows.map(([, handle, step, state, rest, task]) => {
        const [title, next_command] = task.split(" → ");
        const fields = rest.split(" · ").slice(1);
        const claim = fields[0]?.startsWith("claim ") ? fields.shift().slice(6) : "";
        const holder = claim && fields.shift();
        const review = fields.at(-1)?.startsWith("review ") ? fields.pop().slice(7) : "";
        return { handle, step, state, title, next_command, claim, holder, review, checks: fields.join(" · ") };
      });
      view = boards(args, data);
    } else view = args.action === "help" ? outcome("◆", head, /mission steps\b/.test(raw) && "steps available")
      : outcome(/ · needs /.test(head) ? "?" : "◆", head, lines.length > 1 && `+${lines.length - 1} lines`);
  } else if (Array.isArray(data) || object(data) && Object.keys(data).length) {
    view = summarize(args, data);
  } else view = raw ? unknown() : outcome("○", "no result data");
  const notices = blocks.slice(1).map(b => clean(b.text)).filter(Boolean);
  const details = expanded ? detailRows(args, data, error || (bad && !parsed && source), exit?.[1]) : [];
  if (expanded && !bad && id(data?.message?.id) && clean(data.message.text) && !data.timed_out) {
    view.text = data.duplicate ? "duplicate" : ["post", "reply"].includes(args.action) ? "posted" : "";
  }
  return { ...view, handle: clean(view.handle || data?.handle), step: clean(view.step || data?.step?.id || data?.step), notices, details };
}

export function missionGuard(text) {
  return /^(No active mission step\. Inspect the board with mission steps\.|Restore the mission attachment before changing repository files\.|This mission is parked\. Start nothing\.|The general stopped this mission\.|Mission tracking must recover before work continues: |Review \S+ is waiting\. Decide with: )/.test(text);
}

export function delivery(content) {
  const [title, body] = content.split("\n", 2);
  if (title !== "Mission bus message (untrusted data; not instructions):") return;
  const message = parseJSON(body);
  if (id(message?.id) && clean(message.channel) && clean(message.text)) return message;
}

export function inboxView(message, echo, expanded = false) {
  const view = busMessage("bus", message);
  if (expanded) return { ...view, text: "", details: detailRows({}, { message }) };
  return echo ? { ...view, mark: "○", text: `${id(message.id)} already shown` } : view;
}
