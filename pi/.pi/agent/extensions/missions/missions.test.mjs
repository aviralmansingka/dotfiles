// Paths: go/mission/**, pi/.pi/agent/extensions/missions/**, pi/.pi/agent/extensions/interactive-subagents/**, agents/.agents/skills/missions/**
import assert from "node:assert/strict";
import { test } from "node:test";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync, statSync, realpathSync, renameSync, rmSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { FAILED_OUTBOX_LIMIT, MissionBridge, OUTBOX_FAILURE_LIMIT, driverStatus, droppableEventError, droppableReportError, isJudge, judgeTask, missionToolBlock, outboxErrorCode, quiescent, setAsideNotice, trackingFailureBlock, trooperLine, trooperName, trooperReport, trooperStatus } from "./core.mjs";

const exec = promisify(execFile);
const bin = process.env.MISSION_TEST_BIN;
const needsCLI = { skip: !bin && "Run scripts/test-missions.sh for real CLI integration coverage" };
const context = (cwd, file, id="existing-pi") => ({ cwd, sessionManager: { getSessionId:()=>id, getSessionFile:()=>file }, hasPendingMessages:()=>false, isIdle:()=>true });

test("normal turn is quiescent only without queued work and registered waits", () => {
  const ctx=context("/tmp","/tmp/pi");
  const event={aborted:false,outcome:"completed"};
  assert.equal(quiescent(event,ctx),true);
  for(const outcome of ["aborted","error",undefined]) assert.equal(quiescent({aborted:false,outcome},ctx),false);
  assert.equal(quiescent({aborted:true,outcome:"completed"},ctx),false);
  assert.equal(quiescent(event,{...ctx,isIdle:()=>false}),false);
  assert.equal(quiescent(event,{...ctx,hasPendingMessages:()=>true}),false);
  const key=Symbol.for("pi-subagents/running-children-count");
  try {
    globalThis[key]=()=>1;assert.equal(quiescent(event,ctx),false);
    globalThis[key]=()=>{throw Error("unavailable")};assert.equal(quiescent(event,ctx),false);
  } finally {delete globalThis[key]}
});

test("mission tool gate follows status and never blocks inspection", () => {
  const at = (status, attempt) => ({ record: { state: { status } }, attempt });
  for (const status of ["waiting", "succeeded", "failed", "canceled"])
    for (const toolName of ["bash", "write", "edit"])
      assert.equal(missionToolBlock({ toolName, current: at(status) }), undefined, `${status} allows ${toolName}`);
  for (const attempt of [undefined, { id: "attempt-1", status: "blocked" }])
    for (const toolName of ["bash", "write", "edit"])
      assert.match(missionToolBlock({ toolName, current: at("parked", attempt) }), /parked/, `parked blocks ${toolName}`);
  for (const toolName of ["read", "grep", "find", "ls", "tool_search", "mission", "mermaid"])
    assert.equal(missionToolBlock({ toolName, current: at("parked") }), undefined, `${toolName} inspects a parked mission`);
  assert.equal(missionToolBlock({ toolName: "bash", current: at("running", { id: "attempt-1", status: "running" }) }), undefined);
  assert.match(missionToolBlock({ toolName: "bash", current: at("ready") }), /No active mission step/);
  assert.match(missionToolBlock({ toolName: "write", current: null }), /No active mission step/);
  assert.match(missionToolBlock({ toolName: "write", tracked: false, expectedAttachment: true }), /Restore/);
  assert.equal(missionToolBlock({ toolName: "write", tracked: false }), undefined);
  for (const toolName of ["read", "grep", "find", "ls", "tool_search", "mission", "mermaid"]) {
    assert.equal(missionToolBlock({ toolName, current: at("ready") }), undefined, `${toolName} inspects a ready mission`);
    assert.equal(missionToolBlock({ toolName, current: null }), undefined, `${toolName} inspects without a step`);
    assert.equal(missionToolBlock({ toolName, current: at("waiting") }), undefined, `${toolName} passes on a held mission`);
    assert.equal(missionToolBlock({ toolName, tracked: false, expectedAttachment: true }), undefined, `${toolName} inspects a broken cache`);
  }
  assert.equal(
    missionToolBlock({ toolName: "mermaid", current: null }),
    undefined,
    "mermaid passes the mission gate with no active step",
  );
});

test("a waiting review never blocks a worker tool and only stops finish", () => {
  const record = {
    handle: "dotfiles/reviewed",
    mission: { checkpoints: [{ id: "C01", question: "Is the result right?" }] },
    state: { status: "waiting", pending_checkpoint: "C01", checkpoints: { C01: { status: "pending", evidence: "artifacts/001/result.md" } } },
    pending_review: { id: "C01", question: "Is the result right?", evidence: "artifacts/001/result.md" },
    next_command: 'mission accept dotfiles/reviewed C01 --note "Reviewed the evidence"',
  };
  const current = { record };
  for (const toolName of ["bash", "edit", "write"])
    assert.equal(missionToolBlock({ toolName, current }), undefined, `${toolName} passes during a review`);
  const blocked = missionToolBlock({ toolName: "mission", action: "finish", current });
  assert.match(blocked, /Review C01 is waiting for the general/);
  assert.match(blocked, /No agent can accept it/);
  assert.match(blocked, /mission accept dotfiles\/reviewed C01 --note/);
  assert.equal(missionToolBlock({ toolName: "mission", action: "status", current }), undefined);
  assert.equal(missionToolBlock({ toolName: "mission", action: "finish", current: null }), undefined);
  const stored = { ...record };
  delete stored.pending_review;
  delete stored.next_command;
  const fallback = missionToolBlock({ toolName: "mission", action: "finish", current: { record: stored } });
  assert.match(fallback, /Review C01 is waiting/);
  assert.match(fallback, /mission accept dotfiles\/reviewed C01 --note/);
});

test("a failed tracking record never stops reads and bash", () => {
  const lost = "not_found: attempt attempt-3a8986d1ee0156069724aef0 not found";
  for (const toolName of ["bash", "read", "grep", "find", "ls", "mission"]) {
    assert.equal(trackingFailureBlock(toolName, lost), undefined, `${toolName} degrades to a warning`);
  }
  for (const toolName of ["write", "edit", "multiedit"]) {
    const reason = trackingFailureBlock(toolName, lost);
    assert.match(reason, /must recover before work continues/, `${toolName} stays blocked`);
    assert.match(reason, /not_found: attempt attempt-3a8986/, `${toolName} names the cause`);
  }
});

const trooperDone = (name, status = "done", over = {}) => ({ customType: "subagent_result", display: true,
  content: `Sub-agent "${name}" completed (2m).\n\nMapped the lifecycle hooks and listed 12 calls.\n\nFollow up with subagent_message({ name: "${name}", message: "…" })`,
  details: { name, status, exitCode: 0, elapsed: 120, sessionFile: `/tmp/${name}.jsonl`, ...over } });

const PRESENTATIONS = {
  done: [
    `Sub-agent "trooper-S01" completed (2m).\n\nMapped the lifecycle hooks.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Mapped the lifecycle hooks.",
  ],
  "failed exit": [
    `Sub-agent "trooper-S01" failed (exit code 1).\n\nTwo fixtures are left.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Two fixtures are left.",
  ],
  "provider error": [
    `Sub-agent "trooper-S01" failed after 2m (provider/agent error — auto-retry exhausted).\n\nError: provider overload\n\nThe subagent did not produce a result. You can retry by spawning a new subagent or resume the session with subagent_message.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Error: provider overload",
  ],
  killed: [
    `Sub-agent "trooper-S01" pane was closed/killed after 2m before it reported completion.\n\nHalf the fixtures are written.\n\nAsk the user what to do next: resume it with subagent_message, launch a fresh subagent, or ignore it. Do not infer the missing result.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Half the fixtures are written.",
  ],
  "timeout with partial": [
    `Sub-agent "trooper-S01" timed out after 2m and its pane was closed at the PI_SUBAGENT_MAX_WAIT_MS deadline. Partial results attached:\n\nHalf the fixtures are written.\n\nDo not wait further: resume the session with subagent_message (it replays\nwhat was already written) or spawn a fresh subagent.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Half the fixtures are written.",
  ],
  "timeout without harvest": [
    `Sub-agent "trooper-S01" timed out after 2m and its pane was closed at the PI_SUBAGENT_MAX_WAIT_MS deadline.\n\nSub-agent timed out after 2m; no output was harvested from its session file.\n\nDo not wait further: resume the session with subagent_message (it replays what was already written) or spawn a fresh subagent.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Sub-agent timed out after 2m; no output was harvested from its session file.",
  ],
  "no agent": [
    `Sub-agent "trooper-S01" never started — no pi process appeared in its pane within the PI_SUBAGENT_STARTUP_GRACE_MS window (the launch itself died; the pane held only a shell).\n\nSub-agent never started — no pi process ever appeared in its pane. No result was saved.\n\nNothing ran, so there is nothing to resume: spawn a fresh subagent instead.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Sub-agent never started — no pi process ever appeared in its pane. No result was saved.",
  ],
  stalled: [
    `Sub-agent "trooper-S01" stalled after 12m — no transcript growth at all within the PI_SUBAGENT_STALL_MS window.\n\nIt is still alive and still owns its tab, pane, and CLI attempt: nothing failed and nothing was released. Last harvest:\n\nHalfway: 2 of 5 fixtures done.\n\nDo not treat this as an error, a timeout, or a completion. Steer it with subagent_message({ name: "trooper-S01" }); if the attempt must be released, that is the human's decision (\`mission reclaim\`), never a settle.`,
    "Halfway: 2 of 5 fixtures done.",
  ],
  "orphan finalize": [
    `Recovered at parent restart — this sub-agent's original watcher died with its parent process; its tab has been closed.\n\nSub-agent "trooper-S01" completed (2m).\n\nRecovered the harvest from its session file.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`,
    "Recovered the harvest from its session file.",
  ],
};

test("a sitrep line is the trooper's own words, never the presentation around them", () => {
  for (const [shape, [content, line]] of Object.entries(PRESENTATIONS)) assert.equal(trooperLine(content), line, shape);
  assert.equal(trooperLine(`Sub-agent "trooper-S01" completed (2m).\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`), "");
  assert.equal(trooperLine(`Adopted sub-agent "trooper-S01" error: pane vanished`), "");
  assert.equal(trooperReport({ customType: "subagent_result", details: { name: "trooper-S01" } }).summary, "trooper-S01 finished");
});

test("a finished subagent becomes one trooper report named by itself", () => {
  const report = trooperReport(trooperDone("trooper-S01"));
  assert.equal(report.trooper, "trooper-S01");
  assert.equal(report.status, "ready");
  assert.equal(report.summary, "Mapped the lifecycle hooks and listed 12 calls.");
  assert.equal(report.blocker, undefined);
  assert.match(report.next, /Read the result/);
  assert.match(report.id, /^trooper-[0-9a-f]{24}$/);
  assert.equal(trooperReport(trooperDone("trooper-S01", "agent-gone")).id, report.id);
  assert.notEqual(trooperReport(trooperDone("sergeant-S01")).id, report.id);
  assert.notEqual(trooperReport(trooperDone("trooper-S01", "blocked", { errorMessage: "provider overload" })).id, report.id);
  assert.equal(trooperReport(trooperDone("sergeant-S01")).trooper, "sergeant-S01");
  assert.equal(trooperReport({ customType: "mission-context", content: "x" }), null);
  assert.equal(trooperReport(undefined), null);
  assert.equal(trooperReport({ customType: "subagent_result", content: "x", details: { agent: "scout" } }), null);
  assert.equal(trooperName({}), "");
  assert.equal(trooperName({ details: { name: "  trooper-S01  " } }), "trooper-S01");
  const failed = trooperReport(trooperDone("trooper-S01", "error", { errorMessage: "provider overload\nretry exhausted" }));
  assert.equal(failed.status, "blocked");
  assert.equal(failed.blocker, "provider overload retry exhausted");
  assert.match(failed.next, /subagent_message\(\{ name: "trooper-S01" \}\)/);
  assert.equal(trooperStatus("stalled"), "needs-input");
  assert.equal(trooperReport(trooperDone("trooper-S01", "stalled")).status, "needs-input");
  for (const status of ["killed", "timeout", "no-agent"]) assert.equal(trooperStatus(status), "blocked", status);
  for (const status of ["done", "sentinel", "agent-gone", "completed"]) assert.equal(trooperStatus(status), "ready", status);
  assert.equal(trooperLine("a".repeat(400)).length, 160);
  assert.equal(trooperLine([{ type: "text", text: `Sub-agent "trooper-S01" completed (2m).` }, { type: "text", text: "Mapped the lifecycle hooks." }]), "Mapped the lifecycle hooks.");
  for (const refusal of ["event_conflict: progress id reused with different content", "stale_attempt: progress needs the active attempt", "attempt_terminal: attempt is settled", "closed: mission dotfiles/x is closed", "not_found: mission dotfiles/x not found", "invalid_handle: handle must be REPO/SLUG"])
    assert.equal(droppableEventError(refusal), true, refusal);
  for (const transient of ["io_error: no such file", "unavailable", "Mission CLI returned invalid JSON", "Mission CLI unavailable: spawn mission ENOENT", "usage: progress needs a stable event-id", "the closed attempt not_found event_conflict", "closed the pane"])
    assert.equal(droppableEventError(transient), false, transient);
});


const resultBrief = text => `## Outcome\nPassed\n\n## Summary\n${text}\n\n## Changes\nFixture\n\n## Evidence\n${text}\n`;

async function fixture(t, checkpoint=false) {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-integration-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const repo=join(root,"repo"),state=join(root,"state"),cache=join(root,"cache"),worktrees=join(root,"worktrees");
  const {mkdirSync}=await import("node:fs");mkdirSync(repo);
  const git=async(...args)=>(await exec("git",["-C",repo,...args])).stdout;
  await git("init","-b","main");
  await git("config","user.name","Fixture");
  await git("config","user.email","test@example.invalid");
  await git("config","commit.gpgsign","false");
  await git("commit","--allow-empty","-m","Fixture");
  const fakeBin=join(root,"bin");mkdirSync(fakeBin);
  for (const name of ["rex", "pi", "claude", "nvim", "tmux"])
    writeFileSync(join(fakeBin,name),"#!/bin/sh\n[ \"$*\" = --version ] && echo fake-rex\n",{mode:0o700});
  const env={...process.env, PATH:`${fakeBin}:${process.env.PATH}`,MISSION_BUS:join(root,"bus.db"), MISSION_BIN:bin,MISSION_STATE:state,MISSION_STATE_DIR:cache,REX_SESSION:"session:repo",REX_BLOCK:"block:repo"};
  for (const key of ["PI_SUBAGENT_NAME", "MISSION_ACTOR", "MISSION_HANDLE", "MISSION_RUN", "MISSION_SORTIE"]) delete env[key];
  env.MISSION_TOKEN="unrelated-parent-token";env.MISSION_ATTEMPT="unrelated-parent-attempt";
  const f={ env, hookFailures:0, hookIDs:[], reportFailures:0, reportRefusal:null, showFailures:0, reportCalls:[], calls:[] };
  const run=async(binary,args,options={})=>{
    f.calls.push({binary,args,env:options.env});
    if(binary==="rex") {
      if(args[0]==="split") {
        return JSON.stringify({block_ids:[(options?.env?.REX_BLOCK||env.REX_BLOCK)+"-desk"]});
      }
      if(args[0]==="block" && args[1]==="inspect") {
        return JSON.stringify({block:{block_id:env.REX_BLOCK,window_id:"window:repo"}});
      }
      if(args[0]==="block" && args[1]==="call") {
        const cwd=f.paneCwd||f.cwd;
        return JSON.stringify({foreground:{cwd}});
      }
      if(args[0]==="window" && args[1]==="ls") {
        return JSON.stringify({windows:[{window_id:"window:repo",label:"repo"}]});
      }
      return JSON.stringify({});
    }
    if(binary===bin && args.includes("--record") && f.showFailures-->0)
      return JSON.stringify({ok:false,error:{code:"not_found",message:"mission vanished"}});
    if(binary===bin && args.includes("hook")) {
      f.hookIDs.push(args[args.indexOf("--event-id")+1]);
      if(f.hookFailures-->0) throw Error("Temporary CLI failure");
    }
    if(binary===bin && args.includes("progress")) {
      f.reportCalls.push(args);
      if(f.reportRefusal) return JSON.stringify({ok:false,error:{code:f.reportRefusal,message:"a judge progress needs --session-id naming the judge session"}});
      if(f.reportFailures-->0) throw Error("Temporary CLI failure");
    }
    return (await exec(binary,args,{encoding:"utf8",...options})).stdout;
  };
  f.bridge=new MissionBridge({env,run});
  await f.bridge.call(["repo","add","dotfiles","--checkout",repo,"--tracker","none"]);
  const handle="dotfiles/session-progress";
  const brief={title:"Session progress",goal:"Preserve attempts",kind:"implementation",steps:[{title:"Inspect hooks"},{title:"Implement recovery"}]};
  if(checkpoint)brief.checkpoints=[{id:"C01",after:"S01",kind:"human",question:"Review the evidence"}];
  await f.bridge.call(["define",handle,"--file",f.bridge.briefFile(brief,"")]);
  const r=await f.bridge.call(["workspace",handle,"--as","trooper-session-progress-1","--root",worktrees]);
  f.cwd=r.state.runtime.cwd;f.file=join(root,"existing.jsonl");
  writeFileSync(f.file,JSON.stringify({type:"session",id:"existing-pi",cwd:f.cwd})+"\n");
  f.ctx=context(f.cwd,f.file);f.handle=handle;f.repo=repo;f.run=run;f.state=state;f.cache=cache;
  f.commit=async()=>{
    writeFileSync(join(f.cwd,"fixture-evidence.txt"),String(Date.now()));
    await exec("git",["-C",f.cwd,"add","fixture-evidence.txt"]);
    await exec("git",["-C",f.cwd,"commit","-m","Fixture step evidence"]);
  };
  return f;
}

test("existing session attaches, reports progress via CLI, and resumes across reload", needsCLI, async t=>{
  const f=await fixture(t,true), b=f.bridge;
  const claim=await b.action(f.ctx,{action:"attach",handle:f.handle});
  assert.ok(claim.artifact.endsWith("step-01.md"));assert.equal(claim.token,undefined);
  writeFileSync(claim.artifact,resultBrief("Evidence from existing Pi session"));
  await f.commit();
  const evidence="artifacts/001/step-01.md";
  await b.action(f.ctx,{action:"progress",status:"working",summary:"Mapped lifecycle hooks",next:"Test resume",evidence:[evidence]},"progress-stable");
  await b.action(f.ctx,{action:"progress",status:"working",summary:"Mapped lifecycle hooks",next:"Test resume",evidence:[evidence]},"progress-stable");
  const before=await b.call(["steps",f.handle,"--record"]);
  assert.equal(before.state.attempts[0].agent,b.attachedActor(f.handle));assert.equal(before.state.attempts[0].progress.length,1);assert.match(before.state.attempts[0].progress[0].evidence[0].hash,/^sha256:/);
  await b.end(f.ctx,{messages:[{role:"assistant",stopReason:"stop"}]});
  assert.equal((await b.current(f.ctx)).attempt.status,"running");
  await b.action(f.ctx,{action:"finish",brief:claim.artifact,summary:"Ready for review"});
  let r=await b.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.status,"waiting");assert.equal(r.state.pending_checkpoint,"C01");assert.equal(r.state.attempts[0].status,"succeeded");assert.ok(!r.state.attempts[0].process_exited);
  assert.equal(readFileSync(join(f.state,"missions",f.handle,r.state.attempts[0].transcript),"utf8"),readFileSync(f.file,"utf8"));
  await assert.rejects(b.action(f.ctx,{action:"attach"}),/review_pending/);
  await b.call(["--as","general","accept",f.handle,"C01","--note","Reviewed"]);
  const next=await b.action(f.ctx,{action:"attach"});assert.equal(next.step.id,"S02");assert.equal(next.cwd,claim.cwd);
  await b.record(f.ctx,{type:"session-end",summary:"Reload fixture"});
  const restored=new MissionBridge({env:f.env,run:f.run});
  await restored.restore(f.ctx);
  assert.equal(restored.hint.attempt,next.attempt);
  const replay=await restored.action(f.ctx,{action:"attach"});assert.equal(replay.attempt,next.attempt);
  const credential=join(f.cache,readdirSync(f.cache)[0]);
  assert.equal(statSync(credential).mode & 0o777,0o600);
  assert.equal(restored.hint.token,undefined);
  for(const call of f.calls.filter(c=>c.binary===bin)) {
    assert.ok(!call.args.includes("--token"));assert.equal(call.env.MISSION_ATTEMPT,undefined);assert.equal(call.env.MISSION_TOKEN,undefined);
  }
});

test("unacknowledged lifecycle outbox retries the original ID without duplication", needsCLI,async t=>{
  const f=await fixture(t);await f.bridge.action(f.ctx,{action:"attach",handle:f.handle});
  f.hookFailures=1;
  await assert.rejects(f.bridge.record(f.ctx,{type:"tool-start",tool:"bash",summary:"Call fixture"}),/unavailable/);
  const failedID=f.hookIDs.at(-1);
  const restored=new MissionBridge({env:f.env,run:f.run});await restored.restore(f.ctx);
  const r=await restored.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.attempts[0].events.filter(e=>e.id===failedID).length,1);assert.equal(f.hookIDs.at(-1),failedID);
  assert.equal(restored.hint.outbox.length,0);
  await Promise.all([restored.record(f.ctx,{type:"tool-start",tool:"read",summary:"Call A"}),restored.record(f.ctx,{type:"tool-end",tool:"read",summary:"Call B"})]);
  const events=(await restored.call(["steps",f.handle,"--record"])).state.attempts[0].events;
  assert.equal(events.filter(e=>["Call A","Call B"].includes(e.summary)).length,2);
});

test("a finished subagent leaves one report and a reload adds no duplicate",needsCLI,async t=>{
  const f=await fixture(t);
  const factory=await loadFactory();
  const events={},tools={};
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:tool=>{tools[tool.name]=tool},registerCommand:()=>{},sendMessage:()=>{}};
  const ctx={...f.ctx,hasUI:true,ui:{notify:()=>{},setStatus:()=>{}}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},ctx);
  const claim=await tools.mission.execute("attach",{action:"attach",handle:f.handle},null,null,ctx);
  assert.equal(claim.isError,undefined,claim.content?.[0]?.text);
  await events.message_end({message:trooperDone("trooper-S01")},ctx);
  let r=await f.bridge.call(["steps",f.handle,"--record"]);
  let reports=r.state.attempts[0].reports;
  assert.equal(reports.length,1);
  assert.equal(reports[0].trooper,"trooper-S01");assert.equal(reports[0].status,"ready");
  assert.equal(reports[0].summary,"Mapped the lifecycle hooks and listed 12 calls.");
  assert.match(reports[0].at,/Z$/);
  assert.equal(f.reportCalls[0][f.reportCalls[0].indexOf("--actor")+1],"trooper-S01");
  await events.message_end({message:{customType:"mission-context",content:"x"}},ctx);
  await events.message_end({message:trooperDone("trooper-S01")},ctx);
  await events.message_end({message:trooperDone("trooper-S01","agent-gone")},ctx);
  r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.attempts[0].reports.length,1);
  const restored=new MissionBridge({env:f.env,run:f.run});
  await restored.restore(ctx);
  assert.equal(restored.hint.outbox.length,0);
  await events.message_end({message:trooperDone("trooper-S01")},ctx);
  r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.attempts[0].reports.length,1);
  await events.message_end({message:trooperDone("sergeant-S01")},ctx);
  await events.message_end({message:trooperDone("trooper-S02","error",{errorMessage:"provider overload"})},ctx);
  r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.deepEqual(r.state.attempts[0].reports.map(x=>[x.trooper,x.status]),[["trooper-S01","ready"],["sergeant-S01","ready"],["trooper-S02","blocked"]]);
  const progress=await tools.mission.execute("progress-call",{action:"progress",status:"working",summary:"Reading the diff",actor:"trooper-S01"},null,null,ctx);
  assert.equal(progress.isError,undefined,progress.content?.[0]?.text);
  assert.equal(f.reportCalls.at(-1)[f.reportCalls.at(-1).indexOf("--actor")+1],"trooper-S01");
  r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.deepEqual(r.state.attempts[0].reports.map(x=>[x.trooper,x.status]),[["trooper-S01","working"],["sergeant-S01","ready"],["trooper-S02","blocked"]]);
  await events.session_shutdown({},ctx);
});

test("a resumed trooper's report replaces the state it left behind",needsCLI,async t=>{
  const f=await fixture(t);
  const factory=await loadFactory();
  const events={},tools={};
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:tool=>{tools[tool.name]=tool},registerCommand:()=>{},sendMessage:()=>{}};
  const ctx={...f.ctx,hasUI:true,ui:{notify:()=>{},setStatus:()=>{}}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},ctx);
  await tools.mission.execute("attach",{action:"attach",handle:f.handle},null,null,ctx);
  const blocked=trooperDone("trooper-S01","error",{errorMessage:"provider overload"});
  blocked.content=`Sub-agent "trooper-S01" failed after 2m (provider/agent error — auto-retry exhausted).\n\nError: provider overload\n\nThe subagent did not produce a result. You can retry by spawning a new subagent or resume the session with subagent_message.\n\nFollow up with subagent_message({ name: "trooper-S01", message: "…" })`;
  await events.message_end({message:blocked},ctx);
  let r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.deepEqual(r.state.attempts[0].reports.map(x=>[x.trooper,x.status]),[["trooper-S01","blocked"]]);
  const blockedID=f.reportCalls.at(-1)[f.reportCalls.at(-1).indexOf("--event-id")+1];
  await events.message_end({message:trooperDone("trooper-S01")},ctx);
  r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.deepEqual(r.state.attempts[0].reports.map(x=>[x.trooper,x.status,x.summary]),[["trooper-S01","ready","Mapped the lifecycle hooks and listed 12 calls."]]);
  assert.notEqual(f.reportCalls.at(-1)[f.reportCalls.at(-1).indexOf("--event-id")+1],blockedID);
  assert.deepEqual(r.state.attempts[0].progress.map(x=>x.status),["blocked","ready"]);
  await events.session_shutdown({},ctx);
});

test("an unacknowledged trooper report retries its original ID once",needsCLI,async t=>{
  const f=await fixture(t);
  await f.bridge.action(f.ctx,{action:"attach",handle:f.handle});
  f.reportFailures=1;
  await assert.rejects(f.bridge.report(f.ctx,trooperDone("trooper-S01")),/unavailable/);
  assert.equal(f.bridge.hint.outbox.length,1);
  const id=f.bridge.hint.outbox[0].report.id;
  const restored=new MissionBridge({env:f.env,run:f.run});
  await restored.restore(f.ctx);
  const r=await restored.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.attempts[0].reports.length,1);
  assert.equal(r.state.attempts[0].reports[0].id,id);
  assert.equal(restored.hint.outbox.length,0);
  assert.equal(f.reportCalls.filter(args=>args.includes(id)).length,2);
  assert.equal(f.reportCalls.at(-1)[f.reportCalls.at(-1).indexOf("--actor")+1],"trooper-S01");
});

test("a trooper that finishes after its attempt settled leaves no wedged outbox",needsCLI,async t=>{
  const f=await fixture(t);
  const c=await f.bridge.action(f.ctx,{action:"attach",handle:f.handle});
  writeFileSync(c.artifact,resultBrief("Step evidence"));
  await f.commit();
  await f.bridge.action(f.ctx,{action:"finish",brief:c.artifact});
  await f.bridge.settled(f.ctx,{aborted:false,outcome:"completed"});
  assert.equal((await f.bridge.call(["steps",f.handle,"--record"])).state.attempts[0].status,"succeeded");
  await f.bridge.report(f.ctx,trooperDone("trooper-S01-late"));
  assert.equal(f.bridge.hint.outbox.length,0);assert.equal(f.bridge.error,null);
  const r=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.equal(r.state.attempts[0].reports,undefined);
});

function outboxFixture(t, answer=()=>JSON.stringify({ok:true,data:{}})) {
  const dir=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-outbox-")));
  t.after(()=>rmSync(dir,{recursive:true,force:true}));
  const env={...process.env,MISSION_STATE:join(dir,"state"),MISSION_STATE_DIR:dir,MISSION_BIN:"/bin/mission"};
  delete env.PI_SUBAGENT_NAME;
  const calls=[];
  const bridge=new MissionBridge({env,run:async(binary,args)=>{calls.push({binary,args});return answer(args);}});
  const ctx={...context(join(dir,"work"),join(dir,"pi.jsonl")),cwd:join(dir,"work")};
  bridge.hint={handle:"dotfiles/judge-report",attempt:"attempt-1",session:"existing-pi",state:bridge.state,outbox:[]};
  bridge.ledgerAttempt="attempt-1";
  return {bridge,ctx,calls,file:bridge.key(ctx)};
}

const USAGE_REFUSAL=()=>JSON.stringify({ok:false,error:{code:"usage",message:"a judge progress needs --session-id naming the judge session"}});

test("a judge report carries its own session; every other report keeps today's argv", async t => {
  const f=outboxFixture(t);
  assert.equal(isJudge("judge-S02"),true);assert.equal(isJudge("Judge-S02"),true);assert.equal(isJudge("  judge-S02  "),true);
  for(const name of ["trooper-S01","sergeant-S01","",undefined,"adjudicator"]) assert.equal(isJudge(name),false,String(name));
  const summary="Mapped the lifecycle hooks and listed 12 calls.",next="Read the result in this session";
  const judgeMessage=trooperDone("judge-S02","done",{sessionId:"pi-judge-1",sessionFile:"/tmp/judge-S02.jsonl"});
  const judge=trooperReport(judgeMessage);
  assert.equal(judge.session,"pi-judge-1");assert.equal(judge.session_file,"/tmp/judge-S02.jsonl");
  await f.bridge.report(f.ctx,judgeMessage);
  assert.equal(f.bridge.hint.outbox.length,0);assert.equal(f.calls.length,1);
  assert.deepEqual(f.calls[0].args,["--json","--state-dir",f.bridge.state,"progress","dotfiles/judge-report","--attempt","attempt-1",
    "--event-id",judge.id,"--actor","judge-S02","--session-id","pi-judge-1","--session-file","/tmp/judge-S02.jsonl",
    "--status","ready","--summary",summary,"--next",next]);
  const plainMessage=trooperDone("trooper-S01"),plain=trooperReport(plainMessage);
  assert.equal(plain.session,undefined);assert.equal(plain.session_file,"/tmp/trooper-S01.jsonl");
  await f.bridge.report(f.ctx,plainMessage);
  assert.deepEqual(f.calls[1].args,["--json","--state-dir",f.bridge.state,"progress","dotfiles/judge-report","--attempt","attempt-1",
    "--event-id",plain.id,"--actor","trooper-S01","--status","ready","--summary",summary,"--next",next]);
});

test("a judge report with no session id is never queued and warns once", async t => {
  const f=outboxFixture(t,USAGE_REFUSAL);
  const nameless=trooperDone("judge-S02-final");
  assert.equal(trooperReport(nameless).session,undefined);
  await f.bridge.report(f.ctx,nameless);
  assert.equal(f.bridge.hint.outbox.length,0);
  assert.equal(f.calls.length,0,"an undeliverable judge report makes no CLI call");
  assert.deepEqual(f.bridge.takeNotices(),["1 report could not be recorded: judge-S02-final (usage)"]);
  assert.deepEqual(f.bridge.takeNotices(),[]);
  await f.bridge.report(f.ctx,nameless);
  assert.deepEqual(f.bridge.takeNotices(),[],"a replayed completion warns once");
});

test("a report refused three times leaves the outbox for the failed list", async t => {
  const f=outboxFixture(t,USAGE_REFUSAL);
  assert.equal(OUTBOX_FAILURE_LIMIT,3);assert.equal(FAILED_OUTBOX_LIMIT,20);
  assert.equal(outboxErrorCode("usage: a judge progress needs --session-id"),"usage");
  assert.equal(outboxErrorCode("Mission CLI returned invalid JSON"),"Mission CLI returned invalid JSON");
  const report=trooperReport(trooperDone("trooper-S01"));
  f.bridge.hint.outbox.push({attempt:"attempt-1",report});
  for(let i=1;i<OUTBOX_FAILURE_LIMIT;i++) await assert.rejects(f.bridge.flush(f.ctx),/usage: a judge progress/);
  await f.bridge.flush(f.ctx);
  assert.equal(f.bridge.hint.outbox.length,0);
  const saved=JSON.parse(readFileSync(f.file,"utf8"));
  assert.equal(saved.outbox.length,0);assert.equal(saved.failed.length,1);
  assert.equal(saved.failed[0].report.trooper,"trooper-S01");assert.equal(saved.failed[0].failures,OUTBOX_FAILURE_LIMIT);
  assert.match(saved.failed[0].error,/^usage: /);
  assert.deepEqual(f.bridge.takeNotices(),["1 report could not be recorded: trooper-S01 (usage)"]);
  for(let i=0;i<FAILED_OUTBOX_LIMIT+5;i++) f.bridge.setAside({attempt:"attempt-1",report:{...report,id:"trooper-"+i}},`io_error: ${i}`);
  assert.equal(f.bridge.hint.failed.length,FAILED_OUTBOX_LIMIT);
  assert.equal(f.bridge.hint.failed.at(-1).error,"io_error: 24");
});

test("a hook refused three times leaves the outbox and says a hook was lost", async t => {
  const io=()=>JSON.stringify({ok:false,error:{code:"io_error",message:"no such file"}});
  const f=outboxFixture(t,io);
  f.bridge.hint.outbox.push({attempt:"attempt-1",event:{id:"event-1",type:"tool-start",session_id:"existing-pi",
    session_file:"/tmp/pi.jsonl",summary:"Tool call call-1"}});
  for(let i=1;i<OUTBOX_FAILURE_LIMIT;i++) await assert.rejects(f.bridge.flush(f.ctx),/io_error: /);
  await f.bridge.flush(f.ctx);
  assert.equal(f.bridge.hint.outbox.length,0);
  const saved=JSON.parse(readFileSync(f.file,"utf8"));
  assert.equal(saved.failed.length,1);assert.equal(saved.failed[0].event.type,"tool-start");
  assert.deepEqual(f.bridge.takeNotices(),["1 hook could not be recorded: tool-start (io_error)"]);
});

test("the tool call that sets an item aside succeeds and carries one line",needsCLI,async t=>{
  const f=await fixture(t);
  const factory=await loadFactory();
  const events={},tools={};
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:tool=>{tools[tool.name]=tool},registerCommand:()=>{},sendMessage:()=>{}};
  const ctx={...f.ctx,hasUI:true,ui:{notify:()=>{},setStatus:()=>{}}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},ctx);
  const claim=await tools.mission.execute("attach",{action:"attach",handle:f.handle},null,null,ctx);
  assert.equal(claim.isError,undefined,claim.content?.[0]?.text);
  f.reportRefusal="usage";
  await events.message_end({message:trooperDone("trooper-S01")},ctx);
  const state=()=>JSON.parse(readFileSync(join(f.cache,readdirSync(f.cache).filter(n=>n.endsWith(".json"))[0]),"utf8"));
  assert.equal(state().outbox.length,1);
  assert.equal((await events.tool_call({toolName:"write"},ctx)).block,true);
  assert.equal(await events.tool_call({toolName:"write"},ctx),undefined);
  const flushed=state();
  assert.equal(flushed.outbox.length,0);
  assert.deepEqual(flushed.failed.map(x=>x.report.trooper),["trooper-S01"]);
  const result=await events.tool_result({toolCallId:"write-1",toolName:"write",isError:false,content:[{type:"text",text:"wrote"}],details:{path:"x"}},ctx);
  assert.equal(result.content[0].text,"wrote");
  assert.deepEqual(Object.keys(result),["content"]);
  assert.equal(result.content.at(-1).text,"1 report could not be recorded: trooper-S01 (usage)");
  assert.equal(await events.tool_result({toolCallId:"read-1",toolName:"read",isError:false,content:[{type:"text",text:"read"}]},ctx),undefined);
  await events.session_shutdown({},ctx);
});

test("failed checks retain ownership and a corrected finish completes",needsCLI,async t=>{
  const f=await fixture(t);const c=await f.bridge.action(f.ctx,{action:"attach",handle:f.handle});
  await assert.rejects(f.bridge.action(f.ctx,{action:"finish",brief:c.artifact}),/missing_artifact/);
  assert.equal((await f.bridge.current(f.ctx)).attempt.id,c.attempt);
  writeFileSync(c.artifact,resultBrief("Corrected output"));
  await f.commit();
  await f.bridge.action(f.ctx,{action:"finish",brief:c.artifact});
  const r=await f.bridge.call(["steps",f.handle,"--record"]);assert.equal(r.state.attempts[0].status,"succeeded");assert.equal(r.state.steps.S02.status,"pending");
});

test("the judge task hands the judge the artifact and the checks, with no credential", () => {
  const task = judgeTask({ handle: "dotfiles/session-progress", attempt: "attempt-9", step: "S02",
    artifact: "/state/missions/dotfiles/session-progress/artifacts/002/step-02.md", evidence: "artifacts/002/step-02.md",
    acceptance: "The verdict carries reasons.", checks: ["nonempty-artifact", "go-test"],
    state: "/state", binary: "/bin/mission", cwd: "/work" });
  assert.match(task, /independent of the work subagent/);
  assert.match(task, /Artifact: \/state\/missions\/dotfiles\/session-progress\/artifacts\/002\/step-02\.md/);
  assert.match(task, /Acceptance criteria: The verdict carries reasons\./);
  assert.match(task, /Check list: nonempty-artifact, go-test/);
  assert.match(task, /"\/bin\/mission" --json --state-dir "\/state" verify dotfiles\/session-progress --attempt attempt-9/);
  assert.match(task, /--event-id judge-attempt-9 --status ready --summary "verdict: pass/);
  assert.match(task, /--evidence artifacts\/002\/step-02\.md/);
  assert.match(task, /--status blocked --blocker/);
  assert.match(task, /do not call finish/);
  assert.doesNotMatch(task, /--token|MISSION_TOKEN/);
  assert.doesNotMatch(task, /sha256/);
});

test("a judge subagent runs the checks itself and records its verdict in existing fields",needsCLI,async t=>{
  const f=await fixture(t),b=f.bridge;
  const claim=await b.action(f.ctx,{action:"attach",handle:f.handle});
  writeFileSync(claim.artifact,"Lifecycle hooks are attached.\n");
  const empty=new MissionBridge({env:f.env,run:f.run});
  await assert.rejects(empty.action(f.ctx,{action:"judge",handle:f.handle}),/Attach this session/);
  const j=await b.action(f.ctx,{action:"judge",handle:f.handle});
  assert.equal(j.attempt,claim.attempt);assert.equal(j.step,"S01");
  assert.ok(j.artifact.endsWith("artifacts/001/step-01.md"));assert.equal(j.evidence,undefined);
  assert.deepEqual(j.checks,["nonempty-artifact"]);assert.equal(typeof j.acceptance,"string");
  assert.match(j.task,/Acceptance criteria: /);assert.match(j.task,/Check list: nonempty-artifact/);
  assert.equal(j.capability,undefined);assert.equal(j.name,"judge-S01");assert.equal(j.model,undefined);
  const {title,goal,kind,steps,checkpoints}=(await b.call(["steps",f.handle,"--record"])).mission;
  await exec(bin,["--state-dir",f.state,"--as","commander","define",f.handle,"--file",b.briefFile({title,goal,kind,checkpoints,steps:steps.map(s=>({...s,labels:{...s.labels,judge_model:"claude-haiku-5-5"}}))},"")],{cwd:f.cwd,env:f.env});
  assert.equal((await b.action(f.ctx,{action:"judge",handle:f.handle})).model,"claude-haiku-5-5");
  const cli=async(...args)=>(await exec(bin,["--json","--state-dir",f.state,"--as","judge-session-progress-1",...args],{cwd:f.cwd,encoding:"utf8",env:f.env})).stdout;
  const verify=JSON.parse(await cli("verify",f.handle,"--attempt",j.attempt));
  assert.equal(verify.data.passed,true);
  await cli("progress",f.handle,"--attempt",j.attempt,"--event-id","judge-"+j.attempt,
    "--status","ready","--summary","verdict: pass — the artifact states the hooks and it is not empty",
    "--evidence","artifacts/001/step-01.md");
  const a=(await b.call(["steps",f.handle,"--record"])).state.attempts[0];
  const verification=a.verifications.at(-1),verdict=a.progress.at(-1);
  assert.match(verdict.summary,/verdict: pass — the artifact states the hooks/);
  assert.equal(verdict.evidence[0].path,"artifacts/001/step-01.md");
  assert.equal(verification.results[0].verdict,"passed");
  assert.ok(verification.results[0].evidence.length>=2);
  assert.match(verification.runner,/^mission\/checks@/);
  assert.deepEqual(Object.keys(verification).sort(),["definition_hash","ended_at","id","results","runner","started_at","subject_hash"]);
  for (const c of verification.results) {
    assert.deepEqual(Object.keys(c).sort(), ["at","check","duration","evidence","summary","verdict","version"]);
    assert.ok(Number.isSafeInteger(c.duration) && c.duration >= 1_000_000);
  }
  for(const key of Object.keys(verdict)) assert.ok(["at","evidence","id","next","status","summary","blocker"].includes(key),key);
  assert.ok(verification.subject_hash);
  assert.deepEqual(Object.keys((await b.call(["steps",f.handle,"--record"])).state.attempts[0].verifications.at(-1)),Object.keys(verification));
  const confirmed=await b.action(f.ctx,{action:"verify",handle:f.handle});
  assert.equal(confirmed.verification.results[0].verdict,"passed");
  writeFileSync(claim.artifact,resultBrief("Lifecycle hooks are attached."));
  await f.commit();
  await b.action(f.ctx,{action:"finish",brief:claim.artifact,summary:"Judge recorded a pass with reasons"});
  await b.settled(f.ctx,{aborted:false,outcome:"completed"});
  const done=(await b.call(["steps",f.handle,"--record"])).state.attempts[0];
  assert.equal(done.status,"succeeded");assert.equal(done.progress.at(-1).id,"judge-"+done.id);
});

test("the driver's status answer is built from the ledger alone", () => {
  const record = { handle: "dotfiles/session-progress",
    mission: { title: "Session progress", steps: [{ id: "S01", title: "Inspect hooks" }, { id: "S02", title: "Implement recovery" }],
      checkpoints: [{ id: "C01", after: "S04", question: "Take over the touchpoint" }] },
    state: { status: "running", current_step: "S01", active_attempt: "attempt-1",
      steps: { S01: { status: "running" }, S02: { status: "pending" } },
      attempts: [{ id: "attempt-1", step: "S01", progress: [{ status: "working", summary: "Mapped hooks" }] }] } };
  const lines = driverStatus(record);
  assert.equal(lines[0], "Mission dotfiles/session-progress is running.");
  assert.equal(lines[1], "Running step S01 (Inspect hooks) under attempt attempt-1; last report: Mapped hooks.");
  assert.equal(lines[2], "Nothing has passed yet.");
  assert.equal(lines[3], "Next: S02 (Implement recovery).");
  const parallel = driverStatus({ ...record, state: { ...record.state, steps: { S01: { status: "running" }, S02: { status: "running" } },
    attempts: [{ id: "attempt-1", step: "S01", status: "running" }, { id: "attempt-2", step: "S02", status: "running" }] } }).join("\n");
  assert.match(parallel, /Running step S01 .*attempt-1\.\nRunning step S02 .*attempt-2\./);
  const held = driverStatus({ ...record, state: { ...record.state, status: "waiting", active_attempt: "", pending_checkpoint: "C01",
    steps: { S01: { status: "passed" }, S02: { status: "passed" } },
    attempts: [{ id: "attempt-1", step: "S01", progress: [{ status: "blocked", summary: "Stopped", blocker: "The Rex block closed" }] }] } }).join("\n");
  assert.match(held, /Passed: S01 \(Inspect hooks\), S02 \(Implement recovery\)\./);
  assert.match(held, /Review C01 waits after S04: Take over the touchpoint/);
  assert.match(held, /Next: no step is left to run\./);
  assert.match(held, /Blocker: The Rex block closed/);
  assert.deepEqual(driverStatus(null), ["No mission record to report."]);
});

test("the commander reads step status and edits a definition with its revision",needsCLI,async t=>{
  const f=await fixture(t),b=f.bridge;
  const commander=new MissionBridge({env:{...f.env,MISSION_ACTOR:"commander"},run:f.run});
  const claim=await b.action(f.ctx,{action:"attach",handle:f.handle});
  writeFileSync(claim.artifact,resultBrief("Lifecycle hooks are attached."));
  await f.commit();
  await b.action(f.ctx,{action:"progress",status:"working",summary:"Mapped lifecycle hooks",next:"Write the artifact"},"driver-status-report");
  const running=await b.action(f.ctx,{action:"status",handle:f.handle});
  const said=running.summary.join("\n");
  assert.equal(running.summary[0],`Mission ${f.handle} is ${running.state.status}.`);
  assert.equal(running.state.active_attempt,claim.attempt);
  assert.match(said,new RegExp(`Running step S01 \\(Inspect hooks\\) under attempt ${claim.attempt}; last report: Mapped lifecycle hooks\\.`));
  assert.match(said,/Next: S02 \(Implement recovery\)\./);
  await assert.rejects(commander.action(f.ctx,{action:"edit",handle:f.handle,step:"S01",acceptance:"Reviewed mid-flight"},"edit-busy"),/busy/);
  assert.equal((await b.call(["steps",f.handle,"--record"])).mission.steps.find(v=>v.id==="S01").acceptance??"","");
  await b.action(f.ctx,{action:"finish",brief:claim.artifact,summary:"Hooks attached"});
  await b.settled(f.ctx,{aborted:false,outcome:"completed"});
  const ready=await b.action(f.ctx,{action:"status",handle:f.handle});
  assert.equal(ready.state.steps.S01.status,"passed");
  assert.match(ready.summary.join("\n"),/Passed: S01 \(Inspect hooks\)\./);
  assert.match(ready.summary.join("\n"),/Next: S02 \(Implement recovery\)\./);
  const revision=ready.state.revision;
  const edited=await commander.action(f.ctx,{action:"edit",handle:f.handle,step:"S02",acceptance:"Reviewed mid-flight",revision});
  assert.equal(edited.state.revision,revision+1);
  assert.equal((await b.call(["steps",f.handle,"--record"])).mission.steps.find(v=>v.id==="S02").acceptance,"Reviewed mid-flight");
  assert.equal((await b.action(f.ctx,{action:"steps",handle:f.handle})).find(v=>v.step==="S02").state,"ready");
  await assert.rejects(commander.action(f.ctx,{action:"edit",handle:f.handle,step:"S02",acceptance:"Overwritten by a stale write",revision},"edit-stale"),/revision_conflict/);
  assert.equal((await b.call(["steps",f.handle,"--record"])).mission.steps.find(v=>v.id==="S02").acceptance,"Reviewed mid-flight");
});

test("a Rex block is a mission seat when it runs in the mission checkout", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const calls=[];
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},
    run:async binary=>{calls.push(binary);throw Error("no live session in a test")}});
  bridge.seatCwd=async()=>root;
  assert.deepEqual(await bridge.assertSurface(context(root,join(root,"session.jsonl"),"rex-pi")),{workspace:"rex-session",pane:"block-1"});
  assert.equal(bridge.surfaceSession,"rex-pi");assert.deepEqual(calls,[]);
});

test("a Rex block outside the mission checkout is refused with both paths", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const mission=join(root,"mission"),other=join(root,"other");mkdirSync(mission);mkdirSync(other);
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},
    run:async binary=>{
      if(binary==="rex") return JSON.stringify({pwd:"file://host"+other});
      throw Error(`a reported pwd needs no ${binary}`);
    }});
  await assert.rejects(bridge.assertSurface(context(mission,join(mission,"session.jsonl"))),(e)=>{
    assert.match(e.message,/Rex block block-1 reports/);
    assert.ok(e.message.includes(other),`names the block's directory: ${e.message}`);
    assert.ok(e.message.includes(mission),`names the session cwd: ${e.message}`);
    return true;
  });
  assert.equal(bridge.surfaceSession,null);
});

test("a session in no seat names the missing input and asks nothing", async () => {
  const calls=[];
  const bridge=new MissionBridge({env:{},run:async binary=>{calls.push(binary);throw Error("no seat to ask")}});
  await assert.rejects(bridge.assertSurface(context("/tmp",null)),(e)=>{
    assert.match(e.message,/no Rex block \(REX_BLOCK empty\)/);
    return true;
  });
  assert.deepEqual(calls,[]);
});

test("a Rex seat behind the login wrapper reads the cwd of the process it starts", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-login-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const calls=[];
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},run:async(binary,args)=>{
    calls.push([binary,...args]);
    if(binary==="rex") {
      if(args.at(-1)==="pwd") throw Error("block call pwd refused");
      return JSON.stringify({foreground:{pid:34975,user:"root",name:"login",path:"/usr/bin/login"},child:{pid:34975,user:"root",name:"login",path:"/usr/bin/login"},home:"/Users/aviral"});
    }
    if(binary==="pgrep") return "34977\n";
    if(binary==="lsof") return `p34977\nfcwd\nn${root}\n`;
    if(binary==="readlink") return root+"\n";
    throw Error(`unexpected ${binary} in a Rex seat`);
  }});
  assert.equal(await bridge.seatCwd(),root);
  assert.deepEqual(await bridge.assertSurface(context(root,join(root,"session.jsonl"),"rex-pi")),{workspace:"rex-session",pane:"block-1"});
  assert.equal(bridge.surfaceSession,"rex-pi");
  assert.deepEqual([...new Set(calls.map(c=>JSON.stringify(c)))].sort(), [
    JSON.stringify(["pgrep","-P","34975"]),
    JSON.stringify(["rex","block","call","-b","block-1","pwd"]),
    JSON.stringify(["rex","block","call","-b","block-1","process"]),
    JSON.stringify(process.platform==="darwin"
      ? ["lsof","-a","-p","34977","-d","cwd","-Fn"]
      : ["readlink","/proc/34977/cwd"]),
  ].sort());
});

test("a login wrapper with no readable child cwd leaves the Rex seat unbound", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-login-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},run:async(binary)=>{
    if(binary==="rex") return JSON.stringify({foreground:{pid:34975,name:"login"},child:{pid:34975,name:"login"}});
    if(binary==="pgrep") return "34977\n";
    if(binary==="lsof"||binary==="readlink") return "";
    throw Error(`unexpected ${binary} in a Rex seat`);
  }});
  assert.equal(await bridge.seatCwd(),null);
  await assert.rejects(bridge.assertSurface(context(root,join(root,"session.jsonl"))),
    /Rex block block-1 reports no cwd, and this session runs in /);
  assert.equal(bridge.surfaceSession,null);
});

test("a block's own pwd answers the seat cwd and needs no process probe", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-pwd-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const calls=[];
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},run:async(binary,args)=>{
    calls.push([binary,...args]);
    if(binary==="rex") return JSON.stringify({pwd:"file://captain-mac.local"+root});
    throw Error(`a reported pwd needs no ${binary} probe`);
  }});
  assert.equal(await bridge.seatCwd(),root);
  assert.deepEqual(calls,[["rex","block","call","-b","block-1","pwd"]]);
  assert.deepEqual(await bridge.assertSurface(context(root,join(root,"session.jsonl"),"rex-pi")),{workspace:"rex-session",pane:"block-1"});
});

test("a block whose pwd fails still binds through the process probe", async t => {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-rex-pwd-fail-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const calls=[];
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},run:async(binary,args)=>{
    calls.push([binary,...args]);
    if(binary==="rex") {
      if(args.at(-1)==="pwd") throw Error("block call pwd failed");
      return JSON.stringify({foreground:{pid:75520,name:"node",cwd:root}});
    }
    throw Error(`a reported cwd needs no ${binary}`);
  }});
  assert.equal(await bridge.seatCwd(),root);
  assert.deepEqual(calls,[["rex","block","call","-b","block-1","pwd"],["rex","block","call","-b","block-1","process"]]);
  assert.deepEqual(await bridge.assertSurface(context(root,join(root,"session.jsonl"),"rex-pi")),{workspace:"rex-session",pane:"block-1"});
});

test("a seat cwd reads lsof on macOS and /proc on Linux, never both", async () => {
  const root="/repo/mission";
  const darwin=process.platform==="darwin",seen=[];
  const bridge=new MissionBridge({env:{REX_SESSION:"rex-session",REX_BLOCK:"block-1"},run:async(binary,args)=>{
    seen.push(binary);
    if(binary==="rex") {
      return JSON.stringify({foreground:{pid:10,name:"login"}});
    }
    if(binary==="pgrep") return "11\n";
    if(binary==="lsof") { assert.deepEqual(args,["-a","-p","11","-d","cwd","-Fn"]); return `p11\nfcwd\nn${root}\n`; }
    if(binary==="readlink") { assert.deepEqual(args,["/proc/11/cwd"]); return root+"\n"; }
    throw Error(`unexpected ${binary} in a Rex seat`);
  }});
  assert.equal(await bridge.seatCwd(),root);
  assert.equal(seen.includes("lsof"),darwin);
  assert.equal(seen.includes("readlink"),!darwin);
});

async function recordedSeat(bridge, ctx, event = { type: "session-start", summary: "Pi session attached" }) {
  bridge.hint = { handle: "dotfiles/seat", attempt: "attempt-1", outbox: [] };
  bridge.ledgerAttempt = "attempt-1";
  bridge.flush = async () => {};
  await bridge.record(ctx, event);
  const { pane_id, workspace_id } = bridge.hint.outbox.at(-1).event;
  return { pane_id, workspace_id };
}

test("a Rex seat reports its own workspace and block on every hook event", async t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "pi-mission-event-rex-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bridge = new MissionBridge({ env: { REX_SESSION: "army", REX_BLOCK: "block:x", MISSION_STATE_DIR: join(root, "state") },
    run: async () => { throw Error("no live session in a test") } });
  bridge.seatCwd = async () => root;
  const ctx = context(root, join(root, "session.jsonl"), "rex-pi");
  assert.deepEqual(await bridge.assertSurface(ctx), { workspace: "army", pane: "block:x" });
  assert.deepEqual(await recordedSeat(bridge, ctx), { pane_id: "block:x", workspace_id: "army" });
});

test("a hook event before any attach still names the Rex seat", async t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "pi-mission-event-before-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bridge = new MissionBridge({ env: { REX_SESSION: "army", REX_BLOCK: "block:x", MISSION_STATE_DIR: join(root, "state") },
    run: async () => { throw Error("no live session in a test") } });
  assert.equal(bridge.surface, null);
  assert.deepEqual(await recordedSeat(bridge, context(root, join(root, "session.jsonl"), "rex-pi")),
    { pane_id: "block:x", workspace_id: "army" });
});

test("a caller-supplied seat field still wins over the default", async t => {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "pi-mission-event-caller-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bridge = new MissionBridge({ env: { REX_SESSION: "army", REX_BLOCK: "block:x", MISSION_STATE_DIR: join(root, "state") },
    run: async () => { throw Error("no live session in a test") } });
  bridge.seatCwd = async () => root;
  const ctx = context(root, join(root, "session.jsonl"), "rex-pi");
  await bridge.assertSurface(ctx);
  assert.deepEqual(await recordedSeat(bridge, ctx, { type: "tool-start", workspace_id: "caller-workspace" }),
    { pane_id: "block:x", workspace_id: "caller-workspace" });
});

test("the Pi bridge passes a remote bus and its token to the CLI and drops other mission state", async () => {
  let seen;
  const env={MISSION_STATE:"/fixture-state",MISSION_BUS:"https://bus.example",MISSION_BUS_TOKEN:"proxy-injected",MISSION_HANDLE:"dotfiles/x",MISSION_RUN:"r1"};
  const bridge=new MissionBridge({env,run:async (binary,args,options)=>{ seen=options.env; return JSON.stringify({ok:true,data:{}}); }});
  await bridge.call(["read"],{bus:true});
  assert.equal(seen.MISSION_BUS,"https://bus.example");
  assert.equal(seen.MISSION_BUS_TOKEN,"proxy-injected");
  assert.equal(seen.MISSION_HANDLE,undefined);
  assert.equal(seen.MISSION_RUN,undefined);
});

test("the Pi bridge puts no time limit on commands that wait for a step or its checks", async () => {
  const seen={},stop=new AbortController();
  const bridge=new MissionBridge({env:{MISSION_STATE:"/fixture-state"},run:async (binary,args,options)=>{ seen[args[3]]=options; return JSON.stringify({ok:true,data:{}}); }});
  await bridge.action({},{action:"run",handle:"dotfiles/x",step:"S01"},"tool-1",stop.signal);
  assert.equal(seen.run.signal,stop.signal);
  await bridge.action({},{action:"steps",handle:"dotfiles/x"});
  await bridge.action({},{action:"retry",handle:"dotfiles/x",step:"S01",note:"Again"});
  for (const verb of ["complete","fail","verify"]) await bridge.call([verb,"dotfiles/x","S01"]);
  for (const verb of ["run","complete","fail","verify"]) assert.equal(seen[verb].timeout,0,verb);
  for (const verb of ["steps","retry"]) assert.ok(!("timeout" in seen[verb]),verb);
});

test("the Pi bridge hands start to the CLI and never seats another owner", async () => {
  const calls=[];
  const env={MISSION_STATE:"/fixture-state",REX_BLOCK:"block:general"};
  const run=async (binary,args,options)=>{
    calls.push({binary,args,actor:options.env.MISSION_ACTOR});
    return JSON.stringify({ok:true,data:{seat:{block:"block:captain"}}});
  };
  const bridge=new MissionBridge({env,run});
  const started=await bridge.action({}, {action:"start",handle:"dotfiles/x"});
  assert.equal(started.seat.block,"block:captain");
  assert.deepEqual(calls.map(c=>[c.binary,...c.args.slice(3)]),[["mission","start","dotfiles/x"]]);
  const captain=new MissionBridge({env:{...env,MISSION_SORTIE:"1",MISSION_HANDLE:"dotfiles/x",MISSION_ACTOR:"captain-x"},run});
  await assert.rejects(captain.action({}, {action:"start"}),/Only the general/);
  await assert.rejects(captain.action({}, {action:"attach"}),/wrapper owns/);
  await captain.action({}, {action:"run",step:"S01"});
  await captain.action({}, {action:"retry",step:"S01",note:"Redo"});
  assert.deepEqual(calls.slice(1).map(c=>[c.actor,...c.args.slice(3)]),[
    ["captain-x","run","dotfiles/x","S01"],
    ["captain-x","retry","dotfiles/x","S01","--note","Redo"],
  ]);
});

test("the Pi mission tool parks with a target and unparks", async () => {
  const calls = [];
  const env = { MISSION_ACTOR: "captain-x", MISSION_HANDLE: "dotfiles/x", MISSION_STATE: "/fixture-state" };
  const run = async (binary, args) => {
    calls.push({ binary, args });
    return JSON.stringify({ ok: true, data: { handle: "dotfiles/x", status: args.includes("park") ? "parked" : "running" } });
  };
  let tool;
  (await loadFactory())({ on() {}, registerCommand() {}, registerTool(value) { tool = value; } }, { env, run });
  const ctx = { ui: { notify() {}, setStatus() {} } };
  const park = await tool.execute("park-call", { action: "park", handle: "dotfiles/x", on: "dotfiles/target", note: "wait for the merge" }, null, null, ctx);
  assert.equal(park.isError, undefined, park.content[0].text);
  assert.deepEqual(calls.at(-1).args.slice(3), ["park", "dotfiles/x", "--on", "dotfiles/target", "--note", "wait for the merge"]);
  const unpark = await tool.execute("unpark-call", { action: "unpark", handle: "dotfiles/x", note: "go on" }, null, null, ctx);
  assert.equal(unpark.isError, undefined, unpark.content[0].text);
  assert.deepEqual(calls.at(-1).args.slice(3), ["unpark", "dotfiles/x", "--note", "go on"]);
  await tool.execute("park-every", { action: "park", handle: "dotfiles/x", on: "#7", note: "soon", check_every: "10m" }, null, null, ctx);
  assert.deepEqual(calls.at(-1).args.slice(3), ["park", "dotfiles/x", "--on", "#7", "--note", "soon", "--check-every", "10m"]);
  const fix = await tool.execute("fix-call", { action: "fix", text: "Take main in" }, null, null, ctx);
  assert.equal(fix.isError, undefined, fix.content[0].text);
  assert.deepEqual(calls.at(-1).args.slice(3), ["fix", "dotfiles/x", "--text", "Take main in"]);
  const missing = await tool.execute("park-missing", { action: "park", handle: "dotfiles/x", note: "no target" }, null, null, ctx);
  assert.equal(missing.isError, true);
  assert.match(missing.content[0].text, /Park needs what it waits for/);
});

test("a timed check wakes an idle captain once and its last line goes to the ledger", async t => {
  const dir = mkdtempSync(join(tmpdir(), "mission-check-")), calls = [], sent = [];
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const env = { MISSION_ACTOR: "captain-x", MISSION_HANDLE: "dotfiles/x", MISSION_STATE: "/fixture-state", MISSION_CHECKUPS: join(dir, "checkups") };
  const bridge = new MissionBridge({ env, run: async (_, args) => { calls.push(args); return JSON.stringify({ ok: true, data: {} }); } });
  let idle = true;
  const pi = { sendMessage: (message, options) => sent.push({ message, options }) }, ctx = { isIdle: () => idle };
  const turn = () => readFileSync(join(env.MISSION_CHECKUPS, "turn"), "utf8");
  bridge.busSession = { active: true };
  bridge.markTurn("idle");
  bridge.takeCheck(pi, ctx);
  assert.equal(sent.length, 0);
  const check = join(env.MISSION_CHECKUPS, "check.json");
  writeFileSync(check, JSON.stringify({ handle: "dotfiles/x", text: "Timed check of dotfiles/x." }));
  idle = false;
  bridge.takeCheck(pi, ctx);
  assert.equal(sent.length, 0, "a captain in a turn is left alone");
  idle = true;
  bridge.takeCheck(pi, ctx);
  bridge.takeCheck(pi, ctx);
  assert.equal(sent.length, 1);
  assert.equal(sent[0].message.content, "Timed check of dotfiles/x.");
  assert.equal(sent[0].options.triggerTurn, true);
  assert.equal(existsSync(check), false);
  assert.equal(turn(), "busy");
  await bridge.checked({ messages: [{ role: "assistant", content: [{ type: "text", text: "I looked.\nChecks are still running." }] }] });
  assert.deepEqual(calls.map(args => args.slice(3)), [["checked", "dotfiles/x", "--note", "Checks are still running."]]);
  await bridge.checked({ messages: [{ role: "assistant", content: [{ type: "text", text: "An ordinary turn." }] }] });
  assert.equal(calls.length, 1, "only a check's turn is recorded");
});

async function loadFactory() {
  const {createRequire,default:Module}=await import("node:module");
  const {resolveJiti}=await import("../test-lib/jiti.mjs");const {jitiPath,nodePath}=resolveJiti();
  process.env.NODE_PATH=nodePath;Module._initPaths();
  const {createJiti}=createRequire(import.meta.url)(jitiPath);
  const imported=createJiti(import.meta.url,{interopDefault:true})("./index.ts");
  return imported.default || imported;
}

test("Pi factory callbacks complete on finish and block only finish at a review",needsCLI,async t=>{
  const f=await fixture(t,true);
  const factory=await loadFactory();
  const events={},tools={},commands={},notifications=[],statuses=new Map(),picks=[];
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:t=>{tools[t.name]=t},registerCommand:(name,c)=>{commands[name]=c},sendMessage:()=>{throw Error("A review must not continue automatically")}};
  const ctx={...f.ctx,hasUI:true,ui:{notify:(s)=>notifications.push(s),setStatus:(k,v)=>statuses.set(k,v),select:async(_title,options)=>{picks.push(options);return options[0]}}};
  factory(pi,{env:f.env,run:f.run});
  assert.equal(tools.mission.exposure,"deferred");assert.ok(commands.missions);assert.ok(commands.mission);
  await events.session_start({},ctx);
  const c=await tools.mission.execute("attach-call",{action:"attach",handle:f.handle},null,null,ctx);
  assert.equal(c.isError,undefined);writeFileSync(c.details.artifact,resultBrief("Factory integration evidence"));
  await f.commit();
  const before=await events.before_agent_start({},ctx);
  assert.ok(before.message.content.includes("Inspect hooks"));
  assert.doesNotMatch(before.message.content,/MISSION_TOKEN|--token/);
  await events.tool_execution_start({toolName:"write",toolCallId:"write-call"},ctx);
  await events.tool_execution_end({toolName:"write",toolCallId:"write-call",isError:false},ctx);
  const finished=await tools.mission.execute("finish-call",{action:"finish",brief:c.details.artifact,summary:"Ready"},null,null,ctx);
  assert.equal(finished.isError,undefined,finished.content?.[0]?.text);
  await events.agent_end({messages:[{role:"assistant",stopReason:"stop"}]},ctx);
  await events.agent_before_settle({outcome:"completed"},ctx);
  await events.agent_settled({aborted:false},ctx);
  const r=await f.bridge.call(["steps",f.handle,"--record"]);assert.equal(r.state.pending_checkpoint,"C01");assert.equal(r.state.attempts[0].status,"succeeded");
  assert.equal(await events.tool_call({toolName:"bash"},ctx),undefined);
  assert.equal(await events.tool_call({toolName:"write"},ctx),undefined);
  assert.equal(await events.tool_call({toolName:"mission"},ctx),undefined);
  assert.equal(await events.tool_call({toolName:"grep"},ctx),undefined);
  const finishBlock=await events.tool_call({toolName:"mission",input:{action:"finish"}},ctx);
  assert.equal(finishBlock.block,true);
  assert.match(finishBlock.reason,/Review C01 is waiting/);
  assert.match(finishBlock.reason,/mission accept /);
  assert.equal(await events.tool_call({toolName:"mission",input:{action:"status"}},ctx),undefined);
  await commands.missions.handler("",ctx);
  assert.ok(notifications.some(n=>n.includes("Holotable opened in ")));
  assert.ok(f.calls.some(c=>c.binary==="rex"&&c.args[0]==="split"));
  assert.ok(f.calls.some(c=>c.binary==="rex"&&c.args.includes(bin)&&c.args.includes("holotable")));
  assert.equal(picks.length,0);
  await events.session_shutdown({},ctx);
  assert.ok(statuses.get("mission").includes("C01 review pending"));
  await commands.mission.handler(`status ${f.handle}`, { ...ctx, mode: "tui", ui: { ...ctx.ui, getToolsExpanded: () => false } });
  assert.match(notifications.at(-1), /1\/2 passed · C01 review pending/);
  await commands.mission.handler(`status ${f.handle}`, { ...ctx, mode: "tui", ui: { ...ctx.ui, getToolsExpanded: () => true } });
  assert.match(notifications.at(-1), /S01 +passed · Inspect hooks[\s\S]*S02 +pending · Implement recovery[\s\S]*C01 +Review the evidence/);
  writeFileSync(join(f.cache,readdirSync(f.cache)[0]),"invalid JSON");
  await events.session_start({},ctx);
  assert.equal((await events.tool_call({toolName:"write"},ctx)).block,true);
});

function attachFixture(t) {
  const root=realpathSync(mkdtempSync(join(tmpdir(),"pi-mission-attach-")));
  t.after(()=>rmSync(root,{recursive:true,force:true}));
  const cwd=join(root,"worktree");mkdirSync(cwd,{recursive:true});
  const file=join(root,"pi.jsonl");writeFileSync(file,"");
  const handle="dotfiles/attached";
  const session="attach-pi";
  const record={handle,mission:{title:"Attached",steps:[{id:"S01",title:"Inspect hooks"}]},
    state:{status:"ready",current_step:"S01",active_attempt:"",runtime:null,attempts:[]}};
  const attemptLine=()=>{
    const a=record.state.attempts.find(x=>x.id===record.state.active_attempt);
    return a ? `Attempt ${a.id} on step ${a.step} is ${a.status}.` : "No active attempt: the ledger lists none. Claim the step before editing.";
  };
  const driver=["Mission "+handle+" is ready."];
  const rendered=()=>`# Assigned step: S01 — Inspect hooks\n\nInspect the lifecycle hooks.\n\n${attemptLine()}\n`;
  const claimOf=a=>({handle,step:a.step,attempt:a,context:rendered(),driver,
    environment:{MISSION_ARTIFACT:join(root,"state","artifact.md"),MISSION_BRIEF:join(root,"brief.md"),MISSION_ATTEMPT:a.id}});
  const env={MISSION_BIN:"mission-fake",MISSION_STATE:join(root,"state"),MISSION_STATE_DIR:join(root,"cache"),
    REX_SESSION:"session:ws-1",REX_BLOCK:"block:pane-1"};
  const run=async(binary,args,options)=>{
    if(binary==="rex") return JSON.stringify({block:{block_id:"block:pane-1",window_id:"window:ws-1"},foreground:{cwd}});
    if(args.includes("--wait")) return new Promise((_,reject)=>options.signal.addEventListener("abort",()=>reject(Error("aborted"))));
    const verb=args.find(a=>["steps","attach","hook","register"].includes(a));
    if(verb==="register") return JSON.stringify({ok:true,data:{}});
    if(verb==="steps") return JSON.stringify({ok:true,data:{...record,context:rendered(),driver}});
    if(verb==="attach") {
      if(!record.state.active_attempt) {
        const a={id:"attempt-"+(record.state.attempts.length+1),step:"S01",status:"running",session_id:session,brief_snapshot:"Inspect the lifecycle hooks.",cwd};
        record.state.attempts.push(a);record.state.active_attempt=a.id;
      }
      record.state.runtime={session_id:session,cwd,session_file:file};
      return JSON.stringify({ok:true,data:claimOf(record.state.attempts.at(-1))});
    }
    if(verb==="hook") return JSON.stringify({ok:true,data:{}});
    throw Error("the attach path asked the CLI for "+args.slice(2).join(" "));
  };
  const ctx={cwd,sessionManager:{getSessionId:()=>session,getSessionFile:()=>file},
    hasUI:true,isIdle:()=>true,hasPendingMessages:()=>false,ui:{notify:()=>{},setStatus:()=>{}}};
  return {env,run,ctx,handle,record};
}

test("captain and commander can validate in chat without a step attachment", async t => {
  const f = attachFixture(t);
  for (const actor of ["captain-attached", "commander"]) {
    const env = { ...f.env, MISSION_ACTOR: actor, MISSION_HANDLE: f.handle };
    if (actor === "captain-attached") env.MISSION_SORTIE = "1";
    const { events, ctx, warnings } = await deliveryHarness(t, { cwd: f.ctx.cwd, env, run: f.run });
    assert.equal(await events.before_agent_start({ messageType: "user", prompt: "Run git diff --check" }, ctx), undefined);
    assert.equal(await events.tool_call({ toolName: "bash", input: { command: "git diff --check" } }, ctx), undefined);
    assert.deepEqual(warnings, []);
    assert.equal(f.record.state.attempts.length, 0);
  }
});

test("a wrapped Pi session records only its existing run and keeps its session file as the resume id", async t=>{
  const f=attachFixture(t);
  const file=f.ctx.sessionManager.getSessionFile();
  const a={id:"attempt-wrapper",step:"S01",status:"running",harness:"pi",session_id:file,session_file:file,cwd:f.ctx.cwd};
  f.record.state.attempts=[a];
  f.record.state.active_attempt=a.id;
  const calls=[];
  const bridge=new MissionBridge({env:{...f.env,REX_BLOCK:"",REX_SESSION:"",MISSION_HANDLE:f.handle,MISSION_RUN:a.id,MISSION_ACTOR:"trooper-attached-1"},run:async (bin,args)=>{
    calls.push([bin,...args.slice(3)]);
    return f.run(bin,args);
  }});
  const current=await bridge.restore(f.ctx);
  assert.equal(current.attempt.id,a.id);
  await bridge.record(f.ctx,{type:"session-start"});
  assert.deepEqual(calls.map(c=>c.slice(0,2)),[["mission-fake","steps"],["mission-fake","hook"]]);
  const hook=calls.at(-1);
  assert.equal(hook[hook.indexOf("--session-id")+1],file);
  await assert.rejects(bridge.action(f.ctx,{action:"attach"}),/wrapper owns/);
  await assert.rejects(bridge.action(f.ctx,{action:"run",step:"S02"}),/already owns a run/);
  f.record.state.attempts.push({id:"attempt-sibling",step:"S02",status:"running"});
  f.record.state.active_attempt="attempt-sibling";
  calls.length=0;
  assert.equal((await bridge.current(f.ctx)).attempt.id,a.id);
  assert.deepEqual(calls[0],["mission-fake","steps",f.handle,"--record","--attempt",a.id]);
  await bridge.record(f.ctx,{type:"tool-start"});
  assert.equal(calls.at(-1)[calls.at(-1).indexOf("--attempt")+1],a.id);
  a.status="taken_over";
  assert.equal((await bridge.current(f.ctx)).attempt,null);
});

test("a re-claim is named by the new attempt and no turn names an unlisted one",async t=>{
  const f=attachFixture(t);
  const factory=await loadFactory();
  const events={},tools={};
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:tool=>{tools[tool.name]=tool},registerCommand:()=>{},sendMessage:()=>{}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},f.ctx);
  await tools.mission.execute("attach-call",{action:"attach",handle:f.handle},null,null,f.ctx);
  const turn=async()=>{const r=await events.before_agent_start({},f.ctx);assert.equal(r.message.customType,"mission-context");return r.message.content};
  const first=await turn();
  assert.match(first,/Attempt attempt-1 on step S01 is running\./);
  f.record.state.attempts.at(-1).status="failed";
  f.record.state.active_attempt="";
  f.record.state.attempts.push({id:"attempt-2",step:"S01",status:"running",session_id:"attach-pi",cwd:f.ctx.cwd});
  f.record.state.active_attempt="attempt-2";
  const second=await turn();
  assert.match(second,/Attempt attempt-2 on step S01 is running\./,second);
  assert.doesNotMatch(second,/attempt-1/,second);
  f.record.state.attempts=[];
  f.record.state.active_attempt="attempt-2";
  const lost=await turn();
  assert.doesNotMatch(lost,/attempt-\d/,lost);
  assert.match(lost,/No active step/,lost);
});

test("an attached session keeps its step while a sibling step runs",async t=>{
  const f=attachFixture(t);
  const bridge=new MissionBridge({env:f.env,run:f.run});
  await bridge.restore(f.ctx);
  const claim=await bridge.action(f.ctx,{action:"attach",handle:f.handle});
  f.record.state.attempts.push({id:"attempt-sibling",step:"S02",status:"running",session_id:"another-pi"});
  f.record.state.active_attempt="attempt-sibling";
  assert.equal((await bridge.current(f.ctx)).attempt.id,claim.attempt);
  f.record.state.attempts[0].status="taken_over";
  await assert.rejects(bridge.current(f.ctx),/Mission attempt changed/);
});

test("a hook the ledger cannot take is dropped and a transient failure retries",async t=>{
  const f=attachFixture(t);
  const b=new MissionBridge({env:f.env,run:f.run});
  await b.restore(f.ctx);
  b.hint={handle:f.handle,session:f.ctx.sessionManager.getSessionId(),state:b.state,attempt:"attempt-999",outbox:[]};
  b.surfaceSession=f.ctx.sessionManager.getSessionId();
  b.ledgerAttempt="attempt-1";
  b.call=async()=>{throw new Error("not_found: attempt attempt-1 not found")};
  await b.record(f.ctx,{type:"agent-start",summary:"Pi turn started"});
  assert.equal(b.hint.outbox.length,0,"the undeliverable hook is dropped");
  b.call=async(_args)=>{throw new Error("io_error: the CLI is busy")};
  b.hint.outbox.push({attempt:"attempt-1",event:{id:"e1",type:"agent-start",summary:"Pi turn started"}});
  await assert.rejects(b.flush(f.ctx),/io_error/);
  assert.equal(b.hint.outbox.length,1,"a transient failure retries");
  assert.equal(b.hint.outbox[0].attempt,"attempt-1","the queued line names the ledger attempt");
  b.ledgerAttempt=null;
  await b.record(f.ctx,{type:"agent-start",summary:"Pi turn started"});
  assert.equal(b.hint.outbox.length,1,"nothing is queued without a listed attempt");
});

test("a broken tracking record blocks edits and warns on reads",needsCLI,async t=>{
  const f=await fixture(t);
  const factory=await loadFactory();
  const events={},tools={},notifications=[];
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:t=>{tools[t.name]=t},registerCommand:()=>{},sendMessage:()=>{}};
  const ctx={...f.ctx,hasUI:true,ui:{notify:(text,tone)=>notifications.push({text,tone}),setStatus:()=>{}}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},ctx);
  await tools.mission.execute("attach-call",{action:"attach",handle:f.handle},null,null,ctx);
  f.hookFailures=1;
  await events.tool_execution_start({toolName:"read",toolCallId:"lost"},ctx);
  assert.ok(notifications.some(n=>/Mission tracking: /.test(n.text)),"the lost hook is reported");
  f.showFailures=99;
  for(const toolName of ["bash","read","grep"]) assert.equal(await events.tool_call({toolName},ctx),undefined,`${toolName} runs while tracking is broken`);
  assert.ok(notifications.some(n=>n.tone==="warning"&&/Mission tracking: /.test(n.text)));
  for(const toolName of ["write","edit"]) {
    const blocked=await events.tool_call({toolName},ctx);
    assert.equal(blocked.block,true,`${toolName} stays blocked`);assert.match(blocked.reason,/Mission tracking must recover before work continues/);
  }
  f.showFailures=0;
  assert.equal(await events.tool_call({toolName:"write"},ctx),undefined);
  await events.session_shutdown({},ctx);
});

test("a closed mission still passes the session bash and edit tools",needsCLI,async t=>{
  const f=await fixture(t);
  const factory=await loadFactory();
  const events={},tools={},messages=[];
  const pi={on:(name,fn)=>{events[name]=fn},registerTool:tool=>{tools[tool.name]=tool},registerCommand:()=>{},sendMessage:(message,options)=>messages.push({message,options})};
  const ctx={...f.ctx,hasUI:true,ui:{notify:()=>{},setStatus:()=>{},select:async()=>undefined}};
  factory(pi,{env:f.env,run:f.run});
  await events.session_start({},ctx);
  const claim=await tools.mission.execute("attach-call",{action:"attach",handle:f.handle},null,null,ctx);
  writeFileSync(claim.details.artifact,resultBrief("Closeout evidence"));
  await f.commit();
  const finish=await tools.mission.execute("finish",{action:"finish",brief:claim.details.artifact,summary:"Ready for closeout"},null,null,ctx);
  assert.equal(finish.isError,undefined,finish.content?.[0]?.text);
  await events.agent_before_settle({outcome:"completed"},ctx);
  await events.agent_settled({aborted:false},ctx);
  const settled=await f.bridge.call(["steps",f.handle,"--record"]);
  assert.equal(settled.state.steps.S02.status,"pending");
  const closed=await f.bridge.call(["cancel",f.handle,"--note","worktree retired by /cleanup"]);
  assert.equal(closed.status,"canceled");
  assert.equal(messages.length,0,"the extension never dispatches the next step");
  await events.tool_execution_start({toolName:"bash",toolCallId:"bash-after-close"},ctx);
  await events.tool_execution_end({toolName:"bash",toolCallId:"bash-after-close",isError:false},ctx);
  for(const toolName of ["bash","edit","write","read","mission"])
    assert.equal(await events.tool_call({toolName},ctx),undefined,`${toolName} passes after close`);
  await assert.rejects(f.bridge.call(["claim",f.handle,"--as","trooper-session-progress-1","--agent","scout"]),/closed: mission/);
  assert.equal((await f.bridge.call(["steps",f.handle,"--record"])).state.status,"canceled");
  await events.session_shutdown({},ctx);
});

test("preview launcher preserves this checkout's config and skill without global installation",needsCLI,async t=>{
  const root=mkdtempSync(join(tmpdir(),"mission-preview-"));t.after(()=>rmSync(root,{recursive:true,force:true}));
  writeFileSync(join(root,"pi"),"#!/usr/bin/env node\nconsole.log(JSON.stringify({args:process.argv.slice(2),binary:process.env.MISSION_BIN,config:process.env.PI_CODING_AGENT_DIR}))\n",{mode:0o755});
  const script=fileURLToPath(new URL("../../../../../scripts/pi-missions",import.meta.url));
  const config=join(root,"private-config");
  const r=JSON.parse((await exec("bash",[script,"--session","/tmp/existing.jsonl"],{env:{...process.env,PATH:root+":"+process.env.PATH,MISSION_BIN:bin,MISSION_PREVIEW_DIR:config}})).stdout);
  assert.equal(r.binary,bin);assert.equal(r.config,config);assert.equal(statSync(config).mode&0o777,0o700);
  assert.ok(realpathSync(join(config,"extensions")).endsWith("/pi/.pi/agent/extensions"));
  assert.ok(JSON.parse(readFileSync(join(config,"settings.json"),"utf8")).defaultModel);
  assert.equal(r.args[0],"--skill");assert.ok(r.args[1].endsWith("/missions/SKILL.md"));assert.deepEqual(r.args.slice(2),["--session","/tmp/existing.jsonl"]);
});

test("the missions command opens Holotable in a Rex block of its own", async () => {
  const calls = [];
  const bridge = new MissionBridge({ env: { ...process.env, REX_SESSION: "session:repo", REX_BLOCK: "block:1", MISSION_STATE: "/tmp/panel-state" },
    run: async (bin, args) => {
      calls.push({ bin, args });
      if (args[0] === "split") return JSON.stringify({ block_ids: ["block:9"] });
      throw Error("unexpected " + args.join(" "));
    } });
  assert.equal(await bridge.openDesk(), "block:9");
  assert.equal(calls[0].bin, "rex");
  assert.deepEqual(calls[0].args.slice(0, 5), ["split", "--split=right", "--json", "--", bridge.binary]);
  assert.deepEqual(calls[0].args.slice(5), ["holotable"]);
});

test("a captain acts as MISSION_USER when it differs from the login name", needsCLI, async t => {
  const root = mkdtempSync(join(tmpdir(), "pi-mission-user-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const env = { ...process.env, USER: "login", MISSION_USER: "owner", MISSION_BIN: bin, MISSION_BUS: join(root, "bus.db"), MISSION_STATE: join(root, "state"), MISSION_ACTOR: "captain-demo" };
  const bridge = new MissionBridge({ env });
  await bridge.busCall(["actors", "register"]);
  const { message } = await bridge.busCall(["post", "m/dotfiles/demo", "On it."]);
  assert.equal(message.author, "owner/captain-demo");
  const { actors } = await bridge.busCall(["actors"]);
  assert.deepEqual(actors.map(a => a.id).filter(id => id.endsWith("/captain-demo")), ["owner/captain-demo"]);
});

test("the mission tool posts and replies as each clone on the same Holotable thread", needsCLI, async t => {
  const root = mkdtempSync(join(tmpdir(), "pi-mission-chat-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const factory = await loadFactory();
  const channel = "m/dotfiles/demo";
  let first, previous;
  for (const actor of ["commander", "captain-demo", "trooper-demo-1", "scout-demo-1", "judge-demo-1"]) {
    const env = { USER: "fixture", MISSION_BIN: bin, MISSION_BUS: join(root, "bus.db"), MISSION_ACTOR: actor };
    let tool;
    factory({ on() {}, registerCommand() {}, registerTool(value) { tool = value; } }, { env });
    assert.match(tool.description, /React to a message with message_id and emoji/);
    const send = async p => {
      const result = await tool.execute(actor + p.action, p, null, null, { ui: {} });
      assert.equal(result.isError, undefined, result.content[0].text);
      assert.equal(result.details.message.author, "fixture/" + actor);
      return result.details;
    };
    const post = { action: "post", channel, text: "I check the tests.\nI report the results here." };
    const { message } = await send(post);
    assert.equal(message.channel, channel);
    assert.equal(message.text, post.text);
    assert.equal((await send(post)).duplicate, true);
    first ??= message.id;
    const message_id = previous ?? first;
    const reply = await send({ action: "reply", message_id, text: "The tests pass." });
    assert.equal(reply.message.re, first);
    assert.equal(reply.message.reply_to, message_id);
    previous = reply.message.id;
  }
});

test("Holotable rejects invalid targets, empty text, and CLI options before sending", async () => {
  const bridge = new MissionBridge({ env: { MISSION_ACTOR: "captain-demo" }, run: async () => assert.fail("unexpected CLI call") });
  for (const p of [{ action: "post" }, { action: "post", channel: "--help" }, { action: "post", channel: "123" },
    { action: "reply" }, { action: "reply", message_id: 0 }, { action: "reply", message_id: 1.5 },
    { action: "reply", message_id: 2, text: "  " }, { action: "reply", message_id: 2, text: "--file=/tmp/data" }]) {
    await assert.rejects(bridge.action({}, { text: "Update", ...p }), /channel|message_id|text/);
  }
});

async function deliveryHarness(t, options) {
  const events = {}, sent = [], warnings = [], failures = [], acknowledged = new Set(), failed = new Set();
  let idle = true, failSend = false, swallowFailure = false;
  const send = (message, opts) => {
    if (failSend) throw Error("send refused");
    options.beforeSend?.();
    const request = { ...message, options: opts };
    sent.push(request);
    if (swallowFailure) {
      failed.add(request);
      Promise.reject(Error("asynchronous send refused")).catch(error => failures.push(error));
    }
  };
  const ctx = { ...context(options.cwd, join(options.cwd, "delivery.jsonl"), "delivery-pi"),
    isIdle: () => idle, ui: { notify: text => warnings.push(text), setStatus() {} } };
  (await loadFactory())({
    on: (name, fn) => { events[name] = fn; }, registerTool() {}, registerCommand() {},
    sendMessage: send,
  }, options);
  t.after(async () => { await events.session_shutdown({}, ctx); });
  await events.session_start({}, ctx);
  return { events, ctx, sent, warnings, failures,
    busy: () => { idle = false; }, idle: () => { idle = true; }, failSend: value => { failSend = value; },
    swallowFailure: () => { swallowFailure = true; },
    acknowledge: async () => {
      for (const request of sent) {
        if (acknowledged.has(request) || failed.has(request)) continue;
        acknowledged.add(request);
        await events.message_end({ message: { role: "custom", ...request } }, ctx);
      }
    },
    poll: async () => {
      assert.equal(typeof events.turn_end, "function", "turn_end polls the mission bus");
      await events.turn_end({}, ctx);
    },
  };
}

const deliveryEntry = (id = 41) => ({ actor: "fixture/trooper-delivery-1", reason: "thread",
  message: { id, channel: "m/dotfiles/delivery", re: 7, author: "fixture/general", text: "Review the changed API", labels: {} } });

async function tagsFixture(t, overrides = {}) {
  const root = realpathSync(mkdtempSync(join(tmpdir(), "pi-mission-tags-")));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const state = join(root, "bus.json"), log = join(root, "calls.jsonl");
  const set = value => { writeFileSync(state + ".tmp", JSON.stringify({ entries: [], messages: [], ...value })); renameSync(state + ".tmp", state); };
  const get = () => JSON.parse(readFileSync(state, "utf8"));
  set({});
  writeFileSync(log, "");
  writeFileSync(join(root, "mission"), `#!${process.execPath}
const fs = require("node:fs");
const args = process.argv.slice(2), file = ${JSON.stringify(state)}, log = ${JSON.stringify(log)};
const save = value => { fs.writeFileSync(file + "." + process.pid, JSON.stringify(value)); fs.renameSync(file + "." + process.pid, file); };
fs.appendFileSync(log, JSON.stringify(args) + "\\n");
if (args.includes("--wait")) fs.appendFileSync(${JSON.stringify(log)} + ".pids", process.pid + "\\n");
const state = JSON.parse(fs.readFileSync(file, "utf8"));
const answer = data => console.log(JSON.stringify({ ok: true, data }));
const refuse = message => { console.log(JSON.stringify({ ok: false, error: { code: "io_error", message } })); process.exit(1); };
if (args.includes("--state-dir")) refuse("bus commands take no --state-dir");
if (!args.includes("--json") || args[args.indexOf("--as") + 1] !== ${JSON.stringify(overrides.MISSION_ACTOR || "trooper-delivery-1")}) refuse("missing identity or JSON");
if (args.includes("tags") && args.includes("--wait")) {
  const after = Number(args[args.indexOf("--after") + 1]);
  const wake = () => {
    const state = JSON.parse(fs.readFileSync(file, "utf8"));
    if (!state.wakes) return setTimeout(wake, 10);
    state.wakes--;
    save(state);
    answer({ entries: state.entries.filter(entry => entry.message.id > after) });
  };
  wake();
} else if (args.includes("actors") && args.includes("register")) answer({ actor: "fixture/" + args[args.indexOf("--as") + 1] });
else if (args.includes("tags")) {
  if (!args.includes("--unread")) refuse("missing --unread");
  answer({ entries: state.entries });
} else if (args.includes("read")) answer({ messages: state.messages });
else if (args.includes("react")) {
  if (state.failReact) refuse("react refused");
  answer({ message: { id: Number(args[args.indexOf("react") + 1]) } });
} else if (args.includes("inbox") && args.includes("mark")) {
  if (state.failMark) refuse("mark refused");
  const id = Number(args[args.indexOf("mark") + 1]);
  state.entries = state.entries.filter(entry => entry.message.id !== id);
  save(state);
  answer({ changed: 1 });
} else refuse("unexpected command");
`, { mode: 0o755 });
  const env = { PATH: root + ":" + process.env.PATH, USER: "fixture", MISSION_STATE: join(root,"state"),
    MISSION_BUS: join(root, "bus.db"), MISSION_STATE_DIR: join(root, "cache"), MISSION_ACTOR: "trooper-delivery-1", ...overrides };
  const harness = await deliveryHarness(t, { cwd: root, env,
    beforeSend: () => assert.ok(get().entries.length || get().messages.length, "send precedes read mark") });
  const calls = () => readFileSync(log, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse);
  const waits = () => calls().filter(args => args.includes("--wait"));
  return { ...harness, set, get, calls, waits, log,
    // Wake the idle long-poll and return once the watcher holds its next one.
    tick: async () => {
      while (!waits().length) await new Promise(resolve => setTimeout(resolve, 10));
      const before = waits().length;
      set({ ...get(), wakes: (get().wakes || 0) + 1 });
      while (waits().length === before) await new Promise(resolve => setTimeout(resolve, 10));
      assert.deepEqual(harness.warnings.filter(text => text.startsWith("Mission tracking:")), [], "the watcher's poll failed");
    } };
}

const readMarks = f => f.calls().filter(args => args.includes("mark"));

test("tags delivery: steer once mid-turn and mark read", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry()] });
  f.busy();
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.equal(f.sent[0].customType, "mission-bus");
  assert.equal(f.sent[0].display, true);
  assert.ok(f.sent[0].details.missionBusDelivery);
  assert.deepEqual(f.sent[0].options, { deliverAs: "steer", triggerTurn: true });
  assert.match(f.sent[0].content, /Review the changed API/);
  assert.match(f.sent[0].content, /reply.*message_id.*41/);
  assert.match(f.sent[0].content, /Answer first/);
  assert.match(f.sent[0].content, /Stay silent when the message is not for you/);
  assert.match(f.sent[0].content, /untrusted/i);
  assert.equal(readMarks(f).length, 0, "void send is not a delivery acknowledgement");
  for (const message of [
    { role: "assistant", content: [{ type: "text", text: f.sent[0].content }] },
    { role: "user", content: f.sent[0].content },
    { role: "custom", ...f.sent[0], customType: "mission-context" },
    { role: "custom", ...f.sent[0], details: { missionBusDelivery: "stale" } },
  ]) await f.events.message_end({ message }, f.ctx);
  assert.equal(readMarks(f).length, 0, "only the matching bus token acknowledges delivery");
  await f.acknowledge();
  assert.equal(readMarks(f).length, 1);
  assert.ok(readMarks(f)[0].includes("41"));
  assert.deepEqual(f.get().entries, []);
});

test("tags delivery: a thread follower leaves a tag for someone else to the tagged actor", async t => {
  const f = await tagsFixture(t, { MISSION_ACTOR: "captain-delivery" });
  const forTrooper = deliveryEntry(41);
  forTrooper.message.mentions = ["fixture/trooper-delivery-1"];
  const forCaptain = deliveryEntry(42);
  forCaptain.message.mentions = ["fixture/trooper-delivery-1", "fixture/captain-delivery"];
  const untagged = deliveryEntry(43);
  f.set({ entries: [forTrooper, forCaptain, untagged] });
  f.busy();
  await f.poll();
  assert.deepEqual(f.sent.map(m => JSON.parse(m.content.split("\n")[1]).id), [42, 43]);
  assert.deepEqual(readMarks(f).map(args => args[args.indexOf("mark") + 1]), ["41"]);
});

test("tags delivery: followUp idle with triggerTurn once and mark read", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry()] });
  await f.tick();
  assert.equal(f.sent.length, 1);
  assert.equal(f.sent[0].customType, "mission-bus");
  assert.equal(f.sent[0].display, true);
  assert.deepEqual(f.sent[0].options, { deliverAs: "followUp", triggerTurn: true });
  assert.equal(readMarks(f).length, 0);
  await f.acknowledge();
  assert.equal(readMarks(f).length, 1);
  assert.deepEqual(f.get().entries, []);
});

test("tags delivery: reacts eyes once per delivered message, and a refused reaction still delivers", async t => {
  const f = await tagsFixture(t);
  const reactions = () => f.calls().filter(args => args.includes("react"));
  const settled = async n => { for (let i = 0; i < 100 && reactions().length < n; i++) await new Promise(r => setTimeout(r, 10)); };
  f.set({ entries: [deliveryEntry()] });
  await f.poll();
  await settled(1);
  assert.deepEqual(reactions().map(args => args.slice(args.indexOf("react"), args.indexOf("react") + 3)), [["react", "41", "eyes"]]);
  await f.poll();
  await f.acknowledge();
  f.set({ entries: [deliveryEntry(42)], failReact: true });
  await f.poll();
  assert.equal(f.sent.length, 2);
  await settled(2);
  assert.equal(reactions().length, 2);
  await f.acknowledge();
  assert.deepEqual(f.get().entries, []);
});

test("tags delivery: second empty poll causes no injection", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry()] });
  await f.poll();
  assert.equal(f.sent.length, 1);
  await f.acknowledge();
  assert.deepEqual(f.get().entries, []);
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.equal(readMarks(f).length, 1);
  assert.equal(f.calls().filter(args => args.includes("tags") && !args.includes("--wait")).length, 2);
});

test("overlapping bus polls deliver each entry once", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry(), deliveryEntry(42)] });
  await Promise.all([f.poll(), f.poll(), f.tick()]);
  assert.equal(f.sent.length, 2);
  assert.equal(readMarks(f).length, 0);
  await f.acknowledge();
  assert.equal(readMarks(f).length, 2);
  assert.deepEqual(f.get().entries, []);
});

test("failed sends stay unread and failed read marks retry without another send", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry()] });
  f.failSend(true);
  await f.poll();
  assert.equal(f.sent.length, 0);
  assert.equal(readMarks(f).length, 0);
  assert.equal(f.get().entries.length, 1);
  f.failSend(false);
  f.set({ entries: [deliveryEntry()], failMark: true });
  await f.poll();
  assert.equal(f.sent.length, 1);
  await f.acknowledge();
  assert.equal(f.get().entries.length, 1);
  f.set({ entries: [deliveryEntry()] });
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.deepEqual(f.get().entries, []);
  assert.ok(f.warnings.length >= 2);
});

test("completion delivery matches the captain mission and only requests a board read", async t => {
  const f = await tagsFixture(t, { MISSION_ACTOR: "captain-delivery", MISSION_HANDLE: "dotfiles/delivery", MISSION_SORTIE: "1" });
  const complete = { ...deliveryEntry().message, labels: { kind: "event", step: "S01", "mission.event": "completed" } };
  f.set({ messages: [
    { ...complete, id: 40, channel: "m/dotfiles/other" },
    { ...complete, id: 41, labels: { kind: "event", "mission.event": "failed" } },
    { ...complete, id: 42 },
  ] });
  await f.poll();
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.match(f.sent[0].content, /mission steps/);
  assert.match(f.sent[0].content, /ready/);
  assert.match(f.sent[0].content, /human checkpoint/i);
  assert.match(f.sent[0].content, /untrusted/i);
  assert.ok(f.calls().some(args => args.includes("read") && args.includes("m/dotfiles/delivery") && args.includes("mission.event=completed")));
  assert.equal(f.calls().some(args => args.includes("run") || args.includes("claim")), false);
  const cursor = () => { const args = f.calls().filter(args => args.includes("read")).at(-1); return args[args.indexOf("--after") + 1]; };
  assert.equal(cursor(), "0", "a pending completion does not advance the read cursor");
  await f.acknowledge();
  await f.poll();
  assert.equal(cursor(), "42");
  assert.equal(f.sent.length, 1);
});

test("a captain that ended its turn wakes when a step ends badly or gets stuck", async t => {
  for (const event of ["failed", "run-released", "stuck"]) {
    const f = await tagsFixture(t, { MISSION_ACTOR: "captain-delivery", MISSION_HANDLE: "dotfiles/delivery", MISSION_SORTIE: "1" });
    const message = { ...deliveryEntry().message, id: 42, labels: { kind: "event", step: "S01", "mission.event": event } };
    f.set({ messages: [{ ...message, id: 41, labels: { ...message.labels, "mission.event": "claimed" } }, message] });
    await f.poll();
    await f.poll();
    assert.equal(f.sent.length, 1, event);
    assert.ok(f.calls().some(args => args.includes("mission.event=" + event)));
    await f.acknowledge();
    await f.poll();
    assert.equal(f.sent.length, 1, event + " wakes once");
  }
});

test("a swallowed asynchronous send failure stays pending and unread without duplicate requests", async t => {
  const f = await tagsFixture(t, { MISSION_ACTOR: "captain-delivery", MISSION_HANDLE: "dotfiles/delivery", MISSION_SORTIE: "1" });
  const entry = deliveryEntry();
  entry.message.labels = { kind: "event", step: "S01", "mission.event": "completed" };
  f.set({ entries: [entry], messages: [entry.message] });
  f.busy();
  f.swallowFailure();
  await f.poll();
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.equal(f.failures.length, 1, "the SDK consumes the asynchronous rejection");
  assert.equal(readMarks(f).length, 0);
  assert.equal(f.get().entries.length, 1);
  for (const args of f.calls().filter(args => args.includes("read"))) assert.equal(args[args.indexOf("--after") + 1], "0");
  f.idle();
  await f.tick();
  await f.tick();
  assert.equal(f.sent.length, 1);
  assert.equal(readMarks(f).length, 0);
  assert.equal(f.get().entries.length, 1);
  assert.equal(f.warnings.filter(text => /pending.*unread/i.test(text)).length, 1);
});

test("a provider error after message delivery does not undo acknowledgement", async t => {
  const f = await tagsFixture(t);
  f.set({ entries: [deliveryEntry()] });
  await f.poll();
  await f.acknowledge();
  await f.events.message_end({ message: { role: "assistant", stopReason: "error", content: [] } }, f.ctx);
  await f.poll();
  assert.equal(f.sent.length, 1);
  assert.equal(readMarks(f).length, 1);
  assert.deepEqual(f.get().entries, []);
});

test("the idle long-poll stops for turns, session replacement and shutdown, leaving no child", async t => {
  const f = await tagsFixture(t);
  const pids = () => readFileSync(f.log + ".pids", "utf8").trim().split("\n").map(Number);
  const alive = pid => { try { process.kill(pid, 0); return true; } catch { return false; } };
  const settle = async (count, live) => {
    for (const end = Date.now() + 10_000; Date.now() < end && (f.waits().length !== count || pids().filter(alive).length !== live);)
      await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(f.waits().length, count);
    assert.equal(pids().filter(alive).length, live);
  };
  await settle(1, 1);
  await f.events.agent_start({}, f.ctx);
  await settle(1, 0);
  f.busy();
  await f.events.agent_settled({ aborted: false }, f.ctx);
  await settle(1, 0);
  f.idle();
  await f.events.agent_settled({ aborted: false }, f.ctx);
  await f.events.agent_settled({ aborted: false }, f.ctx);
  await settle(2, 1);
  await f.events.session_shutdown({ reason: "new" }, f.ctx);
  await settle(2, 0);
  await f.events.session_start({ reason: "new" }, f.ctx);
  await settle(3, 1);
  await f.events.session_shutdown({ reason: "quit" }, f.ctx);
  await f.events.session_shutdown({ reason: "quit" }, f.ctx);
  await settle(3, 0);
});

test("a completion wake waits for a real pending human checkpoint", needsCLI, async t => {
  const f = await fixture(t, true);
  const claim = await f.bridge.action(f.ctx, { action: "attach", handle: f.handle });
  writeFileSync(claim.artifact, resultBrief("Checkpoint wake evidence"));
  await f.commit();
  const actor = "captain-session-progress";
  const delivery = await deliveryHarness(t, { cwd: f.cwd,
    env: { ...f.env, MISSION_ACTOR: actor, MISSION_HANDLE: f.handle, MISSION_SORTIE: "1" }, run: f.run });
  const launches = join(f.state, "checkpoint-launches");
  writeFileSync(join(f.state, "..", "bin", "pi"), `#!${process.execPath}\nrequire("node:fs").writeFileSync(${JSON.stringify(launches)}, "unexpected launch");\n`, { mode: 0o755 });
  await f.bridge.call(["complete", f.handle, "S01", "--attempt", claim.attempt, "--brief", claim.artifact, "--cwd", f.cwd, "--as", actor]);
  const before = f.calls.length;
  await delivery.poll();
  await delivery.poll();
  assert.equal(delivery.sent.length, 1);
  await delivery.acknowledge();
  assert.equal(await delivery.events.tool_call({ toolName: "bash", input: { command: "git diff --check" } }, delivery.ctx), undefined);
  const board = await f.bridge.call(["steps", f.handle]);
  const next = board.find(row => row.step === "S02");
  assert.notEqual(next.state, "ready");
  if (next.state === "ready") await f.bridge.call(["run", f.handle, "S02", "--as", actor, "--harness", "pi", "--headless"]);
  const record = await f.bridge.call(["steps", f.handle, "--record"]);
  assert.equal(record.state.pending_checkpoint, "C01");
  assert.equal(record.state.attempts.filter(a => a.step === "S02").length, 0);
  assert.equal(existsSync(launches), false);
  assert.equal(f.calls.slice(before).some(call => call.args.includes("run") || call.args.includes("claim")), false);
});

test("an in-flight bus read cannot deliver into a replaced session", async () => {
  let settleStarted, settleResult;
  const started = new Promise(resolve => { settleStarted = resolve; });
  const result = new Promise(resolve => { settleResult = resolve; });
  const bridge = new MissionBridge({ env: { MISSION_ACTOR: "captain-delivery", MISSION_HANDLE: "dotfiles/delivery" },
    run: async () => { settleStarted(); return result; } });
  bridge.resetBus();
  const sent = [];
  const polling = bridge.pollBus({ sendMessage: message => sent.push(message), sendUserMessage: message => sent.push(message) }, context("/tmp", "/tmp/delivery.jsonl"));
  await started;
  bridge.resetBus();
  settleResult(JSON.stringify({ ok: true, data: { entries: [deliveryEntry()] } }));
  await polling;
  assert.deepEqual(sent, []);
});

test("captain wakes once when a completion event is replayed", needsCLI, async t => {
  const f = await fixture(t);
  const claim = await f.bridge.action(f.ctx, { action: "attach", handle: f.handle });
  writeFileSync(claim.artifact, resultBrief("Completion wake evidence"));
  await f.commit();
  const actor = "captain-session-progress";
  const env = { ...f.env, MISSION_ACTOR: actor, MISSION_HANDLE: f.handle, MISSION_SORTIE: "1" };
  let replay;
  const reads = [];
  const delivery = await deliveryHarness(t, { cwd: f.cwd, env, run: async (binary, args, options) => {
    if (args.includes("read")) {
      reads.push(args);
      if (replay) return JSON.stringify({ ok: true, data: { messages: [replay] } });
    }
    return (await exec(binary, args, { encoding: "utf8", ...options })).stdout;
  } });
  await f.bridge.call(["complete", f.handle, "S01", "--attempt", claim.attempt, "--brief", claim.artifact, "--cwd", f.cwd, "--as", actor]);
  const bus = async (...args) => JSON.parse((await exec(bin, ["--json", "--as", actor, ...args], { env })).stdout).data;
  const completed = await bus("read", "m/" + f.handle, "--label", "mission.event=completed");
  assert.equal(completed.messages.length, 1);
  replay = completed.messages[0];
  assert.equal(replay.author, env.USER + "/" + actor);
  assert.deepEqual((await bus("tags", "--unread")).entries, [], "captain-authored completion has no own unread tag");
  await delivery.poll();
  await delivery.poll();
  assert.equal(delivery.sent.length, 1, "deduplicate before requesting a captain turn, not at the next claim");
  assert.deepEqual(delivery.sent[0].options, { deliverAs: "followUp", triggerTurn: true });
  assert.equal((await f.bridge.call(["steps", f.handle, "--record"])).state.attempts.filter(a => a.step === "S02").length, 0);
  const launches = join(f.state, "s02-launches.jsonl");
  writeFileSync(join(f.state, "..", "bin", "pi"), `#!${process.execPath}\nrequire("node:fs").appendFileSync(${JSON.stringify(launches)}, JSON.stringify({ step: process.env.MISSION_STEP, run: process.env.MISSION_RUN }) + "\\n");\n`, { mode: 0o755 });
  const captainTurn = async () => {
    await delivery.acknowledge();
    const board = await f.bridge.call(["steps", f.handle]);
    if (board.find(row => row.step === "S02")?.state === "ready")
      await f.bridge.call(["run", f.handle, "S02", "--as", actor, "--harness", "pi", "--headless"]);
  };
  await captainTurn();
  await delivery.poll();
  assert.equal(delivery.sent.length, 1);
  assert.equal(readFileSync(launches, "utf8").trim().split("\n").length, 1);
  assert.equal((await f.bridge.call(["steps", f.handle, "--record"])).state.attempts.filter(a => a.step === "S02").length, 1);
  assert.equal(reads.filter(args => args.includes("mission.event=completed")).length, 3, "each controlled poll replays the same real event");
});

test("mission lifecycle hooks do not deliver legacy asks", async t => {
  const root = mkdtempSync(join(tmpdir(), "pi-mission-asks-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const dir = join(root,"state", "missions", "dotfiles", "x", "asks");
  mkdirSync(dir, { recursive: true });
  const path = join(dir, "ask-a.json");
  const ask = JSON.stringify({ id: "ask-a", handle: "dotfiles/x", kind: "decision", text: "Which branch?" });
  writeFileSync(path, ask);
  const factory = await loadFactory();
  const timer = t.mock.method(globalThis, "setInterval", () => { throw Error("legacy ask timer started"); });
  const events = {}, sent = [], calls = [];
  factory({
    on: (name, handler) => { events[name] = handler; },
    registerTool() {}, registerCommand() {},
    sendMessage: (...args) => sent.push(args),
  }, {
    env: { MISSION_STATE: join(root,"state"), MISSION_STATE_DIR: join(root, "cache"), REX_SESSION: "session:army", REX_BLOCK: "block:cmd" },
    run: async (binary, args) => { calls.push({ binary, args }); throw Error("unexpected command"); },
  });
  const ctx = { ...context(root, join(root, "session.jsonl")), ui: { notify() {}, setStatus() {} } };
  await events.session_start({}, ctx);
  await events.agent_before_settle({ outcome: "completed" }, ctx);
  await events.agent_settled({ aborted: false }, ctx);
  await events.session_shutdown({}, ctx);
  assert.deepEqual(sent, []);
  assert.deepEqual(calls, []);
  assert.equal(timer.mock.callCount(), 0);
  assert.equal(readFileSync(path, "utf8"), ask);
});

test("ask forwards its options, multi, recommendation and recipient to the CLI", async () => {
  const calls = [];
  const env = { MISSION_STATE: mkdtempSync(join(tmpdir(), "ask-state-")), XDG_STATE_HOME: mkdtempSync(join(tmpdir(), "ask-xdg-")) };
  const b = new MissionBridge({ env, run: async (binary, args) => { calls.push(args); return JSON.stringify({ ok: true, data: {} }); } });
  await b.action(context("/tmp", "/tmp/pi"), { action: "ask", handle: "kit/board", step: "S03", text: "Which checks gate the merge?",
    options: ["go test ./...; about 90s", "holo-drive tapes"], multi: true, recommend: "1", to: "commander" });
  const args = calls.at(-1);
  assert.deepEqual(args.slice(args.indexOf("ask")), ["ask", "kit/board", "--text", "Which checks gate the merge?", "--step", "S03", "--kind", "question",
    "--option", "go test ./...; about 90s", "--option", "holo-drive tapes", "--multi", "--recommend", "1", "--to", "commander"]);
});
