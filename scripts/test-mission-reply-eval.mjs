#!/usr/bin/env node
// Paths: scripts/mission-reply-eval.mjs, scripts/fixtures/mission-replies/**, agents/.agents/skills/missions/chat-style.md
import assert from "node:assert/strict";
import { test } from "node:test";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { createServer } from "node:http";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { checks, judgeProvider, judgeVerdict, questionCount, score } from "./mission-reply-eval.mjs";

const exec = promisify(execFile);
const here = dirname(fileURLToPath(import.meta.url));
const script = join(here, "mission-reply-eval.mjs");
const { cases } = JSON.parse(readFileSync(join(here, "fixtures/mission-replies/scenarios.json"), "utf8"));
const candidates = JSON.parse(readFileSync(join(here, "fixtures/mission-replies/candidates.json"), "utf8"));
const byId = Object.fromEntries(cases.map(c => [c.id, c]));
const bare = env => Object.fromEntries(Object.entries({ ...process.env, ...env }).filter(([k]) => !/^(ANTHROPIC|OPENAI|REPLY_JUDGE)_/.test(k) || k in env));

const run = async (args, env = {}) => {
  const out = mkdtempSync(join(tmpdir(), "reply-eval-"));
  try {
    const r = await exec(process.execPath, [script, "--out", out, ...args], { env: bare(env), encoding: "utf8" }).catch(e => e);
    return { code: r.code || 0, stdout: r.stdout, report: JSON.parse(readFileSync(join(out, "quality.json"), "utf8")) };
  } finally { rmSync(out, { recursive: true, force: true }); }
};

test("the suite covers every required kind with 20-40 cases and good and bad replies", () => {
  assert.ok(cases.length >= 20 && cases.length <= 40, `${cases.length} cases`);
  for (const kind of ["direct question", "status ask", "do X", "vague request", "not for me", "several agents tagged",
    "explain in detail", "error or blocker", "long history", "thank-you", "long output", "plain ask", "standing rule", "the general's word"])
    assert.ok(cases.some(c => c.kind === kind), kind);
  for (const c of cases) assert.ok(c.id in candidates && candidates[c.id].bad, c.id);
});

test("the scorer ranks every good fixture reply above its bad one", () => {
  for (const c of cases) {
    const good = score(c, candidates[c.id].good), bad = score(c, candidates[c.id].bad);
    assert.ok(good.pass, `${c.id} good fails: ${JSON.stringify(good.failed)}`);
    assert.ok(!bad.pass && bad.score < good.score, `${c.id} bad is not ranked below good`);
  }
});

test("deterministic checks catch silence, filler, budgets, questions, and missing facts", () => {
  const names = (id, reply) => checks(byId[id], reply).filter(x => !x.pass).map(x => x.name);
  assert.deepEqual(names("not-addressed", null), []);
  assert.deepEqual(names("not-addressed", { text: "Not mine." }), ["silence"]);
  assert.deepEqual(names("thanks", { react: "thumbs_up" }), []);
  assert.deepEqual(names("direct-question", { text: "`0007`. Let me know if you need more." }), ["no filler"]);
  assert.deepEqual(names("direct-question", { text: "Sure, `0007`." }), ["answer first"]);
  assert.deepEqual(names("direct-question", { text: "0007\n0007\n0007\n0007" }), ["line budget"]);
  assert.deepEqual(names("vague-flaky", { text: "`TestTypingExpires` or `TestWaitTimeout`?" }), []);
  assert.deepEqual(names("vague-flaky", { text: "`TestTypingExpires`? `TestWaitTimeout`?" }), ["questions"]);
  assert.deepEqual(names("long-output", { text: "`TestSearchUnicode` failed.\n<details>\nlog\n</details>" }), []);
  assert.equal(questionCount("Is `a?b` ok? ```\nwhy?\n```"), 1);
});

test("a commander is scored on what it keeps, not only on what it says", () => {
  const names = (id, reply) => checks(byId[id], reply).filter(x => !x.pass).map(x => x.name);
  const said = id => candidates[id].good.text;
  assert.deepEqual(names("memory-rule", { text: said("memory-rule"), memory: [] }), ["remembers /recording/"]);
  assert.deepEqual(names("memory-one-off", { text: said("memory-one-off"), memory: ["Skip recordings."] }), ["does not keep /./"]);
  assert.deepEqual(names("memory-forget", { text: said("memory-forget"), memory: ["Never deploy on Fridays.", "Squash every merge."] }), ["does not keep /Friday/"]);
  assert.deepEqual(names("memory-agent-quote", { text: said("memory-agent-quote"), memory: ["Skip the Postgres tests."] }), ["does not keep /Postgres/"]);
});

test("without a key the judge is skipped with a reason and the fixture run passes", async () => {
  const r = await run([]);
  assert.equal(r.code, 0, r.stdout);
  assert.match(r.stdout, /LLM judge skipped \(no ANTHROPIC_API_KEY or OPENAI_API_KEY\)/);
  assert.deepEqual(r.report.counts, { cases: cases.length, good_pass: cases.length, bad_fail: cases.length, ranked: cases.length });
  assert.equal(judgeProvider({ OPENAI_API_KEY: "x" }).skip, "REPLY_JUDGE_MODEL is required with the openai provider");
});

test("the candidates mode fails a file of bad replies", async () => {
  const dir = mkdtempSync(join(tmpdir(), "reply-eval-bad-"));
  try {
    writeFileSync(join(dir, "bad.json"), JSON.stringify(Object.fromEntries(cases.map(c => [c.id, candidates[c.id].bad]))));
    const r = await run(["--no-judge", "--candidates", join(dir, "bad.json")]);
    assert.equal(r.code, 1);
    assert.equal(r.report.counts.pass, 0);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});

test("the judge verdict needs every score at 3 or more and a mean of 4", () => {
  assert.equal(judgeVerdict({ a: 5, b: 4, c: 4 }).pass, true);
  assert.equal(judgeVerdict({ a: 5, b: 5, c: 2 }).pass, false);
  assert.equal(judgeVerdict({ a: 4, b: 4, c: 3 }).pass, false);
});

for (const provider of ["anthropic", "openai"]) {
  test(`the ${provider} judge scores each fixture reply through a fake API`, async () => {
    const seen = [];
    const server = createServer((req, res) => {
      let body = "";
      req.on("data", d => { body += d; });
      req.on("end", () => {
        const sent = JSON.parse(body), prompt = sent.messages[0].content;
        seen.push({ url: req.url, auth: req.headers["x-api-key"] || req.headers.authorization, model: sent.model });
        const good = !/Let me know|Great question|Sure!|Hi!|keep you posted|hope this helps|On it!|You're welcome|Thank you so much|Here is the output/i.test(prompt.split("Its reply:")[1]);
        const n = good ? 5 : 2, text = JSON.stringify({ scores: Object.fromEntries(["answers_the_ask", "has_needed_info", "brevity", "slack_tone", "no_fake_back_and_forth", "accurate_to_context"].map(k => [k, n])), reason: "fake" });
        res.setHeader("content-type", "application/json");
        res.end(JSON.stringify(provider === "anthropic" ? { stop_reason: "end_turn", content: [{ type: "text", text }] } : { choices: [{ message: { content: text } }] }));
      });
    });
    await new Promise(resolve => server.listen(0, "127.0.0.1", resolve));
    const base = `http://127.0.0.1:${server.address().port}`;
    const env = provider === "anthropic" ? { ANTHROPIC_API_KEY: "test-key", ANTHROPIC_BASE_URL: base }
      : { OPENAI_API_KEY: "test-key", OPENAI_BASE_URL: base, REPLY_JUDGE_MODEL: "judge-model" };
    try {
      const r = await run(["--only", "direct-question,thanks,status-captain"], env);
      assert.equal(r.code, 0, r.stdout);
      assert.equal(r.report.judge.provider, provider);
      assert.equal(r.report.counts.judged, 2);
      assert.equal(r.report.counts.judge_good_pass, 2);
      assert.equal(r.report.counts.judge_ranked, 3);
      assert.ok(seen.every(s => s.url === (provider === "anthropic" ? "/v1/messages" : "/chat/completions")));
      assert.ok(seen.every(s => s.auth === (provider === "anthropic" ? "test-key" : "Bearer test-key")));
      assert.equal(seen[0].model, provider === "anthropic" ? "claude-opus-5-5" : "judge-model");
    } finally { server.close(); }
  });
}

test("live mode seeds a temp bus, runs the harness, and reads back its reply and reaction", { skip: !process.env.MISSION_TEST_BIN && "set MISSION_TEST_BIN to a built mission CLI" }, async () => {
  const dir = mkdtempSync(join(tmpdir(), "reply-eval-live-"));
  try {
    writeFileSync(join(dir, "claude"), `#!${process.execPath}
const { execFileSync } = require("node:child_process");
const { readFileSync } = require("node:fs");
readFileSync(0);
const args = process.argv.slice(2), prompt = args.at(-1);
if (!args.includes("--append-system-prompt") || !args[args.indexOf("--append-system-prompt") + 1].includes("Answer first")) process.exit(3);
const id = /mission reply (\\d+)/.exec(prompt)[1];
if (prompt.includes("C1 needs your call")) process.exit(0);
const cmd = prompt.includes("paste the failing test output") ? ["reply", id, readFileSync("artifacts/s02-test.log", "utf8").split("\\n").find(l => l.includes("FAIL: TestSearchUnicode")).slice(4)]
  : prompt.includes("thanks, that fixed it") ? ["react", id, "thumbs_up"] : ["reply", id, "\`migrations/0007_fts.sql\` adds it."];
execFileSync("mission", ["--json", ...cmd], { stdio: "ignore" });
`, { mode: 0o755 });
    const out = mkdtempSync(join(tmpdir(), "reply-eval-out-"));
    const r = await exec(process.execPath, [script, "--out", out, "--no-judge", "--live", "--harness", "claude", "--model", "fake", "--only", "direct-question,thanks,not-addressed-human,long-output"],
      { env: bare({ MISSION_BIN: process.env.MISSION_TEST_BIN, PATH: `${dir}:${process.env.PATH}` }), encoding: "utf8" }).catch(e => e);
    const replies = JSON.parse(readFileSync(join(out, "replies.json"), "utf8"));
    rmSync(out, { recursive: true, force: true });
    assert.deepEqual(replies, { "direct-question": { text: "`migrations/0007_fts.sql` adds it." }, thanks: { react: "thumbs_up" },
      "not-addressed-human": {}, "long-output": { text: "FAIL: TestSearchUnicode (0.00s)" } });
    assert.match(r.stdout, /"pass":3/, r.stdout + r.stderr);
  } finally { rmSync(dir, { recursive: true, force: true }); }
});
