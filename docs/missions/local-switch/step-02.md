# local-switch S02: One bootstrap script for fresh hosts

Mission: `6_missions/dotfiles/local-switch` (vault). Branch: `mission/local-switch`.

## Changes

- `scripts/bootstrap.sh PROFILE [FLAKE_REF]` (new, POSIX `#!/bin/sh`, `set -eu`, never `set -x`,
  reads no secret file, prints no environment):
  1. Validates PROFILE against `macbook devbox homelab fleet` before doing anything.
     FLAKE_REF defaults to the checkout holding the script.
  2. Puts `~/.nix-profile/bin` and the default Nix profile on PATH, then installs Nix only when
     `nix` is absent. On Linux it uses the upstream multi-user installer (`--daemon --yes`), the
     same installer and flags as `ops/provision/terraform/aws/cloud-init.yaml`. On macOS it uses
     Determinate, which install.sh used there. The installer is downloaded to a temp file and
     checked to be non-empty before it runs.
  3. The nix.conf restore, ported from the provisioner: only when `nix eval --expr 1 --json`
     fails, it appends `experimental-features = nix-command flakes` to `/etc/nix/nix.conf`,
     guarded by `grep -q '^experimental-features'`, then proves `nix eval` works.
  4. Writes `~/.config/fleet/profile` only when its content differs (`FLEET_PROFILE_FILE`
     overrides the path, as in `scripts/switch`).
  5. First switch: `nix run "$FLAKE_REF#home-manager" -- switch --flake "$FLAKE_REF#$PROFILE"`,
     using the flake's own `packages.<system>.home-manager` (pinned by `flake.lock`).
     `BOOTSTRAP_SKIP_SWITCH=1` stops after step 4.
- `install.sh`: its own Nix install and user nix.conf append are replaced by
  `scripts/bootstrap.sh "$PROFILE"`. Profile choice: `FLEET_PROFILE`, else an existing profile
  file, else macOS → `macbook`, hostname `homelab` → `homelab`, `devbox`/`srv717581` → `devbox`,
  anything else → `fleet`. `--stow-only` and `SKIP_DEPLOY=1` install Nix and write the profile
  but skip the switch. It no longer calls the old push-deploy script (S04 deletes that).
- `scripts/test-install-smoke.sh`: the old assertion required install.sh to fetch the
  Determinate installer itself. It now asserts that install.sh calls bootstrap.sh and downloads
  no installer.
- `scripts/test-bootstrap.sh` (new, `# Paths:` header), `docs/ci-tests/bootstrap.md`, and a
  README index row.
- Docs: `docs/nix-profiles.md` now names bootstrap.sh in the install.sh table and under
  "Switching the host you are on". Following the commander's S01 note, `just switch` on a path
  flake sees only git-tracked files, so a new file needs `git add`. That note is now in
  `docs/ci-tests/just-switch.md` and `docs/nix-profiles.md`.

Behaviour change: Linux hosts running install.sh move from the Determinate installer to the
upstream installer. That gives fleet hosts and owned machines one installer, the one the
provisioner already uses.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `sh -n scripts/bootstrap.sh && shellcheck -s sh scripts/bootstrap.sh` (the step's `cmd:` check) | 0 | (no output) |
| `bash scripts/test-bootstrap.sh` | 0 | `16 passed, 0 failed` |
| `bash scripts/test-install-smoke.sh` | 0 | `8 phases — 8 pass, 4 skip, 0 fail` (stow/node absent here) |
| `bash scripts/test-just-switch.sh` | 0 | `13 passed, 0 failed, 0 skipped` |
| `node scripts/test-ci-self.mjs` | 0 | CI discovery accepts the new suite |

`test-bootstrap.sh` covers usage, profile validation, the fresh-host install and nix.conf
restore, the exact switch argv, an idempotent second run (no installer call, nix.conf and
profile file untouched, same switch), a pinned github ref, Nix already present, skip-switch
mode, and two static rules (POSIX shebang, no `set -x`).

## Break proofs

Each break was a mutated copy run through `BOOTSTRAP_SH=…`; the copy was removed afterwards.

| Break | Exit | Result |
|---|---|---|
| Remove profile validation | 1 | 15 pass / 1 fail (validation) |
| Always run the installer | 1 | 14 / 2 (second-run "no install", "nix present") |
| Always rewrite the profile file | 1 | 15 / 1 (second-run "profile rewrite") |
| `switch` → `build` | 1 | 13 / 3 (switch-argv checks) |
| nix.conf append unconditional and unguarded | 1 | 14 / 2 (second-run nix.conf, "nix present") |

## Container proof (clean ubuntu:24.04, Docker in this session)

1. Prepared apt over https through the session proxy and installed
   `curl xz-utils git sudo ca-certificates` → exit 0.
2. Copied the working tree to `/home/ubuntu/dotfiles` and ran, as the `ubuntu` user with
   passwordless sudo: `scripts/bootstrap.sh fleet /home/ubuntu/dotfiles` → **exit 22**, tail:
   ```
   bootstrap: installing Nix (upstream multi-user installer)
   curl: (22) The requested URL returned error: 403
   ```
   It fails closed: no `/nix`, no `~/.config/fleet`.
3. Proxy probes: `nixos.org` 403 (connect_rejected), `install.determinate.systems` 403,
   `releases.nixos.org` 200, `cache.nixos.org` 200, `api.github.com` 200.

The block was not routed around. Because Nix never installed, the run with a temporary local
`fleet` alias could not happen.

## Pending

Acceptance (1)–(4) are all **pending**, each on the same three blockers:

- a session or VM that can reach `nixos.org` (refused by this session's network policy);
- the `fleet` flake output (dotfiles/nix-common-core S03/S04);
- `pkgs.superlogical.com` for the `rex` flake input (refused here, per the commander).

Runbook for the live proof (clean Ubuntu 24.04 container or VM with that network). REV is a
main commit containing this PR and the nix-common-core renames.

```
sudo apt-get update && sudo apt-get install -y curl xz-utils git sudo ca-certificates
git clone https://github.com/aviralmansingka/dotfiles ~/dotfiles
# (1)
~/dotfiles/scripts/bootstrap.sh fleet 'github:aviralmansingka/dotfiles?rev=REV'; echo rc=$?   # expect rc=0
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
home-manager generations | wc -l        # expect 1
pi --version; echo rc=$?                # expect rc=0
rex --version; echo rc=$?               # expect rc=0
# (2)
~/dotfiles/scripts/bootstrap.sh fleet 'github:aviralmansingka/dotfiles?rev=REV'; echo rc=$?   # expect rc=0
home-manager generations | wc -l        # expect still 1
# (3)
cat ~/.config/fleet/profile             # expect fleet
cd ~/dotfiles && just switch-build; echo rc=$?    # expect rc=0
# (4) fresh clone in the same container
git clone https://github.com/aviralmansingka/dotfiles /tmp/df2 && cd /tmp/df2
FLEET_PROFILE=fleet ./install.sh; echo rc=$?      # expect rc=0
just switch; echo rc=$?                           # expect rc=0, prints profile: fleet and a generation
```

Watch items for the first live run:

- The first switch may collide with the stock `~/.bashrc` or `~/.profile`. install.sh removes
  them only after the switch, as before. If it collides, set `HOME_MANAGER_BACKUP_EXT`.
- flake.nix exposes `home-manager` only for `x86_64-linux` and `aarch64-darwin`. An
  `aarch64-linux` fleet host would need that output added. flake.nix belongs to
  nix-common-core, so it is left unchanged here.
