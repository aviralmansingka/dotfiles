# playwright-mcp — CI test suite

## Purpose

Every agent on every host drives one browser: the one `CHROME_PATH` names
(nixpkgs chromium on Linux, the Google Chrome app on the Mac;
`docs/nix-profiles.md`, "Agent browser"). Claude Code and Codex reach it
through the Playwright MCP server, started by the `playwright-mcp` wrapper
(`scripts/playwright-mcp`). The two CLIs' configs get the server from
`agent-mcp/` through `scripts/agent-mcp-merge`, which the Home Manager
activation runs on every switch.

This suite proves both scripts offline. Does the wrapper start the pinned
server on `CHROME_PATH`, headless exactly when there is no display, and refuse
to start without a browser? Does the merge add the server to
`~/.claude.json` and `~/.codex/config.toml` without touching anything else in
them?

## Overview

`scripts/test-playwright-mcp.sh` runs the wrapper with a stub `npx` (it
records its argv) and a stub `uname` (Linux or Darwin) in a clean
environment. It runs the merge against temp HOMEs. Nothing is fetched,
launched or written outside a temp directory.

The headless rule lives in the wrapper, because a config file cannot branch:
`PLAYWRIGHT_MCP_HEADLESS=1` or `0` forces it; otherwise Linux is headless when
neither `DISPLAY` nor `WAYLAND_DISPLAY` is set, and macOS is headed.

## What the suite covers

- **(W1) argv.** `npx -y @playwright/mcp@<pinned> --executable-path
  "$CHROME_PATH" --isolated`, then any extra argument. A path with a space
  stays one argument.
- **(W2) headless.** Linux without a display gets `--headless`; with
  `DISPLAY` or `WAYLAND_DISPLAY` it does not; macOS does not;
  `PLAYWRIGHT_MCP_HEADLESS=1` and `=0` override both ways; any other value is
  refused.
- **(W3) no browser.** `CHROME_PATH` unset, empty, missing, not executable or
  a directory: exit 1 with a message naming `CHROME_PATH`, and `npx` never
  runs (Playwright never downloads a browser of its own).
- **(W4) pin.** The server version is an exact `x.y.z`.
- **(M1) fresh HOME.** Both files are created, holding only `agent-mcp/`'s
  servers, mode 0600.
- **(M2) Claude Code.** Every other key and server in `~/.claude.json` stays;
  a stale `playwright` entry is replaced; the file keeps its mode.
- **(M3) Codex.** Every other line of `config.toml` stays; the managed block
  (between the `# BEGIN dotfiles agent-mcp` and `# END dotfiles agent-mcp`
  lines) is replaced in place, so there is one `[mcp_servers.playwright]`.
- **(M4) idempotent.** A second run leaves both files byte-identical and
  says `unchanged`.
- **(M5) hands off.** A `~/.claude.json` that is not a JSON object, or a
  `config.toml` that declares `[mcp_servers.playwright]` itself, is left
  byte-identical with a warning and exit 0; no temp file is left; a bad
  invocation exits 1.
- **(M6) TOML.** The merged `config.toml` parses with Python's `tomllib`
  (skipped when there is no python3 3.11+).
- **(M7) configs.** `agent-mcp/claude.json` and `agent-mcp/codex.toml` both
  run `playwright-mcp`.

The Nix side (every output installs the wrapper and the activation, core
carries no browser, each output's `CHROME_PATH`) is `scripts/test-nix-layers.sh
browser` (docs/ci-tests/nix-layers.md). The Pi chrome tool's own browser
choice is `pi/.pi/agent/extensions/chrome/cdp.test.mjs`: `CHROME_PATH` wins
over the fixed path list when it exists, and a missing one falls back to the
list (CI's Pi job runs it with the other `*.test.mjs`; `node --test
pi/.pi/agent/extensions/chrome/` runs it too).

## How to run

    scripts/test-playwright-mcp.sh

It needs `bash` and `jq`; `python3` 3.11+ adds the TOML parse. CI runs it in
the scripts job, gated by its `# Paths:` header.

## Runtime and SLA

About 0.6 s. The deadline is 120 s.

## Coverage result

33/33 pass: 2 for (W1), 9 for (W2), 5 for (W3), 1 for (W4), 3 for (M1), 2
for (M2), 1 for (M3), 2 for (M4), 4 for (M5), 2 for (M6), 2 for (M7).

## Known gaps

- Nothing here starts a browser or the real server: whether `@playwright/mcp`
  opens a page on this `CHROME_PATH` is a live check on each host.
- The merge runs only at a switch. A CLI that rewrites its config between
  switches with the server removed keeps it removed until the next switch.
- The Codex check for an owner-declared server reads table headers only; an
  inline `mcp_servers = { playwright = … }` table is not detected.
