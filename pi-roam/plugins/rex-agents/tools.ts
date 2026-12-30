import { readFileSync, existsSync } from "node:fs";
import { pluginFile } from "@earendil-works/chord/plugins";
import { homedir } from "node:os";
import { join } from "node:path";
import { arr, bool, obj, opt, str, union, nul } from "@earendil-works/pi-roam/v1";
import { ROOT_CONVERSATION_ID } from "@earendil-works/pi-roam/v1/worker";
import { defineTool } from "@earendil-works/pi-roam/v1/worker/harness";
import { loadProfile, listProfiles, profileSummary, resolveFolder, resolveModel, roleTask } from "./profiles.ts";

const ROOT = ROOT_CONVERSATION_ID;

function fail(text) {
  return { output: [{ type: "text", text }], isError: true };
}

function text(value) {
  return { output: [{ type: "text", text: typeof value === "string" ? value : JSON.stringify(value) }] };
}

function diagnostics(result) {
  return (result.diagnostics ?? []).map((entry) => entry.message).filter(Boolean).join("; ") || "tool failed";
}

async function nested(api, name, args, context) {
  const result = await api.executeTool(name, args, context);
  if (result.isError) throw new Error(diagnostics(result));
  return result.structuredOutput;
}

function widgetHtml() {
  const candidates = [
    () => join(homedir(), ".config", "pi", "skills", "ask", "ask.html"),
    () => pluginFile("ask.html"),
  ];
  for (const candidate of candidates) {
    try {
      const path = candidate();
      if (existsSync(path)) return readFileSync(path, "utf8");
    } catch {}
  }
  throw new Error("ask.html is missing");
}

function normalizedOptions(options) {
  return (options ?? [])
    .map((option) => ({
      label: String(option.label ?? "").trim(),
      value: String(option.value ?? "").trim() || String(option.label ?? "").trim(),
      description: option.description?.trim() || undefined,
    }))
    .filter((option) => option.label.length > 0);
}

function askUserQuestionTool() {
  return defineTool({
    name: "ask_user_question",
    direct: true,
    callers: ["model"],
    description:
      "Ask the user one interactive question in a form beside the conversation: free text, one choice or several choices, with descriptions and an Other field. " +
      "Use when requirements are ambiguous or a decision affects the work. Show one question, then stop the turn and wait for the answer.",
    parameters: obj({
      question: str({ min: 1 }),
      details: opt(str()),
      options: opt(arr(obj({ label: str({ min: 1 }), value: opt(str()), description: opt(str()) }))),
      multiSelect: opt(bool()),
    }),
    async execute(params, api, context) {
      try {
        const options = normalizedOptions(params.options);
        const mode = options.length === 0 ? "text" : params.multiSelect ? "multi-select" : "single-select";
        const prompt = { question: params.question, details: params.details?.trim() || undefined, options, multiSelect: params.multiSelect === true };
        const html = widgetHtml().replace("__QUESTION_JSON__", () => JSON.stringify(prompt).replaceAll("<", "\\u003c"));
        const made = await nested(api, "pi__html_widgets__widget__make", { name: "Ask", html }, context);
        const widget = made.widget;
        await nested(api, "pi__things__workspace__open", { thing: widget }, context);
        if (api.conversationId !== ROOT) {
          try {
            await nested(api, "pi__subagents__tools__send", {
              to: "main",
              message: `Pending question widget ${widget} from this tab. Forward matching <widget-send> events to this tab unchanged.`,
            }, context);
          } catch {}
        }
        return {
          output: [{ type: "text", text: `Question shown. Widget: ${widget}. Mode: ${mode}. Stop the turn now. Do not poll; the answer arrives as a <widget-send> for this widget.` }],
          details: { status: "shown", widget, mode, question: params.question },
        };
      } catch (error) {
        return fail(`ask_user_question: ${error.message}`);
      }
    },
  });
}

function subagentsListTool() {
  return defineTool({
    name: "subagents_list",
    direct: true,
    callers: ["model"],
    description: "List the available agent profiles with their role, thinking level, persistence and allowed children.",
    parameters: obj({}),
    async execute(_params, api, context) {
      try {
        const agent = await api.agent(context);
        const profiles = listProfiles(agent.cwd);
        return text(profiles.map(profileSummary).join("\n") || "No agent profiles found.");
      } catch (error) {
        return fail(`subagents_list: ${error.message}`);
      }
    },
  });
}

function subagentTool() {
  return defineTool({
    name: "subagent",
    direct: true,
    callers: ["model"],
    scope: "main",
    description:
      "Start a subagent from an agent profile, with fresh context, the role's instructions, its tool allowlist, thinking level and folder. " +
      "It runs in parallel and reports its final answer as a message. The assignment is the first task; omit name to use the profile name with a unique suffix.",
    parameters: obj({
      agent: str({ min: 1 }),
      task: str({ min: 1 }),
      name: opt(str({ min: 1, max: 200 })),
      model: opt(union([str({ min: 1, max: 200 }), obj({ provider: str({ min: 1 }), model: str({ min: 1 }), thinking: opt(str({ min: 1 })) })])),
      cwd: opt(str({ min: 1 })),
    }),
    async execute(params, api, context) {
      try {
        const agent = await api.agent(context);
        const profile = loadProfile(params.agent, agent.cwd);
        if (!profile) return fail(`subagent: no agent profile named ${params.agent}. Use subagents_list to see the profiles.`);
        const listing = await nested(api, "pi__subagents__tools__list", {}, context);
        const offered = new Set((listing.tools ?? []).map((tool) => tool.name));
        const allowed = profile.mappedTools.filter((name) => offered.has(name));
        if (allowed.length === 0) return fail(`subagent: profile ${profile.name} has no available tools`);
        const existing = new Set((listing.agents ?? []).map((row) => row.name));
        const base = params.name ?? profile.name;
        let name = base;
        for (let i = 2; existing.has(name); i++) name = `${base}-${i}`;
        const folder = resolveFolder(agent.cwd, params.cwd ?? profile.cwd);
        const model = resolveModel(profile, agent, params.model ?? profile.model);
        const spawnArgs = {
          name,
          context: "fresh",
          task: `${roleTask(profile)}\n\nAssignment:\n${params.task}`,
          tools: allowed,
          ...(folder ? { location: { folder } } : {}),
          ...(model ? { model } : {}),
        };
        const made = await nested(api, "pi__subagents__tools__spawn", spawnArgs, context);
        return text({
          name: made.name ?? name,
          conversation: made.conversation,
          tools: made.tools ?? allowed,
          ...(made.note ? { note: made.note } : {}),
        });
      } catch (error) {
        return fail(`subagent: ${error.message}`);
      }
    },
  });
}

function subagentMessageTool() {
  return defineTool({
    name: "subagent_message",
    direct: true,
    callers: ["model"],
    scope: "main",
    description: "Send a message to a subagent by name, or reply to its question. A running subagent gets it at its next step. An idle or archived subagent resumes with it.",
    parameters: obj({ name: str({ min: 1 }), message: str({ min: 1 }) }),
    async execute(params, api, context) {
      try {
        const sent = await nested(api, "pi__subagents__tools__send", { to: params.name, message: params.message }, context);
        return text(sent ?? { sent: true });
      } catch (error) {
        return fail(`subagent_message: ${error.message}`);
      }
    },
  });
}

function askQuestionTool() {
  return defineTool({
    name: "ask_question",
    direct: true,
    callers: ["model"],
    description:
      "For a subagent: ask the orchestrator one question and park. Sends the question to main and ends your turn; the reply arrives as your next message. " +
      "Use it for a blocker or a decision only the orchestrator or the person can make. Never guess.",
    parameters: obj({ question: str({ min: 1 }) }),
    async execute(params, api, context) {
      try {
        if (api.conversationId === ROOT) return fail("ask_question is for subagents. Main must use ask_user_question for the person.");
        const sent = await nested(api, "pi__subagents__tools__send", { to: "main", message: `QUESTION: ${params.question}` }, context);
        return text(`Question sent to main (${sent?.sent ? "sent" : "queued"}). End your turn now and wait for the reply. Do not guess or continue.`);
      } catch (error) {
        return fail(`ask_question: ${error.message}`);
      }
    },
  });
}

export function agentTools() {
  return [askUserQuestionTool(), subagentsListTool(), subagentTool(), subagentMessageTool(), askQuestionTool()];
}

export const PROMPT_TEXT =
  "Rex agents (interaction):\n" +
  "- Questions: use ask_user_question to ask a person one question. It shows the form and returns the widget id. Stop the turn; the answer arrives as a <widget-send> for that widget. Never guess or poll.\n" +
  "- Profiles: call subagents_list to see agent profiles with their role, thinking, persistence and allowed children. Delegate with subagent({ agent, task, name? }). It starts a native subagent with fresh context, the role's instructions, its mapped tool allowlist, thinking level and folder.\n" +
  "- Delegation: use native pi__subagents__tools__list to see active subagents; send / answer / stop / update them. A child may call ask_question; its question arrives as a message from it. Reply with subagent_message({ name, message }). If a child asks for delegation, spawn only the children its profile lists, in the requester's folder, record which child serves which requester, and forward each child's report or error to the requester with subagent_message.\n" +
  "- Widget forwarding: if a child reports a pending ask_user_question widget id, forward matching <widget-send> events to that child unchanged with pi__subagents__tools__send. Never answer for the person.\n" +
  "- Never wait inside a loop: end the turn and let reports or replies wake you.\n";
