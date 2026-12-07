# nix-common-core S05: Pi and every config file through one Nix link helper; stow removed

Mission: `6_missions/dotfiles/nix-common-core` (vault). Branch: `mission/nix-common-core`.

## Changes

### dotLink

- **`nix/lib/dot-link.nix`** provides `dotLink target source` and `dotLinkWith opts target source`.
  - A file becomes one entry. A directory becomes one entry per file, listed by
    `nix/lib/source-files.nix`, so out-of-checkout symlinks such as `agents/.agents/skills/terminal-browser`
    are skipped.
  - Options: `force` (used for `~/.profile`) and `pinnedSource` (used for web-fetch).
- **`nix/modules/core/links.nix`**:
  - declares `fleet.dotfiles.checkout` (the host module sets it; default null);
  - derives the read-only `fleet.dotfiles.mode`;
  - turns `fleet.dotLinks` into `home.file` entries;
  - publishes read-only `fleet.links` metadata (target → `{path, mode, target}`) for the checks.
  - **live** mode: `config.lib.file.mkOutOfStoreSymlink "<checkout>/<path>"`. An edit in the checkout
    takes effect with no switch.
  - **pinned** mode: a path inside a per-package store copy at the host's revision, so an extension's
    relative imports keep resolving.
  - An assertion rejects a relative checkout or one inside `/nix/store`.

Checkout paths:

| Host | Set in | Checkout |
|---|---|---|
| macbook | `nix/modules/macbook/home.nix` | `/Users/aviral/dotfiles` (vault `repository.md`) |
| homelab | `nix/hosts/homelab.nix` | `/home/avirus/dotfiles` (vault `repository.md`) |
| devbox | `nix/hosts/devbox.nix` | `/home/aviral/dotfiles`, **assumed**: `repository.md` does not list the devbox |
| fleet | none | pinned |

### Every stow package moved into a layer

| Package | Layer | Targets |
|---|---|---|
| git | core | `.config/git/*`, `.config/lazygit/config.yml` |
| nvim | core | `.config/nvim/**`, `.markdownlint-cli2.yaml` |
| tmux | core | `.tmux.conf` |
| starship | core | `.config/starship.toml` |
| profile | core | `.profile` (`force`, so Ubuntu's skeleton file cannot block a fresh switch) |
| gh-dash | core | `.config/gh-dash/config.yml`, `.local/bin/gh-dash-{open,enqueue}-pr` |
| tuicr | core | `.config/tuicr/config.toml` |
| agents | core | `.agents/skills/**` (terminal-browser skipped) |
| pi | core (`nix/modules/core/pi.nix`) | read-only agent tree: extensions, prompts, themes, skills, `keybindings.json`, `APPEND_SYSTEM.md`, `mcp.json`; also `pi/bin/*` → `~/bin` and the `.env.example` files, as stow placed them |
| rex | **linux** | `.config/rex/{init,missions,notes,notify-ntfy,review,tools}.lua`, `plugins/leaf/init.lua` |
| ghostty | macbook | `.config/ghostty/config` |
| aerospace | macbook | `.aerospace.toml` |
| zsh | — | unchanged: built in from `zsh/` through `programs.zsh` |

Removed:
- `scripts/stow-packages`, `scripts/stow-packages-darwin`, `.stowrc` and `pi/.stow-local-ignore`;
- the stow part of `install.sh` (`--stow-only`, the stow install, the pre-clean);
- the `stow` package from core.

### Acceptance (3): which reading this step uses

The Rex configs are dotLinked by the **linux** layer, not the fleet layer. With that:
- devbox, homelab and fleet link the same 327 targets;
- macbook links that set plus ghostty and aerospace, minus the 7 Rex configs (322);
- the fleet still carries the Rex configs.

This deviates from the instruction's wording "the fleet layer keeps the Rex configs". If they stayed
fleet-only, devbox and homelab would differ from fleet and the first statement would fail. The fleet
now also gets `notes`, `review` and `tools.lua`, which its `init.lua` requires and which S04's three-file
set lacked.

### Pi

- **Package.** `pi.nix` moved from the linux layer into core (`nix/modules/core/pi.nix`), so all four outputs,
  the Mac included, run `nix/packages/pi` (pi-coding-agent 1.7.0).
  - After the merge of openbao-secret-delivery S04/S05, every output gets the keyed bao-exec build:
    `shared/opengateway` on all four, plus `host/homelab/pi-mcp-oauth` first on the homelab.
  - Each output's wrapper install step is byte-identical to main's (a047b9d1), compared with
    `nix derivation show`. Only `src` differs, because of the comment fixes in `nix/packages/pi/default.nix`.
  - Those comment fixes also remove the two stale `nix/modules/remote/pi.nix` mentions left since S03.
- **`settings.json` and `models.json`** are activation copies on every output, the Mac included, with the
  existing base-hash stamp. Neither is a link.
- **`just pi-bump VERSION`** (`scripts/pi-bump`):
  1. uses the flake-pinned node/npm and `prefetch-npm-deps`;
  2. rewrites `package.json`;
  3. runs `npm install --package-lock-only` over the existing lock;
  4. asserts the resolved version;
  5. prefetches `npmDepsHash`;
  6. writes all three files only when every step succeeded.

  Results:
  - The no-op `scripts/pi-bump 1.7.0` prints `already at 1.7.0 … nothing changed`, and all three files keep
    the same sha256.
  - A real bump to 1.6.0, in a scratch copy, changed exactly those three files.
- **`pi/.pi/agent/mcp.json`** is tracked (renamed from `mcp.json.example`) and dotLinked on every output.
  It holds only `command`, `args`, `url` and `description` fields, with no secret value. The
  interactive-subagents test and `mcp-tool-names` read it.
- **web-fetch.** `nix/packages/web-fetch` is a `buildNpmPackage` over the tracked extension directory. Pi
  realpaths an extension before importing it, so in pinned mode the web-fetch dotLinks point into that
  output, and `~/.pi/agent/extensions/web-fetch/node_modules` links to its `node_modules`.
  - The output was built here. From the realpath, `require.resolve` finds turndown, `@mozilla/readability`,
    linkedom and unpdf.
  - Live hosts resolve from the checkout, as before (`npm ci` in the extension directory).

### Other changes

- **`scripts/test-nix-layers.sh`**: new `pi` mode (P1–P3) and `links` mode (L1–L5). With no argument it runs
  all five modes.
- **`test-install-smoke.sh`** is now a static smoke.
- **`test-repo-config.py`**: X8 checks dotLink coverage.
- **`test-repo-parity.py`**: P4 fails on any `stow <pkg>` command in a doc.
- **`test-pi-live-config.mjs`**: the stow part is removed.
- **`scripts/pi-extensions-drift-check`**: treats a real directory of per-file links as linked.
- **`justfile`**: `pi-bump` recipe.
- **CI**: no stow install. The nix job's gate now also covers nvim, gh-dash, starship, `pi/bin` and markdownlint.
- **Docs**: README, `nix-profiles.md` (new "Dotfiles: dotLink" section; the switch section is untouched),
  `pi-live-config.md`, `secrets.md`, `ec2-bringup.md`, `nixos-migration.md` and the `ci-tests` docs.
- **AGENTS.md**: the terminal-browser note now says dotLink skips the out-of-checkout link.

## Baseline deltas (approved-deltas.json, folded by hand, no `--write`)

| Output | homeFiles added | Package removed | Notes |
|---|---|---|---|
| macbook | 322 | stow | the whole Pi tree, skills, nvim (124), ghostty, aerospace |
| homelab | 155 | stow | nvim, git, Rex (7), `~/bin` (8), env examples, `.profile`, tmux, starship, tuicr, gh-dash, markdownlint, `mcp.json` |
| devbox | 155 | stow | same as homelab |
| fleet | 153 | stow | same set; Rex +4 (it had 3); `mcp.json`; `web-fetch/node_modules` |

Nothing else was removed from any output: no homeFile, unit, secret or variable.
- The `layers` check's homelab pin now includes `remove.packages: ["stow"]`.
- The added homeFiles are derived by evaluation from `fleet.links`.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `scripts/test-nix-layers.sh core layers fleet pi links` | 0 | `82 passed, 0 failed in 19 s` |
| `! test -e scripts/stow-packages && ! test -e scripts/stow-packages-darwin && ! grep -qw stow install.sh` | 0 | — |
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (devbox, fleet, homelab, macbook)` |

What the new modes check (acceptance 1–6):
- **L1**: on macbook, devbox and homelab, every `fleet.links` entry is a live link to `<checkout>/<path>`,
  never `/nix/store`, and its `home.file` source is a `mkOutOfStoreSymlink`.
- **L2**: on fleet, every link resolves into `/nix/store`.
- **L3**: the link sets are equal across devbox, homelab and fleet, and macbook's set is the Linux set
  + ghostty + aerospace − the Rex configs.
- **L4**: web-fetch `node_modules` is present in pinned mode, as a store path.
- **L5**: terminal-browser is linked nowhere.
- **P1**: exactly one `nix/packages/pi` derivation per output.
- **P2**: it is the keyed build where a KV path is set.
- **P3**: `settings.json` and `models.json` are activation copies, not `home.file` links.
- **Stow (acceptance 6)**: the stow check above passes.

### Break proofs

| | Change | Check | Result |
|---|---|---|---|
| (a) | `home.file.".tmux.conf".source = lib.mkForce ../../tmux/.tmux.conf;` in `nix/hosts/homelab.nix` | `links` | exit 1: `FAIL (L1) homelab: home.file source is not mkOutOfStoreSymlink of the target: .tmux.conf (source /nix/store/…-source/tmux/.tmux.conf)` |
| (b) | `home.file.".tmux.conf".source = lib.mkForce (config.lib.file.mkOutOfStoreSymlink "/home/ubuntu/dotfiles/tmux/.tmux.conf");` in `nix/hosts/fleet.nix` | `links` | exit 1: `FAIL (L2) fleet: link(s) not a store copy: .tmux.conf -> …-tmux/.tmux.conf (… built by: ln -s /home/ubuntu/dotfiles/tmux/.tmux.conf $out)` |
| (c) | `// dotLink ".pi/agent/settings.json" "pi/.pi/agent/settings.json"` in `core/pi.nix` | `pi` | exit 1: `FAIL (P3) devbox: linked, not copied: .pi/agent/settings.json` (and fleet, homelab, macbook) |

Each was reverted and `cmp`-checked; the check then passed.

### Other suites (exit 0)

- Secrets and OpenBao:
  - STRICT=1 test-bao-exec 75/0, test-bao-hosts 107/0, test-bao-fleet 56/0, test-openbao-unseal 10/0;
  - test-bao-units 64/0, test-openbao-listeners 32/0;
  - test-sops-secrets 5 (selftest 16/16).
- Bootstrap and provisioning:
  - test-bootstrap 28/0;
  - `cd ops/provision && go test ./... && go test -race ./...`;
  - test-provision 7/7.
- Repo checks: test-repo-parity 3/3, test-repo-config 6/6, test-ci-self, test-install-smoke 21/0.
- Shell and editor: test-just-switch 13/0, test-zsh 25/0, test-tmux 16/0, test-ghostty 11/0, test-config-lint 8/8.
- Pi: interactive-subagents, test-extension-loader, the pi `*.test.mjs` glob (38/38), `pi/bin` unittest,
  test-pi-live-config.
- Also: test-tasktrace 6/6, test-rataflow 9/9.
- The ruled probe grep.

`test-osc52` (CI tier 2, needs an interactive terminal) exits 1. Only comments in it changed.

## Merge notes

main moved three times during this step:
- **S04 #641 + openbao S04 #640** (merged into #641's head first): #640's `fleet.pi.mcpOAuthKvPath` and
  `baoExecPaths` were ported from `linux/pi.nix` into `core/pi.nix`.
- **openbao S05 #642**:
  - The Mac's own `fleet.pi.package` definition became `fleet.pi.openGatewayKvPath = "shared/opengateway"`,
    since `core/pi.nix` builds the same wrapper.
  - devbox keeps both the checkout and the KV path.
  - The comment-only `bootstrap.sh` conflict keeps both sides.
- **openbao S06 #643**: one doc-table conflict in `docs/ci-tests/README.md`.

`git diff origin/main HEAD` is the S05 change only.

## Owner notes and decisions

1. **The Mac loses `~/.config/rex`** after migration, because the Rex configs are Linux-only (acceptance 3).
   Its `init.lua` hardcodes `/Users/aviral`, so the Mac probably uses it today. Keeping it would break the
   "minus the Rex configs" clause.
2. **The devbox checkout `/home/aviral/dotfiles` is assumed.** Add the devbox to the vault's `repository.md`,
   or correct `nix/hosts/devbox.nix`.
3. **Fleet hosts now get the git config**, including `url."git@github.com:".insteadOf https://github.com/`.
   An HTTPS `git clone` of a github.com URL on a fleet host without GitHub SSH keys will fail. Fleet's
   `~/.profile` also replaces Ubuntu's, and the replacement does not source `.bashrc`.
4. **`mcp.json` is linked everywhere**, but its `google_workspace` server runs
   `bao-exec host/homelab/pi-google-workspace`, which only the homelab can read. On the Mac, devbox and fleet
   that one server fails when Pi starts it.
5. **A new file in a linked directory needs `just switch`**: directories are linked per file, not folded.
   Edits to existing files are live.
6. **The homelab `PI_WHATSAPP_PI_BIN=%h/.local/bin/pi`** points at the npm install tree. Update it if the
   homelab drops the npm global.
7. **`ops/packer/*` still runs stow.** It is a legacy, already-stale image pipeline: delete it or port it.
8. **`scripts/pi-settings-sync`** stays as a manual tool. Activation owns materialization, and `install.sh`
   no longer calls it.

## Mac migration (owner-run; not run here)

Run these in order. Unstow while the old tree, with its `.stowrc` and ignore files, is still checked out.

1. Stop every Pi session.
2. Back up and prepare Pi's files:
   - `mkdir -p ~/pi-pre-s05 && cp -p ~/.pi/agent/{settings,models}.json ~/pi-pre-s05/`.
   - The first switch replaces both with the tracked base, because no stamp exists yet. Afterwards re-apply
     local settings with `./scripts/pi-settings-sync`, and re-add local `models.json` providers by hand.
   - If `~/.pi/agent/mcp.json` is a real file, move its extra servers into `~/.pi/agent/mcp-adapter.json`
     and delete it.
3. Uninstall the npm global:
   - `npm uninstall -g @earendil-works/pi-coding-agent`;
   - `which -a pi`;
   - remove any leftover `~/.local/bin/pi` link into the npm tree.
4. On the current (pre-S05) checkout, unstow every package:
   `cd ~/dotfiles && stow -D -d ~/dotfiles -t ~ git pi agents tuicr gh-dash rex aerospace ghostty starship nvim tmux profile`.
   Then `find ~ -maxdepth 4 -type l -lname '*dotfiles/*'` should list nothing outside the checkout.
5. Check out this revision and run `just switch -b pre-s05`, which backs up any colliding file.
6. Optional: `(cd ~/dotfiles/pi/.pi/agent/extensions/web-fetch && npm ci --ignore-scripts)`.

homelab and devbox ran stow too. Do steps 1–5 there before their first switch, without ghostty and
aerospace in step 4.

## Live verification — pending owner

The check numbers follow the mission's acceptance list.

**On devbox, after the unstow and the first switch (acceptance 7–10):**

- **(7) Pi is the Nix build.**
  - `readlink -f "$(command -v pi)"` is under `/nix/store`.
  - `pi --version` prints `1.7.0`.
- **(8) Edits are live with no switch.**
  - `touch ~/dotfiles/pi/.pi/agent/extensions/zz-s05-probe.ts && just switch && ls -l ~/.pi/agent/extensions/zz-s05-probe.ts`.
    A new file needs one switch (owner note 5). Then delete it.
  - `echo '-- s05' >> ~/dotfiles/nvim/.config/nvim/init.lua && tail -1 ~/.config/nvim/init.lua` shows the
    line with no switch. Revert it with `git -C ~/dotfiles checkout nvim/`.
- **(9) No stow links are left.** `find ~ -maxdepth 3 -lname '*dotfiles*'` lists only links this profile owns,
  which resolve through `~/.local/state/home-manager` or the home-manager-files store path.
- **(10) Pi loads its extensions.** Pi starts and `/extensions` lists them, web-fetch included.

**On a fleet build (`scripts/bootstrap.sh fleet`) (acceptance 11):**
- `git config user.name` is set.
- `nvim --headless +'lua print(vim.fn.stdpath("config"))' +q` loads the repo config.
- `readlink -f ~/.tmux.conf` is under `/nix/store`.
- web-fetch resolves:
  `node -e "const p=require('fs').realpathSync(process.env.HOME+'/.pi/agent/extensions/web-fetch/index.ts');console.log(require('module').createRequire(p).resolve('turndown'))"`
  prints a store path.

**On the Mac, after the migration above:**
- (7) as on devbox, plus `npm ls -g --depth 0 | grep -c pi-coding-agent` prints 0.
- Settings files are copies:
  `test -f ~/.pi/agent/settings.json -a ! -L ~/.pi/agent/settings.json && cat ~/.pi/agent/.settings.json.base`,
  and the same for `models.json`.
- (8) Edits are live:
  - `readlink -f ~/.tmux.conf ~/.config/nvim/init.lua` lead under `/Users/aviral/dotfiles`;
  - `echo '# s05' >> ~/dotfiles/tmux/.tmux.conf && tail -1 ~/.tmux.conf`, then revert it.
- (9) The same `find` as on devbox.
- (10) Pi lists its extensions.
- `test ! -e ~/.config/rex/init.lua`.

**Everywhere:** rerun all checks with the real rex input (`FLEET_REX_STUB=0`) once `dl.superlogical.com` is
reachable.

## Addendum: commander rulings on #644 (recorded in S06)

1. **Rex configs in the linux layer are approved.** Acceptance (3) is explicit: the Mac links "minus the Rex
   configs". Mac migration, extra step: **`~/.config/rex` disappears after the migration; remove any leftover
   stow link** (`find ~/.config/rex -maxdepth 1 -type l -lname '*dotfiles*' -delete`).
2. **The devbox checkout is approved as an assumption.** The first devbox pending-owner item, before its first
   switch: `ls -d /home/aviral/dotfiles` must exist. If it doesn't, correct `nix/hosts/devbox.nix`.
3. **Fleet must not get the `insteadOf` SSH rewrite.** Fixed in S06 (see step-06.md).
4. **`google_workspace` in the shared `mcp.json` is a known limitation.** bao-exec fails closed and prints no
   secret, so the server simply does not start off the homelab. Owner item: move it into a host-local MCP
   config later.
