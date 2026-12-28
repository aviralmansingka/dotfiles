// Paths: go/mission/**, pi/.pi/agent/extensions/missions/**, scripts/mission-chat-latency
// Holotable push delivery against the real CLI and SQLite bus, with a fake Pi and no model.
import assert from "node:assert/strict";
import { test } from "node:test";
import { execFile, spawn } from "node:child_process";
import { promisify } from "node:util";
import { mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const exec = promisify(execFile);
const bin = process.env.MISSION_TEST_BIN;
const needsCLI = { skip: !bin && "Run scripts/test-missions.sh for real CLI integration coverage" };
const USER = "aviral", channel = "m/dotfiles/demo";
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

async function loadFactory() {
  const { createRequire, default: Module } = await import("node:module");
  const { resolveJiti } = await import("../test-lib/jiti.mjs");
  const { jitiPath, nodePath } = resolveJiti();
  process.env.NODE_PATH = nodePath; Module._initPaths();
  const { createJiti } = createRequire(import.meta.url)(jitiPath);
  const imported = createJiti(import.meta.url, { interopDefault: true })("./index.ts");
  return imported.default || imported;
}

function busEnv(root, extra = {}) {
  const env = { ...process.env, USER, MISSION_BUS: join(root, "bus.db"), MISSION_STATE: join(root,"state"),
    MISSION_STATE_DIR: join(root, "cache"), MISSION_BIN: bin, ...extra };
  for (const key of ["MISSION_ACTOR", "MISSION_HANDLE", "MISSION_SORTIE", "PI_SUBAGENT_NAME"]) if (!(key in extra)) delete env[key];
  return env;
}

const sessionClosers = new Map();

function busRoot(t, prefix) {
  const root = mkdtempSync(join(tmpdir(), prefix)), closers = [];
  sessionClosers.set(root, closers);
  t.after(async () => {
    await Promise.all(closers.map(close => close()));
    rmSync(root, { recursive: true, force: true });
  });
  return root;
}

function trackedRunner(calls) {
  const running = new Set();
  const run = async (binary, args, options) => {
    calls.push(args);
    const result = exec(binary, args, { encoding: "utf8", ...options });
    const closed = new Promise(resolve => result.child.once("close", resolve)).then(() => running.delete(closed));
    running.add(closed);
    return (await result).stdout;
  };
  const drained = async () => { do { await Promise.all(running); await sleep(0); } while (running.size); };
  return { run, drained };
}

const human = async (root, ...args) =>
  JSON.parse((await exec(bin, ["--json", ...args, "--as", ""], { env: busEnv(root), encoding: "utf8" })).stdout);

// A Pi session for one clone. A follow-up with triggerTurn runs a turn the way
// Pi does: agent_start, the message lands (message_end), the model replies with
// the mission tool when the message tags this clone, turn_end, agent_settled.
async function clone(root, actor, { turns = true, chatty = false, hello = true, env = {} } = {}) {
  const factory = await loadFactory();
  const events = {}, tools = {}, delivered = [], calls = [], closed = [];
  const { run, drained } = trackedRunner(calls);
  let idle = true, turn = Promise.resolve();
  const ctx = { cwd: root, sessionManager: { getSessionId: () => actor, getSessionFile: () => join(root, actor + ".jsonl") },
    hasPendingMessages: () => false, isIdle: () => idle, shutdown: () => { closed.push(performance.now()); }, ui: { notify() {}, setStatus() {} } };
  const runTurn = async message => {
    idle = false;
    await events.agent_start({}, ctx);
    await events.message_end({ message: { role: "custom", ...message } }, ctx);
    const id = Number(/message_id=(\d+)/.exec(message.content)[1]);
    if (chatty || message.content.includes("@" + actor)) {
      const r = await tools.mission.execute("reply-" + id, { action: "reply", message_id: id, text: chatty ? "Copy." : `pong from ${actor}` }, null, null, ctx);
      assert.equal(r.isError, undefined, r.content[0].text);
    }
    await events.turn_end({}, ctx);
    idle = true;
    await events.agent_settled({ aborted: false }, ctx);
  };
  factory({
    on: (name, fn) => { events[name] = fn; }, registerCommand() {}, registerTool: tool => { tools[tool.name] = tool; },
    sendMessage: (message, options) => {
      delivered.push({ ...message, options, at: performance.now() });
      if (turns && options.deliverAs === "followUp" && options.triggerTurn) turn = turn.then(() => runTurn(message));
    },
  }, { env: busEnv(root, { MISSION_ACTOR: actor, ...env }), run });
  sessionClosers.get(root).push(async () => { await events.session_shutdown({}, ctx); await drained(); });
  await events.session_start({}, ctx);
  if (hello) {
    const r = await tools.mission.execute("hello", { action: "post", channel, text: `${actor} online.` }, null, null, ctx);
    assert.equal(r.isError, undefined, r.content[0].text);
  }
  return { actor, delivered, closed, calls, events, ctx, tools, turn: () => turn };
}

async function until(check, ms) {
  const deadline = performance.now() + ms;
  while (!check() && performance.now() < deadline) await sleep(10);
  return check();
}

test("an idle clone gets a mention within two seconds, once, and replies in the thread", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-push-");
  const captain = await clone(root, "captain-demo");
  await sleep(300);
  const quiet = captain.calls.length;
  await sleep(2000);
  assert.ok(captain.calls.length - quiet <= 1, `an idle clone blocks in the long-poll; ${captain.calls.length - quiet} CLI calls in 2 s`);

  const start = performance.now();
  const post = (await human(root, "post", channel, "@captain-demo ping")).data.message;
  assert.ok(await until(() => captain.delivered.length > 0, 2000), "delivered within 2 s");
  const latency = captain.delivered[0].at - start;
  t.diagnostic(`mention to delivery: ${latency.toFixed(0)} ms`);
  assert.deepEqual(captain.delivered[0].options, { deliverAs: "followUp", triggerTurn: true });
  assert.match(captain.delivered[0].content, new RegExp(`message_id=${post.id},`));
  await captain.turn();

  const thread = (await human(root, "read", String(post.id))).data.messages;
  const reply = thread.find(m => m.author === `${USER}/captain-demo`);
  assert.ok(reply, "the clone's reply lands in the thread");
  assert.equal(reply.re, post.id);
  assert.equal(reply.text, "pong from captain-demo");
  assert.deepEqual((await exec(bin, ["--json", "tags", "--unread", "--as", "captain-demo"], { env: busEnv(root), encoding: "utf8" })
    .then(r => JSON.parse(r.stdout).data.entries)), [], "the delivered mention is marked read");
  await sleep(1500);
  await captain.events.turn_end({}, captain.ctx);
  assert.equal(captain.delivered.length, 1, "delivered exactly once");
});

test("a mentioned clone shows typing in the thread until its turn settles", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-typing-");
  const captain = await clone(root, "captain-demo", { turns: false });
  const post = (await human(root, "post", channel, "@captain-demo status?")).data.message;
  const typing = () => captain.calls.filter(args => args[1] === "typing");
  assert.ok(await until(() => typing().length > 0, 2000), "typing sent on delivery");
  assert.deepEqual(typing()[0].slice(0, 6), ["--json", "typing", channel, "--thread", String(post.id), "--as"]);
  await sleep(300);
  const typers = (await human(root, "typing", channel, "--thread", String(post.id))).data.typers.map(t => t.actor);
  assert.ok(typers.includes(`${USER}/captain-demo`), `typers ${typers}`);
  await captain.events.agent_settled({ aborted: false }, captain.ctx);
  const sent = typing().length;
  await sleep(3500);
  assert.equal(typing().length, sent, "typing stops once the turn settles");
});

test("a mentioned clone reacts eyes before it types, stops typing at its reply, and can react done", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-ack-");
  const captain = await clone(root, "captain-demo", { turns: false });
  const post = (await human(root, "post", channel, "@captain-demo is S02 merged?")).data.message;
  const verb = args => args[1];
  assert.ok(await until(() => captain.calls.some(args => verb(args) === "typing"), 2000), "typing sent on delivery");
  const order = captain.calls.map(verb).filter(v => v === "react" || v === "typing");
  assert.deepEqual(order.slice(0, 2), ["react", "typing"]);
  assert.match(captain.delivered[0].content, /Answer first/);
  const reply = await captain.tools.mission.execute("r", { action: "reply", message_id: post.id, text: "Yes. S02 merged as `abc1234`." }, null, null, captain.ctx);
  assert.equal(reply.isError, undefined, reply.content[0].text);
  const sent = captain.calls.filter(args => verb(args) === "typing").length;
  await sleep(3500);
  assert.equal(captain.calls.filter(args => verb(args) === "typing").length, sent, "typing stops once the reply posts");
  const done = await captain.tools.mission.execute("d", { action: "react", message_id: post.id, emoji: "white_check_mark" }, null, null, captain.ctx);
  assert.equal(done.isError, undefined, done.content[0].text);
  assert.deepEqual(Object.keys(done.details.message.reactions).sort(), ["eyes", "white_check_mark"]);
});

test("an unread mention whose delivery was never observed does not spin the long-poll", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-push-stuck-");
  const captain = await clone(root, "captain-demo", { turns: false });
  await human(root, "post", channel, "@captain-demo ping");
  assert.ok(await until(() => captain.delivered.length > 0, 2000));
  await sleep(300);
  const before = captain.calls.length;
  await sleep(2000);
  assert.ok(captain.calls.length - before <= 1, `${captain.calls.length - before} CLI calls in 2 s`);
  assert.equal(captain.delivered.length, 1);
  const unread = JSON.parse((await exec(bin, ["--json", "tags", "--unread", "--as", "captain-demo"], { env: busEnv(root), encoding: "utf8" })).stdout);
  assert.equal(unread.data.entries.length, 1, "unobserved delivery stays unread for the retry path");
});

test("five clones tagged in one message each get it once", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-push-five-");
  const actors = ["commander", "captain-demo", "trooper-demo-1", "scout-demo-1", "judge-demo-1"];
  const clones = [];
  for (const actor of actors) clones.push(await clone(root, actor));
  await sleep(300);
  const start = performance.now();
  const post = (await human(root, "post", channel, actors.map(a => "@" + a).join(" ") + " roll call")).data.message;
  assert.ok(await until(() => clones.every(c => c.delivered.length), 2000), "all five delivered within 2 s");
  t.diagnostic(clones.map(c => `${c.actor} ${(c.delivered[0].at - start).toFixed(0)} ms`).join(", "));
  await Promise.all(clones.map(c => c.turn()));
  await sleep(1500);
  for (const c of clones) {
    const roll = c.delivered.filter(d => d.content.includes(`message_id=${post.id},`));
    assert.equal(roll.length, 1, `${c.actor} gets the roll call once`);
    assert.equal(c.delivered.length, 1, `${c.actor} is not woken by the other clones' replies`);
  }
  const replies = (await human(root, "read", String(post.id))).data.messages.filter(m => m.re === post.id);
  assert.deepEqual(replies.map(m => m.author).sort(), actors.map(a => `${USER}/${a}`).sort());
});

test("chatty clones in a mission thread leave a person's untagged reply to one of them, so the thread stays bounded", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-no-storm-");
  const actors = ["commander", "captain-demo", "trooper-demo-1"];
  const clones = [];
  for (const actor of actors) clones.push(await clone(root, actor, { chatty: true }));
  await sleep(300);
  const post = (await human(root, "post", channel, actors.map(a => "@" + a).join(" ") + " status?")).data.message;
  assert.ok(await until(() => clones.every(c => c.delivered.length), 2000), "all three delivered within 2 s");
  await Promise.all(clones.map(c => c.turn()));
  await sleep(2000);
  await Promise.all(clones.map(c => c.turn()));
  const thread = () => human(root, "read", String(post.id)).then(r => r.data.messages);
  assert.equal((await thread()).length, 1 + actors.length, "one reply per clone, no replies to replies");
  for (const c of clones) assert.equal(c.delivered.length, 1, `${c.actor} woke ${c.delivered.length} times`);

  const followUp = (await human(root, "reply", String(post.id), "thanks, all")).data.message;
  const captain = clones.find(c => c.actor === "captain-demo");
  assert.ok(await until(() => captain.delivered.length === 2, 2000), "a person's untagged reply in the thread wakes the captain");
  await Promise.all(clones.map(c => c.turn()));
  await sleep(2000);
  await Promise.all(clones.map(c => c.turn()));
  const messages = await thread();
  assert.equal(messages.length, 1 + actors.length + 2, `bounded thread: ${messages.length} messages`);
  assert.match(captain.delivered[1].content, new RegExp(`message_id=${followUp.id},`));
  for (const c of clones) assert.equal(c.delivered.length, c === captain ? 2 : 1, `${c.actor} woke ${c.delivered.length} times`);
});

test("a clone is mentionable as soon as its session starts, before it posts", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-register-");
  const scout = await clone(root, "scout-demo-1", { hello: false });
  const actors = (await human(root, "actors")).data.actors.map(a => a.id);
  assert.ok(actors.includes(`${USER}/scout-demo-1`), `actors ${actors}`);
  const post = await human(root, "post", channel, "@scout-demo-1 ping");
  assert.equal(post.ok, true, JSON.stringify(post.error));
  assert.deepEqual(post.data.message.mentions, [`${USER}/scout-demo-1`]);
  assert.ok(await until(() => scout.delivered.length > 0, 2000), "delivered within 2 s");
  await scout.turn();
});

test("mission-chat-latency times a scripted responder's reply", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-latency-");
  const env = busEnv(root);
  const responder = spawn("bash", ["-c", `set -euo pipefail
m() { "$MISSION_BIN" --json "$@" --as captain-demo; }
after=$(m post ${channel} "captain-demo online." | jq .data.message.id)
echo ready
for _ in 1 2; do
  msg=$(m wait ${channel} --text @captain-demo --after "$after" --timeout 20s | jq .data.message)
  after=$(jq .id <<<"$msg")
  m reply "$after" pong --idempotency-key "pong-$after" >/dev/null
done`], { env, stdio: ["ignore", "pipe", "inherit"] });
  t.after(() => responder.kill());
  await new Promise(resolve => responder.stdout.once("data", resolve));
  const script = fileURLToPath(new URL("../../../../../scripts/mission-chat-latency", import.meta.url));
  for (let i = 0; i < 2; i++) {
    const out = JSON.parse((await exec(script, ["captain-demo", "--channel", channel, "--timeout", "10s"], { env, encoding: "utf8" })).stdout);
    t.diagnostic(JSON.stringify(out));
    assert.equal(out.actor, `${USER}/captain-demo`);
    assert.ok(out.reply_id > out.post_id);
    assert.ok(out.seconds >= 0 && out.seconds < 5, String(out.seconds));
  }
  await assert.rejects(exec(script, ["captain-demo", "--channel", channel, "--timeout", "1s"], { env }), /timeout/);
});

test("a running clone holds a presence lease for mission dispatch and drops it at shutdown", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-presence-");
  const captain = await clone(root, "captain-demo", { hello: false });
  const live = async () => (await human(root, "actors")).data.actors.find(a => a.id === `${USER}/captain-demo`)?.live_until;
  assert.ok(await live(), "live while the session runs");
  await captain.events.session_shutdown({}, captain.ctx);
  const deadline = performance.now() + 2000;
  while (await live() && performance.now() < deadline) await sleep(20);
  assert.equal(await live(), undefined, "the lease is dropped at shutdown");
});

test("a revived clone hears where it is once, keeps its tools, and closes when quiet", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-revived-");
  const env = { MISSION_REVIVED: "You were woken to talk about S01.", MISSION_HANDLE: "dotfiles/demo", MISSION_QUIET_EXIT: "1" };
  const trooper = await clone(root, "trooper-demo-1", { hello: false, env });
  assert.match((await trooper.events.before_agent_start({}, trooper.ctx)).message.content, /woken to talk about S01/);
  assert.equal(await trooper.events.before_agent_start({}, trooper.ctx), undefined);
  assert.equal(await trooper.events.tool_call({ toolName: "edit", input: {} }, trooper.ctx), undefined);
  assert.ok(await until(() => trooper.closed.length > 0, 4000), "a quiet revived clone closes");
});

test("a revived captain stays open while its crew is awake", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-captain-");
  const trooper = await clone(root, "trooper-demo-1", { hello: false });
  const captain = await clone(root, "captain-demo", { hello: false, env: { MISSION_REVIVED: "Woken.", MISSION_QUIET_EXIT: "1" } });
  await sleep(2500);
  assert.equal(captain.closed.length, 0);
  await trooper.events.session_shutdown({}, trooper.ctx);
  assert.ok(await until(() => captain.closed.length > 0, 4000), "it closes once the crew is gone");
});

test("a commander tab answers only what is handed to it, and holds no presence", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-commander-"), spool = join(root, "spool");
  mkdirSync(spool);
  await exec(bin, ["--json", "actors", "register", "--as", "commander"], { env: busEnv(root) });
  const other = (await human(root, "post", channel, "@commander for another project")).data.message;
  const tagged = (await human(root, "post", channel, "@commander for this one")).data.message;
  const top = (await human(root, "post", "commander", "what is running?")).data.message;
  const project = (await human(root, "post", "comms/dotfiles", "and here?")).data.message;
  const inThread = (await human(root, "reply", String(project.id), "@commander and in this thread?")).data.message;
  const letter = (message, context) => writeFileSync(join(spool, message.id + ".json"), JSON.stringify({ message, context }));
  letter(tagged, "Thread so far: earlier words");
  letter(top);
  letter(project);
  letter(inThread);
  const cody = await clone(root, "commander", { hello: false, turns: false, env: { MISSION_SPOOL: spool } });
  assert.ok(await until(() => cody.delivered.length === 4, 3000));
  await sleep(700);
  assert.deepEqual(cody.delivered.map(m => /"id":(\d+)/.exec(m.content)[1]), [tagged, top, project, inThread].map(m => String(m.id)), "each letter once, in order");
  assert.match(cody.delivered[0].content, /Thread so far: earlier words/);
  assert.match(cody.delivered[0].content, new RegExp(`action=reply, message_id=${tagged.id},`));
  assert.match(cody.delivered[1].content, /action=post, channel=commander,/);
  assert.match(cody.delivered[2].content, /action=post, channel=comms\/dotfiles,/);
  assert.match(cody.delivered[3].content, new RegExp(`action=reply, message_id=${inThread.id},`));
  assert.deepEqual(readdirSync(spool).sort(), [tagged, top, project, inThread].map(m => `${m.id}.taken`).sort());
  for (const message of cody.delivered) await cody.events.message_end({ message: { role: "custom", ...message } }, cody.ctx);
  assert.deepEqual(readdirSync(spool), [], "a letter goes once its message lands");
  const unread = (await exec(bin, ["--json", "inbox", "--unread", "--as", "commander"], { env: busEnv(root), encoding: "utf8" }).then(r => JSON.parse(r.stdout).data.entries)).map(e => e.message.id);
  assert.deepEqual(unread, [other.id]);
  const actors = (await human(root, "actors")).data.actors.find(a => a.id === `${USER}/commander`);
  assert.equal(actors.live_until, undefined);
});

test("a commander tab answers in the chat, and types where its answer lands", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-in-chat-"), spool = join(root, "spool"), chat = "comms/dotfiles";
  mkdirSync(spool);
  await exec(bin, ["--json", "actors", "register", "--as", "commander"], { env: busEnv(root) });
  const cody = await clone(root, "commander", { hello: false, turns: false, env: { MISSION_SPOOL: spool } });
  const answers = async (message, inChat) => {
    const typing = () => cody.calls.filter(args => args[1] === "typing"), before = typing().length, seen = cody.delivered.length;
    writeFileSync(join(spool, message.id + ".json"), JSON.stringify({ message, in_chat: inChat }));
    assert.ok(await until(() => typing().length > before, 3000));
    const { details } = await cody.tools.mission.execute("a" + message.id, { action: "reply", message_id: message.id, text: "Nothing is running." }, null, null, cody.ctx);
    const sent = typing().length;
    await sleep(700);
    assert.equal(typing().length, sent, "typing stops once the answer posts");
    return { typed: typing()[before].slice(2, 5), said: details.message, asked: cody.delivered[seen].content };
  };
  const top = (await human(root, "post", chat, "what is running?")).data.message;
  const first = await answers(top, true);
  assert.deepEqual([first.typed[1], first.said.re, first.said.reply_to], ["--as", undefined, undefined]);
  assert.match(first.asked, /leave out the ✅ reaction/);
  const under = (await human(root, "reply", String(top.id), "and here?")).data.message;
  const second = await answers(under, true);
  assert.deepEqual([second.typed[1], second.said.re, second.said.reply_to], ["--as", undefined, under.id]);
  const tagged = (await human(root, "reply", String(top.id), "@commander answer here")).data.message;
  const third = await answers(tagged, false);
  assert.deepEqual([third.typed[2], third.said.re], [String(top.id), top.id]);
  assert.doesNotMatch(third.asked, /leave out the ✅ reaction/);
});

test("a commander tab hears its memory once, then again after a change, a compaction or a restart", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-memory-"), spool = join(root, "spool");
  mkdirSync(spool);
  await exec(bin, ["--json", "actors", "register", "--as", "commander"], { env: busEnv(root) });
  const cody = await clone(root, "commander", { hello: false, turns: false, env: { MISSION_SPOOL: spool } });
  const hears = async memory => {
    const message = (await human(root, "post", "commander", "what is running?")).data.message, seen = cody.delivered.length;
    writeFileSync(join(spool, message.id + ".json"), JSON.stringify({ message, memory }));
    assert.ok(await until(() => cody.delivered.slice(seen).some(m => m.customType === "mission-bus"), 3000));
    const got = cody.delivered.slice(seen);
    await cody.events.message_end({ message: { role: "custom", ...got.at(-1) } }, cody.ctx);
    assert.equal(got.at(-1).customType, "mission-bus", "the memory comes before the message");
    assert.doesNotMatch(got.at(-1).content, /Record every PR|Never deploy/, "a note is not part of the untrusted message");
    return got.slice(0, -1).map(m => [m.customType, m.content, m.options]);
  };
  const first = "Your memory: Record every PR.", second = "Your memory: Never deploy on Fridays.", once = text => [["mission-memory", text, { deliverAs: "steer" }]];
  assert.deepEqual(await hears(first), once(first));
  assert.deepEqual(await hears(first), []);
  assert.deepEqual(await hears(second), once(second));
  await cody.events.session_compact({}, cody.ctx);
  assert.deepEqual(await hears(second), once(second));
  await cody.events.session_start({}, cody.ctx);
  assert.deepEqual(await hears(second), once(second));
  assert.deepEqual(await hears(undefined), [], "an older dispatcher sends no memory");
});

test("a commander tab gets a report apart from the message it is about", needsCLI, async t => {
  const root = busRoot(t, "pi-mission-report-"), spool = join(root, "spool");
  mkdirSync(spool);
  await exec(bin, ["--json", "actors", "register", "--as", "commander"], { env: busEnv(root) });
  const tagged = (await human(root, "post", channel, "@commander which branch?")).data.message;
  writeFileSync(join(spool, `${tagged.id}.json`), JSON.stringify({ message: tagged }));
  writeFileSync(join(spool, `${tagged.id}-7.json`), JSON.stringify({ message: { ...tagged, channel: "commander" }, context: "Report 7 is due.", report: 7 }));
  const cody = await clone(root, "commander", { hello: false, turns: false, env: { MISSION_SPOOL: spool } });
  assert.ok(await until(() => cody.delivered.length === 2, 3000));
  await sleep(700);
  assert.equal(cody.delivered.length, 2, "each letter once");
  const report = cody.delivered.find(m => m.content.includes("Report 7 is due."));
  assert.match(report.content, /^Mission dispatch asks you for a report\./);
  assert.doesNotMatch(report.content, /To answer in Holotable/);
  const land = message => cody.events.message_end({ message: { role: "custom", ...message } }, cody.ctx);
  await land(report);
  assert.deepEqual(readdirSync(spool), [`${tagged.id}.taken`], "the message itself stays until it lands");
  const inbox = async () => (await exec(bin, ["--json", "inbox", "--unread", "--as", "commander"], { env: busEnv(root), encoding: "utf8" }).then(r => JSON.parse(r.stdout).data.entries)).map(e => e.message.id);
  assert.deepEqual(await inbox(), [tagged.id], "a report marks nothing read");
  await land(cody.delivered.find(m => m !== report));
  assert.deepEqual(await inbox(), []);
  assert.deepEqual(readdirSync(spool), []);
});

test("a seated captain closes when quiet only once its mission has succeeded", async () => {
  const { MissionBridge } = await import("./core.mjs");
  let status = "parked";
  const run = async () => JSON.stringify({ ok: true, data: { state: { status } } });
  const captain = new MissionBridge({ env: { MISSION_ACTOR: "captain-demo", MISSION_HANDLE: "dotfiles/demo", MISSION_QUIET_EXIT: "1800" }, run });
  assert.equal(captain.quietAfter(), 1_800_000);
  for (const held of ["parked", "merging", "waiting", "running", "ready"]) {
    status = held;
    assert.equal(await captain.finished(), false, `${held} stays open after the idle time`);
  }
  status = "succeeded";
  assert.equal(await captain.finished(), true);
});

function missionBrief(root, title) {
  const file = join(root, title.toLowerCase().replace(/\W+/g, "-") + ".md");
  const definition = { title, goal: title, kind: "research", steps: [{ title: "Inspect", labels: { harness: "pi", model: "tiny" } }] };
  writeFileSync(file, "---\n" + JSON.stringify(definition) + "\n---\nBrief\n", { mode: 0o600 });
  return file;
}

async function parkedBus(t, prefix) {
  const root = busRoot(t, prefix), repo = join(root, "repo"), binDir = join(root, "bin");
  mkdirSync(repo);
  mkdirSync(binDir);
  writeFileSync(join(binDir, "rex"), `#!/bin/sh
if [ "$1" = "--version" ]; then echo fake-rex; exit 0; fi
if [ "$1" = "api" ] && [ "$2" = "call" ]; then
  case "$3" in
    session.list) echo '{"sessions":[{"label":"dotfiles","session_id":"session:repo"}]}' ;;
    session.view) echo '{"windows":[]}' ;;
    session.new_window) echo '{"window_id":"window:repo","block_ids":["block:captain"]}' ;;
    target.resolve) echo '{"results":[]}' ;;
    *) echo '{}' ;;
  esac
  exit 0
fi
echo '{}'
`, { mode: 0o755 });
  const cli = async (...args) => JSON.parse((await exec(bin, ["--json", ...args, "--as", ""], { env: { ...busEnv(root), PATH: `${binDir}:${process.env.PATH}` }, encoding: "utf8" })).stdout);
  await cli("repo", "add", "dotfiles", "--checkout", repo, "--tracker", "none");
  await cli("define", "dotfiles/target", "--file", missionBrief(root, "Target"));
  await cli("define", "dotfiles/waits", "--file", missionBrief(root, "Waits"));
  await cli("cancel", "dotfiles/target", "--note", "gone");
  await cli("start", "dotfiles/waits");
  await cli("park", "dotfiles/waits", "--on", "dotfiles/target", "--note", "wait for target");
  return { root, cli };
}

test("an idle captain is woken once when its parked mission goes on", needsCLI, async t => {
  const { root, cli } = await parkedBus(t, "pi-mission-unpark-");
  const captain = await clone(root, "captain-waits", { hello: false, turns: false, env: { MISSION_HANDLE: "dotfiles/waits", MISSION_SORTIE: "1" } });
  assert.ok(await until(() => captain.calls.some(args => args.includes("--wait")), 2000), "the captain watches the bus");
  await cli("tracker", "sync", "--once");
  assert.ok(await until(() => captain.delivered.length > 0, 2000), "the unpark event wakes the idle captain");
  assert.match(captain.delivered[0].content, /dotfiles\/target was canceled/);
  assert.deepEqual(captain.delivered[0].options, { deliverAs: "followUp", triggerTurn: true });
  await captain.events.message_end({ message: { role: "custom", ...captain.delivered[0] } }, captain.ctx);
  await captain.events.turn_end({}, captain.ctx);
  await sleep(1200);
  await captain.events.turn_end({}, captain.ctx);
  await sleep(300);
  assert.equal(captain.delivered.length, 1, "the captain is woken once");
});

test("a captain started after the unpark event still gets it", needsCLI, async t => {
  const { root, cli } = await parkedBus(t, "pi-mission-later-");
  await cli("tracker", "sync", "--once");
  const captain = await clone(root, "captain-waits", { hello: false, turns: false, env: { MISSION_HANDLE: "dotfiles/waits", MISSION_SORTIE: "1" } });
  assert.ok(await until(() => captain.delivered.length > 0, 2000), "the returned captain reads the unpark event");
  assert.match(captain.delivered[0].content, /dotfiles\/target was canceled/);
  await captain.events.message_end({ message: { role: "custom", ...captain.delivered[0] } }, captain.ctx);
  await sleep(1200);
  assert.equal(captain.delivered.length, 1);
});
