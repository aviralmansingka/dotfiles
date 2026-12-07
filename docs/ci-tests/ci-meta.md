# CI meta layer

## Purpose

This document explains the CI workflow, `.github/workflows/ci.yml`.

## CI structure and path gating

- `changes` — diffs against the merge base; writes area outputs.
- `lint` — always runs: syntax sweeps plus the CI self-check.
- `pi-tests` — runs only when files under `pi/` or `agents/` change.
- `nvim-tests` — runs only when `nvim/` or `scripts/test-nvim-*` changes.
- `scripts-tests` — runs only when `scripts/`, `systemd/`, `launchd/`,
  `gh-dash/`, a root config, or a declared path changes.
- `ops-tests` — runs only when files under `ops/` change.
- `nix-tests` — runs only when `nix/`, `flake.nix`, `flake.lock`,
  `tests/nix-baseline/`, `tests/stubs/`, `scripts/nix-profile-dump`, or a
  path `scripts/test-nix-layers.sh` declares changes.
- `result` — always reports, with `if: !cancelled()`. Make it the
  required check; a skipped area job does not fail it, a failed one does.

A `ci.yml` change starts every area job; an undeclared `*.md` change
starts none (declared paths beat the strip; no trigger filter, PR #175).

The workflow triggers on `push` (main), `pull_request` (main), and
`merge_group`. The last one is load-bearing: a merge-queue entry runs on
the synthetic `gh-readonly-queue/main/pr-<n>` commit, and the required
`CI result` check must report on that ref or the entry waits until the
queue times out. The `changes` job reads `merge_group.base_sha` as its
diff base, because a queue entry has an empty `base_ref` and a null
`before`. `scripts/test-ci-self.mjs` guards the trigger. Queue behavior
and the one-time activation: `docs/merge-queue.md`.

## Discovery and exclusions

CI discovers test files with `git ls-files` globs, never a written list
(PRs #227, #257, #279: hand lists drift; tests go missing silently).

- `pi-tests`: `pi/.pi/agent/extensions/**` and `agents/**` filtered to
  `*.test.mjs`, plus `pi/bin` `test_*.py` via unittest; installs `uv`,
  `lua5.4`, and jiti+typebox on step env.
- `scripts-tests`: `scripts/test-*`, minus routed files; the suffix
  picks the runner — `.mjs` node, `.sh` bash, `.py` python3.
- `nvim-tests`: every `scripts/test-nvim-*.sh`, plus a headless `-u`
  `NONE` spec loop over the top-level specs in
  `nvim/.config/nvim/tests/`. The job builds a pinned treesitter go
  parser (`dap_eval_spec` parses go; runners ship no parser).
- `ops-tests`: `scripts/test-terraform*` with `STRICT=1` (terraform from
  `hashicorp/setup-terraform`); `TF_VALIDATE=1` stays off (it downloads
  providers).
- `nix-tests`: installs Nix with flakes (`cachix/install-nix-action`) and
  uv, runs `scripts/nix-profile-dump --check tests/nix-baseline`, then
  every `scripts/test-nix-layers*` with `STRICT=1`. Evaluation only;
  nothing is built.

Self-wiring path headers: an entry declares its trigger paths in a
`# Paths:` header (`// Paths:` for `.mjs` entries). The `changes` job
harvests every header into the gate of the job that runs the entry; the
self-check proves it with a synthetic `zsh/**` diff against the real
gate logic.

Live-environment tests stay out of CI via the exclusion table
`scripts/ci-tier2-exclusions.txt` (osc52, PTY render, tmux focus, the
sidekick-dependent mapping spec). The self-check fails on stale entries,
hand-listed tests, dropped routing, or a trigger `paths:` filter.

`scripts/test-extension-loader.mjs` is the loader smoke: it jiti-imports
every `.ts` under `pi/.pi/agent/extensions/` (never `.mjs` modules),
asserts each top-level file exports a default factory (PR #230 class),
checks `settings.json` entries, and bootstraps jiti without env.

## How to run locally

```sh
npm install --prefix /tmp/meta-jiti jiti@2 typebox@1.3.27
export JITI_PATH=/tmp/meta-jiti/node_modules/jiti/lib/jiti.cjs
export NODE_PATH=/tmp/meta-jiti/node_modules
node scripts/test-ci-self.mjs   # self-check
```

## Runtime and SLA

Local timings, serial: `pi-tests` 30 s, `nvim-tests` 10 s, `scripts-tests`
6 s, `lint` 2 s, `ops` 0.1 s — 49 s total. GitHub runs jobs in parallel:
expect 2-3 minutes end to end (target: 5 or less); timeouts make hangs red.

## Known gaps

- apt neovim on noble is 0.9.5 (tree-sitter 0.20.8, parser ABI 14):
  never use it for the nvim lane; the nvim and pi jobs install a
  pinned official tarball (v0.12.6).
- `nvim-tests` runs only the no-plugin specs (`verify-nvim` needs the
  full set); `mermaid.corpus.mjs` needs real binaries — both stay local.
- Many agents share this worktree; tests go red mid-edit and green
  again — a clean checkout tells regressions from WIP.
