# interactive-subagents + nvim-open — CI test suite

## Purpose

This suite guards the subagent and editor lifecycle: the
`interactive-subagents/` extension and `nvim-open.ts`. Fake rex and tmux
binaries go on PATH before import, and `nvim-open.ts` reaches a
multiplexer only through an injectable exec seam. No test touches a live
multiplexer or editor.

## What the suite covers

- Surface dispatcher: `surface.ts` loads cleanly and re-exports every symbol
  index.ts imports.
- Initial prompt: encode/build round-trips; bad payloads throw (#216).
- Name registry: null prototype (`__proto__` safe); `-2`/`-3` chain;
  parallel-spawn reservations hold and release (#209).
- Exit polling: `.exit` sidecar decoding and an already-aborted signal.
- Runtime profiles: bundled defaults, project overrides win, bundled agents
  inherit the session model; every frontmatter key parses; an unknown agent
  resolves to nothing; a profile naming a nonexistent tool fails loudly at
  spawn with a clear error, before any surface is created (C30).
- S7: bundled agent profiles hold zero stale tool references (#243).
- index.ts `__test__` hooks: list rendering, the baseline renderer and
  `--tools` replay, result presentation, and the tab-close decision (clean
  auto-exit closes the tab; interactive, killed, failed, and stalled runs
  keep it; an auto-exit timeout closes it).
- Session core: fork and lineage-only seeds; ids resolve exact then prefix;
  last assistant message with error fallback; stats.
- S6 surface dispatch matrix: `REX_SESSION`+`REX_BLOCK` with rex on PATH →
  rex; `TMUX` with tmux on PATH → tmux; neither → a hint naming both; the
  tmux direction mapping and screen reader.
- tmux `closeTabForPane`: list-panes → kill-window, with a kill-pane fallback.
- Rex surface: selection and the nested-mux tie-break; session reuse and
  creation; cross-session block scoping; `closeTabForPane`; a long command
  under an interactive bash; `assertAdoptablePane` refuses the parent's own
  block and a block hosting a live agent.
- Rex routing: `PI_SUBAGENT_SESSION` (a session file) never routes a child,
  `PI_SUBAGENT_REX_SESSION` does, and the launch script carries that variable
  to a grandchild only when the caller had it.
- The mux gate is lazy: the surface follows the environment per call.
- nvim-open: the provenance log line and its path (`PI_NVIM_LAUNCH_LOG`);
  dotfiles checkout detection (`XDG_CONFIG_HOME` points at the checkout's
  nvim config); `openEditor` splits a Rex block beside the caller, else a
  tmux pane, each with an `nvim --listen` socket, else returns the manual
  command; relative paths resolve against cwd; registration is the deferred
  `nvim_open` tool plus `/nvim`, with no `session_shutdown` handler.

## How to run

    npm install --prefix /tmp/sub-jiti jiti@2 typebox@1.3.27
    export JITI_PATH=/tmp/sub-jiti/node_modules/jiti/lib/jiti.cjs NODE_PATH=/tmp/sub-jiti/node_modules
    node pi/.pi/agent/extensions/interactive-subagents.test.mjs
    node pi/.pi/agent/extensions/nvim-open.test.mjs

For coverage, install c8 (`npm install --prefix /tmp/sub-cov c8`), then from
`pi/.pi/agent/extensions` run c8 with `--reporter=text` and
`--include='interactive-subagents/pi-extension/subagents/**'`
`--include='nvim-open.ts'` over both test files in one shell command.

## Runtime and SLA

Keep each file under 5 s. Add no new wall-clock wait.

## Coverage result

No c8 figures have been recorded since the Herdr surface (`herdr.ts`) and
its tests were removed; rerun the command above to measure. Some modules
load twice (native and jiti); c8 merges the copies.

## Known gaps

- The readiness gate, the agent-gone end-to-end steer, orphaned-subagent
  adoption at session_start, and `subagent_message`'s live-orphan steer have
  no case here since their Herdr-staged tests were removed.
- `agents/.agents/skills/nvim/nvim-open.sh` has no test in this suite.
- c8 line numbers for jiti-loaded files are approximate; behavior tests are
  the source of truth.
