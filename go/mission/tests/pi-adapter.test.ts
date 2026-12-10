import { test, expect } from "bun:test";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { spawnSync } from "node:child_process";

function fixture() {
  const root = mkdtempSync(join(tmpdir(), "mission-cli-contract-"));
  const vault = join(root, "vault"), checkout = join(root, "checkout"), stubs = join(root, "bin");
  mkdirSync(checkout);
  mkdirSync(stubs);
  for (const name of ["pi", "claude", "nvim", "tmux", "rex"])
    writeFileSync(join(stubs, name), "#!/bin/sh\nexit 1\n", { mode: 0o700 });
  const bin = process.env.MISSION_TEST_BIN || resolve(import.meta.dir, "../bin/mission");
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !/^(MISSION_|REX_)/.test(key)));
  Object.assign(env, { MISSION_BIN: bin, MISSION_BUS: join(root, "bus.db"), PATH: `${stubs}:${process.env.PATH}` });
  const run = (args: string[]) => spawnSync(bin, ["--vault", vault, ...args], { encoding: "utf8", timeout: 5000, env });
  const call = (args: string[], status = 0) => {
    const r = run(args);
    expect(r.status, r.stdout + r.stderr).toBe(status);
    expect(r.stdout).not.toContain("\x1b");
    return JSON.parse(r.stdout);
  };
  const define = (handle: string, title: string, goal: string, steps: object[], status = 0) => {
    const file = join(root, "definition.md");
    writeFileSync(file, `---\n${JSON.stringify({ title, goal, kind: "research", steps })}\n---\n`);
    return call(["define", handle, "--file", file], status);
  };
  return { root, vault, checkout, env, run, call, define, clean: () => rmSync(root, { recursive: true, force: true }) };
}

test("optional Pi adapter preserves lifecycle evidence through the real CLI", () => {
  const f = fixture();
  try {
    expect(f.call(["define"], 2).error.code).toBe("usage");
    f.call(["repo", "add", "dotfiles", "--checkout", f.checkout]);
    const handle = "dotfiles/hook-contract";
    f.define(handle, "Hook contract", "Preserve hook evidence", [{ title: "Record events" }]);
    const r = f.call(["run", handle, "S01", "--as", "trooper-hook-contract-1", "--agent", "trooper-hook-contract-1", "--", process.execPath, resolve(import.meta.dir, "mock-pi.ts")]).data;
    const a = r.state.attempts[0];
    expect(r.state.status).toBe("succeeded");
    expect(a.session_id).toBe("mock-pi-contract");
    expect(a.process_exited).toBe(true);
    expect(a.events.map((e: any) => e.type)).toEqual(expect.arrayContaining([
      "process-start", "session-start", "tool-start", "tool-end", "agent-end", "session-end", "process-exit", "run-succeeded",
    ]));
    unlinkSync(join(f.checkout, "mock-session.jsonl"));
    const preserved = join(f.vault, "6_missions", handle, a.transcript);
    expect(readFileSync(preserved, "utf8")).toContain("mock-pi-contract");
    const projection = readFileSync(join(f.vault, "6_missions", handle, "attempts/001.events.jsonl"), "utf8");
    expect(projection.trim().split("\n").map(line => JSON.parse(line))).toEqual(a.events);
  } finally { f.clean(); }
});

test("define normalizes title-only steps, preserves required-check evidence and freezes merged steps", () => {
  const f = fixture();
  try {
    f.call(["repo", "add", "dotfiles", "--checkout", f.checkout]);
    const handle = "dotfiles/json-events";
    const title = "JSON event map", goal = "Preserve valid event metadata";
    const steps = [{ title: "Map the events" }, { title: "Summarize gaps" }];
    f.define(handle, title, goal, steps);
    const record = () => f.call(["steps", handle, "--record"]).data;
    expect(record().mission.steps[0]).toMatchObject({ id: "S01", agent: "any", output: "step-01.md", checks: ["nonempty-artifact"] });
    expect(f.call(["steps", handle]).data[0]).toMatchObject({ step: "S01", state: "ready" });
    const check = "cmd:jq -e . events.json";
    const customized = { ...steps[0], instructions: "Map session and tool events", acceptance: "Include shutdown", checks: [check] };
    f.define(handle, title, goal, [customized, steps[1]]);
    expect(record().mission.steps[0].checks).toEqual(["nonempty-artifact", check]);
    expect(f.call(["checks"]).data.map((c: any) => c.name)).toContain("go-test");
    const role = ["--as", "trooper-json-events-1"];
    const claimed = f.call(["claim", handle, "S01", ...role, "--agent", "trooper-json-events-1"]).data;
    const attempt = ["--attempt", claimed.attempt.id];
    writeFileSync(claimed.environment.MISSION_ARTIFACT, "## Outcome\nPassed\n## Summary\nMap the hook events\n## Changes\nEvent artifact\n## Evidence\nChecked events.json\n");
    const json = join(f.checkout, "events.json");
    writeFileSync(json, "invalid JSON");
    const verify = ["verify", handle, ...role, ...attempt];
    const complete = ["complete", handle, "S01", ...role, ...attempt, "--brief", claimed.environment.MISSION_ARTIFACT];
    const failed = f.call(verify, 1);
    expect(failed.error.code).toBe("checks_failed");
    expect(failed.data.verification.results[1].verdict).toBe("failed");
    expect(f.call(complete, 1).error.code).toBe("checks_failed");
    expect(record().state.active_attempt).toBe(claimed.attempt.id);
    writeFileSync(json, '{"events":["session-start","session-end"]}\n');
    expect(f.call(verify).data.passed).toBe(true);
    expect(f.call(complete).data.status).toBe("succeeded");
    const finished = record();
    expect(finished.state.steps.S01.status).toBe("passed");
    expect(finished.state.steps.S02.status).toBe("pending");
    expect(finished.state.attempts[0].verifications.map((v: any) => v.results[1].verdict)).toEqual(["failed", "failed", "passed", "passed"]);
    expect(finished.state.attempts[0].step_definition.acceptance).toBe("Include shutdown");
    expect(f.define(handle, title, goal, [{ ...customized, acceptance: "Include restarts" }, steps[1]], 1).error.code).toBe("step_merged");
    f.define(handle, title, goal, [customized, { ...steps[1], acceptance: "Include restarts" }]);
    expect(record().state.steps.S01.status).toBe("passed");
    expect(record().state.attempts[0].step_definition.acceptance).toBe("Include shutdown");
    expect(record().mission.steps[1].acceptance).toBe("Include restarts");
  } finally { f.clean(); }
});

test("--json bypasses human views and returns structured success and errors", () => {
  const f = fixture();
  try {
    f.call(["--json", "repo", "add", "dotfiles", "--checkout", f.checkout]);
    const handle = "dotfiles/json-interface";
    f.define(handle, "Agent interface", "Return structured work", [{ title: "Inspect JSON output" }]);
    const baseline = f.call(["list", "--json"]);
    expect(baseline.ok).toBe(true);
    expect(baseline.data[0].handle).toBe(handle);
    expect(f.call(["--json", "list"])).toEqual(baseline);
    expect(f.run(["list"]).stdout).toContain(`${handle} ready`);
    expect(f.run([]).stdout).toContain("mission — work that survives the agent");
    expect(f.call(["steps", handle, "--json"]).data[0]).toMatchObject({ step: "S01", title: "Inspect JSON output" });
    expect(f.call(["steps", handle, "--record", "--json"]).data.mission.steps[0].title).toBe("Inspect JSON output");
    f.define(handle, "Agent interface", "Return structured work", [{ title: "Inspect JSON output", checks: ["json-valid"] }]);
    expect(f.call(["steps", handle, "--record", "--json"]).data.mission.steps[0].checks).toContain("json-valid");
    expect(f.call(["help", "--json"]).data.output).toBe("json");
    expect(f.call(["--json", "--help"]).data.default_command).toBe("help");
    expect(f.call(["define", "--json"], 2).error.code).toBe("usage");
    expect(f.call(["--json", "unknown-command"], 2).error.code).toBe("usage");
    expect(f.call(["--json", "--unknown-option"], 2).error.code).toBe("usage");
    expect(f.call(["steps", "dotfiles/missing-mission", "--record", "--json"], 2).error.code).toBe("not_found");
  } finally { f.clean(); }
});
