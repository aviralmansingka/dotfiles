---
description: Open a page in terminal-browser inside this tab
argument-hint: "<url or file>"
---
Open the page in terminal-browser, in this tab. Do not open a new window and do
not create a split.

The text after the command is: ${@:-the page discussed in this conversation}

- Run `tb-router "<url>"`. It resolves this tab from `REX_BLOCK`, reuses the
  browser already open here with `terminal-browser new-tab`, and pins the tab so
  later clicks land in the same place. A page that asks for a passkey goes to
  Chrome instead.
- Read `~/.local/state/tb-router/claims.log` and report the last line: the
  placement (`tab`, `layer`, `passkey-fallback`), the browser key, the window,
  and the page title from `terminal-browser ls`.
- When the log says `passkey-fallback`, continue in Chrome:
  `agent-browser --session <name> connect <port>`, then the usual `snapshot`,
  `click`, `fill`.
- Never call `terminal-browser open --split`, never open a split, and never let a
  page land in another window.
