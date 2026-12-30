import { defineFacet } from "@earendil-works/pi-roam/v1";
import { AgentConversation, SessionSpend } from "@earendil-works/pi-roam/v1/sessions";
import { type ConversationView, Popover, useHeld, usePopup } from "@earendil-works/pi-roam/v1/web";
import { composerPart, type ComposerButtonProps, type SessionPartProps } from "@earendil-works/pi-roam/v1/web/transcript";
import { useMemo } from "react";
import { usagePlugin } from "./plugin.ts";
import { type Ledger, summarize } from "./usage.ts";

const compact = new Intl.NumberFormat(undefined, { notation: "compact" });
const usd = new Intl.NumberFormat(undefined, { style: "currency", currency: "USD", maximumFractionDigits: 4 });

function Usage({ session, conversation }: SessionPartProps) {
  const popup = usePopup();
  const feed = useHeld(AgentConversation, { session, conversation }, ["view"]);
  const costs = useHeld(SessionSpend, { session }, ["spend"]);
  const view = feed.kind === "ready" ? feed.held.data.view as ConversationView : undefined;
  const ledger = view?.docs["pi.usage"] as unknown as Ledger | undefined;
  const usage = useMemo(() => ledger && summarize(ledger), [ledger]);
  const spend = costs.kind === "ready" ? costs.held.data.spend : null;
  const total = spend?.conversations.reduce((sum, agent) => sum + agent.costs.total, 0);
  const price = total === undefined ? "—" : usd.format(total);
  return (
    <Popover.Root popup={popup}>
      <Popover.Trigger style={{ fontSize: 12, cursor: "pointer", color: "inherit", fontVariantNumeric: "tabular-nums" }}>
        Usage · {usage ? compact.format(usage.tokens) : "—"} tokens · Session {price}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Positioner side="top" sideOffset={6}>
          <Popover.Popup>
            <div style={{ width: "min(24rem, 85vw)", padding: 12, maxHeight: "55vh", overflow: "auto", fontVariantNumeric: "tabular-nums" }}>
              <strong>Conversation · {usage?.tokens.toLocaleString() ?? "—"} tokens</strong>
              {usage && <>
                <p>Input {usage.input.toLocaleString()} · Output {usage.output.toLocaleString()}<br />
                  Cache read {usage.cacheRead.toLocaleString()} · Write {usage.cacheWrite.toLocaleString()}</p>
                <table style={{ width: "100%", textAlign: "right" }}>
                  <thead><tr><th style={{ textAlign: "left" }}>Model or tool</th><th>Tokens</th><th>Cost</th></tr></thead>
                  <tbody>{usage.rows.map(row => (
                    <tr key={`${row.kind}:${row.name}`}>
                      <td style={{ textAlign: "left", overflowWrap: "anywhere" }}>{row.kind === "Tool" && "Tool: "}{row.name}</td>
                      <td>{row.tokens.toLocaleString()}</td><td>{usd.format(row.cost)}</td>
                    </tr>
                  ))}</tbody>
                </table>
              </>}
              <hr />
              <strong>Session · {price}</strong>
              {spend?.conversations.map(agent => (
                <div key={agent.conversation} style={{ display: "flex", justifyContent: "space-between", gap: 8 }}>
                  <span style={{ overflowWrap: "anywhere" }}>{agent.conversation === spend.main ? "Main" : agent.name}</span>
                  <span>{usd.format(agent.costs.total)}</span>
                </div>
              ))}
            </div>
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}

function Footer({ where: { session, conversation } }: ComposerButtonProps) {
  return session === undefined || conversation === undefined ? null : <Usage session={session} conversation={conversation} />;
}

export default defineFacet((_host, self) => {
  composerPart(self, { slot: "below", part: usagePlugin.id("usage"), component: Footer });
});
