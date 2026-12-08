# CI tests — overview and index

This directory holds one `/simple` doc per test domain. This file is the
index: what exists, what it covers, how to run everything, and the rules the
suites follow. Source of record for the CI design: `.github/workflows/ci.yml`
and `docs/ci-test-surfaces.md` (the plan). Landed-fix and issue tracker:
`docs/code-enhancements-from-testing.md`.

## Per-component coverage

pi agent extensions (job `pi-tests`, gated on `pi/**` + `agents/**`):

| Domain | Suite | Coverage | Runtime |
|---|---|---|---|
| Renderer core | tool-call-renderer-public.test.mjs (+ usage, thinking-title, web-fetch, web-search) | see docs/ci-tests/renderer.md | 2.5 s |
| Python tool | python.test.mjs | see docs/ci-tests/python-tool.md | 2.35 s |
| Call shape (title comment, relative edit path) | call-shape.test.mjs | tool_call guard: 7 blocked shapes, 6 allowed, edit paths | 0.1 s |
| Subagents + editor | interactive-subagents.test.mjs, nvim-open.test.mjs | see docs/ci-tests/subagents.md | 1.1 s |
| User input | user-input/** (10 files) + quiz/explain/ask | see docs/ci-tests/user-input.md | 0.48 s |
| Lesson journal | md-log / lesson / focus-buffer tests | see docs/ci-tests/journal.md | 3.1 s |
| Practice (problem / conclude) | practice.test.mjs | see docs/ci-tests/practice.md | 0.05 s |
| Mermaid v2 | mermaid.test.mjs | see docs/ci-tests/mermaid.md | 0.44 s |
| Tuicr | tuicr.test.mjs | see docs/ci-tests/tuicr.md | 1.7 s |
| Telegram daemon | pi/bin unittest (155 cases) | see docs/ci-tests/telegram.md | 1.1 s |
| Loader | scripts/test-extension-loader.mjs | 26 factories + 23 nested + settings entries | 0.2 s |
| OpenGateway provider | opengateway.test.mjs | provider registration + model metadata | 0.13 s |
| Missions | missions/missions.test.mjs + scripts/test-missions.sh | see docs/ci-tests/missions.md | under 30 s warm |

Neovim (job `nvim-tests`, gated on `nvim/**`): offline headless harness
(`nvim/.config/nvim/tests/ci/`) + eleven entries `scripts/test-nvim-*.sh`;
33 specs green in ~0.74 s. Domains: octo, dap-eval, markdown/mermaid/links,
plugin-configs, ui-shape, picker-actions, ask-pipeline, workspaces,
autoread, send-orchestration, base suite. Coverage is inventory-based: every
behavior-relevant export is exercised or listed as a gap in its doc.

Scripts, configs, infra (job `scripts-tests` + `ops-tests` + `nix-tests`):

| Component | Entry | Checks | Runtime |
|---|---|---|---|
| zsh layer | test-zsh.sh | 25 | 1.4 s |
| tmux + ghostty + terminfo | test-tmux.sh, test-ghostty.sh | 17 + 11 | 0.36 s |
| Config lint (starship, aerospace, git) | test-config-lint.py | 8, 5 files | 0.06 s |
| install.sh (static: lint, nvim root, dotLink coverage, guards) | test-install-smoke.sh | 21 | 0.2 s |
| Repo config (skills frontmatter, dotLink parity, gh-dash, settings, Brewfile) | test-repo-config.py | 10 | 0.20 s |
| Repo parity (skills store, docs accuracy) | test-repo-parity.py | 3 suites | 0.37 s |
| Terraform invariants | test-terraform.sh | 18 (20 w/ TF_VALIDATE=1) | 0.1–22 s |
| systemd + launchd units | test-service-units.py | 47 | ~0.5 s |
| CI meta (structure, routing, gate matching, discovery) | test-ci-self.mjs | 20 synthetic gate cases | — |
| Merge queue submit helper | test-gh-dash-enqueue-pr.sh | 8, fake gh boundary | 0.1 s |
| Worktree pi runner | test-pi-dev.sh | 19, fake pi on PATH, no live session | 0.9 s |
| pi-mcp-adapter OAuth patch | test-pi-mcp-adapter-patch.mjs | 7, fixture excerpt + temp agent dirs, no live session | 0.4 s |
| Playwright MCP wrapper and agent MCP merge (argv, headless rule, CHROME_PATH guard; ~/.claude.json and ~/.codex/config.toml merge) | test-playwright-mcp.sh | 33, stub npx/uname + temp HOMEs | 0.6 s |
| rataflow-view + visualize/artifact skills | test-rataflow.py | 9 offline + 16 cargo (opt-in) | 0.05 s |
| justfile build recipes | test-just-build.py | see docs/ci-tests/just-build.md | 0.02 s |
| justfile switch recipes | test-just-switch.sh | see docs/ci-tests/just-switch.md | 0.2 s |
| Host bootstrap (Nix, profile file, first switch, `approle` unwrap) | test-bootstrap.sh | see docs/ci-tests/bootstrap.md | 0.2 s |
| Fleet secrets (sops) | test-sops-secrets.py | see docs/ci-tests/sops-secrets.md | 0.07 s |
| Nix layers (core: every output's drvPath, Mac included; core host-free; core ⊆ every output; layers; fleet: Rex only, no secret, no CUDA; pi: one nix/packages/pi, settings copied; links: live/pinned dotLinks, link sets, web-fetch node_modules, GitHub SSH rewrite live-only; browser: CHROME_PATH per output, core browser-free, playwright-mcp) | test-nix-layers.sh (job `nix-tests`, which also runs `nix-profile-dump --check`) | see docs/ci-tests/nix-layers.md | ~20 s warm |
| OpenBao listeners + tailnet Serve + unseal on every server start | test-openbao-listeners.py | see docs/ci-tests/openbao-listeners.md (SKIPs without Nix) | ~4 s warm |
| OpenBao unseal after a server restart, against a real server (S06) | test-openbao-unseal.sh | see docs/ci-tests/openbao-unseal.md (SKIPs without bao) | ~45 s |
| OpenBao per-host AppRoles + bao-rotate | test-bao-hosts.sh | see docs/ci-tests/bao-hosts.md (SKIPs without bao) | ~8 s |
| Fleet host OpenBao identity: service-policy attacks, fixed `fleet-host` policy, host unwrap (S05) | test-bao-fleet.sh | see docs/ci-tests/bao-fleet.md (SKIPs without bao) | ~3 s |
| bao-exec (one KV entry into one command) | test-bao-exec.sh | see docs/ci-tests/bao-exec.md (SKIPs without bao) | ~12 s |
| Homelab units on bao-exec (S04) | test-bao-units.py | see docs/ci-tests/bao-units.md (SKIPs without Nix) | ~20 s cold, ~2 s warm |
| SemiAnalysis cookie source | test-semianalysis-sync.py | see docs/ci-tests/semianalysis-sync.md | 0.1 s |
| quicknote CLI + Rex chord | test-quicknote.sh | see docs/ci-tests/quicknote.md | 2 s warm |
| Rex review layer + chord | test-rex-review.sh | see docs/ci-tests/rex-review.md | under 0.1 s |
| tasktrace collector + waterfall | test-tasktrace.py | see docs/ci-tests/tasktrace.md | ~10 s (pytest suite included) |

Existing wired suites (pre-wave): auto-git-sync, gh-dash-open-pr,
pi-live-config, pi-hidden-thinking. The merge-queue helper joins them; its
flow is `docs/merge-queue.md`.

## Totals

82 discovered tests. Local serial run ≈ 44 s; CI critical path ≈ 2–3 min
(setup dominates) — inside the 5-minute SLA. Two consecutive full rounds
showed zero flakes.

## How to run

Local replication of the CI environment:

```sh
npm install --prefix /tmp/ci-jiti jiti@2 typebox@1.3.27
export JITI_PATH=/tmp/ci-jiti/node_modules/jiti/lib/jiti.cjs \
       NODE_PATH=/tmp/ci-jiti/node_modules
```

- Everything CI runs: read the step scripts in `.github/workflows/ci.yml`
  (the lint job also runs `node scripts/test-ci-self.mjs`).
- One extension suite: `node pi/.pi/agent/extensions/<name>.test.mjs`.
- One scripts entry: `bash|python3|node scripts/test-<name>.*`.
- Terraform validate (network-gated, opt-in): `TF_VALIDATE=1
  STRICT=1 scripts/test-terraform.sh`.

## Rules every suite follows

- Offline, deterministic, hermetic: no network, no live tmux/nvim
  server, no `$HOME` mutation, no sleeps over 100 ms, fake binaries on PATH
  before import, env saved and restored in `finally`.
- Behavior assertions only — never source-text greps.
- SLA: each test file under 5 s; each entry under 30–60 s; the whole CI
  under 5 min. Every CI invocation is wrapped in `timeout 120`.
- Dual mode: a missing tool means SKIP with a message by default (local),
  and FAIL under `STRICT=1` (CI).
- Self-wiring: a new `scripts/test-*` entry declares `# Paths: <globs>`
  (or `// Paths:` for .mjs) and the changes job routes those paths to the
  job that runs it. No hand-written test lists anywhere.
- Tier 2 (live environment, never in CI) is recorded in
  `scripts/ci-tier2-exclusions.txt`: osc52, hidden-thinking-render.
  The mermaid corpus
  (`mermaid.corpus.mjs`) is a pre-merge local gate, not CI.
- Every domain doc follows the `/simple` style with the sections Purpose /
  Overview / What the suite covers / How to run / Runtime and SLA /
  Coverage result / Known gaps.

## Index of domain docs

bao-exec · bao-fleet · bao-hosts · bao-units · ci-meta · config-lint · install-smoke · journal · just-build · mermaid · nvim ·
nvim-ask · nvim-autoread · nvim-dap · nvim-markdown · nvim-octo · nvim-picker ·
nvim-plugin-configs · nvim-send · nvim-ui-shape · nvim-workspaces · nix-layers · openbao-listeners · openbao-unseal · ops ·
pi-dev · pi-mcp-adapter-patch · playwright-mcp · practice · python-tool · rataflow · renderer · repo-config · repo-parity ·
semianalysis-sync ·
sops-secrets · subagents · tasktrace · telegram · terminal · tuicr ·
user-input · zsh
