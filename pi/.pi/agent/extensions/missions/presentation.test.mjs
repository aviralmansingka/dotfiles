import assert from "node:assert/strict";
import test from "node:test";
import { doing, missionResult } from "./presentation.mjs";

const handle = "kit/branch";
const steps = ["S01", "S02", "S03", "S04"].map(id => ({ id, title: `Task ${id}` }));
const state = { status: "waiting", steps: Object.fromEntries(steps.map(s => [s.id, { status: "passed" }])),
  pending_checkpoint: "C01", checkpoints: { C01: { status: "pending" } } };
const record = { handle, mission: { steps, checkpoints: [{ id: "C01", question: "Ship it?" }] }, state };
const text = value => ({ type: "text", text: value });
const view = (action, data, args = {}) => missionResult({ action, ...args }, { content: [text(JSON.stringify(data))] });

test("the last step passing does not decide a checkpoint", () => {
  for (const data of [record, { ok: true, data: record }, { ...record, pending_review: { id: "C01", question: "Ship it?" } }]) {
    const v = view("status", data);
    assert.equal(v.mark, "?");
    assert.match(v.text, /4\/4 passed · C01 review pending · Ship it\?/);
  }
  const board = steps.map(s => ({ handle, step: s.id, state: "passed", review: s.id === "S04" ? "C01 pending" : "" }));
  assert.match(view("steps", board).text, /4\/4 passed · C01 review pending/);
  assert.match(view("list", [{ handle, status: "waiting", checkpoint: "C01" }]).text, /C01 review pending/);
  const accepted = { ...record, state: { ...state, status: "succeeded", pending_checkpoint: "", checkpoints: { C01: { status: "accepted" } }, decisions: [{ checkpoint: "C01", decision: "accept" }] } };
  assert.match(view("accept", accepted).text, /C01 accepted · succeeded/);
  assert.doesNotMatch(view("accept", record).text, /accepted/);
});

test("the general's word shows what was done, once", () => {
  const say = "Approved C01 of Branch. m/kit/branch";
  assert.match(view("accept", { say, duplicate: false }, { source: 57 }).text, /^Approved C01 of Branch/);
  assert.match(view("stop", { say, duplicate: true, status: "stopped" }, { source: 57 }).text, /^already done · Approved/);
});

test("active ownership, unmet checks, multiple missions, and filters stay visible", () => {
  const rows = [{ handle, step: "S01", state: "running", holder: "owner", claim: "live" }];
  assert.match(view("steps", rows).text, /0\/1 passed · S01 running · owner/);
  assert.doesNotMatch(view("steps", rows, { state: "running" }).text, /0\/1/);
  assert.match(view("steps", [...rows, { handle: "kit/docs", step: "S01", state: "passed", review: "C02 pending" }]).text, /2 missions · kit\/docs.*C02 review pending/);
  assert.match(view("steps", [{ ...rows[0], checks: "go-test: failed" }]).text, /go-test: failed/);
  assert.match(view("steps", { handle, state: { status: "ready", steps: { S01: { status: "pending" } } } }).text, /S01 ready/);
});

test("parallel steps each show their own holder and progress", () => {
  const attempts = [{ id: "a2", step: "S02", agent: "trooper-2", status: "running", progress: [{ status: "working", summary: "Left half" }] },
    { id: "a3", step: "S03", agent: "trooper-3", status: "running", progress: [{ status: "blocked", summary: "Right half", blocker: "Quota reached" }] }];
  const parallel = { handle, mission: { steps }, state: { status: "running", active_attempt: "a3", attempts,
    steps: { S01: { status: "passed" }, S02: { status: "running" }, S03: { status: "running" }, S04: { status: "pending" } } } };
  const v = view("status", parallel);
  assert.equal(v.mark, "×");
  assert.match(v.text, /1\/4 passed · S03 running · trooper-3 · Quota reached · S02 running · trooper-2/);
  const shown = missionResult({ action: "status" }, { content: [text(JSON.stringify(parallel))] }, false, true).details.map(d => d.body).join("\n");
  assert.match(shown, /S02 · trooper-2 · a2/);
  assert.match(shown, /S03 · trooper-3 · a3/);
  assert.match(shown, /working · Left half/);
  assert.match(view("run", parallel, { step: "S02" }).text, /running · trooper-2/);
});

test("control and dispatch distinguish starting a run from finishing a step", () => {
  assert.match(view("define", { handle, state: { revision: 21 } }).text, /revision 21/);
  assert.match(view("cancel", { handle, already: true, status: "succeeded" }).text, /already closed · no change/);
  assert.match(view("resume", { handle, action: "started", sortie: 2, captain: "pilot" }).text, /started · pilot · sortie 2/);
  assert.match(view("open", { handle, action: "focused", machine: "station" }).text, /focused · station/);
  for (const action of ["claim", "run", "retry"]) {
    const r = view(action, { handle, step: steps[1], attempt: { id: "a1", step: "S02", agent: "worker", status: "running" } });
    assert.equal(r.step, "S02");
    assert.equal(r.mark, "●");
    assert.match(r.text, /running · worker · Task S02/);
  }
  assert.equal(view("attach", { handle, step: steps[1], attempt: "a2" }).step, "S02");
});

test("progress shows the blocker first and review briefs are not verdicts", () => {
  const progress = { status: "blocked", summary: "Suite stopped", blocker: "Quota reached", next: "Select another runner" };
  const v = view("progress", { handle, state: { active_attempt: "a", attempts: [{ id: "a", step: "S01", progress: [progress] }] } });
  assert.equal(v.mark, "×");
  assert.equal(v.step, "S01");
  assert.match(v.text, /blocked · Quota reached · Suite stopped · Select another runner/);
  assert.equal(view("progress", { progress: { ...progress, status: "needs-input" } }).mark, "?");
  assert.match(view("judge", { step: "S01", checks: ["test"], task: "long instructions" }).text, /review brief · 1 check · awaiting verdict/);
  assert.match(view("fail", { handle, step: "S02", attempt_status: "failed" }).text, /step failed · claim released/);
});

test("reported, verified and complete are distinct", () => {
  const reported = view("finish", { status: "running", attempt_status: "reported", message: "Checks passed; the step is complete." });
  assert.equal(reported.mark, "!");
  assert.match(reported.text, /reported · not final/);
  const checks = "nonempty-artifact: passed, cmd:lint: passed; advisory: advisory:cmd:format: failed";
  const v = view("complete", { handle, checks, status: "succeeded" });
  assert.equal(v.mark, "!");
  assert.match(v.text, /step complete · 2\/3 checks passed · advisory failed · cmd:format/);
  assert.match(view("finish", { status: "succeeded", pending_review: { id: "C03" }, checks }).text, /C03 review pending.*advisory failed/);
  assert.equal(view("complete", { status: "succeeded", already: true }).text, "already complete");
  assert.equal(view("verify", { passed: true, verification: { results: [{ check: "format", verdict: "passed" }] } }).mark, "✓");
  for (const verdict of ["failed", "inconclusive", "not_run"]) {
    const check = { check: "cmd:lint", verdict, summary: "Check notes" };
    const d = { passed: true, verification: { results: [check] } };
    assert.equal(view("verify", d).mark, "×");
    assert.equal(view("verify", { ...d, verification: { results: [{ ...check, check: "advisory:cmd:lint" }] } }).mark, "!");
    assert.match(view("verify", { ok: false, data: d, error: { code: "checks_failed", message: "required checks did not pass" } }).text, /required .*cmd:lint · Check notes/);
  }
});

test("error envelopes beat exit status and preserve timeout and ownership", () => {
  const error = { code: "checks_failed", message: "required checks did not pass; the claim is kept: go-test: inconclusive (Go tests exceeded the two-minute deadline)" };
  const response = JSON.stringify({ ok: false, data: { handle, step: "S02", status: "running" }, error }, null, 2);
  for (const suffix of ["", "\n\nCommand exited with code 1"]) {
    const v = missionResult({ action: "complete" }, { content: [text(response + suffix)], details: { exitCode: 0 } });
    assert.equal(v.mark, "×");
    assert.match(v.text, /claim retained.*timed out after 2m/);
  }
  const v = missionResult({ action: "edit" }, { content: [text("revision_conflict: step changed; refresh and retry")] }, true);
  assert.match(v.text, /step changed; refresh and retry/);
  assert.equal(view("version", { ok: false, error: { code: "usage", message: "unknown command version" } }).mark, "×");
  assert.match(view("help", { usage: "mission steps ..." }).text, /steps available/);
});

test("threads keep questions, duplicate receipts, and empty reads distinct", () => {
  const message = { id: 23, re: 12, channel: "m/kit/branch", author: "owner", text: "Proceed?", labels: { kind: "decision", step: "S02" } };
  const automation = { ...message, text: "tool call", labels: { "mission.event": "tool-end" } };
  const read = view("read", { messages: [message, automation] });
  assert.equal(read.mark, "?");
  assert.match(read.text, /thread #12 · owner #23 · Proceed\?.*1 tool event/);
  assert.equal(view("ask", { message }).mark, "?");
  assert.match(view("reply", { message, duplicate: true }).text, /duplicate #23/);
  assert.equal(view("read", { messages: [] }).mark, "○");
  assert.equal(view("tags", { entries: [], timed_out: true }).mark, "!");
  assert.match(view("channels", { channels: [{ path: "team" }] }).text, /1 channel · team/);
});

test("Holotable keeps the mission thread, direct reply, and resolved mentions", () => {
  const message = { id: 31, channel: "commander", reply_to: 28, author: "fixture/captain", text: "Which branch?",
    labels: { kind: "decision", "mission.handle": handle, "mission.thread": "5", step: "S01", run: "r2" }, mentions: ["fixture/general"] };
  const tag = view("tags", { entries: [{ message }] });
  assert.equal(tag.handle, "commander");
  assert.equal(tag.step, "S01");
  assert.equal(tag.text, "kit/branch · thread #5 · reply to #28 · fixture/captain #31 · @fixture/general · Which branch?");
  const duplicate = view("reply", { message: { ...message, re: 28, text: "@fixture/general Which branch?" }, duplicate: true });
  assert.equal(duplicate.text, "kit/branch · thread #28 · duplicate #31 · fixture/captain · @fixture/general Which branch?");
  const completed = { ...message, labels: { kind: "event", "mission.event": "completed" }, text: "completed: completed" };
  assert.equal(view("read", { messages: [completed] }).text, "reply to #28 · fixture/captain #31 · completed · @fixture/general");
});

test("plain boards, interrupted output, and shell diagnostics do not leak JSON", () => {
  const board = "kit/branch · S01 · passed · review C01 pending — Test";
  const view = missionResult({ action: "steps" }, { content: [text(board)] }, false, true);
  assert.match(view.text, /1\/1 passed · C01 review pending/);
  assert.deepEqual(view.details.map(row => row.body), ["passed · Test", "C01 pending"]);
  for (const status of ["Command aborted", "Command timed out after 15 seconds"]) {
    const v = missionResult({ action: "complete" }, { content: [text(`{\"ok\":true,\"data\":{}}\n\n${status}`)] }, true);
    assert.equal(v.mark, "×");
    assert.equal(v.text, status);
  }
  const truncated = missionResult({ action: "steps" }, { content: [text("last line")], details: { truncation: { truncated: true } } });
  assert.equal(truncated.mark, "!");
});

test("expanded records connect each step with review evidence and the next decision", () => {
  const details = { ...record, pending_review: { id: "C01", question: "Release?", evidence: "checks.log" }, next_command: "mission accept kit/branch C01" };
  const args = { action: "status" };
  assert.deepEqual(missionResult(args, { details }).details, []);
  const rows = missionResult(args, { details }, false, true).details;
  assert.equal(rows.filter(r => r.tone === "success").length, 4);
  assert.deepEqual(rows.slice(-3).map(r => [r.label, r.body]), [["C01", "Release?"], ["Evidence", "checks.log"], ["Next", details.next_command]]);
});

test("expanded operations use the actual request, owner, outcome and evidence", () => {
  const expanded = (action, data) => missionResult({ action }, { content: [text(JSON.stringify({ ok: true, data }))] }, false, true).details;
  for (const [action, data, label, body] of [
    ["define", { ...record, mission: { steps, goal: "Build cache" } }, "Goal", "Build cache"],
    ["resume", { captain: "pilot", runs: [{ step: "S02", action: "remote", run: "r3" }] }, "S02", "remote · r3"],
    ["run", { step: { id: "S01", instructions: "Check keys" }, attempt: { id: "a1", agent: "worker" } }, "Instructions", "Check keys"],
    ["progress", { progress: { status: "blocked", blocker: "Key missing", summary: "Waiting", next: "Ask owner" } }, "Next", "Ask owner"],
    ["judge", { name: "judge-S01", task: "Review", acceptance: "Check checksum", checks: ["go-test"] }, "Acceptance", "Check checksum"],
    ["finish", { status: "reported", run: "a1" }, "Run", "a1 · reported"],
    ["complete", { status: "succeeded", checks: "cmd:check: passed; advisory: advisory:cmd:style: failed" }, "Advisory", "cmd:style · failed"],
    ["channels", { channels: [{ path: "ops", count: 7, unread: 3 }] }, "ops", "7 messages · 3 unread"],
    ["help", { usage: "commands\nmore" }, "Usage", "commands\nmore"],
    ["demo", [record], "S04", "passed · Task S04"],
  ]) assert.ok(expanded(action, data).some(r => r.label === label && r.body === body), action);
  const message = { id: 32, channel: "ops", author: "pilot", text: "Ship?\n- Yes\n- No" };
  assert.match(expanded("ask", { message })[0].body, /Ship\?\n- Yes\n- No/);
  const tail = [message, { ...message, id: 33, re: 32, text: "Not yet" }].map(m => JSON.stringify(m)).join("\n");
  const read = missionResult({ action: "tail" }, { content: [text(tail)] }, false, true);
  assert.deepEqual(read.details.map(row => row.label), ["#32", "#33"]);
  assert.deepEqual(expanded("read", { messages: [message, { ...message, id: 33, re: 32, text: "Not yet" }] }).map(r => r.label), ["#32", "#33"]);
});

test("missing or malformed data cannot report success or erase extra notices", () => {
  for (const value of [null, false, 1, {}, { ok: true }, { ok: false }, { strange: [] }, { entries: { map: true } }, [null]]) {
    for (const action of ["steps", "finish", "verify", "run", "tags", "unknown"]) assert.notEqual(view(action, value).mark, "✓");
  }
  const v = missionResult({ action: "finish" }, { content: [text('{"ok":true'), text("1 hook could not be recorded")] });
  assert.equal(v.mark, "○");
  assert.deepEqual(v.notices, ["1 hook could not be recorded"]);
  assert.equal(missionResult({ action: "finish" }, {}).mark, "○");
});

test("what an agent is doing names the file or program and never its arguments", () => {
  for (const [tool, args, want] of [
    ["edit", { path: "/home/user/kit/redefine.go" }, "Editing redefine.go"],
    ["read", { path: "notes.md" }, "Reading notes.md"],
    ["read", {}, "Using read"],
    ["bash", { command: "cd go/mission && go test ./... -run Secret" }, "Running go test"],
    ["bash", { command: "curl -H 'Authorization: hunter2' https://example.com" }, "Running curl"],
    ["bash", { command: "echo hunter2" }, "Running echo"],
    ["bash", { command: "TOKEN=hunter2 deploy" }, "Running a command"],
    ["bash", { command: "git -c http.extraheader=hunter2 push" }, "Running git"],
    ["bash", undefined, "Using bash"],
    ["mission", { action: "progress" }, "Using mission"],
  ]) assert.equal(doing(tool, args), want);
});
