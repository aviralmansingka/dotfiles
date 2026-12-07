# Nix fleet: two profiles, one flake

This document is the profile model. It says which profile owns which host, what
each ownership layer owns, and how a host switches. The MacBook reproduction
definition stays in the mission's `overview.md` scope table until the mission
lands; this file carries the same model for the repository.

## The model

One flake. Three profiles, and no profile per host.

| Profile | Hosts | Built with | Purpose |
| --- | --- | --- | --- |
| `remote` | homelab, devbox | Home Manager (`homeConfigurations.homelab`, `homeConfigurations.devbox`) | One shared user environment for both Ubuntu hosts |
| `macbook` | every MacBook the owner has | nix-darwin plus Home Manager (`darwinConfigurations.macbook`) | One system and user environment that reproduces the live Mac |
| `fleet` | every provisioned EC2 host | Home Manager (`homeConfigurations.fleet`) | core + linux + the fleet layer: managed Rex, user `ubuntu`, nothing of a workstation |

The two hosts of the `remote` profile share the same layers (`nix/lib/fleet.nix`):
`devbox` is core + linux + workstation, and `homelab` adds the control-plane
layer on top. A small host file (`nix/hosts/<host>.nix`) carries only the
username, home directory, dotfiles checkout and secrets file. Nothing else
about a host is declared per host.

The `macbook` profile is not per machine either. A second MacBook gets the same
profile; a real difference becomes a per-host module entry, with the evidence
recorded in the scope table.

## Why the MacBook profile is nix-darwin, not plain Home Manager

A Home Manager profile on macOS can install packages, but it cannot own the
system layer. Two things need that layer:

1. **Fonts.** A font package in `home.packages` lands in the Nix store and macOS
   does not see it: CoreText reads font directories, not the Nix store. A
   symlink into `~/Library/Fonts` works only while the link survives.
   nix-darwin's `fonts.packages` owns this properly. It builds
   `/Library/Fonts/Nix Fonts` and installs real files there with
   `rsync --copy-links`, so every application sees the fonts and a rebuild
   replaces them.
2. **System settings.** `launchd` agents, the login window, software update,
   the SMB client, and per-user defaults belong to a system configuration.
   nix-darwin's `system.defaults` writes those domains through
   `launchctl asuser` for user preferences and `/Library/Preferences/...` for
   system preferences.

So the MacBook profile is `darwinConfigurations.macbook`: nix-darwin for the
system layer, Home Manager for the user layer, and Homebrew for the applications
that only exist as casks.

## Ownership split

Five owners keep state. Each owns one layer. No layer takes work from another.

| Layer | Owner | Owns | Never owns |
| --- | --- | --- | --- |
| Linux system | apt | Kernel, drivers, firmware, Docker, k3s, libvirt/qemu, system daemons, display stack | User CLI tools, user services |
| Files | Nix (Home Manager, dotLink) | The configuration files in this repo, into `$HOME` | Package installs, services |
| Linux user packages | Nix (Home Manager) | CLI tools, language runtimes, systemd user units | Kernel-coupled packages, secrets |
| Mac system | nix-darwin | `system.defaults`, `fonts.packages`, launchd agents, macOS system settings | Application bundles, secrets |
| Mac applications | Homebrew | Applications, casks | Fonts, CLI formulae once Nix takes them (C02 decision) |

Consequences that shape every step:

- A package tied to the kernel, the driver, or the boot chain stays with apt.
  The Nix store must not provide a second kernel module tree.
- The profile places the files (see "Dotfiles: dotLink" below). There is no
  second link tool: `install.sh` links nothing.
- `install.sh` bootstraps Nix when Nix is absent and runs the first switch.
  Every install is a flake module, a Homebrew cask, or an apt package.
- A user service travels with its unit file. On Linux that is a systemd user
  unit from the `remote` profile; on the Mac it is a launchd agent from the
  `macbook` profile.
- Fonts are a system concern, so they belong to nix-darwin on the Mac and to
  apt (or nothing) on the Linux hosts. They never come from Homebrew.

The per-area owner table from the audit (`audit-areas.md`, S01) is the evidence
for this split. Every audit area has exactly one owner: the `remote` profile, a
per-host step, or apt.

## What `install.sh` does

`install.sh` is a bootstrap script, not an installer. It has one role, plus two
small host steps:

| Role | Action | Why it is here |
| --- | --- | --- |
| 1. Bootstrap | Run `scripts/bootstrap.sh <profile>`: Nix when absent, `~/.config/fleet/profile`, the first switch (which also links every dotfile) | Nothing else can install anything before Nix exists |
| 2. Pi | `scripts/pi-mcp-adapter-patch` | The adapter is installed by Pi at runtime, outside the profile |
| 3. gh dash | `gh extension install dlvhdr/gh-dash`, behind `command -v gh` | A gh extension is not a Nix package |

Everything else is owned by the flake or by Homebrew:

| Install | Owner | Example |
| --- | --- | --- |
| User CLI tools and runtimes | Nix (`home.packages`) | `herdr`, `rustup`, `neovim`, `delta`, `gh-dash`, `claude-code`, `codex`, npm globals |
| Pi extension dependencies | Nix, built by the same derivation | `npm ci` for the Pi plugins |
| Herdr plugins, Oh My Zsh, zsh plugins | Nix, as managed inputs | plugin trees and their versions |
| Shell integrations: prompt, `cd` jumper, env switcher, fuzzy finder | Nix (`programs.starship`/`zoxide`/`direnv`/`fzf`) | no `eval "$(<tool> init zsh)"` line in `zsh/.zshrc` (S02) |
| terminal-browser render settings | Nix, as a config file | `render.fps = 30` |
| User services | Nix (`systemd.user.services`, `launchd.agents`) | the eight units (S05, `nix/services`), the four agents |
| Fonts | nix-darwin (`fonts.packages`) | every font now installed by a Homebrew cask |
| macOS system settings | nix-darwin (`system.defaults`) | dock, Finder, trackpad, keyboard, login window |
| Applications and casks | Homebrew, from a documented `brew bundle` step | Ghostty, app casks |
| Kernel, drivers, Docker, k3s, libvirt | apt | the system layer from the audit |

Rules that follow:

1. `install.sh` contains no `brew bundle`, `curl | sh` installer, `npm install
   -g`, `cargo install`, `git clone`, or `herdr plugin install` once the flake
   lands. A reviewer can check that by reading the script.
2. `brew bundle` stays a separate documented command. A person runs it for
   casks and applications; `install.sh` does not.
3. A new tool arrives as a flake change, not as a new line in `install.sh`.
4. A deployed host is reproducible from the flake (plus, on a live host, its
   checkout). The bootstrap is the only step that needs the network before Nix
   exists.

## Dotfiles: dotLink

Every repository file reaches `$HOME` through one helper, `dotLink`
(`nix/lib/dot-link.nix`), and one module decides what each link points at
(`nix/modules/core/links.nix`):

| Mode | Hosts | A link is | An edit in the checkout |
| --- | --- | --- | --- |
| live | macbook (`/Users/aviral/dotfiles`), devbox (`/home/aviral/dotfiles`), homelab (`/home/avirus/dotfiles`) | `mkOutOfStoreSymlink` to the file in the host's checkout, named by the host module (`fleet.dotfiles.checkout`) | takes effect at once; a new file needs `just switch` |
| pinned | fleet | a store copy at the switched revision | needs a new revision and a switch |

A directory is linked file by file, so both modes link the same paths. Which
layer links what:

| Layer | Links |
| --- | --- |
| core | git and lazygit config (the GitHub SSH rewrite, `ssh-rewrite`, on live hosts only), nvim (and `~/.markdownlint-cli2.yaml`), tmux, starship, `~/.profile`, gh-dash (config and its `~/.local/bin` scripts), tuicr, `~/.agents/skills`, Pi's read-only agent tree (extensions, prompts, themes, `keybindings.json`, `APPEND_SYSTEM.md`, `mcp.json`), `pi/bin` and the `pi/.config/*.env.example` templates |
| linux | the Rex lua configs (`~/.config/rex`, minus Rex's own `ssh_config`) |
| macbook | ghostty, aerospace |

So devbox and homelab link one set, the fleet links it minus
`~/.config/git/ssh-rewrite`, and the macbook links it plus ghostty and
aerospace, minus the Rex configs (`scripts/test-nix-layers.sh links`).
`ssh-rewrite` holds `url."git@github.com:".insteadOf https://github.com/`; the
tracked git config includes it by a relative path, which git skips when the
file is not there. A fleet host has no GitHub SSH key, so its HTTPS clones
(Rex, agents) stay HTTPS.
`zsh/` is not linked: core's `programs.zsh` reads it. Pi's `settings.json` and
`models.json` are activation copies with a base-hash stamp, not links, on every
output (`scripts/test-nix-layers.sh pi`). A tracked link out of the checkout
(the terminal-browser skill under `agents/.agents/skills`) is skipped, never linked. On a fleet
host the web-fetch extension is linked from `nix/packages/web-fetch`, which puts
its `node_modules` beside it.

### The capture budget (learned the hard way)

`scripts/capture-macos-defaults.py` writes a curated set of domains by default:
the ones that define system behaviour (dock, finder, screencapture, keyboard and
trackpad, hot corners, menubar, universal access, and so on). `--all` still
captures every domain, but only for documentation.

The reason is a hard limit, not taste. nix-darwin inlines `system.defaults` into
the activation script, and Nix passes that script in the **builder's
environment**. macOS caps a process environment at `ARG_MAX` (1 MB). A
full capture produced a 1,256,749-byte activation script and 1,261,350 bytes of
environment, so every switch died at once with:

```
error: executing '/nix/store/…-bash-5.3p20/bin/bash': Undefined error: 0
```

`Undefined error: 0` is `E2BIG` surfacing badly. The curated capture emits about
37 KB of Nix and 228 KB of environment, and the system builds in seconds. The
script now refuses to emit a module above 200 KB and explains why.

## Agent browser

Every host has one browser for agents, named by `CHROME_PATH`
(nix-common-core S06; `scripts/test-nix-layers.sh browser`):

| Output | Browser | `CHROME_PATH` |
| --- | --- | --- |
| devbox, homelab, fleet | nixpkgs `chromium`, from the linux layer (`nix/modules/linux`) | `/nix/store/<hash>-chromium-<version>/bin/chromium` |
| macbook | Google Chrome, the Homebrew cask (`Brewfile`), outside Nix | `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome` |

Core carries no browser: nixpkgs chromium is Linux-only, and the Mac keeps the
Chrome that holds its passkeys and sign-ins. The Linux profile no longer
installs `google-chrome`.

Two consumers read `CHROME_PATH`:

- **The Pi chrome tool** (`pi/.pi/agent/extensions/chrome/cdp.ts`): `CHROME_BIN`
  if set, else `CHROME_PATH` when that file exists, else its fixed list of
  install paths. It runs headless on Linux with no display.
- **Claude Code and Codex**, through the Playwright MCP server. Core installs
  `playwright-mcp` (`scripts/playwright-mcp`, `nix/pkgs/playwright-mcp.nix`),
  which runs the pinned `@playwright/mcp` with `--executable-path
  "$CHROME_PATH" --isolated`, adding `--headless` on Linux when neither
  `DISPLAY` nor `WAYLAND_DISPLAY` is set. macOS runs headed;
  `PLAYWRIGHT_MCP_HEADLESS=1` or `0` overrides either way. The server itself
  comes from npm through `npx` on first use.

The servers live in `agent-mcp/claude.json` and `agent-mcp/codex.toml`. Neither
CLI's config can be a link, because each CLI rewrites it, so the
`agentMcpServers` activation merges them on every switch
(`scripts/agent-mcp-merge`): the `playwright` key of `~/.claude.json`'s
`mcpServers`, and a marked block in `~/.codex/config.toml`. Everything else in
both files is left alone (`scripts/test-playwright-mcp.sh`). A CLI started
outside a login shell (a GUI launch on the Mac) may not see `CHROME_PATH`; the
wrapper then exits with a message instead of fetching a browser of its own.

pi-browserbase (the hosted browser) is unchanged.

## How macOS settings become Nix

The capture script turns the live Mac into a module, in one pass:

```sh
python3 scripts/capture-macos-defaults.py
# -> ~/.local/state/nix-fleet/macos-defaults-<date>/
#      domains/*.plist      redacted raw capture
#      nix/system-defaults.nix   a system.defaults module
```

The generated module uses `system.defaults.CustomUserPreferences` for each
captured user domain and `system.defaults.CustomSystemPreferences` for the
system domains. System attribute names are full plist paths
(`/Library/Preferences/com.apple.loginwindow`), because nix-darwin passes the
name straight to `defaults write` in a root activation; a bare domain would
land in root's user domain. That is the documented nix-darwin escape hatch for any domain
that has no typed option, so a captured setting has an owner on the first run
instead of waiting for a hand-written mapping.

The boundary, stated plainly:

| Value kind | In the Nix module? | Why |
| --- | --- | --- |
| bool, int, float, string, list, dict | yes | nix-darwin's preference value type |
| binary data (tokens, blobs) | no, and redacted in the capture | no plist-binary type in the option, and it is a secret |
| date and time values | no; recorded as a skipped key | the option type has no date |
| `-currentHost` preferences | yes, under the absolute `/Users/<owner>/Library/Preferences/ByHost/<domain>` path | nix-darwin writes its own `controlcenter` option the same way; an absolute path is used because a root activation would expand a tilde to root's home, and the per-machine UUID in the plist file name is not reproduced |
| credential-shaped keys | no; key path recorded in `redactions.txt` | secrets stay out of the store |

`scripts/capture-macos-defaults.py --nix-out <path>` writes the module
somewhere else. The default stays outside every repository, and a repository
path is refused unless `--allow-repo` is passed.

## Hosts and profiles

There is no target table and no push deploy. Each host names its own profile in
`~/.config/fleet/profile` and switches itself from its own checkout. The valid
profile names are `macbook`, `devbox`, `homelab` and `fleet` (every provisioned
EC2 host); the flake's `homeConfigurations` hold their outputs, built by the
constructors in `nix/lib/fleet.nix`.

| Host | Profile | How it changes |
| --- | --- | --- |
| the MacBook | `macbook` | `just switch` in its checkout |
| devbox | `devbox` | `just switch` in its checkout |
| homelab | `homelab` | `just switch` in its checkout |
| a provisioned EC2 host | `fleet` | never: it stays on its creation revision; a new revision is a new host |

### The API's `rex` profile

`ops/provision` ships one logical profile, `rex`. Its `flake_ref` in
`ops/provision/config/profiles.yaml` names the repository and a pinned 40-character
revision, and no output: the deploy fetches `scripts/bootstrap.sh` at that revision
and runs it with profile `fleet`, which appends its own `#fleet`. The domain refuses
a reference that carries a fragment, and the Go suite
(`internal/config/profiles_flake_test.go`) asserts the shipped reference is pinned
and fragment-free.

Every provisioned host runs the one `fleet` output: core + linux + the fleet
layer (`nix/modules/fleet`), managing the image user `ubuntu`. The fleet layer is
the managed-Rex profile: system `tailscaled` only (one tailnet device per host),
Rex on `127.0.0.1:7297`, publication through `tailscale serve` on HTTPS 443,
linger for the user service, and the Rex config file links. It stacks no
workstation layer (no CUDA, libvirt or `nix/services` unit) and declares no sops
secret; `scripts/test-nix-layers.sh fleet` holds it to that.

### Switching the host you are on

`just switch` reads the host's profile from `~/.config/fleet/profile` (one of
`macbook`, `devbox`, `homelab`, `fleet`) and runs `home-manager switch --flake
<checkout>#<profile>`, so uncommitted edits apply; `just switch-build` builds
without activating. Logic: `scripts/switch`; test: `scripts/test-just-switch.sh`.
A path flake only sees git-tracked files: uncommitted edits to tracked files
apply, but a new untracked file needs `git add` before `just switch` (or
`scripts/bootstrap.sh` with its default local flake) picks it up.

A new host starts with `scripts/bootstrap.sh <profile> [flake-ref]`: it
installs Nix when absent (upstream multi-user installer on Linux, Determinate on
macOS), restores `experimental-features` in `/etc/nix/nix.conf` behind a grep
guard, writes the profile file, and runs the flake's pinned home-manager
(`nix run <ref>#home-manager -- switch --flake <ref>#<profile>`). The ref
defaults to the checkout; the provisioner passes a pinned github revision.
`install.sh` calls it. Test: `scripts/test-bootstrap.sh`.

Rules for a switch:

1. A failed build changes nothing. A failed switch leaves the previous
   generation active; rollback is one generation step back
   (`home-manager generations`).
2. A switch never touches apt packages, `stow` links, or Homebrew. Those keep
   their own entry points (`install.sh`, `brew bundle`).
3. Nothing switches a machine other than the one it runs on: to change the
   homelab, run `just switch` on the homelab.

### Layout

The flake lives at the repository root (`flake.nix`), with its module tree under
`nix/` and the in-repo `rataflow` crate as a locked path input. The flake sits at
the root because Nix refuses a path input that leaves the flake directory, and
the crate has to be part of the flake's own tree to be built by it.

| Path | Contents |
| --- | --- |
| `flake.nix`, `flake.lock` | inputs and the profile outputs |
| `nix/lib/fleet.nix` | profile constructors |
| `nix/modules/core` | code every profile imports |
| `nix/modules/linux`, `nix/modules/workstation`, `nix/modules/control-plane`, `nix/modules/fleet` | the Linux layers, stacked per output by `nix/lib/fleet.nix` |
| `nix/hosts/<host>.nix` | homelab, devbox and fleet: username, home directory, secrets file |
| `nix/modules/macbook` | the MacBook's Home Manager user layer |
| `nix/pkgs/rataflow-view.nix` | the crate as a package |

## MacBook scope

The definition of "reproduce the live MacBook" is a table, not prose: one row
per category, one capture command per row, and a status per row (`owned`,
Homebrew, or accepted gap). Until the mission lands that table lives in
`6_missions/dotfiles/nix-fleet/overview.md`; this repo keeps the capture script:

```sh
python3 scripts/capture-macos-defaults.py                 # capture plus Nix module
python3 scripts/capture-macos-defaults.py --dry-run       # list domains only
python3 scripts/capture-macos-defaults.py --out DIR --nix-out DIR/system-defaults.nix
```

## Secrets

No plaintext secret enters the repo or the Nix store. What the repo tracks is
sops ciphertext (`secrets/*.yaml`) plus the recipients that open it
(`.sops.yaml`); hosts decrypt at activation through sops-nix. The operations —
add a host, rotate a value, rotate access, recover a lost key — are in
`docs/secrets.md`. Everywhere else, name the file and never the value:

| Path | Rule |
| --- | --- |
| `~/.env` | name and mode only |
| `~/.ssh/id_*` | name only; `~/.ssh/config` contributes host names |
| `~/.config/pi-*.env` | name only; three of these moved into `secrets/homelab.yaml` (S02) |
| cloud-init `user-data.txt` | record path, mode, and hash |
| `tailscale.state`, `/etc/sudoers.d/*` | per-host; never copied |

A capture script must redact by key name before its output leaves the machine.
`scripts/capture-macos-defaults.py` follows that rule, and its Nix output is
built only from redacted values.

### The inventory and the 1Password target

`scripts/audit-secrets.py` answers the owner's question: which credentials exist
on this Mac, where do they live, and what should happen to each one?

```sh
python3 scripts/audit-secrets.py
# -> ~/.local/state/nix-fleet/secrets-audit-<date>/secrets-inventory.md
# -> .../secrets-inventory.json
```

What it records: file paths, modes, ages, key names, key counts, SSH key types
and fingerprints, launchd environment variable names, and a count of
credential-shaped shell history lines. What it never records: a value.

Duplicate detection uses a per-run HMAC fingerprint. Two files that hold the
same value share a digest inside one run, so the report can say "this value
appears in three places". The salt stays in memory, so a fingerprint cannot be
looked up later.

The report gives each asset one action:

| Action | Meaning |
| --- | --- |
| `move to 1Password` | the value belongs in a vault item, not in a file |
| `consolidate` | the same value appears in several places; keep one item |
| `chmod 600 then 1Password` | the file is also readable by group or other |
| `keep` | SSH key material, public halves, host lists, and configuration |

The target model:

| Credential | Home | Reference from a host |
| --- | --- | --- |
| API keys, tokens, bot tokens, webhooks | 1Password item per service | `op run --env-file=.env.1p` or `op inject -i template` |
| SSH private keys | stay in `~/.ssh`, never copied | agent or file; passphrase in 1Password |
| Keychain items | login keychain | macOS reads them; the audit lists them for manual review |
| gcloud application default credentials | 1Password, then `gcloud auth application-default login` | no file in the repo |

A repo may hold a template (`*.env.example`) with names and no values. A working
file (`*.env`) stays outside the repo.

Two things stay manual on purpose, because they need the owner at the keyboard:
`security dump-keychain` (asks for the keychain password) and `op item list`
(needs the account password and MFA). The audit records their state and prints
the exact commands instead of running them.

## The three uv venvs (S05 decision)

The daemons' third-party Python dependencies live in `uv`-built venvs under
`~/.local/share/<name>/.venv`, not in the system interpreter (PEP 668-managed)
and not as Nix Python packages. One method covers all three:

| Venv | Contents | Rebuild |
| --- | --- | --- |
| `~/.local/share/pi-stt/.venv` | faster-whisper, ctranslate2, onnxruntime, NVIDIA CUDA wheels (compiled `requirements.txt` next to it) | `uv venv --python 3.13 .venv && uv pip install -r requirements.txt` |
| `~/.local/share/pi-telegram/.venv` | telethon | `uv venv --python 3.13 .venv && uv pip install telethon` |
| `~/.local/share/pi-telegram-voice/.venv` | same stack as pi-stt | same as pi-stt |
| `~/.local/share/pi-whatsapp/.venv` | cryptography (added in S05 when the system pip install that used to satisfy it disappeared) | `uv venv --python 3.13 .venv && uv pip install cryptography` |

Why not Nix: `pi-stt` pins NVIDIA wheel libraries that must match the host's
apt-owned NVIDIA driver; building that stack inside Nix would duplicate the GPU
runtime and fight the driver. Why not pip: PEP 668. `uv` itself is owned by the
profile (`home.packages`), so the tool that builds the venvs is Nix-managed;
the venvs are host state, like the 1Password items.

## Fences

1. Ubuntu stays on the homelab and the devbox. Nix is not NixOS.
2. No secret, token, or SSH material in the repo or the Nix store.
3. `ops/packer` and the devbox AMI stay as they are.

## Where the evidence lives

| Question | File |
| --- | --- |
| Which area belongs to which owner? | mission `audit-areas.md`, S01 table |
| What does the MacBook scope cover? | mission `overview.md` scope table |
| What does a step change and prove? | mission `artifacts/<attempt>/step-NN.md` |
| How does a deploy roll back? | the homelab switch artifact (S04) |
