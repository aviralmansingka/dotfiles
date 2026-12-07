# nix-layers — CI test suite

## Purpose

This suite guards the layers of the Home Manager flake. It has two modes.

`core` checks `nix/modules/core`, which every output imports. Does every
output still evaluate on its own system, the Mac included? Does core stay free
of host-specific content? Does every output carry all of core?

`layers` checks the Linux stack in `nix/lib/fleet.nix`: `homelab` is core +
linux + workstation + control-plane, `devbox` is core + linux + workstation.
Did the split leave the homelab exactly as it was? Is the devbox the homelab
minus the control plane, with nothing of it and nothing enabled?

## Overview

`scripts/test-nix-layers.sh core layers` evaluates the flake. It builds
nothing.

The flake exposes each layer per system as `fleet.layers.<layer>.<system>`
(`nix/lib/fleet.nix`, `mkLayer`). A layer config holds the sops-nix option
set, the layer's stack, and a placeholder user whose home is
`/var/empty/layer-check`. `fleet.layers.base` is bare Home Manager plus
sops-nix. Home Manager declares some units of its own (for example
`tray.target`), and the suite subtracts them using `base`. `core` is core
alone; `linux`, `workstation` and `control-plane` are each that layer on the
stack below it, for x86_64-linux only. What a layer adds is the difference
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
  `google-cloud-sdk`, minus the `.agents/skills/terminal-browser` link) and
  nothing else. `approved-deltas.json` must approve exactly that for
  `homelab`. Both are pinned in the script; a step that changes the homelab
  on purpose re-baselines it and updates the pin.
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

Each evaluation runs in parallel: one per system for the core layer, one per
output, the two-output dump, and the layer stacks. A failure names the
system, output or check and gives nix's error line or the difference.

## How to run

    scripts/test-nix-layers.sh core
    scripts/test-nix-layers.sh layers
    scripts/test-nix-layers.sh            # every mode: core layers (CI)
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

About 15 s warm for both modes on a 4-core box: five output evaluations,
two core-layer evaluations, the two-output dump and the layer stacks run in
parallel. Locally the deadline is 120 s. In CI the first
run also fetches the flake inputs, and the step timeout is 600 s.

## Coverage result

`core`: 18/18 pass: 4 core checks for each of 2 systems, 5 drvPaths, and 5
subsets. `layers`: 15/15 pass on the S03 tree: 2 for (1), 1 for (2), 6 for
(3), 5 for (4).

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
  is skipped, because every Linux drvPath evaluates with the link in place.
