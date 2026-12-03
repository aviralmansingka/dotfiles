# nvim headless test suite

## Purpose

This suite runs the Neovim config code with no editor UI. It catches
regressions that parse checks miss. Each case loads the WORKTREE copy of
the config, never a stowed `~/.config/nvim` copy. It starts no plugin
manager, opens no network socket, and runs no live tmux or Rex process.

## What the suite covers

- agent mux seam: a `$REX_BLOCK` beside another Rex marker selects Rex.
- Rex adapter (`rex_agent_send_spec`): `rex.run` argv/decode/failure,
  same-window pi block before the session fallback, send then Enter (a
  failed send never presses Enter), bracketed paste, and the send path's
  fallback when no agent is found.
- ask/cli: the `pi` argv contract and the result shape.
- markdown_ansi: SGR parser, atomic rejects, decode/encode round trip.
- obsidian: DST date math on a frozen clock; first-Log heading rule.
- workspace: tab binding, buffer membership, snapshot/restore round trip.
- mermaid_render: the real fence walk and the real width formula.
- config/indent: stance table, untouched filetypes, reload idempotency.
- autoread: a clean buffer reloads after an outside write; a modified
  buffer, a special buffer, and a nameless buffer stay as they are.
- octo keys: no `group=` entries, all `<leader>O*` present, deletions.
- project patterns: `.git` in, `BUILD.bazel` out.
- python and mason pins: basedpyright in, pyright out.
- go spec: `GOPACKAGESDRIVER` env respect, idempotent post-merge hook.

## How to run

Run `scripts/test-nvim-headless.sh` from the repository root. The script
finds nvim on `PATH`. It runs each case with
`nvim --headless -u NONE`. It runs the wired `nvim/tests/rex_agent_send_spec.lua`
and `nvim/tests/sidekick_ask_cli_spec.lua`, then globs
`nvim/tests/ci/*_spec.lua`, so a new case file runs with no list change. `obsidian_spec` runs twice: once
for `America/New_York` and once for `UTC`, because `os.date` cannot
switch time zones inside one process. Each case must print `PASS` and
exit zero. nvim exits zero even when a lua chunk fails, so the script
also requires the `PASS` mark.

## Runtime and SLA

The whole suite finishes in under 1 s on this host. The SLA is 60 s for
the whole entry and 30 s per case. Every case stays deterministic:
frozen clocks, pinned `TZ`, no `vim.wait`, no sleep above 10 ms. Run the
entry twice before you merge. Both runs must show the same result.

## Coverage result

Lua has no c8, so this table is the inventory. "Part" means the suite
runs the export through a stub boundary or an indirect call.

| Module | Covered | Not covered |
|---|---|---|
| agent mux / rex / send | `kind`, `backend`, `run`, resolve, deliver, `send` | live Rex (stubbed through `rex.run`) |
| ask/cli | `spawn` | — |
| markdown_ansi | `parse`, `decode`, `encode`, `setup` | — |
| obsidian | all exports | — |
| workspace | all exports | multi-buffer `cycle` |
| mermaid_render | `render_float`, `foldexpr` | `foldtext`, `setup_inline` |
| indent | whole file behavior | — |
| plugin specs | tables under test | `go` opts `root_dir` |

## Known gaps

These surfaces stay out of the fast lane:

- `term_paste_tilde_spec.lua` needs a real PTY. It stays Tier 2.
- `lazygit_cwd_spec.lua` runs offline, but this entry does not own it.
  Wire it in a later PR.
- `mermaid_render.setup_inline` reads `stdpath("config")`, which points
  at the stowed copy under `-u NONE`. A case would test the wrong tree,
  so it stays out.
