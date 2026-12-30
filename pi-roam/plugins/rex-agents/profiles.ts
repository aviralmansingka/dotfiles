import { existsSync, readFileSync, readdirSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";

const LEVELS = new Set(["off", "minimal", "low", "medium", "high", "xhigh", "max"]);
const MAPPINGS = {
  grep: ["bash"], find: ["bash"], ls: ["bash"], mission: ["bash"], tool_search: [], mcp: [],
  web_search: ["aviral__rex__tools"], web_fetch: ["aviral__rex__tools"],
  ask_user_question: ["ask_user_question"],
  quiz: ["pi__html_widgets__widget", "pi__things__workspace"],
  explain: ["pi__html_widgets__widget", "pi__things__workspace"],
  problem: ["pi__html_widgets__widget", "pi__things__workspace"],
  conclude: ["pi__html_widgets__widget", "pi__things__workspace"],
  lesson: ["pi__html_widgets__widget", "pi__things__workspace"],
  nvim_open: ["pi__terminals__tools"],
  mermaid: ["read"],
  tuicr: ["read"],
  tuicr_reply: ["read"],
};

function value(frontmatter, key) {
  const match = frontmatter.match(new RegExp(`^${key}:\\s*(.+)$`, "m"));
  return match ? match[1].trim() : undefined;
}

function parseBoolean(raw) {
  return raw == null ? undefined : raw === "true";
}

function parseList(raw) {
  if (raw == null) return [];
  return raw.split(",").map((part) => part.trim()).filter(Boolean);
}

export function parseAgent(content, fallbackName) {
  const match = content.match(/^---\n([\s\S]*?)\n---/);
  if (!match) return null;
  const frontmatter = match[1];
  const body = content.replace(/^---\n[\s\S]*?\n---\n*/, "").trim();
  const tools = parseList(value(frontmatter, "tools") ?? "read, write, edit, bash");
  const mapped = [...new Set(tools.flatMap((tool) => MAPPINGS[tool] ?? [tool]))];
  if (!mapped.includes("ask_question")) mapped.push("ask_question");
  const thinking = value(frontmatter, "thinking");
  return {
    name: value(frontmatter, "name") ?? fallbackName,
    description: value(frontmatter, "description") ?? "",
    model: value(frontmatter, "model"),
    tools,
    mappedTools: mapped,
    thinking: thinking && LEVELS.has(thinking) ? thinking : undefined,
    children: parseList(value(frontmatter, "subagent_agents")),
    skills: value(frontmatter, "skill") ?? value(frontmatter, "skills"),
    body,
    autoExit: parseBoolean(value(frontmatter, "auto-exit")),
    interactive: parseBoolean(value(frontmatter, "interactive")),
    cwd: value(frontmatter, "cwd"),
    disableModelInvocation: value(frontmatter, "disable-model-invocation") === "true",
  };
}

function dirs(cwd) {
  const candidates = [
    cwd ? join(cwd, ".pi", "agents") : undefined,
    join(homedir(), ".config", "pi", "agents"),
    join(homedir(), ".pi", "agent", "agents"),
    join(homedir(), ".pi", "agent", "extensions", "interactive-subagents", "agents"),
  ];
  candidates.push(join(homedir(), "dotfiles", "pi", ".pi", "agent", "extensions", "interactive-subagents", "agents"));
  return candidates.filter((dir) => dir && existsSync(dir));
}

export function listProfiles(cwd) {
  const found = new Map();
  for (const dir of dirs(cwd)) {
    let names = [];
    try {
      names = readdirSync(dir).filter((file) => file.endsWith(".md"));
    } catch {
      continue;
    }
    for (const file of names) {
      const name = file.slice(0, -3);
      if (found.has(name)) continue;
      try {
        const parsed = parseAgent(readFileSync(join(dir, file), "utf8"), name);
        if (parsed) found.set(name, parsed);
      } catch {}
    }
  }
  return [...found.values()].sort((a, b) => a.name.localeCompare(b.name));
}

export function loadProfile(name, cwd) {
  return listProfiles(cwd).find((profile) => profile.name === name);
}

export function profileSummary(profile) {
  const flags = [
    profile.thinking && `thinking ${profile.thinking}`,
    profile.autoExit === true ? "auto-exit" : profile.autoExit === false ? "persistent" : undefined,
    profile.children.length ? `delegates: ${profile.children.join(", ")}` : undefined,
  ].filter(Boolean);
  return `${profile.name}: ${profile.description}${flags.length ? ` (${flags.join("; ")})` : ""}`;
}

export function roleTask(profile) {
  const legacy = profile.tools;
  const children = profile.children;
  const mapped = profile.mappedTools;
  return [
    profile.body,
    "Pi Roam overrides for this role and its skills:",
    "Use this native tab. Do not start another agent runtime. End with a final answer, not an exit command.",
    "Use Code Mode api() for namespaces. To ask the orchestrator a question, call ask_question; it sends the question to main and ends your turn. Do not poll or guess.",
    profile.skills && `Read these skills before work: ${profile.skills}. Use their role mode, not their launcher.`,
    children.length
      ? `Only main can spawn. Request only ${children.join(", ")} from main with ask_question or a message. Include role, assignment, context and folder per child. End the turn with "Delegation pending". Main sends back reports. Never poll.`
      : "Do not delegate.",
    "Use bash for rg, find, ls and mission CLI where authorized. Use Mermaid text for diagrams.",
    !legacy.includes("bash") && "Bash is for read-only local file discovery only. Never build, test or modify via shell.",
    legacy.includes("web_fetch") && "Use only aviral__rex__tools__web_search and aviral__rex__tools__web_fetch as permitted by this role. If unavailable, report gaps. Never invent citations.",
    mapped.includes("ask_user_question") && "Use ask_user_question for a person-facing question. Send main the widget ID and your tab name, then wait. Main forwards widget events.",
    ["professor", "reviser"].includes(profile.name) && "Read ~/.config/pi/skills/learning/SKILL.md and each named instrument skill. On resume read journal.md, journal-probes.md and .learning.json for the pending widget ID. Learning logs cards, not vault updates.",
    profile.name === "professor" && "Use lesson, quiz and explain in the absolute professor-lessons/<task>/ directory beside session.md. Use roam-editor instead of nvim_open.",
    profile.name === "reviser" && "Use problem and conclude in ~/.local/state/pi/learning/<Roam session id>/ (expand ~).",
    profile.name.startsWith("mission-") && "Read missions. Never invent an actor, source message or CLI seat. Stop if required briefing, environment or authorization is missing. Do not assume automatic wakeups.",
    profile.name === "tuicr-review" && "Use roam-editor for native terminals and the tuicr skill and CLI instead of extension tools. Never assume a watcher. Check comments on request.",
  ].filter(Boolean).join("\n");
}

export function resolveFolder(cwd, requested) {
  const target = requested || cwd;
  if (!target) return undefined;
  if (target.startsWith("~/")) return join(homedir(), target.slice(2));
  if (target === "~") return homedir();
  return resolve(cwd || homedir(), target);
}

export function resolveModel(profile, agent, requested) {
  const thinking = profile.thinking ?? agent.thinkingLevel;
  if (requested && typeof requested === "object") {
    return {
      provider: requested.provider,
      model: requested.model,
      thinking: LEVELS.has(requested.thinking) ? requested.thinking : thinking,
    };
  }
  if (!agent.model) return undefined;
  const model = requested && typeof requested === "string" ? requested : agent.model.modelId;
  return { provider: agent.model.provider, model, thinking };
}
