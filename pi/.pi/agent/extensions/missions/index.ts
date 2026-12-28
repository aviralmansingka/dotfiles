import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { MissionBridge, missionToolBlock, trackingFailureBlock } from "./core.mjs";
import { doing, missionResult } from "./presentation.mjs";
import { bashWithLogins } from "./logins.mjs";

export default function missions(pi: ExtensionAPI, options: any = {}) {
  const bridge = new MissionBridge(options);
  const guarded = (fn: Function) => async (event: any, ctx: any) => {
    try { await fn(event, ctx); }
    catch (e: any) { bridge.error = e.message; ctx.ui.notify("Mission tracking: " + e.message, "warning"); }
  };
  let watch: AbortController | undefined;
  const pauseBus = () => { watch?.abort(); watch = undefined; };
  const watchBus = (ctx: any) => {
    if (watch || !bridge.busSession?.active || bridge.env.MISSION_SPOOL || !ctx.isIdle()) return;
    const w = watch = new AbortController();
    bridge.watchBus(pi, ctx, w.signal).finally(() => { if (watch === w) watch = undefined; });
  };
  let quiet: ReturnType<typeof setTimeout> | undefined;
  const stay = () => { clearTimeout(quiet); quiet = undefined; };
  const closeWhenQuiet = (ctx: any) => {
    stay();
    const after = bridge.quietAfter();
    if (!after) return;
    const timer = quiet = setTimeout(async () => {
      const busy = !ctx.isIdle() || ctx.ui.getEditorText?.() ||
        await bridge.finished().then(done => !done || bridge.crewAwake()).catch(() => true);
      if (quiet !== timer) return;
      if (busy) closeWhenQuiet(ctx);
      else ctx.shutdown();
    }, after);
  };
  const stopBus = () => {
    pauseBus();
    bridge.stopTyping();
    clearInterval(bridge.spool);
    clearInterval(bridge.checks);
    const presence = bridge.stopPresence();
    if (bridge.busSession) bridge.busSession.active = false;
    return presence;
  };
  const pollBus = guarded(async (_event: any, ctx: any) => { await bridge.pollBus(pi, ctx); });
  pi.on("turn_end", pollBus);
  const badge = async (ctx: any, record?: any) => {
    if (!bridge.hint) {
      ctx.ui.setStatus?.("mission", record ? `${record.handle} · ${record.state?.status || "unknown"}` : undefined);
      return;
    }
    const c = await bridge.current(ctx);
    const checkpoint = c?.record.state.pending_checkpoint;
    const status = checkpoint ? `${checkpoint} review pending` : c?.attempt?.step || c?.record.state.status;
    ctx.ui.setStatus?.("mission", `${bridge.hint.handle} · ${status}`);
  };
  pi.on("session_start", guarded(async (_e: any, ctx: any) => {
    await stopBus();
    bridge.logins.end();
    bridge.resetBus();
    if (bridge.busSession && bridge.logins.offered() && pi.getActiveTools().includes("bash")) {
      const createBash = options.createBash || (await import("@earendil-works/pi-coding-agent")).createBashToolDefinition;
      pi.registerTool(bashWithLogins(bridge.logins, createBash, ctx.cwd));
    }
    await bridge.registerBus(ctx);
    await bridge.startPresence();
    watchBus(ctx);
    bridge.watchSpool(pi, ctx);
    bridge.watchChecks(pi, ctx);
    closeWhenQuiet(ctx);
    await bridge.restore(ctx);
    if (bridge.hint) await bridge.record(ctx, {type:"session-start",summary:"Pi session bound to the mission run"});
    await badge(ctx);
  }));
  pi.on("session_compact", () => { bridge.forgetRecalled(); });
  pi.on("session_before_switch", guarded(async (_e: any, ctx: any) => { await bridge.record(ctx, { type: "session-end", summary: "Session switch; ownership preserved for resume" }); }));
  pi.on("session_shutdown", guarded(async (_e: any, ctx: any) => { stay(); bridge.logins.end(); await stopBus(); await bridge.record(ctx, { type: "session-end", summary: "Session shutdown; preserve transcript and owner" }); }));
  let told = false;
  pi.on("before_agent_start", async (_e, ctx) => {
    bridge.lastOutcome = undefined;
    if (bridge.env.MISSION_REVIVED) {
      if (told) return;
      told = true;
      return { message: { customType: "mission-context", display: false, content: bridge.env.MISSION_REVIVED } };
    }
    if (!bridge.hint) {
      if (bridge.expectedAttachment) return {message:{customType:"mission-context",display:false,content:"Restore the mission attachment before changing repository files."}};
      return;
    }
    try {
      await bridge.flush(ctx);
      const c = await bridge.current(ctx);
      const content = c?.attempt ? c.record.context || `Mission ${bridge.hint.handle}, step ${c.attempt.step}.` :
        `No active step owned by this session. Read the board with mission steps; do not claim another step here.`;
      return {message:{customType:"mission-context",display:false,content}};
    } catch (e: any) { bridge.error = e.message; return { message: { customType: "mission-context", display: false, content: "Mission tracking failed: " + e.message + ". Restore tracking before making changes." } }; }
  });
  pi.on("tool_call", async (event, ctx) => {
    if (!bridge.hint) {
      const reason = missionToolBlock({ toolName: event.toolName, tracked: false, expectedAttachment: bridge.expectedAttachment });
      return reason ? { block: true, reason } : undefined;
    }
    let current;
    try { await bridge.flush(ctx); current = await bridge.current(ctx); }
    catch (e: any) {
      const reason = trackingFailureBlock(event.toolName, e.message);
      if (reason) return { block: true, reason };
      ctx.ui.notify("Mission tracking: " + e.message, "warning");
      return undefined;
    }
    const reason = missionToolBlock({ toolName: event.toolName, action: event.input?.action, current });
    return reason ? { block: true, reason } : undefined;
  });
  pi.on("tool_result", (event: any) => {
    const notices = bridge.takeNotices();
    if (!notices.length) return;
    const patch: any = { content: [...(event.content || []), ...notices.map((text: string) => ({ type: "text", text }))] };
    if (event.structuredContent !== undefined) patch.structuredContent = event.structuredContent;
    return patch;
  });
  pi.on("agent_end", guarded(async (event: any, ctx: any) => { await bridge.end(ctx, event); await bridge.checked(event); await badge(ctx); }));
  pi.on("agent_start", () => { bridge.markTurn("busy"); stay(); pauseBus(); });
  pi.on("agent_before_settle", (event) => { bridge.lastOutcome = event.outcome; });
  pi.on("agent_settled", guarded(async (event: any, ctx: any) => {
    bridge.markTurn("idle");
    bridge.checking = false;
    bridge.logins.end();
    bridge.stopTyping();
    watchBus(ctx);
    closeWhenQuiet(ctx);
    await bridge.settled(ctx, { ...event, outcome: bridge.lastOutcome });
    await badge(ctx);
  }));
  pi.on("tool_execution_start", guarded(async (e: any, ctx: any) => { await bridge.record(ctx, { type: "tool-start", tool: e.toolName, summary: doing(e.toolName, e.args) }); }));
  pi.on("tool_execution_end", guarded(async (e: any, ctx: any) => { await bridge.record(ctx, { type: "tool-end", tool: e.toolName, summary: "Tool call " + e.toolCallId + (e.isError ? " failed" : " ended") }); }));
  pi.on("message_end", guarded(async (event: any, ctx: any) => { await bridge.observeBusMessage(event?.message); await bridge.report(ctx, event?.message); }));

  const chatOnly = ["scout", "worker"].includes(bridge.env.PI_SUBAGENT_AGENT);
  const actions = chatOnly ? [] : ["list", "define", "steps", "edit", "status", "start", "attach", "run", "park", "unpark", "fix", "open", "ask", "progress", "judge", "verify", "finish", "fail", "retry"];
  pi.registerTool({
    name: "mission", label: "Mission", exposure: "deferred",
    description: (chatOnly ? "" : "Define and inspect vault missions, start a captain, or report and verify an owned step. ") +
      "Post to Holotable with channel and text. Reply in a thread with message_id and text. React to a message with message_id and emoji.",
    promptGuidelines: [
      "Use the mission tool to answer Holotable questions, with the action, and the channel or message ID, that the delivered message names.",
      "Follow the chat style in each delivered Holotable message: answer first in 1-3 lines with exact names and numbers, no filler, one question at most, silence when the message is not for you, and a thumbs_up reaction instead of a reply to thanks.",
    ],
    parameters: Type.Object({
      action: Type.Union([...actions, "post", "reply", "react"].map(v => Type.Literal(v))),
      channel: Type.Optional(Type.String({ description: "Post destination. Defaults to m/<repo>/<slug> for the current mission." })),
      message_id: Type.Optional(Type.Integer({ minimum: 1, description: "ID of the message to answer, including a reply." })),
      handle: Type.Optional(Type.String()), repo: Type.Optional(Type.String()), title: Type.Optional(Type.String()), goal: Type.Optional(Type.String()),
      kind: Type.Optional(Type.Union([Type.Literal("research"), Type.Literal("implementation")])), steps: Type.Optional(Type.Array(Type.String())),
      step: Type.Optional(Type.String()), instructions: Type.Optional(Type.String()), acceptance: Type.Optional(Type.String()),
      checks: Type.Optional(Type.Array(Type.String())), agent: Type.Optional(Type.String()),
      brief: Type.Optional(Type.String()), note: Type.Optional(Type.String()), revision: Type.Optional(Type.Integer()),
      on: Type.Optional(Type.String({ description: "For park: what the mission waits for: a mission handle, #N, or a GitHub issue or pull request URL." })),
      check_every: Type.Optional(Type.String({ description: "For park: how often a timed check wakes you during this wait, such as 10m, or off." })),
      record: Type.Optional(Type.Boolean()), text: Type.Optional(Type.String()),
      options: Type.Optional(Type.Array(Type.String(), { description: "For ask: one choice each, as \"LABEL; DETAIL\". Prefer choices to an open question." })),
      multi: Type.Optional(Type.Boolean({ description: "For ask: the human may pick several options." })),
      recommend: Type.Optional(Type.String({ description: "For ask: the recommended option's label or number." })),
      to: Type.Optional(Type.Union(["captain", "commander", "general"].map(v => Type.Literal(v)), { description: "For ask: who decides." })),
      emoji: Type.Optional(Type.Union(["thumbs_up", "white_check_mark", "eyes", "heart", "tada", "smile"].map(v => Type.Literal(v)))),
      status: Type.Optional(Type.Union(["working", "blocked", "needs-input", "ready"].map(v => Type.Literal(v)))),
      summary: Type.Optional(Type.String()), next: Type.Optional(Type.String()), blocker: Type.Optional(Type.String()),
      actor: Type.Optional(Type.String()),
      evidence: Type.Optional(Type.Array(Type.String())), event_id: Type.Optional(Type.String({ description: "Reuse the same ID and text when you retry a post, reply, or progress report." })),
    }),
    async execute(id, p, signal, _update, ctx) {
      try {
        const result = await bridge.action(ctx, p, id, signal);
        if (!["post", "reply", "react"].includes(p.action)) await badge(ctx);
        return { content: [{ type: "text", text: JSON.stringify(result) }], details: result };
      } catch (e: any) { return { content: [{ type: "text", text: e.message }], isError: true }; }
    },
  });
  pi.registerCommand("mission", {
    description: "Inspect or operate a mission: /mission list or /mission attach|start|status|steps REPO/SLUG",
    handler: async (args, ctx) => {
      const [action = "list", handle] = args.trim().split(/\s+/).filter(Boolean);
      if (!["list", "attach", "start", "status", "steps"].includes(action)) {
        ctx.ui.notify("Use /mission list or /mission attach|start|status|steps REPO/SLUG", "warning");
        return;
      }
      try {
        const result = await bridge.action(ctx, { action, handle });
        await badge(ctx);
        if (ctx.mode === "tui") {
          const expanded = ctx.ui.getToolsExpanded();
          const view = missionResult({ action, handle }, { details: result }, false, expanded);
          const title = [view.mark, "mission", action, view.handle || handle, view.step].filter(Boolean).join(" ");
          const lines = [`${title}  ${view.text}`, ...view.details.map(({ label, body }) => `${label}  ${body}`)];
          if (expanded && !view.details.length) lines.push(JSON.stringify(result, null, 2));
          ctx.ui.notify(lines.join("\n"), view.mark === "×" ? "error" : ["?", "!"].includes(view.mark) ? "warning" : "info");
        } else ctx.ui.notify(JSON.stringify(result, null, 2), "info");
      }
      catch (e: any) { ctx.ui.notify(e.message, "error"); }
    },
  });
  pi.registerCommand("missions", {
    description: "Open Holotable in a Rex block of its own",
    handler: async (_args, ctx) => {
      try { ctx.ui.notify("Holotable opened in " + (await bridge.openDesk()) + ".", "info"); }
      catch (e: any) { ctx.ui.notify("Holotable needs a Rex block: " + e.message, "warning"); }
    },
  });
}
