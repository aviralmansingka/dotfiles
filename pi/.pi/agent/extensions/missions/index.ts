import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { CommanderInbox, MissionBridge, missionToolBlock, trackingFailureBlock } from "./core.mjs";

export default function missions(pi: ExtensionAPI, options = {}) {
  const bridge = new MissionBridge(options);
  let live: any = null;
  const inbox = new CommanderInbox({
    vault: bridge.vault, env: bridge.env,
    run: (bin: string, args: string[], opts: any) => bridge.run(bin, args, opts),
    send: (message: any, opts: any) => pi.sendMessage(message, opts),
  });
  const deliverAsks = async () => {
    if (!live || bridge.hint || bridge.env.PI_SUBAGENT_NAME || bridge.env.MISSION_SORTIE) return;
    if (!live.isIdle() || live.hasPendingMessages()) return;
    try { await inbox.drain(live.sessionManager.getSessionId()); }
    catch (e: any) { bridge.error = e.message; }
  };
  const guarded = (fn: Function) => async (event: any, ctx: any) => {
    try { await fn(event, ctx); }
    catch (e: any) { bridge.error = e.message; ctx.ui.notify("Mission tracking: " + e.message, "warning"); }
  };
  const badge = async (ctx: any, record?: any) => {
    if (!bridge.hint) {
      ctx.ui.setStatus?.("mission", record ? `${record.handle} · ${record.state?.status || "unknown"}` : undefined);
      return;
    }
    const c = await bridge.current(ctx);
    ctx.ui.setStatus?.("mission", `${bridge.hint.handle} · ${c?.attempt?.step || c?.record.state.status}`);
  };
  pi.on("session_start", guarded(async (_e: any, ctx: any) => {
    live = ctx;
    inbox.reset();
    await bridge.restore(ctx);
    if (bridge.hint) await bridge.record(ctx, {type:"session-start",summary:"Pi session bound to the mission run"});
    await badge(ctx);
  }));
  pi.on("session_before_switch", guarded(async (_e: any, ctx: any) => { await bridge.record(ctx, { type: "session-end", summary: "Session switch; ownership preserved for resume" }); }));
  pi.on("session_shutdown", guarded(async (_e: any, ctx: any) => { clearInterval(askTimer); live = null; await bridge.record(ctx, { type: "session-end", summary: "Session shutdown; preserve transcript and owner" }); }));
  pi.on("before_agent_start", async (_e, ctx) => {
    bridge.lastOutcome = undefined;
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
  const askTimer = setInterval(() => { void deliverAsks(); }, 5000);
  (askTimer as any)?.unref?.();
  pi.on("agent_end", guarded(async (event: any, ctx: any) => { await bridge.end(ctx, event); await badge(ctx); }));
  pi.on("agent_before_settle", (event) => { bridge.lastOutcome = event.outcome; });
  pi.on("agent_settled", guarded(async (event: any, ctx: any) => {
    await bridge.settled(ctx, { ...event, outcome: bridge.lastOutcome });
    await badge(ctx);
    void deliverAsks();
  }));
  pi.on("tool_execution_start", guarded(async (e: any, ctx: any) => { await bridge.record(ctx, { type: "tool-start", tool: e.toolName, summary: "Tool call " + e.toolCallId }); }));
  pi.on("tool_execution_end", guarded(async (e: any, ctx: any) => { await bridge.record(ctx, { type: "tool-end", tool: e.toolName, summary: "Tool call " + e.toolCallId + (e.isError ? " failed" : " ended") }); }));
  pi.on("message_end", guarded(async (event: any, ctx: any) => { await bridge.report(ctx, event?.message); }));

  pi.registerTool({
    name: "mission", label: "Mission", exposure: "deferred",
    description: "Define and inspect vault missions, start a captain, or report and verify an owned step through the mission CLI.",
    parameters: Type.Object({
      action: Type.Union(["list", "define", "steps", "edit", "status", "start", "attach", "run", "open", "ask", "progress", "judge", "verify", "finish", "fail", "retry"].map(v => Type.Literal(v))),
      handle: Type.Optional(Type.String()), repo: Type.Optional(Type.String()), title: Type.Optional(Type.String()), goal: Type.Optional(Type.String()),
      kind: Type.Optional(Type.Union([Type.Literal("research"), Type.Literal("implementation")])), steps: Type.Optional(Type.Array(Type.String())),
      step: Type.Optional(Type.String()), instructions: Type.Optional(Type.String()), acceptance: Type.Optional(Type.String()),
      checks: Type.Optional(Type.Array(Type.String())), agent: Type.Optional(Type.String()),
      brief: Type.Optional(Type.String()), note: Type.Optional(Type.String()), revision: Type.Optional(Type.Integer()),
      record: Type.Optional(Type.Boolean()), text: Type.Optional(Type.String()),
      status: Type.Optional(Type.Union(["working", "blocked", "needs-input", "ready"].map(v => Type.Literal(v)))),
      summary: Type.Optional(Type.String()), next: Type.Optional(Type.String()), blocker: Type.Optional(Type.String()),
      actor: Type.Optional(Type.String()),
      evidence: Type.Optional(Type.Array(Type.String())), event_id: Type.Optional(Type.String()),
    }),
    async execute(id, p, _signal, _update, ctx) {
      try {
        const result = await bridge.action(ctx, p, id);
        await badge(ctx);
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
      try { const result = await bridge.action(ctx, { action, handle }); await badge(ctx); ctx.ui.notify(JSON.stringify(result, null, 2), "info"); }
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
