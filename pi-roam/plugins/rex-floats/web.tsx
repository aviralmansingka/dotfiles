import { defineFacet, Translations } from "@earendil-works/pi-roam/v1";
import {
  type Command, command, CommandScope, plugin, SmartToyIcon, useCommand, useMessages, useRegistry,
} from "@earendil-works/pi-roam/v1/web";
import { usePaneConversations } from "@earendil-works/pi-roam/v1/web/sessions";
import { SubagentPane } from "@earendil-works/pi-roam/v1/web/subagents";
import { type SessionPartProps, SessionParts, sidePart } from "@earendil-works/pi-roam/v1/web/transcript";
import { useLayoutEffect, useRef, useState } from "react";
import { cycle } from "./cycle.ts";
import { floats } from "./plugin.ts";

const messages = floats.messages({ en: {
  next: "Show next floating subagent",
  previous: "Show previous floating subagent",
  toggle: "Minimize or restore floating subagent",
  hide: "Minimize all floating subagents",
  float: "Float selected subagent",
  minimize: "Minimize",
} });

function action(name: "next" | "previous" | "toggle" | "hide" | "float", key: string): Command {
  const cycling = name === "next" || name === "previous";
  return {
    id: floats.id(name), title: messages.message(name), icon: SmartToyIcon,
    keys: cycling ? [{ key, platform: "mac" }] : [key],
    ...(cycling && { repeats: true as const }),
  };
}

const next = action("next", "mod+shift+j");
const previous = action("previous", "mod+shift+k");
const toggle = action("toggle", "ctrl+a m");
const hide = action("hide", "ctrl+a shift+m");
const float = action("float", "ctrl+a f");

function FloatCommands({ session, conversation }: SessionPartProps) {
  const { t } = useMessages(messages);
  const parts = useRegistry(SessionParts);
  const pane = parts?.find(part => part.part === SubagentPane.part);
  const list = usePaneConversations(session);
  const agents = list.kind === "ready" ? list.conversations.filter(row => row.kind === "subagent") : [];
  const ids = agents.map(row => row.conversation);
  type Id = typeof ids[number];
  const [shown, show] = useState<Id>();
  const last = useRef<Id>(undefined);
  const dialog = useRef<HTMLDialogElement>(null);
  const current = agents.find(row => row.conversation === shown);
  const available = pane?.slot === "side" && ids.length > 0;
  const minimize = () => show(undefined);
  useCommand(next, available ? () => show(cycle(ids, shown, 1)) : undefined);
  useCommand(previous, available ? () => show(cycle(ids, shown, -1)) : undefined);
  useCommand(toggle, available ? () => show(current ? undefined : ids.find(id => id === last.current) ?? ids[0]) : undefined);
  useCommand(hide, current ? minimize : undefined);
  useCommand(float, available ? () => {
    const selected = document.activeElement?.closest("[data-subagents-pane]")?.getAttribute("data-subagents-pane");
    show(ids.find(id => id === selected) ?? current?.conversation ?? ids[0]);
  } : undefined);

  const active = current?.conversation;
  useLayoutEffect(() => {
    if (!dialog.current || !active) return;
    last.current = active;
    const before = document.activeElement;
    dialog.current.focus();
    return () => { if (before instanceof HTMLElement) before.focus(); };
  }, [active]);

  if (!current || pane?.slot !== "side") return null;
  const Pane = pane.component;
  return (
    <dialog ref={dialog} open tabIndex={-1} aria-label={current.name} style={{
      position: "fixed", inset: 0, margin: "auto", width: "min(88vw, 64rem)", height: "80dvh",
      display: "flex", flexDirection: "column", border: "1px solid GrayText", borderRadius: "1rem",
      boxShadow: "0 1rem 5rem #0006", zIndex: 50, overflow: "hidden",
    }}>
      <header style={{ display: "flex", alignItems: "center", justifyContent: "space-between" }}>
        <strong>{current.name} · {agents.indexOf(current) + 1}/{agents.length}</strong>
        <button type="button" onClick={minimize}>{t("minimize")}</button>
      </header>
      <CommandScope>
        <Pane key={current.conversation} session={session} conversation={conversation}
          piece={pane.pieceOf(current.conversation)} onPiece={() => {}} />
      </CommandScope>
    </dialog>
  );
}

export default defineFacet((_host, self) => {
  for (const item of [next, previous, toggle, hide, float]) command(self, item);
  self.contribute(Translations, messages.translations);
  self.contribute(SessionParts, [sidePart({
    token: plugin("aviral.rex-floats").sidePart<undefined>("float-commands"),
    title: messages.message("float"), icon: SmartToyIcon, opens: "open",
    component: () => null, commands: FloatCommands,
  })]);
});
