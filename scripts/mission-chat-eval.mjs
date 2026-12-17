#!/usr/bin/env node
// Chat eval for scripts/verify-missions chat: wake, reply, fan-out, thread correctness, no storm.
// usage: mission-chat-eval.mjs --out DIR [--clones N] [--rounds R]
//        mission-chat-eval.mjs --out DIR --real --actors a,b [--rounds R] [--channel CH] [--timeout D]
//        mission-chat-eval.mjs --out DIR --cold [--clones N] [--rounds R] [--real --harness pi|claude|codex]
// --cold runs no clone: it starts `mission dispatch` on a temp bus and times each mention to the
// agent's 👀 and to its reply, polling the channel every 25 ms. Without --real the harness is a
// fake on PATH that answers after FAKE_DELAY_MS (200); --real uses the installed harness and the
// model keys in the environment, and writes DIR/chat-cold.json.
// Default mode loads the Pi missions extension once per clone with a fake Pi (as chat.test.mjs
// does) against a temp bus, so it measures the real long-poll delivery code. --real only posts
// to clones already running on $MISSION_BUS and times them with scripts/mission-chat-latency.
// The storm probe ends each run: one fan-out mention, then the bus must stay silent for
// CHAT_QUIET_WINDOW_MS within CHAT_QUIET_MS of the post, with one reply per clone.
// Writes DIR/chat.json; exits 1 when a bar fails. $MISSION_BIN is the CLI.
import { execFile, spawn } from "node:child_process";
import { promisify } from "node:util";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import Module, { createRequire } from "node:module";

const exec = promisify(execFile);
const here = dirname(fileURLToPath(import.meta.url));
const ext = join(here, "../pi/.pi/agent/extensions");
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const bin = process.env.MISSION_BIN || "mission";

const opts = { clones: "5", rounds: "10", channel: "m/dotfiles/demo", timeout: "120s", actors: "", out: "", harness: "pi" };
const argv = process.argv.slice(2);
for (let i = 0; i < argv.length; i++) {
  const flag = argv[i].replace(/^--/, "");
  if (flag === "real" || flag === "cold") opts[flag] = true;
  else if (argv[i].startsWith("--") && flag in opts && i + 1 < argv.length) opts[flag] = argv[++i];
  else { console.error("usage: mission-chat-eval.mjs --out DIR [--clones N] [--rounds R] [--real --actors a,b]"); process.exit(2); }
}
if (!opts.out || (opts.real && !opts.cold && !opts.actors) || !["pi", "claude", "codex"].includes(opts.harness)) { console.error("mission-chat-eval: need --out, and --actors with --real"); process.exit(2); }
const rounds = Number(opts.rounds);
const envMs = (name, fallback) => Number(process.env[name] || fallback);
const bars = opts.cold
  ? { ack_p95_ms: envMs("CHAT_COLD_ACK_P95_MS", 1000),
      reply_p50_ms: envMs("CHAT_REPLY_P50_MS", opts.real ? 20000 : 1500), reply_p95_ms: envMs("CHAT_REPLY_P95_MS", opts.real ? 60000 : 3000),
      quiet_ms: envMs("CHAT_QUIET_MS", opts.real ? 120000 : 5000), quiet_window_ms: envMs("CHAT_QUIET_WINDOW_MS", opts.real ? 30000 : 2000) }
  : opts.real
  ? { reply_p50_ms: envMs("CHAT_REPLY_P50_MS", 20000), reply_p95_ms: envMs("CHAT_REPLY_P95_MS", 60000),
      quiet_ms: envMs("CHAT_QUIET_MS", 120000), quiet_window_ms: envMs("CHAT_QUIET_WINDOW_MS", 30000) }
  : { wake_p95_ms: envMs("CHAT_WAKE_P95_MS", 2000), quiet_ms: envMs("CHAT_QUIET_MS", 5000), quiet_window_ms: envMs("CHAT_QUIET_WINDOW_MS", 2000) };

const stats = xs => {
  const s = [...xs].sort((a, b) => a - b), at = q => s[Math.min(s.length - 1, Math.ceil(q * s.length) - 1)];
  return s.length ? { n: s.length, p50: at(0.5), p95: at(0.95), max: s[s.length - 1] } : { n: 0, p50: null, p95: null, max: null };
};
const round1 = x => Math.round(x * 10) / 10;

function busEnv(extra = {}) {
  const env = { ...process.env, ...extra };
  for (const key of ["MISSION_ACTOR", "MISSION_HANDLE", "MISSION_SORTIE", "PI_SUBAGENT_NAME"]) if (!(key in extra)) delete env[key];
  return env;
}
const cli = async (env, args) => {
  const { stdout } = await exec(bin, ["--json", ...args], { env, encoding: "utf8" }).catch(e => e);
  const r = JSON.parse(stdout || "{}");
  if (!r.ok) throw new Error(`mission ${args[0]}: ${r.error?.code}: ${r.error?.message}`);
  return r.data;
};

async function loadFactory() {
  const { resolveJiti } = await import(join(ext, "test-lib/jiti.mjs"));
  const { jitiPath, nodePath } = resolveJiti();
  process.env.NODE_PATH = nodePath; Module._initPaths();
  const { createJiti } = createRequire(import.meta.url)(jitiPath);
  const imported = createJiti(import.meta.url, { interopDefault: true })(join(ext, "missions/index.ts"));
  return imported.default || imported;
}

async function clone(factory, root, actor) {
  const events = {}, tools = {}, woke = new Map(), replied = new Map();
  let idle = true, turn = Promise.resolve();
  const ctx = { cwd: root, sessionManager: { getSessionId: () => actor, getSessionFile: () => join(root, actor + ".jsonl") },
    hasPendingMessages: () => false, isIdle: () => idle, ui: { notify() {}, setStatus() {} } };
  const runTurn = async message => {
    idle = false;
    await events.agent_start({}, ctx);
    await events.message_end({ message: { role: "custom", ...message } }, ctx);
    const id = Number(/message_id=(\d+)/.exec(message.content)[1]);
    const tagged = message.content.includes("@" + actor);
    const r = await tools.mission.execute("reply-" + id, { action: "reply", message_id: id, text: tagged ? `pong from ${actor}` : "Copy." }, null, null, ctx);
    if (r.isError) throw new Error(r.content[0].text);
    if (tagged) replied.set(id, performance.now());
    await events.turn_end({}, ctx);
    idle = true;
    await events.agent_settled({ aborted: false }, ctx);
  };
  factory({
    on: (name, fn) => { events[name] = fn; }, registerCommand() {}, registerTool: tool => { tools[tool.name] = tool; },
    sendMessage: (message, options) => {
      const id = Number(/message_id=(\d+)/.exec(message.content)?.[1]);
      if (!woke.has(id)) woke.set(id, performance.now());
      if (options.triggerTurn) turn = turn.then(() => runTurn(message)).catch(e => console.error(`${actor}: ${e.message}`));
    },
  }, { env: busEnv({ MISSION_ACTOR: actor, MISSION_BUS: join(root, "bus.db"), MISSION_VAULT: join(root, "vault"), MISSION_STATE_DIR: join(root, "cache") }) });
  await events.session_start({}, ctx);
  const hello = await tools.mission.execute("hello", { action: "post", channel: opts.channel, text: `${actor} online.` }, null, null, ctx);
  if (hello.isError) throw new Error(hello.content[0].text);
  return { actor, woke, replied, stop: () => events.session_shutdown({}, ctx), idle: () => turn };
}

async function until(check, ms) {
  const deadline = performance.now() + ms;
  while (!check() && performance.now() < deadline) await sleep(5);
  return check();
}

async function quiet(env, actors, text) {
  const post = (await cli(env, ["post", opts.channel, actors.map(a => "@" + a).join(" ") + " " + text, "--as", ""])).message;
  const start = performance.now(), newest = async () => (await cli(env, ["read", opts.channel, "--last", "1", "--as", ""])).messages.at(-1)?.id || 0;
  let last = await newest(), changed = start;
  while (performance.now() - changed < bars.quiet_window_ms && performance.now() - start < bars.quiet_ms + bars.quiet_window_ms) {
    await sleep(100);
    const id = await newest();
    if (id !== last) { last = id; changed = performance.now(); }
  }
  const thread = (await cli(env, ["read", String(post.id), "--as", ""])).messages.filter(m => m.id !== post.id);
  return { post_id: post.id, quiet_ms: round1(changed - start), silent: performance.now() - changed >= bars.quiet_window_ms,
    replies: thread.length, expected_replies: actors.length, newest_id: last };
}

async function scripted(report) {
  const n = Number(opts.clones), root = mkdtempSync(join(tmpdir(), "mission-chat-eval-"));
  const env = busEnv({ MISSION_BUS: join(root, "bus.db"), MISSION_VAULT: join(root, "vault") });
  const factory = await loadFactory();
  const clones = [];
  try {
    for (let i = 1; i <= n; i++) clones.push(await clone(factory, root, `trooper-eval-${i}`));
    await sleep(300);
    const wake = [], reply = [], threads = [];
    const human = text => cli(env, ["post", opts.channel, text, "--as", ""]).then(d => ({ id: d.message.id, at: performance.now() }));
    const measure = async (post, tagged) => {
      await until(() => tagged.every(c => c.replied.has(post.id)), 10_000);
      for (const c of tagged) {
        if (c.woke.has(post.id)) wake.push(c.woke.get(post.id) - post.at);
        if (c.replied.has(post.id)) reply.push(c.replied.get(post.id) - post.at);
      }
      threads.push({ post, expect: tagged.map(c => c.actor) });
    };
    for (let r = 0; r < rounds; r++) {
      // One mention per clone, posted together, then one message tagging every clone.
      const posts = await Promise.all(clones.map(c => human(`@${c.actor} round ${r} ping`)));
      await Promise.all(posts.map((p, i) => measure(p, [clones[i]])));
      await measure(await human(clones.map(c => "@" + c.actor).join(" ") + ` round ${r} roll call`), clones);
      await Promise.all(clones.map(c => c.idle()));
    }
    await sleep(1000); // late duplicates would land here
    report.storm = await quiet(env, clones.map(c => c.actor), "storm probe. Reply here.");
    await Promise.all(clones.map(c => c.idle()));
    let correct = 0, fanExact = 0, fanouts = 0;
    for (const { post, expect } of threads) {
      const replies = (await cli(env, ["read", String(post.id), "--as", ""])).messages.filter(m => m.id !== post.id);
      const authors = replies.map(m => m.author).sort(), want = expect.map(a => `${process.env.USER}/${a}`).sort();
      const ok = replies.every(m => m.re === post.id) && JSON.stringify(authors) === JSON.stringify(want);
      if (expect.length > 1) { fanouts++; if (ok) fanExact++; }
      if (ok) correct++;
      else report.failures.push({ post_id: post.id, expected: want, got: replies.map(m => ({ id: m.id, re: m.re, author: m.author })) });
    }
    report.metrics = { wake_ms: stats(wake), reply_ms: stats(reply) };
    report.counts = { clones: n, rounds, mentions: threads.length, expected_replies: threads.reduce((s, t) => s + t.expect.length, 0),
      replies: reply.length, fanouts, fanouts_exact: fanExact, threads_correct: correct };
  } finally {
    await Promise.all(clones.map(c => c.stop()));
    rmSync(root, { recursive: true, force: true });
  }
}

async function real(report) {
  const actors = opts.actors.split(",").filter(Boolean), env = busEnv();
  const latency = join(here, "mission-chat-latency"), reply = [], fanReply = [];
  let fanouts = 0, fanExact = 0, threads = 0, correct = 0;
  for (let r = 0; r < rounds; r++) {
    for (const actor of actors) {
      threads++;
      try {
        const out = JSON.parse((await exec(latency, [actor, "--channel", opts.channel, "--timeout", opts.timeout, "--text", `eval round ${r}. Reply here with pong.`], { env, encoding: "utf8" })).stdout);
        reply.push(out.seconds * 1000); correct++;
      } catch (e) { report.failures.push({ round: r, actor, error: String(e.stderr || e.message).trim() }); }
    }
    fanouts++; threads++;
    const post = (await cli(env, ["post", opts.channel, actors.map(a => "@" + a).join(" ") + ` eval round ${r} roll call. Reply here.`, "--as", ""])).message;
    const start = performance.now(), authors = actors.map(a => a.includes("/") ? a : `${process.env.USER}/${a}`);
    await Promise.all(authors.map(by => cli(env, ["wait", "--re", String(post.id), "--by", by, "--after", String(post.id), "--timeout", opts.timeout, "--as", ""])
      .then(() => fanReply.push(performance.now() - start), () => {})));
    await sleep(2000); // late duplicates would land here
    const got = (await cli(env, ["read", String(post.id), "--as", ""])).messages.filter(m => m.re === post.id && authors.includes(m.author)).map(m => m.author).sort();
    if (JSON.stringify(got) === JSON.stringify([...authors].sort())) { fanExact++; correct++; }
    else report.failures.push({ post_id: post.id, expected: authors, got });
  }
  report.storm = await quiet(env, actors, "storm probe. Reply here.");
  report.metrics = { wake_ms: stats([]), reply_ms: stats(reply), fanout_reply_ms: stats(fanReply) };
  report.counts = { clones: actors.length, actors, rounds, mentions: threads, fanouts, fanouts_exact: fanExact, threads_correct: correct };
  report.notes = ["Real mode cannot see a clone's wake; wake_ms is empty and reply_ms is mention to reply."];
}

async function cold(report) {
  const n = Number(opts.clones), root = mkdtempSync(join(tmpdir(), "mission-chat-cold-")), fake = join(root, "bin");
  const env = busEnv({ MISSION_BUS: join(root, "bus.db"), MISSION_VAULT: join(root, "vault"), MISSION_DISPATCH_HARNESS: opts.harness,
    ...(opts.real ? {} : { PATH: fake + ":" + process.env.PATH, FAKE_DELAY_MS: process.env.FAKE_DELAY_MS || "200" }) });
  mkdirSync(fake, { recursive: true });
  writeFileSync(join(fake, opts.harness), `#!/bin/sh\nsleep "$(awk "BEGIN{print $FAKE_DELAY_MS/1000}")"\necho "pong from $MISSION_DISPATCH_ACTOR"\n`, { mode: 0o755 });
  writeFileSync(join(root, "dispatch.yaml"), `concurrency: ${Math.max(4, n)}\ntimeout: ${opts.timeout}\n`);
  const agents = Array.from({ length: n }, (_, i) => `trooper-cold-${i + 1}`);
  for (const a of agents) await cli(env, ["actors", "register", "--as", a]);
  await cli(env, ["post", opts.channel, "cold eval start", "--as", ""]);
  const log = [];
  const dispatch = spawn(bin, ["dispatch", "--config", join(root, "dispatch.yaml")], { env, stdio: ["ignore", "ignore", "pipe"] });
  dispatch.stderr.on("data", d => log.push(String(d)));
  const ack = [], reply = [], fanAck = [], fanReply = [], threads = [];
  const user = process.env.USER, deadline = ms => performance.now() + ms, limit = opts.real ? 600_000 : 20_000;
  const watch = async (posts) => {
    const seen = new Map(), after = Math.min(...posts.map(p => p.id)) - 1, end = deadline(limit);
    const want = posts.flatMap(p => p.agents.map(a => `${p.id} ${user}/${a}`));
    while (performance.now() < end) {
      const now = performance.now();
      for (const m of (await cli(env, ["read", opts.channel, "--after", String(after), "--as", ""])).messages) {
        for (const a of m.reactions?.eyes || []) if (!seen.has(`ack ${m.id} ${a}`)) seen.set(`ack ${m.id} ${a}`, now);
        if (m.reply_to && !seen.has(`reply ${m.reply_to} ${m.author}`)) seen.set(`reply ${m.reply_to} ${m.author}`, now);
      }
      if (want.every(k => seen.has("reply " + k))) break;
      await sleep(25);
    }
    return seen;
  };
  const round = async (posts, ackOut, replyOut) => {
    const seen = await watch(posts);
    for (const p of posts) for (const a of p.agents) {
      const key = `${p.id} ${user}/${a}`;
      if (seen.has("ack " + key)) ackOut.push(seen.get("ack " + key) - p.at);
      if (seen.has("reply " + key)) replyOut.push(seen.get("reply " + key) - p.at);
    }
    threads.push(...posts);
  };
  const human = async (text, agentsTagged) => {
    const at = performance.now(), m = (await cli(env, ["post", opts.channel, text, "--as", ""])).message;
    return { id: m.id, at, agents: agentsTagged };
  };
  try {
    await sleep(300);
    for (let r = 0; r < rounds; r++) {
      await round(await Promise.all(agents.map(a => human(`@${a} cold round ${r}`, [a]))), ack, reply);
      await round([await human(agents.map(a => "@" + a).join(" ") + ` cold round ${r} roll call`, agents)], fanAck, fanReply);
    }
    report.storm = await quiet(env, agents, "storm probe. Reply here.");
    let correct = 0, fanExact = 0, fanouts = 0;
    for (const p of threads) {
      const got = (await cli(env, ["read", String(p.id), "--as", ""])).messages.filter(m => m.id !== p.id);
      const ok = JSON.stringify(got.map(m => m.author).sort()) === JSON.stringify(p.agents.map(a => `${user}/${a}`).sort()) &&
        got.every(m => m.re === p.id && m.reply_to === p.id && !m.labels?.dispatch);
      if (p.agents.length > 1) { fanouts++; if (ok) fanExact++; }
      if (ok) correct++;
      else report.failures.push({ post_id: p.id, expected: p.agents, got: got.map(m => ({ id: m.id, author: m.author, text: m.text })) });
    }
    report.metrics = { ack_ms: stats(ack), reply_ms: stats(reply), fanout_ack_ms: stats(fanAck), fanout_reply_ms: stats(fanReply), wake_ms: stats([...ack, ...fanAck]) };
    report.counts = { clones: n, rounds, harness: opts.harness, mentions: threads.length, expected_replies: threads.reduce((s, p) => s + p.agents.length, 0),
      replies: reply.length + fanReply.length, fanouts, fanouts_exact: fanExact, threads_correct: correct };
    report.notes = ["No clone runs; mission dispatch starts a headless session per agent and thread. ack is post to 👀 and reply is post to reply, both seen by a 25 ms channel poll.",
      opts.real ? `Real ${opts.harness} harness; keys from the environment.` : `Fake ${opts.harness} on PATH answering after ${env.FAKE_DELAY_MS} ms.`];
  } finally {
    dispatch.kill("SIGTERM");
    await new Promise(resolve => dispatch.once("exit", resolve));
    writeFileSync(join(opts.out, "dispatch.log"), log.join(""));
    rmSync(root, { recursive: true, force: true });
  }
}

mkdirSync(opts.out, { recursive: true });
const report = { mode: opts.cold ? (opts.real ? "cold-real" : "cold") : opts.real ? "real" : "scripted", channel: opts.channel, bars, failures: [], started: new Date().toISOString() };
const t0 = performance.now();
await (opts.cold ? cold : opts.real ? real : scripted)(report);
report.duration_s = round1((performance.now() - t0) / 1000);
for (const m of Object.values(report.metrics)) for (const k of ["p50", "p95", "max"]) if (m[k] != null) m[k] = round1(m[k]);
const { metrics: m, counts: c } = report;
report.checks = {
  ...(opts.cold
    ? { ack_p95: m.ack_ms.p95 != null && Math.max(m.ack_ms.p95, m.fanout_ack_ms.p95) < bars.ack_p95_ms,
        reply_p50: m.reply_ms.p50 != null && m.reply_ms.p50 < bars.reply_p50_ms,
        reply_p95: m.reply_ms.p95 != null && Math.max(m.reply_ms.p95, m.fanout_reply_ms.p95) < bars.reply_p95_ms }
    : opts.real
    ? { reply_p50: m.reply_ms.p50 != null && m.reply_ms.p50 < bars.reply_p50_ms, reply_p95: m.reply_ms.p95 != null && m.reply_ms.p95 < bars.reply_p95_ms }
    : { wake_p95: m.wake_ms.p95 != null && m.wake_ms.p95 < bars.wake_p95_ms }),
  fanout_exact: c.fanouts > 0 && c.fanouts_exact === c.fanouts,
  thread_correctness: c.mentions > 0 && c.threads_correct === c.mentions,
  no_storm: report.storm.silent && report.storm.quiet_ms < bars.quiet_ms && report.storm.replies <= report.storm.expected_replies,
};
report.pass = Object.values(report.checks).every(Boolean);
writeFileSync(join(opts.out, opts.cold ? "chat-cold.json" : "chat.json"), JSON.stringify(report, null, 2) + "\n");
const fmt = s => s.n ? `p50 ${s.p50} p95 ${s.p95} max ${s.max} ms (n=${s.n})` : "n/a";
if (opts.cold) console.log(`chat (${report.mode}): 👀 ${fmt(m.ack_ms)}; reply ${fmt(m.reply_ms)}; all-at-once 👀 ${fmt(m.fanout_ack_ms)}; reply ${fmt(m.fanout_reply_ms)}`);
else console.log(`chat (${report.mode}): wake ${fmt(m.wake_ms)}; reply ${fmt(m.reply_ms)}`);
console.log(`chat: storm probe quiet after ${report.storm.quiet_ms} ms with ${report.storm.replies}/${report.storm.expected_replies} replies`);
console.log(`chat: fan-out ${c.fanouts_exact}/${c.fanouts} exact; threads ${c.threads_correct}/${c.mentions} correct; ${report.pass ? "PASS" : "FAIL " + Object.keys(report.checks).filter(k => !report.checks[k]).join(", ")}`);
process.exit(report.pass ? 0 : 1);
