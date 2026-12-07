# nix-common-core S06: A headless browser for every agent

Mission: `6_missions/dotfiles/nix-common-core` (vault). Branch: `mission/nix-common-core`.

## Changes

- **Linux layer** (`nix/modules/linux/default.nix`): `pkgs.google-chrome` is replaced by `pkgs.chromium`
  (156.0.8078.79), and `home.sessionVariables.CHROME_PATH = "${pkgs.chromium}/bin/chromium"`.
- **Mac** (`nix/modules/macbook/home.nix`): `CHROME_PATH = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"`.
  Chrome stays the Homebrew cask (`Brewfile:40`, `cask "google-chrome"`), outside Nix.
- **Core** has no browser. It gains the `playwright-mcp` wrapper, which only refers to `$CHROME_PATH`.
- **`pi/.pi/agent/extensions/chrome/cdp.ts`**: binary resolution is a pure, exported
  `resolveBinary({env, exists, platform, home})`, and `binary()` wraps it. The order is:
  1. `CHROME_BIN`, the existing override, taken as given;
  2. `CHROME_PATH` if that file exists;
  3. the first existing path in the fixed per-platform list.

  A missing or empty `CHROME_PATH` falls back to the list. The error text names `CHROME_PATH`.
- **`cdp.test.mjs`** (7 tests), with an injected `exists()` that records every path checked:
  - `CHROME_PATH` wins, and no fixed path is even checked;
  - with no `CHROME_PATH`, the first existing list entry wins, in list order;
  - a `CHROME_PATH` that names no file falls back to the list;
  - `CHROME_BIN` still wins over `CHROME_PATH`;
  - each platform gets its own list;
  - a real-filesystem `binary()` test.

  `node --test <dir>` takes the directory as a module path, so `chrome/package.json` sets
  `"main": "./cdp.test.mjs"` and `"type": "module"`. Pi's loader reads `pi.extensions` (kept as
  `./index.ts`), never `main`. CI's `**/*.test.mjs` glob also runs the test.
- **Playwright MCP for Claude Code and Codex.**
  - The wrapper, `playwright-mcp` (`scripts/playwright-mcp`, packaged in `nix/pkgs/playwright-mcp.nix`), runs
    `npx -y @playwright/mcp@0.0.86 --executable-path "$CHROME_PATH" --isolated [--headless]`.
  - Headless: on Linux when neither `DISPLAY` nor `WAYLAND_DISPLAY` is set. The Mac runs headed.
    `PLAYWRIGHT_MCP_HEADLESS=0/1` forces it either way.
  - The wrapper refuses to run, and never downloads its own browser, if `CHROME_PATH` is unusable.
  - **Where the config goes.** The repo had no Claude Code or Codex configs. `agent-mcp/claude.json` and
    `agent-mcp/codex.toml` hold the server entry. Neither CLI's file can be a link, because both CLIs rewrite
    their own files. Instead, a `home.activation.agentMcpServers` step runs `agent-mcp-merge` on every switch:
    - Claude Code: it replaces only `mcpServers.playwright` in `${CLAUDE_CONFIG_DIR:-~}/.claude.json`.
    - Codex: it writes a marked block in `${CODEX_HOME:-~/.codex}/config.toml`.
    - It writes only when the content changed, atomically, keeping the file mode.
    - It leaves a file alone, with a warning, if it is unparsable or the owner already declared their own
      `playwright` server.
    - No secret is involved.
  - pi-browserbase is unchanged.
- **Commander ruling 3 on #644 (git SSH rewrite).**
  - The `url."git@github.com:".insteadOf https://github.com/` block moved from `git/.config/git/config` into
    `git/.config/git/ssh-rewrite`, which the config pulls in with `[include] path = ssh-rewrite`.
  - `ssh-rewrite` is dotLinked in **live** mode only (macbook, devbox, homelab). Fleet does not get it, and git
    ignores the missing include.
  - L3 now states the one exception: fleet's link set is devbox's minus exactly `.config/git/ssh-rewrite`.
  - New **L6**:
    - the tracked config has `user.name`, no `insteadOf`, and the include;
    - `ssh-rewrite` holds the rewrite;
    - fleet links the config but not the rewrite, and every live output links both;
    - per output, a temp HOME holding exactly that output's `.config/git` links is checked with
      `git ls-remote --get-url https://github.com/o/r`: live outputs get `git@github.com:o/r`, fleet stays
      HTTPS, `user.name` is set everywhere, and stderr is empty.
- **`scripts/test-nix-layers.sh browser`** (B1–B4), included in the no-argument run:
  - B1: on every Linux output, `CHROME_PATH` is `/nix/store/<hash>-chromium-<ver>/bin/chromium`, that chromium
    is installed, and no google-chrome is present.
  - B2: core carries no browser and sets no `CHROME_PATH`, on either system.
  - B3: macbook's `CHROME_PATH` is the Chrome app binary, no browser comes from Nix, and the Brewfile keeps
    `cask "google-chrome"`.
  - B4: the wrapper passes `--executable-path "$CHROME_PATH"`; both agent-mcp files run `playwright-mcp`; and
    every output installs `playwright-mcp` and runs the `agentMcpServers` merge.
- **New suite** `scripts/test-playwright-mcp.sh` (offline, with stub `npx` and `uname`; 33 checks) and its doc
  `docs/ci-tests/playwright-mcp.md`.
- **Docs**: `docs/nix-profiles.md` (an "Agent browser" section; the switch section is untouched),
  `docs/ci-tests/{nix-layers,README}.md`, README (an `agent-mcp` package row), and AGENTS.md (a short
  "Agent browser" entry).
- **step-05.md**: an addendum records the commander's rulings on #644. The Mac migration gains the
  `~/.config/rex` item, and the devbox checkout check is listed first.

## Baseline deltas (approved-deltas.json, folded by hand)

| Output | Packages | homeFiles | sessionVariables |
|---|---|---|---|
| devbox, homelab | + chromium, + playwright-mcp, − google-chrome | + `.config/git/ssh-rewrite`, + `.pi/agent/extensions/chrome/{cdp.test.mjs,package.json}` | + `CHROME_PATH` (chromium) |
| fleet | + chromium, + playwright-mcp, − google-chrome | + the two chrome files (no ssh-rewrite) | + `CHROME_PATH` (chromium) |
| macbook | + playwright-mcp | + ssh-rewrite, + the two chrome files | + `CHROME_PATH` (Chrome app) |

The dump drops store hashes but keeps the chromium version, so a nixpkgs bump that moves chromium needs the
delta re-approved.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `scripts/test-nix-layers.sh core layers fleet pi browser` | 0 | `90 passed, 0 failed in 21 s` |
| `node --test pi/.pi/agent/extensions/chrome/` | 0 | `# pass 7`, `# fail 0` |
| `scripts/test-nix-layers.sh` (all six modes) | 0 | `119 passed, 0 failed in 22 s` |
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (devbox, fleet, homelab, macbook)` |
| `scripts/test-playwright-mcp.sh` | 0 | `33 passed, 0 failed` |

The trooper also ran, all exit 0:
- test-repo-parity 3/3, test-repo-config 6/6, test-config-lint 8/8, test-ci-self;
- test-install-smoke 21/0, test-just-switch 13/0;
- the Pi & agents job: extension-loader; the `*.test.mjs` glob, 39 files; `pi/bin` unittest 239 OK; test-pi-live-config.

`python.test.mjs` fails only with this sandbox's `UV_NATIVE_TLS` exported, and passes once it is unset.

### Sandbox end-to-end (supporting evidence; not the owner's live checks)

- **Playwright MCP.** The built `playwright-mcp` wrapper ran with the real npx. `initialize` and
  `tools/list` returned 25 tools. `browser_navigate` to a local page returned `Page Title: Example Domain`,
  headless, and no chromium process was left.
- **Pi's chrome extension.** `cdp.ts` `launch()` with `CHROME_PATH` pointing at a scratch binary chose it over
  an existing `/usr/bin/google-chrome`, returned the title "Example Domain", and left no process behind.

### Break proofs

| | Change | Check | Result |
|---|---|---|---|
| (a) | `pkgs.chromium` in core | `browser` | exit 1: `FAIL (B2) core/x86_64-linux: carries a browser: chromium`, `FAIL (B2) core/aarch64-darwin: …`, `FAIL browser: macbook does not evaluate: Refusing to evaluate package 'chromium-156.0.8078.79' … not available on the requested hostPlatform`. `core` also fails `drvPath macbook`. |
| (b) | homelab `CHROME_PATH` blank, or `/usr/bin/google-chrome` | `browser` | exit 1: `FAIL (B1) homelab: CHROME_PATH  is not a /nix/store/<hash>-chromium-<version>/bin/chromium path` (same for the apt path) |
| (c) | `cdp.ts` checks the list before `CHROME_PATH` | `node --test …/chrome/` | exit 1: `not ok 1 - CHROME_PATH wins over the fixed list when it exists`, `not ok 2`, `not ok 4 - a CHROME_PATH that names no file falls back to the fixed list`, `not ok 7`; 3 pass, 4 fail |
| (g) | fleet links `ssh-rewrite` | `links` | exit 1: `FAIL (L3) … + .config/git/ssh-rewrite`, `FAIL (L6) fleet (pinned): links .config/git/ssh-rewrite`, `FAIL (L6) fleet: … https://github.com/o/r -> 'git@github.com:o/r'` |

Each was reverted, `cmp`-checked, and passes again.

## Merge notes

main had #644 (S05, squash) and nothing else beyond this branch: `git diff <pre-S06 tip> origin/main` is
empty. main was recorded with `-s ours`. `git diff origin/main HEAD` is the S06 change only (23 files).

## Owner notes

1. **`~/.claude.json` and `~/.codex/config.toml` are touched on every switch**, but only the `playwright` entry
   in each. To opt out, declare your own `playwright` server and the merge leaves the file alone.
2. **The first run fetches `@playwright/mcp@0.0.86` with npx** and caches it in `~/.npm`. Nix does not build
   it, so npm must be reachable once per host.
3. **A Claude Code or Codex launched from the Mac's GUI** may not see `CHROME_PATH`, which comes from
   hm-session-vars. The wrapper then exits with a message. Launch from a shell, or export it in the app's
   environment.
4. **chromium is now in every Linux profile, fleet included.** The first switch downloads a large closure.
   An apt `/usr/bin/google-chrome`, if present, stays in cdp.ts's fallback list.
5. **The terminal-browser restore item (S02) conflicts with L5.** L5 asserts terminal-browser is linked
   nowhere. Restoring a real `agents/.agents/skills/terminal-browser/SKILL.md`, as step-02 proposed, would make
   it a normal skill directory that dotLink links. L5 and the S02 `remove.homeFiles` deltas would then have to
   change together. **Owner decision**: restore it and update L5 and the deltas in the same change, or keep it
   out.

## Live verification — pending owner

**devbox and homelab** (no DISPLAY), after `just switch` and a new login shell:

- **(4) Pi's chrome tool uses the Nix Chromium.**
  - `echo $CHROME_PATH` prints `/nix/store/…-chromium-156…/bin/chromium`, and `test -x "$CHROME_PATH"` succeeds.
  - In Pi, run `chrome_launch` (headless), then `chrome_open https://example.com`. The result names
    `CHROME_PATH` as the binary, and `document.title` is `Example Domain`.
- **(5) Claude Code and Codex reach it through Playwright MCP.**
  - `jq .mcpServers.playwright ~/.claude.json` shows the `playwright-mcp` entry, and `claude mcp list` shows
    playwright connected.
  - Ask Claude Code to open https://example.com with the Playwright tools and report the title:
    `Example Domain`.
  - Codex: `grep -c '^\[mcp_servers.playwright\]' ~/.codex/config.toml` prints 1, then make the same request.
- **(6) Nothing is left running.** After each session, `pgrep -fa chromium` lists nothing.
- **git rewrite.** `git ls-remote --get-url https://github.com/x/y` prints the `git@github.com:` form.

**fleet:** `git ls-remote --get-url https://github.com/x/y` stays HTTPS, and `git config user.name` is set.

**Mac:**
- `echo $CHROME_PATH` is the Chrome app binary.
- Pi's `chrome_launch` is headed: a visible Chrome window, and the same `Example Domain` title.
- Claude Code and Codex work the same way. Set `PLAYWRIGHT_MCP_HEADLESS=1` to check headless.
- Afterwards, `pgrep -fa -- '--remote-debugging'` lists nothing.
