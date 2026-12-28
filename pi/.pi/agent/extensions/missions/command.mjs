import { createQuoteTracker } from "../shell-classify.mjs";

function words(command) {
  const tracker = createQuoteTracker();
  const argv = [];
  let word, escaping = false, start = 0;
  for (let i = 0; i < command.length; i++) {
    const char = command[i];
    const event = tracker.step(char);
    escaping = event === "escape";
    if (escaping) continue;
    if (event === "escaped" && char === "\n") continue;
    if (event === "plain" && /[ \t]/.test(char)) {
      if (/^MISSION_\w+=/.test(word) && !/^MISSION_\w+=/.test(command.slice(start, i))) return;
      if (word !== undefined) argv.push(word);
      word = undefined;
      start = i + 1;
      continue;
    }
    if (event === "plain" && /[\n;|&<>(){}*?\[\]#~]/.test(char)) return;
    if (event !== "escaped" && tracker.state !== "'" && /[$`]/.test(char)) return;
    word ??= "";
    if (event === "escaped" && tracker.state === '"' && !/["\\$`]/.test(char)) word += "\\";
    if (event !== "open" && event !== "close") word += char;
  }
  if (tracker.state || escaping) return;
  if (word !== undefined) argv.push(word);
  return argv;
}

const switches = new Set("json record list multi take headless fresh here resume go quiescent stdin mark private unread demo".split(" "));
const options = {
  list: "", checks: "", demo: "", help: "", version: "", start: "source", resume: "source note",
  status: "", show: "", next: "", review: "note",
  steps: "state record", define: "file revision", accept: "note source", stop: "note source", cancel: "note source", reopen: "from note source", unpark: "note source",
  answer: "pick source",
  repo: "checkout remote", workspace: "base root cwd", captain: "sortie headless resume",
  claim: "agent session-id cwd take", release: "attempt note", retry: "note source", open: "go",
  complete: "brief attempt evidence note actor cwd", fail: "brief attempt note",
  run: "agent harness model cwd headless fresh take here resume",
  attach: "agent harness session-id session-file pid cwd workspace pane attempt take",
  heartbeat: "attempt", verify: "attempt",
  progress: "attempt event-id status actor summary next blocker evidence session-id session-file",
  hook: "handle attempt event-id session-id session-file tool message model pane workspace quiescent stdin",
  ask: "list text step attempt kind to option multi recommend idempotency-key",
  whoami: "", actors: "", channels: "private", holotable: "demo", holo: "demo",
  post: "file label evidence idempotency-key", reply: "file label evidence idempotency-key",
  read: "re by label text after before limit last mark", tail: "re by label text after last",
  wait: "re by label text after timeout", tags: "unread wait after limit", inbox: "unread reason wait after limit through",
};

const slug = /^[a-z0-9]+(?:-[a-z0-9]+)*$/;
const handle = /^[a-z0-9]+(?:-[a-z0-9]+)*\/[a-z0-9]+(?:-[a-z0-9]+)*$/;
const step = /^[SC]\d{2,}$/;
const channel = /^[a-zA-Z0-9][a-zA-Z0-9._-]*(?:\/[a-zA-Z0-9][a-zA-Z0-9._-]*)*\/?$/;
const trialPath = /(?:^|[\/._-])(?:tmp|test|demo)(?:[\/._-]|$)/i;

function targets(args, pos) {
  const { action } = args;
  if (action === "repo") {
    if (pos[0] !== "add" || !slug.test(pos[1] ?? "")) return;
    args.subcommand = pos.shift();
    args.repo = pos.shift();
  }
  if (action === "channels" && pos[0] === "create") {
    args.subcommand = pos.shift();
    if (!pos.length) return;
  }
  if (action === "inbox" && pos.length) {
    args.subcommand = pos.shift();
    if (!["follow", "unfollow", "mark", "follows"].includes(args.subcommand)) return;
    if (pos.length !== (args.subcommand === "follows" || args.through ? 0 : 1)) return;
  }
  if (["read", "tail", "wait", "post", "reply", "channels", "inbox"].includes(action)) {
    const target = pos.shift();
    if (target !== undefined && /^\d+$/.test(target) && action !== "channels") {
      if (args.re || !Number.isSafeInteger(+target) || +target < 1) return;
      args.message_id = +target;
    } else if (action === "reply") return;
    else if (target !== undefined) {
      if (args.subcommand === "mark" || !channel.test(target)) return;
      args.channel = target;
    }
    if (action === "post" || action === "reply") {
      if (!target || (!pos.length && !args.file)) return;
      if (pos.length) args.text = pos.shift();
    }
  } else if (action === "answer") {
    if (!/^\d+$/.test(pos[0]) || !Number.isSafeInteger(+pos[0]) || +pos[0] < 1) return;
    args.message_id = +pos.shift();
    if (pos.length) args.text = pos.shift();
  } else if (action === "hook") {
    if (pos.length) args.type = pos.shift();
  } else if (action === "steps") {
    if (handle.test(pos[0])) args.handle = pos.shift();
    else if (pos.length && slug.test(pos[0])) args.repo = pos.shift();
  } else if (["status", "show", "next", "accept", "review", "define", "start", "stop", "resume", "cancel", "reopen", "unpark", "workspace", "captain"].includes(action)) {
    if (action === "status" && !pos.length) return args;
    if (!handle.test(pos[0])) return;
    args.handle = pos.shift();
    if (["accept", "review"].includes(action) && /^C\d{2,}$/.test(pos[0])) args.checkpoint = pos.shift();
    if (action === "review") {
      if (/^S\d{2,}$/.test(pos[0]) && !args.checkpoint) args.step = pos.shift();
      if (["accept", "revise"].includes(pos[0])) args.decision = pos.shift();
    }
  } else if (["run", "open", "claim", "complete", "fail", "release", "retry", "attach", "progress", "verify", "ask", "heartbeat"].includes(action)) {
    const combined = pos[0]?.match(/^([^/]+\/[^/]+)\/([SC]\d{2,})$/);
    if (combined) pos.splice(0, 1, combined[1], combined[2]);
    if (handle.test(pos[0])) args.handle = pos.shift();
    if (action !== "heartbeat" && step.test(pos[0])) {
      if (args.step && args.step !== pos[0]) return;
      args.step = pos.shift();
    }
    if (["run", "open", "retry"].includes(action) && !args.step && !args.source) return;
    if (action === "open" && pos.length) args.attempt = pos.shift();
  }
  if (pos.length || args.step && !step.test(args.step) || args.handle && !handle.test(args.handle)) return;
  return args;
}

export function missionCommand(command) {
  if (typeof command !== "string" || !command.includes("mission") || /[\r\0]/.test(command)) return;
  const argv = words(command.trim().replace(/^#(?!!)[^\n]*\n/, ""));
  if (!argv) return;
  let trial = false;
  if (argv[0] === "env") argv.shift();
  while (/^MISSION_\w+=/.test(argv[0])) {
    const assignment = argv.shift();
    if (/^MISSION_(STATE|BUS)=/.test(assignment) && trialPath.test(assignment.split("=")[1])) trial = true;
  }
  if (!/^(?:[^=\s]*\/)?mission$/.test(argv.shift())) return;
  const args = {};
  const pos = [];
  for (let i = 0; i < argv.length; i++) {
    const word = argv[i];
    if (!args.action && ["--help", "--version"].includes(word)) {
      args.action = word.slice(2);
      continue;
    }
    if (!word.startsWith("--")) {
      if (args.action) pos.push(word);
      else if (Object.hasOwn(options, word)) args.action = word;
      else return;
      continue;
    }
    const [, key, inline] = /^--([^=]+)(?:=(.*))?$/s.exec(word) ?? [];
    if (!["json", "as", "state-dir"].includes(key) && !options[args.action]?.split(" ").includes(key)) return;
    const name = key === "idempotency-key" ? "event_id" : key.replaceAll("-", "_");
    if (switches.has(key)) {
      if (inline !== undefined && inline !== "true") return;
      args[name] = true;
      continue;
    }
    const value = inline ?? argv[++i];
    if (value === undefined || inline === undefined && value.startsWith("--")) return;
    if (["evidence", "label", "option", "pick"].includes(key)) (args[key === "evidence" ? key : `${key}s`] ??= []).push(value);
    else if (["revision", "after", "before", "re", "last", "through", "limit", "source"].includes(key)) {
      if (!/^\d+$/.test(value) || !Number.isSafeInteger(+value)) return;
      args[name] = +value;
    } else args[name] = value;
  }
  if (!args.action) return;
  if (trial || args.action === "demo" || args.demo || trialPath.test(args.state_dir)) args.trial = true;
  return targets(args, pos);
}
