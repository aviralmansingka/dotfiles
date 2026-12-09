# Repository Agent Instructions

CI (`.github/workflows/ci.yml`) enforces the mechanical rules: Python packaging, extension loading,
skill frontmatter, test discovery. This file holds only what no check can catch.

- A Git repository owns one Rex session; every worktree is a tab inside it, never a session of its
  own. Reuse an existing worktree tab instead of starting a second session for it.
- Tests never launch live pi, nvim, or tmux sessions: fake the binary on `PATH` instead.
- Register a rarely used tool with `exposure: "deferred"` and name it in the subagent profiles
  that need it; captains reach it through `tool_search`.
- terminal-browser: a resize can multiply page zoom up to 500% (#618), so do not open a page in
  a new split yet. Keep `TERMINAL_BROWSER_FPS` unset everywhere (upstream issue #102).
- Closeout: once a PR's `CI result` check is green, add the `queue` label (`M` in gh-dash) before
  reporting. Mergify squash-merges it; `docs/merge-queue.md` has the details.
- Do not write docs or code comments; names, types, and tests carry the meaning. `# Paths:`
  headers and lint directives are wiring, not comments.
- `docs/adr/decisions.md` holds the why behind the code, by area. Read the section you are about
  to change; record a new or changed decision there in the same PR.
- Runbooks for manual work live in `docs/` (secrets, provisioning, EC2 bring-up, nix profiles,
  merge queue, CUDA LSP, pi live config). Edit one only when its procedure changes.

Keep this file under 2 KB. Before adding a line, try to make it a test or lint instead.
