# just-switch — CI test suite

## Purpose

This suite locks `just switch` and `just switch-build`, the recipes that apply
this checkout's Home Manager profile to the host you are on. Both call
`scripts/switch`, which reads the host's profile from one file and passes the
checkout's absolute path as the flake, so uncommitted edits apply.

## Overview

A host names its profile in `~/.config/fleet/profile` (`FLEET_PROFILE_FILE`
overrides the path): one of `macbook`, `devbox`, `homelab`, `fleet`, with
surrounding whitespace trimmed. The list is fixed in the script; the flake is
not evaluated. `just switch` prints the profile, runs `home-manager switch
--flake <checkout>#<profile>`, then prints the first line of `home-manager
generations`. `just switch-build` runs `home-manager build` with the same flake
reference and activates nothing.

A path flake only sees git-tracked files: uncommitted edits to tracked files
apply, but a new untracked file needs `git add` before `just switch` (or
`scripts/bootstrap.sh` with its default local flake) picks it up.

Entry: `scripts/test-just-switch.sh` (`# Paths: justfile scripts/switch
scripts/test-just-switch.sh`), so it joins `scripts-tests`.

## What the suite covers

Each case runs against a stub `home-manager` on PATH, which records its argv,
and a temporary `HOME`. Every case runs `scripts/switch` directly and again
through `just --justfile <checkout>/justfile <recipe>`.

- **Missing profile file.** Both recipes exit non-zero, stderr says `no
  profile file at <path>` with the full path, and `home-manager` is never
  called.
- **Unknown profile.** A file holding `remote` makes both recipes exit
  non-zero; stderr names the bad value and lists `macbook devbox homelab
  fleet`; `home-manager` is never called.
- **Valid profile, switch.** A file holding `  devbox\n\n` produces exactly
  `switch --flake <checkout>#devbox` then `generations`; stdout prints
  `profile: devbox` and the stub's newest generation.
- **Valid profile, switch-build.** Exactly `build --flake <checkout>#devbox`,
  and nothing else.
- **Override.** `FLEET_PROFILE_FILE` pointing at a `homelab` file wins over
  `$HOME`.

## How to run

    bash scripts/test-just-switch.sh

## Rules

- Offline: no Nix evaluation, no real `home-manager`, no live session; `HOME`
  is a temporary directory, removed on exit.
- Dual mode: without `just` on PATH the recipe layer SKIPs with a message (CI
  runners do not install `just`); under `STRICT=1` it FAILs. The script layer
  always runs and asserts the same contract.

## Runtime and SLA

About 0.2 s with `just` on PATH. Budget is 5 s.

## Coverage result

13/13 checks pass (bash, just 1.x). Breaking the missing-file check, the
valid-name check, or switching `build` to `switch` each fails the suite.

## Known gaps

- The real `home-manager` and the flake outputs are not exercised; whether
  `<checkout>#<profile>` exists is proved live on each host.
- Extra arguments (`just switch -b backup`) are passed through but not
  asserted.
