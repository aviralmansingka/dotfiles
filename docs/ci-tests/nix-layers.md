# nix-layers — CI test suite

## Purpose

This suite guards the layers of the Home Manager flake. It has five modes.

`core` checks `nix/modules/core`, which every output imports. Does every
output still evaluate on its own system, the Mac included? Does core stay free
of host-specific content? Does every output carry all of core?

`layers` checks the Linux stack in `nix/lib/fleet.nix`: `homelab` is core +
linux + workstation + control-plane, `devbox` is core + linux + workstation.
Did the split leave the homelab exactly as it was? Is the devbox the homelab
minus the control plane, with nothing of it and nothing enabled?

`fleet` checks the one output every provisioned host runs: `fleet` is core +
linux + fleet, user `ubuntu`. Does it carry only Rex (no workstation unit, no
package outside its three layers, no sops secret, no CUDA path), and does it
publish Rex on `127.0.0.1:7297` through `tailscale serve` on 443?

`pi` checks Pi on every output: is the one Pi the `nix/packages/pi`
derivation, and are `settings.json` and `models.json` activation copies, not
links?

`links` checks dotLink (`nix/lib/dot-link.nix`, `nix/modules/core/links.nix`):
do the live hosts link into their checkout and the fleet into the store, do
the outputs link the sets they should, and does the web-fetch extension
resolve its `node_modules` on the pinned fleet?

## Overview

`scripts/test-nix-layers.sh core layers fleet pi links` evaluates the flake. It
builds nothing.

The flake exposes each layer per system as `fleet.layers.<layer>.<system>`
(`nix/lib/fleet.nix`, `mkLayer`). A layer config holds the sops-nix option
set, the layer's stack, and a placeholder user whose home is
`/var/empty/layer-check`. `fleet.layers.base` is bare Home Manager plus
sops-nix. Home Manager declares some units of its own (for example
`tray.target`), and the suite subtracts them using `base`. `core` is core
alone; `linux`, `workstation` and `control-plane` are each that layer on the
stack below it, and `fleet` is the fleet layer on core + linux, for
x86_64-linux only. What a layer adds is the difference
between its entry and the one below it.

The `rex` flake input may not be fetchable here. The suite gets the rex
override from `scripts/nix-profile-dump --rex-args`, which applies the
"Which rex" rule in that script's docstring. Both scripts therefore evaluate
the same flake and print the same one-line notice.

## What the suite covers

- **(a) Every output evaluates.** For each `homeConfigurations` output, the
  suite evaluates `activationPackage.drvPath` with that output's own `pkgs`:
  x86_64-linux for the four Linux outputs and aarch64-darwin for `macbook`.
  A package that is not available on a platform fails this check, naming the
  output and the package.
- **(b) Core alone, per system.** Compared with `base`, core adds no systemd
  user unit and no launchd agent. Core declares no sops secret. No line under
  `home.sessionVariables`, `home.sessionPath`, `home.sessionSearchVariables`,
  `home.shellAliases`, `home.file` (target and text), `home.activation`, or
  the `programs.zsh` text and aliases holds an absolute path under `/home`,
  `/Users` or `/usr/local`. The path must start at a slash that does not
  follow a name character, so store paths such as `…-home-manager-files`
  never match.
- **(c) Subset.** For every output, the core package names
  (`lib.getName`, as in `nix-profile-dump`) for that output's system are a
  subset of the output's own package names.

`layers` reads `scripts/nix-profile-dump homelab devbox` and one evaluation
of `fleet.layers.{workstation,control-plane}.x86_64-linux`:

- **(1) Homelab unchanged.** The homelab dump equals
  `tests/nix-baseline/remote.json` plus the S02 additions (package
  `google-cloud-sdk`, minus the `.agents/skills/terminal-browser` link), the
  S04 rename of the session variable `FLEET_PROFILE` to `FLEET_HOST_CLASS`
  (same value, `remote`), the S05 removal of the `stow` package and the S05
  dotLinks, and nothing else. The dotLinks are the homelab's
  `fleet.links` targets the baseline lacks, read by evaluation, so they are
  not listed in the script. `approved-deltas.json` must approve exactly that
  for `homelab`. The rest of the delta is pinned in the script; a step that
  changes the homelab on purpose re-baselines it and updates the pin.
- **(2) Packages.** The devbox package set equals the homelab's minus the
  control-plane packages: those in `fleet.layers.control-plane` and not in
  `fleet.layers.workstation`. The list is derived, never written down.
- **(3) Nothing of the control plane on the devbox.** No `openbao*`,
  `fleet-provision*` or `semianalysis-sync*` unit; none of the units or sops
  secrets the control-plane layer adds; no user unit with a WantedBy. The
  workstation layer itself gives no unit a WantedBy.
- **(4) Daemons on the homelab.** `pi-stt-worker`, `pi-telegram`,
  `pi-whatsapp`, `whatsapp-bridge` and `vault-auto-sync` are each WantedBy
  `default.target`. The control-plane switch
  `fleet.controlPlane.piDaemons.enable` adds that WantedBy.

`fleet` reads one evaluation of `homeConfigurations.fleet` and one of
`fleet.layers.{base,linux,workstation,control-plane,fleet}.x86_64-linux`:

- **(F1) Units.** Beyond what bare Home Manager declares (`base`), the only
  user units are `rex.service` and `rex-serve.service`, and both exist.
- **(F2) Packages.** Every package is in `fleet.layers.fleet` (core + linux +
  fleet, derived by evaluation), and none is one the workstation layer adds
  over linux or the control-plane layer adds over workstation.
- **(F3) Secrets.** No `sops.secrets` entry and no `sops.defaultSopsFile`.
- **(F4) CUDA.** Nothing matching `cuda` (any case) in a session variable,
  `home.sessionPath`, a `home.sessionSearchVariables` entry
  (`LD_LIBRARY_PATH`) or a package name.
- **(F5) Rex.** `programs.rex` and `services.rex` are enabled,
  `services.rex.tailscale.enable` is false, `services.rex.extraListen` is
  exactly `[ "127.0.0.1:7297" ]` with `allowAnonymous`, `rex.service` and
  `rex-serve.service` are WantedBy `default.target`, rex-serve runs after
  `rex.service`, and its ExecStart and ExecStop are the scripts the fleet
  layer exposes as `fleet.rex` (read-only). The start script's text must run
  `tailscale serve --bg --https=443 http://127.0.0.1:7297` and never
  `funnel`; the stop script must turn off `--https=443` only. The listener
  and the port are pinned in the script, not read from the module.
  What the real Rex module renders from `services.rex` (the server's own
  command line, its unit's WantedBy) is checked only against the stub here;
  with `FLEET_REX_STUB=0` and the real input it is the real module's.

`pi` reads one evaluation of every output's Pi option, Pi packages, settings
files and activation, and one of the flake's `packages.<system>.pi`:

- **(P1) One Pi.** Exactly one `pi`/`pi-coding-agent` package in
  `home.packages`, and it is `fleet.pi.package`.
- **(P2) nix/packages/pi.** Its `src` is the flake's `nix/packages/pi` and
  equals `packages.<system>.pi`'s, with the same name and version. An output
  with no OpenBao KV path installs exactly that drvPath; one with a path
  (since openbao-secret-delivery S05, every output: `shared/opengateway`, plus
  the MCP OAuth path on the homelab) installs the keyed build of the same
  package, built by core's `pi.nix` from `fleet.pi.*KvPath`.
- **(P3) Activation copies.** Neither `.pi/agent/settings.json` nor
  `.pi/agent/models.json` is a `home.file` entry or a dotLink, and
  `home.activation.piAgentSettings` runs `install -m` for each from its store
  base, with the stamp set to the sha256 of the tracked file (0600 for
  settings, 0644 for models).

`links` reads one evaluation of every output's `fleet.dotfiles` mode and
checkout, `fleet.links` (each link's intended target), each link's
`home.file` source, the enabled `home.file` targets, and `fleet.pi.webFetch`:

- **(L1) Live.** macbook, devbox and homelab are live, with the checkout
  pinned in the script (`/Users/aviral/dotfiles`, `/home/aviral/dotfiles`,
  `/home/avirus/dotfiles`). Every link leads inside that checkout and never
  into `/nix/store`, and its `home.file` source is an out-of-store symlink
  whose whole build is `ln -s <target> $out`.
- **(L2) Pinned.** fleet is pinned with no checkout. Every link leads into
  `/nix/store`, and its `home.file` source is that store path itself.
- **(L3) Sets.** devbox, homelab and fleet link the same targets. macbook
  links that set plus `.config/ghostty/config` and `.aerospace.toml`, minus
  the Rex configs (`.config/rex/*`, linked by the linux layer).
- **(L4) web-fetch.** On fleet, the linked web-fetch files lead into the
  `nix/packages/web-fetch` output, `node_modules` is linked to that output's
  `node_modules`, and its drvPath evaluates. Pi imports an extension from its
  real path, so the siblings are what makes the imports resolve.
- **(L5) terminal-browser.** `.agents/skills/terminal-browser` is neither a
  `home.file` target nor a link on any output.

Each evaluation runs in parallel: one per system for the core layer, one per
output, the two-output dump, the layer stacks, the fleet output with its
stacks, and the `pi` and `links` evaluations. A failure names the
system, output or check and gives nix's error line or the difference.

## How to run

    scripts/test-nix-layers.sh core
    scripts/test-nix-layers.sh layers
    scripts/test-nix-layers.sh fleet
    scripts/test-nix-layers.sh pi
    scripts/test-nix-layers.sh links
    scripts/test-nix-layers.sh            # every mode: core layers fleet pi links (CI)
    STRICT=1 scripts/test-nix-layers.sh   # a missing nix/jq/uv fails

The script needs `nix` (from PATH, or `/nix/var/nix/profiles/default/bin`),
`jq`, and `uv` (to run `scripts/nix-profile-dump`). The nixpkgs,
home-manager, and sops-nix inputs come from `flake.lock`. Evaluation uses
`--no-write-lock-file` and never writes `flake.lock`.

In CI, the `nix-tests` job runs this suite. It installs Nix with flakes
enabled (`cachix/install-nix-action`) and runs
`scripts/nix-profile-dump --check tests/nix-baseline` first. Any PR that
changes what an output deploys must therefore update `tests/nix-baseline`
or approve the delta in the same PR. The job runs when the diff touches
`nix/**`, the flake, the baselines, the rex stub, or a repo path the flake
reads (see the `# Paths:` header).

## Runtime and SLA

About 15 s warm for all five modes on a 4-core box: four output
evaluations, two core-layer evaluations, the two-output dump, the layer stacks,
the fleet evaluations and the `pi` and `links` evaluations run in parallel. Locally the deadline is 120 s. In CI the first
run also fetches the flake inputs, and the step timeout is 600 s.

## Coverage result

`core`: 16/16 pass: 4 core checks for each of 2 systems, 4 drvPaths, and 4
subsets. `layers`: 15/15 pass: 2 for (1), 1 for (2), 6 for (3), 5 for (4).
`fleet`: 15/15 pass on the S04 tree: 1 for (F1), 2 for (F2), 2 for (F3), 1
for (F4), 9 for (F5). `pi`: 20/20 on the S05 tree, 5 per output (P1, P2, P3
×3). `links`: 16/16: 9 for (L1), 2 for (L2), 3 for (L3), 1 for (L4), 1 for
(L5).

S05's break proofs: one homelab dotLink made a store copy fails (L1); one
fleet dotLink made an out-of-store symlink fails (L2); `settings.json` linked
instead of copied fails (P3).

Importing `../services` (the workstation units) in `nix/hosts/fleet.nix`
fails `(F1) fleet: user unit(s) other than Rex's: dotfiles-auto-sync.service,
…`. Importing `../workstation` in `nix/modules/fleet` also fails (F2) on
`libvirt` and (F4) on `CUDA_HOME`, `/usr/local/cuda/bin` and
`LD_LIBRARY_PATH`. Declaring a homelab secret there
(`sops.defaultSopsFile = ../../secrets/homelab.yaml;`
`sops.secrets."pi-telegram.env" = { };`) fails both (F3) checks and (F1) on
`sops-nix.service`.

Enabling one daemon in the workstation layer
(`systemd.user.services.pi-telegram.Install.WantedBy = [ "default.target" ];`
in `nix/modules/workstation`) fails `layers` with
`(3) devbox: user unit(s) with a WantedBy: pi-telegram.service` and
`(3) workstation layer: user unit(s) with a WantedBy: pi-telegram.service`.

Each of these breaks was applied to core and then reverted, and each fails
the suite with named checks:

- `home.sessionVariables.BREAK_PROOF = "/home/aviral/break-proof"`: the
  host-path check fails on both systems.
- `systemd.user.services.break-proof`: the unit check fails on both
  systems.
- `inotify-tools` in core's packages: the aarch64-darwin core layer and the
  `macbook` drvPath fail ("not available on the requested hostPlatform").

## Known gaps

- The suite only evaluates; it does not build. A derivation that evaluates
  for aarch64-darwin but fails to build there is not caught.
- The host-path scan covers the option values listed above. A host path
  inside a built file that core references only by store path (a script
  in a package) is not scanned.
- Nix has no readlink. A tracked symlink is linked into a profile only when
  it resolves to a directory inside the checkout (`nix/lib/source-files.nix`).
  The suite proves that the out-of-tree link in `agents/.agents/skills`
  is skipped: every drvPath evaluates with the link in place, and (L5).
- `links` proves where a link leads, not that the file is there on the host:
  a live link into a checkout that lacks the file dangles. That is a live
  check on each host.
- (L4) proves the layout by evaluation; it does not build the web-fetch
  `node_modules` or load the extension in Pi.
