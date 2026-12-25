// Paths: pi/.pi/agent/extensions/missions/**
import assert from "node:assert/strict";
import { test } from "node:test";
import { createServer } from "node:http";
import { linkSync, mkdirSync, mkdtempSync, readdirSync, renameSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { Logins, bashWithLogins } from "./logins.mjs";

const MINUTE = 60_000;

function lab(t) {
  const state = mkdtempSync(join(tmpdir(), "ml-"));
  const it = { state, asks: [], clock: Date.now(), minted: 0, refuse: "" };
  const answer = (req, res) => {
    let body = "";
    req.on("data", chunk => { body += chunk; });
    req.on("end", async () => {
      const ask = JSON.parse(body);
      it.asks.push(ask);
      await it.before?.(ask);
      if (it.refuse) return res.writeHead(502).end(JSON.stringify({ error: it.refuse }));
      const env = ask.channel === "private" ? {} : { GH_TOKEN: `ghs_${++it.minted}_${ask.channel}`, LINEAR_API_KEY: "lin_app" };
      res.end(JSON.stringify({ env, expires: new Date(it.clock + 60 * MINUTE).toISOString() }));
    });
  };
  it.start = () => new Promise(resolve => {
    mkdirSync(join(state, "logins"), { recursive: true });
    rmSync(join(state, "logins", "sock"), { force: true });
    it.server = createServer(answer).listen(join(state, "logins", "sock"), resolve);
  });
  it.stop = async () => {
    const sock = join(state, "logins", "sock");
    linkSync(sock, sock + ".kept");
    await new Promise(resolve => { it.server.close(resolve); it.server.closeAllConnections(); });
    renameSync(sock + ".kept", sock);
  };
  it.logins = new Logins({ state, actor: "commander", now: () => it.clock, pause: 20 });
  const ran = [];
  const createBash = (cwd, { spawnHook }) => ({ name: "bash", execute: async (_id, { command }) => { ran.push(spawnHook({ command, cwd, env: { GH_TOKEN: "aviral", HOME: "/h" } })); return ran.at(-1); } });
  it.createBash = createBash;
  it.bash = bashWithLogins(it.logins, createBash, "/work");
  it.run = async () => (await it.bash.execute("id", { command: "gh pr list" })).env;
  t.after(async () => { if (it.server?.listening) await it.stop(); rmSync(state, { recursive: true, force: true }); });
  return it;
}

test("a tagged turn runs commands with the app's logins, renews them before they expire, and drops them at its end", async t => {
  const it = lab(t);
  await it.start();
  assert.equal((await it.run()).GH_TOKEN, "aviral", "no tag, no app login");
  it.logins.begin("m/dotfiles/x");
  assert.deepEqual(await it.run(), { GH_TOKEN: "ghs_1_m/dotfiles/x", LINEAR_API_KEY: "lin_app", HOME: "/h" });
  await it.run();
  assert.deepEqual(it.asks, [{ actor: "commander", channel: "m/dotfiles/x" }], "one login serves the turn");
  it.clock += 51 * MINUTE;
  assert.equal((await it.run()).GH_TOKEN, "ghs_2_m/dotfiles/x", "a long turn gets a new one");
  it.logins.end();
  assert.equal((await it.run()).GH_TOKEN, "aviral");
  it.clock += 300 * MINUTE;
  it.logins.begin("m/dotfiles/x");
  assert.equal((await it.run()).GH_TOKEN, "ghs_3_m/dotfiles/x", "a turn after the first login expired");
  assert.equal(process.env.GH_TOKEN?.startsWith("ghs_") ?? false, false);
});

test("each channel gets its own login, also when a message moves the turn while one is on its way", async t => {
  const it = lab(t);
  await it.start();
  it.logins.begin("m/dotfiles/x");
  await it.run();
  it.logins.begin("m/vault/y");
  assert.equal((await it.run()).GH_TOKEN, "ghs_2_m/vault/y");
  it.logins.begin("private");
  assert.equal((await it.run()).GH_TOKEN, "aviral");
  it.logins.begin("m/dotfiles/x");
  it.before = () => { it.before = undefined; it.logins.begin("m/vault/y"); };
  assert.match((await it.run()).GH_TOKEN, /_m\/vault\/y$/);
});

test("a command waits out a dispatcher restart, and does not run as the owner when no login comes", async t => {
  const it = lab(t);
  await it.start();
  it.refuse = "linear token: the Linear app can reach team MOH";
  it.logins.begin("general");
  await assert.rejects(it.run(), /did not run: linear token: the Linear app can reach team MOH/);
  it.refuse = "";
  await it.run();
  it.refuse = "github token: HTTP 500";
  it.clock += 55 * MINUTE;
  assert.equal((await it.run()).GH_TOKEN, "ghs_1_general", "the old login still has five minutes");
  it.clock += 6 * MINUTE;
  await assert.rejects(it.run(), /HTTP 500/);
  it.refuse = "";
  await it.stop();
  await assert.rejects(it.run(), /ECONNREFUSED/);
  const back = setTimeout(it.start, 30);
  t.after(() => clearTimeout(back));
  assert.match((await it.run()).GH_TOKEN, /^ghs_\d+_general$/);
});

test("a machine whose dispatcher holds no logins leaves commands alone", async t => {
  const it = lab(t);
  it.logins.begin("general");
  assert.equal((await it.run()).GH_TOKEN, "aviral");
  assert.deepEqual(readdirSync(it.state), []);
});

async function loadFactory() {
  const { createRequire, default: Module } = await import("node:module");
  const { resolveJiti } = await import("../test-lib/jiti.mjs");
  const { jitiPath, nodePath } = resolveJiti();
  process.env.NODE_PATH = nodePath; Module._initPaths();
  const imported = createRequire(import.meta.url)(jitiPath).createJiti(import.meta.url, { interopDefault: true })("./index.ts");
  return imported.default || imported;
}

test("the extension gives a tagged turn's shell its channel's login until the turn settles", async t => {
  const it = lab(t);
  await it.start();
  const factory = await loadFactory();
  const events = {}, tools = {}, sent = [];
  const ctx = { cwd: "/work", sessionManager: { getSessionId: () => "s", getSessionFile: () => join(it.state, "s.jsonl") },
    hasPendingMessages: () => false, isIdle: () => false, shutdown() {}, ui: { notify() {}, setStatus() {} } };
  const message = { id: 7, channel: "m/dotfiles/x", text: "@captain-x open a PR" };
  const run = async (_bin, args) => {
    const tags = args.includes("tags");
    return JSON.stringify({ ok: true, data: tags ? { entries: [{ message, reason: "mention" }] } : { messages: [] } });
  };
  factory({ on: (name, fn) => { events[name] = fn; }, registerCommand() {}, registerTool: tool => { tools[tool.name] = tool; }, getActiveTools: () => ["bash"], sendMessage: m => sent.push(m) },
    { env: { MISSION_ACTOR: "captain-x", MISSION_STATE: it.state, MISSION_STATE_DIR: join(it.state, "cache") }, run, createBash: it.createBash });
  await events.session_start({}, ctx);
  t.after(() => events.session_shutdown({}, ctx));
  const token = async () => (await tools.bash.execute("id", { command: "gh" })).env.GH_TOKEN;
  assert.equal(await token(), "aviral");
  await events.turn_end({}, ctx);
  await events.message_end({ message: { role: "custom", ...sent[0] } }, ctx);
  assert.match(await token(), /^ghs_\d+_m\/dotfiles\/x$/);
  await events.agent_settled({ aborted: false }, ctx);
  assert.equal(await token(), "aviral");
});
