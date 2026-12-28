import assert from "node:assert/strict";
import test from "node:test";
import { missionCommand } from "./command.mjs";

test("reads board filters, global flags and judge commands", () => {
  assert.deepEqual(missionCommand("mission list"), { action: "list" });
  assert.deepEqual(missionCommand("mission steps kit --state pending"), { action: "steps", repo: "kit", state: "pending" });
  assert.deepEqual(missionCommand("mission --json steps kit/board --state=running --record"), {
    action: "steps", json: true, handle: "kit/board", state: "running", record: true,
  });
  assert.deepEqual(missionCommand('"/bin/mission" --json --state-dir "/state" verify kit/board --attempt run-1'), {
    action: "verify", json: true, state_dir: "/state", handle: "kit/board", attempt: "run-1",
  });
});

test("recognizes diagnostics and legacy verbs after a single intent line", () => {
  assert.deepEqual(missionCommand("# Read CLI help\nmission --help"), { action: "help" });
  for (const verb of ["version", "--version"]) assert.deepEqual(missionCommand(`mission ${verb}`), { action: "version" });
  for (const action of ["show", "status"]) {
    assert.deepEqual(missionCommand(`mission ${action} kit/board`), { action, handle: "kit/board" });
  }
  assert.deepEqual(missionCommand('mission review kit/board C01 accept --note "Looks good"'), {
    action: "review", handle: "kit/board", checkpoint: "C01", decision: "accept", note: "Looks good",
  });
});

test("recognizes explicit and implicit step targets and checkpoints", () => {
  for (const target of ["kit/board S01", "kit/board/S01"]) {
    assert.deepEqual(missionCommand(`mission run ${target} --agent worker --headless`), {
      action: "run", handle: "kit/board", step: "S01", agent: "worker", headless: true,
    });
  }
  assert.deepEqual(missionCommand("mission complete S04 --brief 'step notes.md'"), {
    action: "complete", step: "S04", brief: "step notes.md",
  });
  assert.deepEqual(missionCommand('mission accept kit/board C02 --note="Ready to merge"'), {
    action: "accept", handle: "kit/board", checkpoint: "C02", note: "Ready to merge",
  });
  assert.deepEqual(missionCommand("mission ask kit/board --step S03 --text 'OK?' --option yes --option no"), {
    action: "ask", handle: "kit/board", step: "S03", text: "OK?", options: ["yes", "no"],
  });
  assert.deepEqual(missionCommand("mission ask kit/board S03 --text 'Gates?' --option 'go test; 90s' --option tapes --multi --recommend 1 --to commander"), {
    action: "ask", handle: "kit/board", step: "S03", text: "Gates?", options: ["go test; 90s", "tapes"], multi: true, recommend: "1", to: "commander",
  });
});

test("reads the general's word carried by the commander", () => {
  assert.deepEqual(missionCommand('mission --as commander answer 41 "use dev" --pick 2 --pick 3 --source 57'), {
    action: "answer", as: "commander", message_id: 41, text: "use dev", picks: ["2", "3"], source: 57,
  });
  for (const action of ["accept", "retry", "stop", "resume", "reopen", "unpark", "cancel"]) {
    assert.deepEqual(missionCommand(`mission --as commander ${action} kit/board --source 57`), {
      action, as: "commander", handle: "kit/board", source: 57,
    });
  }
  assert.equal(missionCommand("mission retry kit/board"), undefined);
  assert.equal(missionCommand("mission answer kit/board --source 57"), undefined);
});

test("preserves progress values and repeated evidence", () => {
  assert.deepEqual(missionCommand(`mission progress kit/board S02 --attempt run-7 --status ready \\
    --event-id report-7 --summary 'A & B; checks | passed' --evidence a --evidence=b`), {
    action: "progress", handle: "kit/board", step: "S02", attempt: "run-7", status: "ready",
    event_id: "report-7", summary: "A & B; checks | passed", evidence: ["a", "b"],
  });
});

test("distinguishes channels, message IDs, and filters without executing text", () => {
  assert.deepEqual(missionCommand("mission --as scout post m/kit/board 'Use `check` & $x' --idempotency-key key"), {
    action: "post", as: "scout", channel: "m/kit/board", text: "Use `check` & $x", event_id: "key",
  });
  assert.deepEqual(missionCommand('mission reply 24 "Ready \\"now\\""'), { action: "reply", message_id: 24, text: 'Ready "now"' });
  assert.deepEqual(missionCommand("mission post 24 --file report.md"), { action: "post", message_id: 24, file: "report.md" });
  assert.deepEqual(missionCommand("mission wait --re 24 --after=0 --timeout 10m"), { action: "wait", re: 24, after: 0, timeout: "10m" });
  assert.deepEqual(missionCommand("mission read m/kit/ --label kind=thread --after 20"), {
    action: "read", channel: "m/kit/", labels: ["kind=thread"], after: 20,
  });
  assert.deepEqual(missionCommand("mission inbox mark 32"), { action: "inbox", subcommand: "mark", message_id: 32 });
});

test("only explicit trial stores or demo commands signal a trial", () => {
  for (const command of [
    "mission demo --state-dir ./isolated", "mission holo --demo", "mission holotable --demo",
    "mission --state-dir /tmp/state list", "MISSION_STATE='./test-state' mission steps",
    "env MISSION_ACTOR=worker MISSION_BUS=/dir/demo.db mission read",
  ]) assert.equal(missionCommand(command)?.trial, true, command);
  assert.equal(missionCommand("mission --state-dir /latest/list steps kit/test-demo").trial, undefined);
  assert.equal(missionCommand("mission post demo 'test' --file /tmp/sample").trial, undefined);
});

test("falls back for prose, scripts, batches, expansion, malformed input, and unknown commands", () => {
  for (const command of [
    null, {}, "", "mission", "mission accomplished", "mission list some prose", "run mission steps",
    "rg 'mission list'", "echo mission list", "bash -c 'mission list'", "python -c 'mission steps'",
    "cat <<EOF\nmission list\nEOF", "# mission list", "missionary list", "./mission.sh list",
    "mission list | jq", "mission list&&true", "mission list || false", "mission list; mission steps",
    "mission list\nls", "mission list >log", "mission list &", "mission list # note", "cd repo && mission list",
    "mission steps $HANDLE", 'mission post team "$(echo hi)"', "mission post team `date`", "mission steps kit/*",
    "mission post team 'oops", "mission post team hi\\", "mission reply team hello", "mission reply 0 hello",
    "mission run kit/board S01 -- bash -c test", "mission steps --unknown", "mission --vault /v list", "mission --state-dir", "mission steps --state",
    "mission ask kit/board S02 --step S01", "mission post team two words", "mission constructor", "mission list --__proto__",
    "mission __proto__", "mission toString", "#!/bin/bash\nmission list", "# a\n# b\nmission list", "# a\nmission list; ls",
    "MISSION_ACTOR=scout 'MISSION_BUS=/tmp' mission read",
  ]) assert.equal(missionCommand(command), undefined, String(command));
});
