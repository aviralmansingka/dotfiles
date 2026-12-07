# bootstrap — CI test suite

## Purpose

This suite locks `scripts/bootstrap.sh PROFILE [FLAKE_REF]`, the first bring-up
of a fleet host: install Nix when absent, restore the flake features in
`/etc/nix/nix.conf`, write `~/.config/fleet/profile`, and run the first Home
Manager switch. `install.sh` calls it; the provisioner's SSM deploy calls it
with profile `fleet` and the pinned github revision.

Its second form, `scripts/bootstrap.sh approle ROLE_ID [--force] <
approle-wrap-token`, is the fleet host's one OpenBao unwrap (mission
openbao-secret-delivery, S05): it writes `{"role_id","secret_id"}` (0600) to
the file bao-exec reads by default and never unwraps twice.

## Overview

`PROFILE` is one of `macbook`, `devbox`, `homelab`, `fleet` (the list
`scripts/switch` reads). `FLAKE_REF` defaults to the checkout holding the
script. Linux installs with the upstream multi-user installer pinned to one
release (`https://releases.nixos.org/nix/nix-2.28.3/install --daemon --yes`).
Before it runs, its sha256 must equal the digest pinned in the script, and the
release's published `install.sha256` must name the same digest; a mismatch or
an empty file aborts without running it. macOS uses Determinate Nix. The Linux
installer rewrites `/etc/nix/nix.conf`, so when
`nix eval --expr 1 --json` fails the script appends `experimental-features =
nix-command flakes` behind a `grep -q '^experimental-features'` guard, then
proves the eval. The switch is the flake's own pinned home-manager:
`nix --extra-experimental-features "nix-command flakes" run <ref>#home-manager
-- switch --flake <ref>#<profile>`. `BOOTSTRAP_SKIP_SWITCH=1` stops before the
switch (`install.sh --stow-only` and `SKIP_DEPLOY=1`).

Entry: `scripts/test-bootstrap.sh` (`# Paths: scripts/bootstrap.sh
scripts/test-bootstrap.sh install.sh`), so it joins `scripts-tests`.

## What the suite covers

Stub `nix`, `curl` (it serves the stub installer and its `.sha256`), `sudo`
and a stub installer sit on a PATH that holds only
the stubs and a few coreutils; `HOME`, the Nix default profile
(`FLEET_NIX_DEFAULT_PROFILE`) and nix.conf (`FLEET_NIX_CONF`) are temporary.

- **Usage and validation.** No profile exits 2; `remote` exits non-zero,
  names the bad value and lists the four. Neither calls anything or writes the
  profile file.
- **Fresh host.** Fetches the versioned installer and its published sha256,
  runs it `--daemon --yes`,
  restores the feature line exactly once after the stub installer rewrites
  nix.conf, writes `fleet`, and ends with the exact switch argv against the
  checkout.
- **Second run.** No curl, installer or sudo call; nix.conf and the profile
  file (inode and mtime) are unchanged; the same switch argv.
- **Pinned ref.** `devbox github:…?rev=<sha>` rewrites the profile and
  switches against that ref.
- **Nix present.** A working Nix leaves a nix.conf without the line alone.
- **Skip switch.** `BOOTSTRAP_SKIP_SWITCH=1` writes the profile, runs no
  `nix run`.
- **Checksum refusals.** A pinned digest the download does not match, a
  published sha256 that disagrees with the pin, and an empty published file
  each exit non-zero with a message; the stub installer is never invoked, and
  no Nix, profile file or switch follows. (`FLEET_NIX_INSTALLER_SHA256` swaps
  the pin for the stub installer's digest; it is a test override only.)
- **`approle`.** A stub curl answers `sys/wrapping/unwrap`. The first run
  writes exactly `{"role_id","secret_id"}` to
  `~/.config/sops-nix/secrets/openbao-approle.json`, 0600, in a directory it
  creates 0700, with one POST whose token is only in a header file (never in
  argv) and nothing secret printed. A second run with the same RoleID exits 0
  without calling curl; another RoleID is refused without `--force`; a role
  name, a quote, a short or an empty RoleID is refused before any call; a
  spent token (HTTP 400) exits 1 with the server's reason and writes no file.
  The same mode against a real OpenBao is in docs/ci-tests/bao-fleet.md.
- **Static.** `#!/bin/sh`, no `set -x`; `install.sh` calls `bootstrap.sh` and
  fetches no installer itself.

## How to run

    bash scripts/test-bootstrap.sh

`BOOTSTRAP_SH=<copy>` points the suite at a mutated copy (place it in
`scripts/` so the default flake ref still resolves to the checkout).

## Rules

- Offline: no download, no real Nix or home-manager, no live session; every
  path is a temporary directory removed on exit.

## Runtime and SLA

About 0.2 s. Budget is 5 s.

## Coverage result

28/28 checks pass. Each of these breaks fails the suite: dropping the profile
validation, always running the installer, always rewriting the profile file,
`switch` to `build`, an unguarded unconditional nix.conf append, and removing
the installer checksum check (the three checksum cases fail).

## Known gaps

- The real installers, the daemon, and the flake outputs are not exercised;
  that is the live acceptance in a clean Ubuntu 24.04 host.
- Whether home-manager reuses the generation on an unchanged second switch is
  home-manager's behaviour, proved live, not here.
