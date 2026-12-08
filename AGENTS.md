# Repository Agent Instructions

CI (`.github/workflows/ci.yml`) enforces the mechanical rules: Python packaging, extension loading,
tool-call shape, skill frontmatter, test discovery. This file holds only what no check can catch.

- A Git repository owns one Rex session; every worktree is a tab inside it, never a session of its
  own. Reuse an existing worktree tab instead of starting a second session for it.
- Tests never launch live pi, nvim, or tmux sessions: fake the binary on `PATH` instead.
- Register a rarely used tool with `exposure: "deferred"` and name it in the subagent profiles
  that need it; captains reach it through `tool_search`.
- terminal-browser: a resize can multiply page zoom up to 500% (#618), so do not open a page in
  a new split yet. Keep `TERMINAL_BROWSER_FPS` unset everywhere (upstream issue #102).
- Closeout: once a PR's `CI result` check is green, add the `queue` label (`M` in gh-dash) before
  reporting. Mergify squash-merges it; `docs/merge-queue.md` has the details.
- Component runbooks own their own rules: `ops/pi-stt/README.md`, `docs/neovim-cuda-lsp.md`,
  `docs/nix-profiles.md` (agent browser), `docs/ci-tests/README.md`.

Keep this file under 2 KB. Before adding a line, try to make it a test or lint instead.
