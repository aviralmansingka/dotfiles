# Nix fleet: four outputs, one flake

This document is the profile model. It names the flake's outputs, the layers
each one stacks, what each layer carries and in which file, how a host
switches, and the checks that hold the layers apart.

## The model

One flake, four outputs, and no output per host. Every output is a standalone
Home Manager configuration (`homeConfigurations.<name>` in `flake.nix`):
there is no system layer on any host. The Ubuntu hosts keep apt for the system,
and the Mac keeps macOS and Homebrew for it.

| Output | Hosts | Layers | User | Dotfiles |
| --- | --- | --- | --- | --- |
| `macbook` | every MacBook the owner has | core + macbook | `aviral` | live, `/Users/aviral/dotfiles` |
| `devbox` | the devbox | core + linux + workstation | `aviral` | live, `/home/aviral/dotfiles` |
| `homelab` | the homelab | core + linux + workstation + control-plane | `avirus` | live, `/home/avirus/dotfiles` |
| `fleet` | every provisioned EC2 host | core + linux + fleet | `ubuntu` | pinned: store copies at the switched revision |

`nix/lib/fleet.nix` builds them: `mkLinux` stacks the Linux layers in its
`linuxHosts` table and adds the host file; `mkHome` builds the Mac from core
plus `nix/modules/macbook/home.nix`. No layer imports another, so the stack is
written out once there, and `fleet.layers` (evaluation only, never deployed)
evaluates each layer on its own stack for the tests.

A second MacBook gets the same `macbook` output. A real difference between two
machines becomes a host module entry, with the evidence for it.

## The layers

```text
                core  (every user-space tool, macOS + Linux; Pi and its agent tree)
               /    \
          macbook    linux  (chromium, tailscale client, sops key path, Rex lua configs)
                     /    \
            workstation    fleet  (managed Rex: rex + rex-serve behind tailscale serve)
             /       \
         devbox    homelab = workstation + control-plane
                           (OpenBao, fleet-provision, the Pi daemons switched on)
```

Each leaf is an output. The fleet layer stacks on linux with no workstation
layer, so a provisioned host carries no CUDA, no libvirt and no user unit from
`nix/services`. The Rex lua configs are linked by the linux layer, not the fleet
layer, so devbox, homelab and fleet link one set. Pi and its read-only agent
tree are in core, linked by dotLink, so the Mac runs the same Pi.

| Layer | File | Carries | Never carries |
| --- | --- | --- | --- |
| core | `nix/modules/core/default.nix`, `links.nix`, `pi.nix`, `sops.nix` | Every user-space tool any host needs, macOS and Linux alike: the CLI set, `claude-code`, `codex`, `bao-exec`, `playwright-mcp`, the provisioning toolchain with its exact-version assertions (terraform 1.17.1, awscli2 2.36.31, openbao 2.7.2), zsh from `zsh/` through `programs.zsh`, starship, zoxide, direnv and fzf. The Rex CLI from the `rex` input's stable channel (`programs.rex`, with its terminfo, the only one any host installs; the ssh guard only where `programs.ssh` is on). The Pi CLI and its agent tree (`pi.nix`). The shared dotLinks: git, lazygit, nvim, tmux, starship, `~/.profile`, gh-dash, tuicr, the skills. The `agentMcpServers` activation. The sops tools and format. | a host path (`/home`, `/Users`, `/usr/local`), a systemd unit or launchd agent, a sops secret, a browser |
| linux | `nix/modules/linux/default.nix` | `targets.genericLinux`; nixpkgs `chromium` and `CHROME_PATH`; the tailscale client (tailscaled stays apt's); `sops.age.keyFile = ~/.config/sops/age/keys.txt`; `/usr/local/bin` and `/usr/local/go/bin` on PATH; `FLEET_HOST_CLASS=remote`; the Rex lua configs under `~/.config/rex` (not Rex's own `ssh_config`) | units, CUDA |
| workstation | `nix/modules/workstation/default.nix` | the user units from `nix/services` (pi-stt-worker, pi-telegram, pi-whatsapp, whatsapp-bridge and the two auto-sync jobs), every one with no `WantedBy`; the libvirt client; the apt-owned CUDA toolkit on PATH, `CUDA_HOME` and `LD_LIBRARY_PATH` | a started unit |
| control-plane | `nix/modules/control-plane/default.nix` | OpenBao (`nix/services/openbao.nix`: the server, `openbao-serve`, unseal, snapshots, and the `openbao-hosts`, `openbao-agents` and `openbao-fleet-token` tools); the fleet provisioning stack behind `fleet.services.fleetProvision.enable` (off); the semianalysis sync (`nix/services/homelab.nix`); Cody's mission services (`nix/services/mission.nix`: `mission-dispatch-commander`, `mission-slack`, `mission-serve`, `mission-serve-tailnet`, `mission-backup` and `mission-backup-files`, on the bus `fleet.mission.bus` names); the homelab's sops secrets; Pi's two KV paths (`shared/opengateway`, `host/homelab/pi-mcp-oauth`); and `fleet.controlPlane.piDaemons.enable`, the one switch that gives the Pi daemons and vault-auto-sync `WantedBy=default.target` | — |
| fleet | `nix/modules/fleet/default.nix` | `programs.ssh` (so core's `programs.rex` adds the ssh guard), `services.rex` on `127.0.0.1:7297` with Rex's embedded Tailscale off, the `rex-serve` oneshot (`tailscale serve --bg --https=443`), the linger activation; Pi's KV path `shared/opengateway` | workstation units, CUDA, libvirt, any sops secret |
| macbook | `nix/modules/macbook/home.nix` | the launchd agents (`nix/services/launchd.nix`), the ghostty and aerospace links, `bun`, `age` and `age-plugin-se`, `CHROME_PATH` for the Homebrew Google Chrome, the admin age key path, Pi's KV path `shared/opengateway` | a system layer, the Rex configs |

The host files say only what makes a host different:

| Host file | Carries |
| --- | --- |
| `nix/hosts/homelab.nix` | user `avirus`, home, checkout `/home/avirus/dotfiles`, `sops.defaultSopsFile = secrets/homelab.yaml`, the personal Rex server (`services.rex` with its own Tailscale node `homelab-rex`), `claude-remote-control`, the deploy timer as the first machine (`nix/services/dotfiles-deploy.nix`) |
| `nix/hosts/devbox.nix` | user `aviral`, home, checkout `/home/aviral/dotfiles` (an assumption the owner confirms), Pi's KV path `shared/opengateway`, `sops.defaultSopsFile = secrets/devbox.yaml`, the personal Rex server (`services.rex` with its own Tailscale node `devbox-rex`), the mission dispatcher that answers for the repos and missions homed here, `claude-remote-control`, the deploy timer as a follower (`nix/services/dotfiles-deploy.nix`) |
| `nix/hosts/fleet.nix` | user `ubuntu`, home `/home/ubuntu`; no checkout, so every link is pinned; no sops file |

`nix/services/claude-remote-control.nix` keeps `claude remote-control` running in
`~/dotfiles`, so claude.ai projects list the machine as a device of its own. It stays
off until the machine is signed in. Once per machine, in a terminal on it:

```sh
claude auth login
cd ~/dotfiles && claude remote-control   # answer y to both questions, then Ctrl+C
systemctl --user start claude-remote-control
```

The Mac's identity and checkout sit in `nix/modules/macbook/home.nix`, which is
its host module.

## The Mac: no system layer

The Mac is a standalone Home Manager profile, switched as `aviral` with
`home-manager switch`, never as root and never as a system activation. The flake
has had no macOS system output since #528. What a system layer would have owned
now has another owner:

- **Fonts** are Homebrew casks (`Brewfile`, the `font-*-nerd-font` casks).
- **System settings** (dock, Finder, trackpad, login window) belong to macOS
  itself. Nothing captures or manages them; the setup is Home Manager only.
- **Applications** are Homebrew casks, from the documented `brew bundle` step.
- **Per-user agents** are Home Manager's `launchd.agents`
  (`nix/services/launchd.nix`), written into `~/Library/LaunchAgents`.

## Ownership split

Four owners keep state. Each owns one layer. No layer takes work from another.

| Layer | Owner | Owns | Never owns |
| --- | --- | --- | --- |
| Linux system | apt | Kernel, drivers, firmware, Docker, k3s, libvirt/qemu, tailscaled, CUDA toolkit, system daemons, display stack | User CLI tools, user services |
| Files | Nix (Home Manager, dotLink) | The configuration files in this repo, into `$HOME` | Package installs, services |
| User packages and services | Nix (Home Manager), every output | CLI tools, language runtimes, systemd user units, launchd agents | Kernel-coupled packages, secrets |
| Mac system and applications | macOS and Homebrew | System settings, fonts (casks), applications, Google Chrome | CLI formulae Nix provides, secrets |

Consequences that shape every change:

- A package tied to the kernel, the driver, or the boot chain stays with apt.
  The Nix store must not provide a second kernel module tree.
- The profile places the files (see "Dotfiles: dotLink" below). There is no
  second link tool: `install.sh` links nothing, and stow is gone.
- `install.sh` bootstraps Nix when Nix is absent and runs the first switch.
  Every install is a flake module, a Homebrew cask, or an apt package.
- A user service travels with its unit file. On Linux that is a systemd user
  unit from `nix/services`; on the Mac it is a launchd agent from the same job
  records (`nix/services/jobs.nix`).
- Fonts belong to Homebrew on the Mac and to apt (or nothing) on the Linux
  hosts. They never come from Nix.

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
| User CLI tools and runtimes | Nix (`home.packages`, core) | `rustup`, `neovim`, `delta`, `gh`, `claude-code`, `codex`, `just` |
| Pi | Nix (`nix/packages/pi`, core) | the CLI at the version its lock pins; `just pi-bump VERSION` moves it |
| Oh My Zsh, zsh plugins | Nix (`programs.zsh`) | the plugin list in `nix/modules/core/default.nix` |
| Shell integrations: prompt, `cd` jumper, env switcher, fuzzy finder | Nix (`programs.starship`/`zoxide`/`direnv`/`fzf`) | no `eval "$(<tool> init zsh)"` line in `zsh/.zshrc` |
| User services | Nix (`systemd.user.services`, `launchd.agents`) | the `nix/services` units, the Mac's two sync agents |
| Fonts | Homebrew casks | the `font-*-nerd-font` casks in `Brewfile` |
| macOS system settings | macOS | dock, Finder, trackpad, keyboard, login window |
| Applications and casks | Homebrew, from a documented `brew bundle` step | Ghostty, Google Chrome, app casks |
| Kernel, drivers, Docker, k3s, libvirt | apt | the system layer |

Rules that follow:

1. `install.sh` contains no `brew bundle`, `curl | sh` installer, `npm install
   -g`, `cargo install`, `git clone`, or plugin installer. A reviewer can check
   that by reading the script.
2. `brew bundle` stays a separate documented command. A person runs it for
   casks and applications; `install.sh` does not.
3. A new tool arrives as a flake change, not as a new line in `install.sh`.
4. A deployed host is reproducible from the flake (plus, on a live host, its
   checkout). The bootstrap is the only step that needs the network before Nix
   exists.

## Dotfiles: dotLink

Every repository file reaches `$HOME` through one helper, `dotLink`
(`nix/lib/dot-link.nix`), and one module decides what each link points at
(`nix/modules/core/links.nix`). A layer names a target and a source:

```nix
fleet.dotLinks = dotLink ".config/nvim" "nvim/.config/nvim";
```

A directory is linked file by file, never as one directory link, so both
modes link the same paths. `nix/lib/source-files.nix` lists the files and skips
any tracked symlink that leaves the checkout (the terminal-browser skill link
under `agents/.agents/skills`), which is therefore linked nowhere.
`dotLinkWith` takes two per-link options: `force` (replace what is there, used
for `~/.profile`) and `pinnedSource` (link a built store path in pinned mode,
used for web-fetch).

The mode is the host's, derived from `fleet.dotfiles.checkout` (read-only
`fleet.dotfiles.mode`):

| Mode | Hosts | Checkout (`fleet.dotfiles.checkout`) | A link is | An edit in the checkout |
| --- | --- | --- | --- | --- |
| live | macbook, devbox, homelab | `/Users/aviral/dotfiles` (`nix/modules/macbook/home.nix`), `/home/aviral/dotfiles` (`nix/hosts/devbox.nix`), `/home/avirus/dotfiles` (`nix/hosts/homelab.nix`) | `mkOutOfStoreSymlink` to the file in the checkout | takes effect at once; a new file needs `just switch` |
| pinned | fleet, and every layer evaluated alone | none | a path inside a per-package store copy at the switched revision, so an extension's relative imports still resolve | needs a new revision and a switch |

An assertion refuses a relative checkout or one inside `/nix/store`.
`fleet.links` records every link with its mode and target, so the tests check
both modes by evaluation without building anything.

Which layer links what:

| Layer | Links |
| --- | --- |
| core | git and lazygit config (the GitHub SSH rewrite, `ssh-rewrite`, on live hosts only), nvim (and `~/.markdownlint-cli2.yaml`), tmux, starship, `~/.profile` (forced), gh-dash (config and its `~/.local/bin` scripts), tuicr, `~/.agents/skills`, Pi's read-only agent tree, `pi/bin` (into `~/bin`) and the `pi/.config/*.env.example` templates |
| linux | the Rex lua configs (`~/.config/rex`, minus Rex's own `ssh_config`) |
| macbook | ghostty, aerospace |

So devbox and homelab link one set, the fleet links it minus
`~/.config/git/ssh-rewrite`, and the macbook links it plus ghostty and
aerospace, minus the Rex configs (`scripts/test-nix-layers.sh links`).
`ssh-rewrite` holds `url."git@github.com:".insteadOf https://github.com/`; the
tracked git config includes it by a relative path, which git skips when the
file is not there. A fleet host has no GitHub SSH key, so its HTTPS clones stay
HTTPS. `zsh/` is not linked: core's `programs.zsh` reads it.

## Pi

Pi is in core (`nix/modules/core/pi.nix`), so all four outputs, the Mac
included, run the same build:

- **The package.** `nix/packages/pi` builds the CLI from npm at the version its
  lock file pins; `just pi-bump VERSION` (`scripts/pi-bump`) moves the pin.
  `fleet.pi.package` is the one Pi an output installs.
- **The keyed wrapper.** Every output sets `fleet.pi.openGatewayKvPath =
  "shared/opengateway"` (control-plane, `nix/hosts/devbox.nix`, the macbook and
  fleet layers), and the homelab also sets `fleet.pi.mcpOAuthKvPath`. With a
  path set, the `pi` wrapper runs node under `bao-exec`, which reads the key
  from OpenBao into node's environment alone. So Pi **fails closed**: it exits
  65 until the host has its OpenBao access file
  (`~/.config/sops-nix/secrets/openbao-approle.json`), 73 until the KV entry
  exists, and 69 or 70 while OpenBao is unreachable or sealed
  (`docs/secrets.md`, "Reading a secret: `bao-exec`").
- **The agent tree.** Extensions, prompts, themes, `keybindings.json`,
  `APPEND_SYSTEM.md`, `mcp.json` and the skills are dotLinks: live links into
  the checkout, store copies on the fleet. On the fleet, web-fetch is linked
  from `nix/packages/web-fetch`, with its `node_modules` beside it; a live host
  resolves them from the checkout after `npm ci` in that directory.
- **The materialized settings.** `~/.pi/agent/settings.json` and `models.json`
  are written by a running Pi, so they are not links: the `piAgentSettings`
  activation copies each from the tracked base and stamps the base's hash
  (`~/.pi/agent/.settings.json.base`). A switch replaces a live file only when
  the tracked base changed, so a host's own edits survive an unchanged base.
  `scripts/pi-settings-sync` stays as a manual tool.
- **Never in the profile.** `~/.pi/agent/auth.json`, sessions and caches,
  `~/.pi/agent/npm` (where Pi installs `pi-mcp-adapter`) and the host's own
  `mcp-adapter.json`.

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

## What a switch changes

What the owner should expect from the first switch of a host on this tree
(nix-common-core S05 and S06; the per-host order is the mission's S07 runbook):

- **Links.** Every repository file becomes a per-file link: into the checkout on
  the macbook, the devbox and the homelab, into the store on a fleet host. Stow
  links from an older checkout must be removed before the switch, on that older
  checkout; a link left in the way stops the switch (`just switch -b <ext>`
  moves a colliding file aside instead).
- **`~/.profile` is forced.** The profile's copy replaces whatever is there,
  Ubuntu's skeleton included, and it does not source `~/.bashrc`.
- **Pi's settings are re-materialized.** `settings.json` and `models.json` are
  copied from the tracked base whenever its hash differs from the stamp. On the
  first switch there is no stamp, so both are replaced: copy them aside first,
  then re-apply local settings with `scripts/pi-settings-sync`.
- **Pi fails closed** until the host has its OpenBao access file (exit 65); see
  "Pi" above.
- **Claude Code and Codex configs are merged.** The `agentMcpServers`
  activation (`scripts/agent-mcp-merge`) writes only the `playwright` entry of
  `mcpServers` in `~/.claude.json` and one marked block in
  `~/.codex/config.toml`, on every switch, and leaves a file alone when it
  already declares its own `playwright` server.
- **One npm fetch per host.** The first Playwright MCP start runs
  `npx -y @playwright/mcp@0.0.86`, which needs npm's registry once and is then
  cached in `~/.npm`.
- **Chromium on every Linux output.** Its closure is a large first download,
  most visible on a fresh fleet host.
- **The Mac loses `~/.config/rex`.** The Rex configs are linked by the linux
  layer only; a leftover stow link there is removed by hand.

## Hosts and profiles

There is no target table and no push deploy. Each host pulls and switches itself
from its own checkout: the homelab and the devbox run `dotfiles-deploy.timer`
every two minutes (`nix/services/dotfiles-deploy.nix`, `docs/mission-deploy.md`
section 8), and the Mac stays manual. Each host names its own profile in
`~/.config/fleet/profile`. The valid profile names are `macbook`, `devbox`,
`homelab` and `fleet` (every provisioned EC2 host); the flake's
`homeConfigurations` hold their outputs, built by the constructors in
`nix/lib/fleet.nix`.

| Host | Profile | How it changes |
| --- | --- | --- |
| the MacBook | `macbook` | by hand: `just switch` in its checkout |
| devbox | `devbox` | `dotfiles-deploy.timer` (follower: deploys the commit the homelab last reported healthy); `just switch` by hand |
| homelab | `homelab` | `dotfiles-deploy.timer` (first: picks the newest green commit on `main`); `just switch` by hand |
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
`nix/` and the in-repo `rataflow` crate as a plain path in the flake's own tree.
The flake sits at the root because Nix refuses a path input that leaves the
flake directory, and the crate has to be part of the flake's own tree to be
built by it.

| Path | Contents |
| --- | --- |
| `flake.nix`, `flake.lock` | inputs, the four `homeConfigurations`, `packages.<system>.{home-manager,pi}`, and the evaluation-only `fleet.layers` |
| `nix/lib/fleet.nix` | the constructors (`mkLinux`, `mkHome`, `mkLayer`), the `linuxHosts` stacks and the `layers` table |
| `nix/lib/dot-link.nix`, `nix/lib/source-files.nix` | `dotLink` and the file lister that skips out-of-checkout links |
| `nix/lib/bao-exec.nix` | the OpenBao address every host uses and the systemd shape of a `bao-exec` unit |
| `nix/modules/core` | every output: `default.nix`, `links.nix`, `pi.nix`, `sops.nix` |
| `nix/modules/linux`, `nix/modules/workstation`, `nix/modules/control-plane`, `nix/modules/fleet` | the Linux layers, stacked per output by `nix/lib/fleet.nix` |
| `nix/modules/macbook` | the Mac's host module (`home.nix`) |
| `nix/hosts` | homelab, devbox and fleet: user, home, checkout, secrets file |
| `nix/services` | the user units, the launchd renderer, OpenBao and the provisioning stack |
| `nix/packages` | `pi`, `bao-exec`, `web-fetch` |
| `nix/pkgs` | in-repo tools: `rataflow-view`, `tb-vim`, `tasktrace`, `playwright-mcp` |

## Checks: layers, and seeing what a change deploys

The layer suite holds the outputs and layers to rules that do not change when
a package is added: every output evaluates, the devbox and fleet carry nothing
of the control plane, live hosts link into their checkout. It evaluates the
flake and builds nothing; the CI `nix-tests` job runs it.

The migration-era profile baselines (a snapshot every change had to
re-approve) are retired. To see what a change deploys, diff the
dump by hand: `scripts/nix-profile-dump` evaluates every output and prints,
per output, its packages, systemd user units and their `WantedBy`, launchd
agents, sops secrets, session variables, PATH and home files, with store hashes
normalised. `scripts/nix-profile-dump --write DIR` before a change and
`--check DIR` after it shows the difference; nothing in CI requires it.

**Layers.** `scripts/test-nix-layers.sh [mode...]` runs every mode with no
argument (CI adds `STRICT=1`, which fails instead of skipping when nix, jq or uv
is missing).

| Mode | Holds |
| --- | --- |
| `core` | every output evaluates on its own system, the Mac included; core alone declares no unit, agent, secret or host path; core's packages are in every output |
| `layers` | the devbox is the homelab minus the control-plane packages, with no OpenBao, provisioning or semianalysis unit, and no `WantedBy` beyond its own Rex server, mission dispatcher and deploy timer; the homelab starts the Pi daemons; both declare `dotfiles-deploy.service` with `X-SwitchMethod = keep-old` and a store-path command, whose PATH holds every program `scripts/deploy` calls; the fleet and the Mac have no deploy unit |
| `fleet` | only Rex's two units, no package outside core + linux + fleet, no sops secret, no CUDA path, Rex on `127.0.0.1:7297` behind `tailscale serve` on 443 |
| `pi` | one Pi per output, the `nix/packages/pi` build (keyed where a KV path is set), settings as activation copies |
| `links` | live links into each checkout, store links on the fleet, the link sets per output, web-fetch on the fleet, terminal-browser nowhere, the SSH rewrite on live hosts only |
| `browser` | chromium and `CHROME_PATH` on every Linux output, no browser in core, Google Chrome on the Mac, `playwright-mcp` and its merge everywhere |

**The rex stub rule.** The `rex` input is a tarball behind a host that
sandboxed and offline machines cannot reach, so both scripts may evaluate
against the stub flake in `tests/stubs/rex`. The rule lives in
`scripts/nix-profile-dump` (`--rex-args` hands it to the layer suite):
`FLEET_REX_STUB=1` always uses the stub, `FLEET_REX_STUB=0` always uses the
locked input, and unset uses the locked input when its fixed store path is
already valid, the stub otherwise. One stderr line names the choice. The stub
mirrors the real module's dump shape (a `rex` package, a `rex.service` unit),
so the baselines hold either way, but what the real module renders from
`services.rex` is only checked with the real input.

## Secrets

No plaintext secret enters the repo or the Nix store. What the repo tracks is
sops ciphertext (`secrets/*.yaml`) plus the recipients that open it
(`.sops.yaml`); hosts decrypt at activation through sops-nix, and only the
homelab has a sops file today. Since openbao-secret-delivery, the daemons and
Pi read their secrets from OpenBao through `bao-exec`, logging in with the
host's access file. The operations (add a host, rotate a value, rotate access,
recover a lost key, OpenBao) are in `docs/secrets.md`. Everywhere else, name
the file and never the value:

| Path | Rule |
| --- | --- |
| `~/.env` | name and mode only |
| `~/.ssh/id_*` | name only; `~/.ssh/config` contributes host names |
| `~/.config/pi-*.env` | name only; their values move into OpenBao KV (`docs/secrets.md`, Runbook 6) |
| cloud-init `user-data.txt` | record path, mode, and hash |
| `tailscale.state`, `/etc/sudoers.d/*` | per-host; never copied |

A capture script must redact by key name before its output leaves the machine.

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

## Related runbooks

| Question | File |
| --- | --- |
| How do the hosts read their secrets? | `docs/secrets.md` |
| How does a provisioned host get its identity and profile? | `docs/provisioning.md` |
