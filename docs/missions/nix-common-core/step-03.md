# nix-common-core S03: Split linux, workstation and control-plane layers

Mission: `6_missions/dotfiles/nix-common-core` (vault). Branch: `mission/nix-common-core`.

## Changes

**Outputs.**
- `remote` → `homelab`; `remote-devbox` → `devbox`. The old names are gone.
- In approved-deltas.json, `homelab` uses `"from": "remote"` and `devbox` uses `"from": "remote-devbox"`,
  so both are compared against their S01 baselines.
- `remote-probe` and `remote-mumbai` keep their names until S04 deletes them. They are now built as
  core + linux + workstation (+ `rex-host.nix` for mumbai).

**Layers.**

| Layer | Contents |
|---|---|
| `nix/modules/linux` | genericLinux; tailscale client; the sops-nix key path (`sops.age.keyFile`); `/usr/local/bin` and `/usr/local/go/bin` on PATH; `FLEET_PROFILE` (unchanged value); google-chrome (moves out in S06); `pi.nix`, the Pi agent tree every Linux host needs (moved from `nix/modules/remote`) |
| `nix/modules/workstation` | CUDA (`/usr/local/cuda/bin` on PATH at `mkOrder 1600` so the PATH order stays byte-identical; `CUDA_HOME`; `LD_LIBRARY_PATH`); libvirt client; `nix/services`, whose user units all ship with no WantedBy |
| `nix/modules/control-plane` | OpenBao; the fleet-provision stack and its flag (`fleet.services.fleetProvision.enable`, default false); semianalysis-sync; the seven homelab sops secrets (plus the two fleet-provision ones when that flag is on); the `pi-mcp-oauth` envExtra; and the one switch, **`fleet.controlPlane.piDaemons.enable`** (default true) |
| `nix/hosts/homelab.nix` | username `avirus`, home `/home/avirus`, `sops.defaultSopsFile = secrets/homelab.yaml` |
| `nix/hosts/devbox.nix` | username `aviral`, home `/home/aviral`; **no sops file** (see Owner notes) |

- **Pi daemon switch.** `fleet.controlPlane.piDaemons.enable` gives pi-stt-worker, pi-telegram,
  pi-whatsapp, whatsapp-bridge and vault-auto-sync `WantedBy = default.target`. It replaces
  `fleet.services.enableUnits` everywhere: code, tests and docs.
- **Stacks.** homelab = core + linux + workstation + control-plane. devbox = core + linux + workstation.
- **What's left in `nix/modules/remote`.** `nix/modules/remote/{default,homelab,devbox}.nix` are deleted.
  `nix/modules/remote` still holds `probe.nix`, `mumbai.nix` and `rex-host.nix`, which S04 deletes or
  moves into the fleet layer.
- **`nix/lib/fleet.nix`.** A `linuxHosts` table (layer list + host file per host) drives `mkLinux`.
  `fleet.layers` now exposes `base` and `core` on both systems, and `linux`, `workstation` and
  `control-plane` stacks on x86_64-linux, so the checks can evaluate each layer.

**Tests and docs.**
- `scripts/test-nix-layers.sh layers` is new. With no argument the suite runs `core layers`, which
  is what the CI nix-tests job now runs.
- `scripts/test-sops-secrets.py` (an openbao-secret-delivery suite). Its check 4 required every
  module that declares a secret to reach a `defaultSopsFile` through its own imports. A layer never
  names one; the host file does. The check now follows `nix/lib/fleet.nix` to every host that stacks
  the layer, and checks the layer's secrets against each of those hosts' files. The selftest seed
  now targets `control-plane/default.nix`.
- `scripts/test-openbao-listeners.py` now reads `homeConfigurations.homelab`.
- Docs: `docs/nix-profiles.md` (model table and layout rows only; the deploy and switch sections
  are left to local-switch), `docs/nixos-migration.md`, `docs/secrets.md`, `docs/provisioning.md`,
  `docs/ec2-bringup.md`, and `docs/ci-tests/{nix-layers,openbao-listeners,sops-secrets,zsh}.md`.
- `nix/packages/pi/default.nix` is unchanged. It builds from `src = ./.`, so even a comment edit
  rebuilds Pi on every host. Its comment still names the old `nix/modules/remote/pi.nix` path, on
  purpose.

## Dump differences (what C01 approves)

Approved deltas for the two outputs, relative to the S01 baselines:

| Output | Delta | Source |
|---|---|---|
| homelab | + google-cloud-sdk | S02 (core) |
| homelab | − homeFile `.agents/skills/terminal-browser` | S02 (out-of-repo symlink, never deployable) |
| devbox | + kubectl, + kubernetes-helm | S02 (core) |
| devbox | − homeFile `.agents/skills/terminal-browser` | S02 |
| devbox | **+ libvirt** | **S03**: the libvirt client now comes from the workstation layer |

- **homelab** has no difference beyond the S02 additions: no unit, secret, variable, PATH entry or
  file changed. Its activation-package drvPath on this branch
  (`/nix/store/b5zhxal5ad66mmb9cydkd6b76j5cbvcy-home-manager-generation.drv`) is byte-identical to
  `homeConfigurations.remote` before the split, at 1813b77. The split itself changes nothing in what
  the homelab activates.
- **devbox** gains exactly one package in S03 (libvirt). No unit, secret, variable, PATH entry or
  file changed.
- remote-probe and remote-mumbai also gain libvirt in S03, for the same reason; S04 deletes both
  outputs.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (devbox, homelab, macbook, remote-mumbai, remote-probe)` |
| `scripts/test-nix-layers.sh core layers` | 0 | `nix-layers core layers: 33 passed, 0 failed in 10 s` |
| `python3 scripts/test-repo-parity.py` | 0 | `3/3 checks passed` |
| `python3 scripts/test-repo-config.py` | 0 | `6/6 checks passed` |
| `node scripts/test-ci-self.mjs` | 0 | discovers `scripts/test-nix-layers.sh (nix)` |
| `python3 scripts/test-sops-secrets.py` | 0 | `5 check(s) passed` (selftest 11/11) |
| `python3 scripts/test-openbao-listeners.py` | 0 | `passed 18, failed 0` |
| `scripts/test-just-switch.sh` | 0 | `7 passed, 0 failed, 1 skipped` (no `just` here) |
| `bash scripts/test-bootstrap.sh` | 0 | `19 passed, 0 failed` |
| `scripts/test-provision.sh` | 0 | `7 pass, 0 fail` |
| `python3 scripts/test-tasktrace.py` | 0 | `6/6 checks passed` |
| `interactive-subagents.test.mjs` (CI jiti bootstrap) | 0 | `# pass 1 # fail 0` |

The 15 `layers` assertions:

```
PASS (1) homelab dump = tests/nix-baseline/remote.json + the S02 additions, nothing else
PASS (1) approved-deltas.json approves the S02 additions for homelab and nothing more
PASS (2) devbox packages = homelab minus control-plane (age, openbao-agents, openbao-fleet-token, openbao-hosts, openbao-snapshot, openbao-unseal)
PASS (3) devbox: no openbao unit
PASS (3) devbox: no fleet-provision unit
PASS (3) devbox: no semianalysis-sync unit
PASS (3) devbox: none of the 8 units the control-plane layer declares
PASS (3) devbox: none of the 7 sops secrets the control-plane layer declares
PASS (3) devbox: no user unit has a WantedBy
PASS (3) workstation layer: no user unit has a WantedBy
PASS (4) homelab: pi-stt-worker.service WantedBy default.target
PASS (4) homelab: pi-telegram.service WantedBy default.target
PASS (4) homelab: pi-whatsapp.service WantedBy default.target
PASS (4) homelab: whatsapp-bridge.service WantedBy default.target
PASS (4) homelab: vault-auto-sync.service WantedBy default.target
```

The control-plane package set in (2) is derived by evaluation (the control-plane stack minus the
workstation stack), not hand-listed.

### Break proof: a daemon enabled in the workstation layer

```diff
   home.sessionPath = lib.mkOrder 1600 [ "/usr/local/cuda/bin" ];
+  systemd.user.services.pi-telegram.Install.WantedBy = [ "default.target" ];
```

`scripts/test-nix-layers.sh layers` exits 1:

```
FAIL (3) devbox: user unit(s) with a WantedBy: pi-telegram.service (WantedBy default.target)
FAIL (3) workstation layer: user unit(s) with a WantedBy: pi-telegram.service (WantedBy default.target)
nix-layers layers: 13 passed, 2 failed in 6 s
```

`nix-profile-dump --check` also fails (exit 1) on devbox, remote-mumbai and remote-probe
(`~ pi-telegram.service: [] -> ["default.target"]`). After the revert: `nix-layers layers: 15
passed, 0 failed`, exit 0.

A second proof for (1): a session variable added in control-plane gives `FAIL (1) ...
sessionVariables: BREAK: null -> "x"`, exit 1. After the revert, both the dump and the drvPath
are byte-identical again.

## Merge notes

- S03 was built on top of S02 before `local-switch` S04 (#633) landed. The merge with the branch
  accepted #633's deletions: `scripts/nix-deploy`, `scripts/test-nix-deploy.sh`, the deploy-target
  attrset in `flake.nix`, `fleet.hosts`, and the `nix/adhoc/identity.nix` hook.
- In docs, #633's wording was kept, with only path and name substitutions.
- main (squash of #636 + local-switch S05 #637) was then merged. The only content main had beyond
  this branch was `docs/missions/local-switch/step-05.md`. `git diff origin/main HEAD` equals the S03
  diff exactly.

### openbao-secret-delivery S03 (#635) port

main gained #635, which puts bao-exec in core. That merge was done normally, not with
`-s ours`, and #635's edits to files this step moved or deleted were ported:

- `remote/pi.nix` → `nix/modules/linux/pi.nix`: #635's version is taken whole (`fleet.pi.openGatewayKvPath`,
  config block, bao-exec wiring). Only two comments differ.
- `remote/homelab.nix` → `nix/modules/control-plane/default.nix`:
  `fleet.pi.openGatewayKvPath = "shared/opengateway"` and #635's comment on the `pi-opengateway.env` secret.
- `scripts/test-bao-exec.sh`'s `# Paths:` header and the comment in `nix/lib/bao-exec.nix` point at
  `nix/modules/linux/pi.nix`.
- Baselines: #635's `bao-exec` package lines merged cleanly into all five baseline files. No hand edit, no `--write`.
- homelab's activation drvPath after the port
  (`/nix/store/mrn0f42q32007z3nfyp34lygsi23hp82-home-manager-generation.drv`) is byte-identical to
  main's `homeConfigurations.remote`. devbox differs from main's `remote-devbox` only by the approved
  libvirt delta.
- `nix/packages/pi/default.nix` keeps two comments that name `nix/modules/remote/pi.nix`. The package
  builds from `src = ./.`, so editing them would change the Pi derivation on every host.

| Command | Exit | Tail |
|---|---|---|
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (devbox, homelab, macbook, remote-mumbai, remote-probe)` |
| `scripts/test-nix-layers.sh core layers` | 0 | `33 passed, 0 failed` |
| `STRICT=1 scripts/test-bao-exec.sh` | 0 | `58 passed, 0 failed` |
| `STRICT=1 scripts/test-bao-hosts.sh` | 0 | `77 passed, 0 failed` |
| openbao-listeners, sops-secrets, repo-parity, repo-config, ci-self, just-switch, bootstrap, provision, tasktrace, interactive-subagents | 0 | all pass |

## Owner notes

- **devbox has no sops file.** `secrets/devbox.yaml` does not exist and `.sops.yaml` has no devbox
  rule, so `nix/hosts/devbox.nix` sets no `sops.defaultSopsFile`. A comment there says how to add
  one. The devbox declares no secret today.
- **`FLEET_PROFILE = "remote"`** (pre-existing) is still set as a session variable on the Linux hosts
  for homelab parity. `install.sh` reads `FLEET_PROFILE` as the profile name (macbook, devbox,
  homelab or fleet). Worth aligning in a later step or mission.
- **`test-sops-secrets.py` change.** It is the openbao-secret-delivery mission's suite. Its check 4
  now understands layers (above); please review.

## Live verification — pending owner

1. After the homelab switch (S07 / C02 runbook, owner-run): `systemctl --user is-enabled pi-stt-worker
   pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync openbao openbao-unseal` → all `enabled`.
   `bao status` → `Sealed false`.
2. After the devbox switch: `systemctl --user list-unit-files 'pi-*' 'whatsapp-*' 'openbao*'
   'fleet-provision*' 'semianalysis*'` → no unit `enabled`. `command -v virsh` → a /nix/store path.
3. Rerun both checks with the real rex input (`FLEET_REX_STUB=0`) once `dl.superlogical.com` is
   reachable (see step-01).
