# install-smoke CI tests

## Purpose

`scripts/test-install-smoke.sh` is a static smoke for `install.sh` and the
dotfile packages. Since nix-common-core S05, `install.sh` places no file: the
Home Manager switch it runs links every repository file through dotLink
(`nix/lib/dot-link.nix`), and `scripts/test-nix-layers.sh links` proves those
links by evaluation. This suite keeps the checks that need neither Nix nor a
network.

## Overview (merged PRs)

- **#11** wrote the install pipeline. The package list then drifted from
  the package directories. The coverage phase now ties every dotfile
  package directory to a dotLink under `nix/modules`.
- **#199** added guarded optional steps. A missing tool must make a
  step skip, not abort under `set -e`. This smoke checks the gh guard in the
  text.
- **C35** found a stray file at the nvim package root, which lands in the
  `$HOME` root. The pkgshape phase keeps that root to the config tree and
  the markdownlint file.
- **nix-common-core S05** replaced the stow deployment with dotLink. The
  stow phases (plan, deploy, idempotence, conflict, failure containment)
  went with it: Home Manager's own link check refuses to overwrite a file it
  does not own, and the links are evaluated, not run, in `nix-layers`.

## What the suite covers

- **lint.** `bash -n` accepts `install.sh`.
- **pkgshape.** Every tracked entry at the nvim package root is `.config`
  or `.markdownlint-cli2.yaml`, and both are still tracked.
- **coverage.** Each dotfile package (`profile tmux nvim starship ghostty
  aerospace rex gh-dash tuicr agents pi git`) has tracked files and is the
  source of a `dotLink` call in `nix/modules`. `zsh` is not one: core's
  `programs.zsh` reads it. No stow package list is back.
- **guards.** `install.sh` runs no package installer (`brew bundle`, npm,
  cargo, go, `git clone`, rustup, pip, snap), no `stow` and no `ln -s`; it
  delegates the Nix install to `scripts/bootstrap.sh`; it runs
  `scripts/pi-mcp-adapter-patch` with `|| true`; and `gh extension install`
  stays behind `command -v gh`.

## How to run

```bash
scripts/test-install-smoke.sh
```

Set `INSTALL_SH=<copy>` to point at a mutated copy of `install.sh`: a removed
guard, a returned `stow` line, or broken syntax exits 1.

## Runtime and SLA

One run takes well under 1 s. The SLA is 60 s; a longer run fails.

## Coverage result

21 checks: 1 lint, 1 pkgshape, 12 package coverage plus the stow-list check,
5 guards, and the SLA.

## Known gaps

- **Nothing runs.** The suite reads text. What the switch links, and where
  each link leads, is `scripts/test-nix-layers.sh links`; whether a switch
  activates is a live check on each host.
- **Coverage is per directory.** A package directory with one dotLink passes
  even if a file in it is never linked; `nix-layers` and the profile
  baselines (`tests/nix-baseline`) carry the per-file set.
- **Intentional nvim root entries.** Core links `.markdownlint-cli2.yaml`
  into the `$HOME` root on purpose: markdownlint-cli2 picks up
  `~/.markdownlint-cli2.yaml` as the default config for every project, and
  nvim's conform/markdown wiring passes that exact path.
