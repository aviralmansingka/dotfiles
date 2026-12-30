import assert from "node:assert/strict";
import test from "node:test";
import { homedir } from "node:os";
import { join } from "node:path";
import { listProfiles, loadProfile, profileSummary, resolveFolder, roleTask } from "../profiles.ts";

const bundled = ["worker", "scout", "researcher", "research-orchestrator", "professor", "reviser", "tuicr-review", "mission-commander", "mission-captain", "mission-worker"];

test("loads the ten bundled profiles with their roles and settings", () => {
  const profiles = listProfiles();
  const byName = Object.fromEntries(profiles.map((profile) => [profile.name, profile]));
  for (const name of bundled) assert.ok(byName[name], `missing profile ${name}`);
  assert.equal(byName.scout.thinking, "low");
  assert.equal(byName.researcher.thinking, "medium");
  assert.equal(byName.worker.thinking, "high");
  assert.deepEqual(byName.worker.children, ["scout", "researcher"]);
  assert.deepEqual(byName["research-orchestrator"].children, ["researcher"]);
  assert.deepEqual(byName.professor.children, ["researcher", "tuicr-review"]);
  assert.equal(byName["mission-captain"].autoExit, false);
  assert.equal(byName["mission-worker"].autoExit, true);
  assert.equal(byName.professor.interactive, undefined);
  assert.ok(profileSummary(byName.reviser).includes("thinking high"));
});

test("maps legacy tool names to Pi Roam tools and always allows ask_question", () => {
  const scout = loadProfile("scout");
  assert.deepEqual(scout.mappedTools, ["read", "bash", "ask_question"]);
  const researcher = loadProfile("researcher");
  assert.ok(researcher.mappedTools.includes("bash"));
  assert.ok(researcher.mappedTools.includes("aviral__rex__tools"));
  assert.ok(researcher.mappedTools.includes("ask_question"));
  const professor = loadProfile("professor");
  assert.ok(professor.mappedTools.includes("ask_user_question"));
  assert.ok(professor.mappedTools.includes("pi__html_widgets__widget"));
  assert.ok(professor.mappedTools.includes("pi__things__workspace"));
  const worker = loadProfile("worker");
  assert.ok(worker.mappedTools.includes("aviral__rex__tools"));
  assert.ok(worker.mappedTools.includes("mcp__browserbase"));
});

test("builds a role task with instructions, overrides and child limits", () => {
  const worker = loadProfile("worker");
  const task = roleTask(worker);
  assert.match(task, /You are a worker agent/);
  assert.match(task, /Pi Roam overrides/);
  assert.match(task, /Only main can spawn\. Request only scout, researcher/);
  assert.match(task, /ask_question/);
  const scout = roleTask(loadProfile("scout"));
  assert.match(scout, /Do not delegate/);
  assert.match(scout, /read-only local file discovery/);
});

test("resolves folders against the caller folder and home", () => {
  assert.equal(resolveFolder("/tmp/project", "sub"), "/tmp/project/sub");
  assert.equal(resolveFolder("/tmp/project", "/abs/path"), "/abs/path");
  assert.equal(resolveFolder("/tmp/project", "~/agents"), join(homedir(), "agents"));
  assert.equal(resolveFolder(undefined, undefined), undefined);
});
