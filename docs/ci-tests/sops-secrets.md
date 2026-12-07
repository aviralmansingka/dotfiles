# sops-secrets — CI test suite

## Purpose

This suite guards the fleet's encrypted secrets. It answers one question
offline, with no key: does every Nix module read a key name that the secrets
file it points at really holds, and is every file under `secrets/` encrypted?

## Overview

Fleet secrets live in `secrets/*.yaml` as sops ciphertext, tracked. Their
recipients live in `.sops.yaml`. Hosts decrypt at activation through
sops-nix, and three units on the homelab read the decrypted copies.

Two failures were possible and neither had a check on this side of the deploy:

- a plaintext file landing under `secrets/` (an `.env`, a backup, a
  hand-decrypted copy);
- a `sops.secrets.<name>` declared in a Nix module with no matching key in
  the secrets file that module references.

The second one only shows up in `sops-install-secrets -check-mode=sopsfile`,
which runs on a Linux host, so a Mac-only edit looked fine until a deploy
failed. The suite added by S04 runs on the CI runner, in under a second, with
no sops, no age key and no Nix.

## What the suite covers

- **`secrets/` holds only encrypted YAML.** Any file under `secrets/` that is
  not `*.yaml`/`*.yml` fails. The two names the root `.gitignore` reserves for
  local scratch (`keys.txt`, `*.dec.*`) are out of scope: they cannot be
  committed.
- **Every secrets YAML has a `sops:` block.** A YAML file that parses but
  carries no `sops:` mapping (or no `sops.version`) is plaintext that got
  tracked.
- **The guard is green.** `scripts/sops-check.py` — the script behind
  `just secrets-check` — must exit 0. That covers one creation rule per file,
  every rule's recipients wrapped in the file, the admin recipient on every
  rule, and no plaintext leaf outside the `sops` block. The suite calls it as a
  subprocess, so the two checks cannot drift apart.
- **Declared names exist.** Every `sops.secrets."<name>"` in `nix/**` must be a
  top-level key in the secrets file that module references through
  `sops.defaultSopsFile` — its own, or one reachable through `imports`. A
  layer (`nix/modules/<layer>/default.nix`) names no file; its secrets are
  checked against the file of every host `nix/lib/fleet.nix` stacks it on. A
  missing `sops.defaultSopsFile`, a path that does not exist, and a declared
  name with no key each fail with the module path and the file.
- **One access file per host.** `HOST_FILES` lists the files allowed in
  `secrets/` and the keys each may hold:
  - devbox and macbook hold exactly `openbao-approle.json`. Until the owner
    creates them, they may be absent.
  - homelab holds `openbao-init.json` and `openbao-snapshot-token` (the
    approved exception), plus `openbao-approle.json` and the seven keys whose
    consumers S04 moved to OpenBao (`HOMELAB_PENDING_OWNER_DELETION`).
  - probe holds `dummy`.

  A pending key is allowed only while no file under `nix/` consumes it. A
  consumer is a non-comment line that names the deployed path
  `sops-nix/secrets/<key>` (whatever prefix: `%h/.config`, `$HOME/.config`,
  `~/.config`) or reads `config.sops.secrets."<key>".path`, quoted or bare. A
  bare `sops.secrets."<key>"` declaration is not a consumer: sops-nix needs it
  until the owner runs `sops unset` on the key, and the owner's final change
  drops the key, its declaration and its list entry together. With the list
  empty, homelab must hold exactly `openbao-approle.json`, `openbao-init.json`
  and `openbao-snapshot-token`.

  Any other `secrets/*.yaml` fails: fleet hosts get no sops file. The `hosts`
  list in `nix/services/openbao.nix` must name the same workstations.
- **Self-test.** `--selftest` copies `.sops.yaml`, `secrets/`, `nix/` and the
  two scripts into a temporary tree and proves sixteen cases:
  - the clean copy passes;
  - a YAML file with no `sops:` block is rejected;
  - a plaintext `.env` under `secrets/` is rejected;
  - a declared name with no key is rejected.

  The rest are the host files. A fixture uses `ENC[...]` leaves over homelab's
  sops block, with an admin-only rule:
  - a macbook.yaml with exactly `openbao-approle.json` passes;
  - a homelab.yaml with that key added passes;
  - a devbox.yaml with an extra key fails;
  - a devbox.yaml without the key fails;
  - a homelab key outside the set fails;
  - a fleet host's file fails;
  - a hosts list in openbao.nix that has drifted fails.

  The pending-deletion rule (C02):
  - a pending key still read through an `EnvironmentFile` fails, naming the
    file and line;
  - a pending key read through `config.sops.secrets."<key>".path` fails;
  - a pending key with only a declaration and a comment passes;
  - with the list emptied, a leftover env key fails, and so does a missing
    `openbao-approle.json`.

## How to run

    python3 scripts/test-sops-secrets.py

Against the seeded failures, in a throwaway copy:

    python3 scripts/test-sops-secrets.py --selftest

## Runtime and SLA

About 0.07 s on the real tree with PyYAML (0.5 s through the `ruby -ryaml`
fallback: four processes instead of one library call). The self-test copies a
small tree sixteen times and runs the suite sixteen times: about 2 s. No network,
no writes outside a temporary directory, no `$HOME` mutation, no sleeps.
Budget is 5 s.

## Coverage result

5/5 checks pass on the shipped tree: `secrets/` holds two YAML files, both
carry a `sops:` block, both are within their key sets (devbox, macbook and
homelab's `openbao-approle.json` reported pending owner, seven keys pending
owner deletion and none consumed), seven declared names (among them `pi-stt-worker.env`,
`pi-telegram.env`, `pi-whatsapp.env`) resolve to keys in
`secrets/homelab.yaml`, and the guard exits 0. `--selftest` matches all
sixteen cases.

## Known gaps

- **YAML parser.** PyYAML is used when it imports; otherwise `ruby -ryaml`
  (the fallback `scripts/sops-check.py` uses). With neither, all three
  parse-dependent checks SKIP locally and FAIL under `STRICT=1`, including the
  guard check, because the guard needs a parser too.
- **Per-secret `sopsFile`.** A `sops.secrets` block that sets its own
  `sopsFile` is refused rather than followed: this guard reads
  `sops.defaultSopsFile` only. No module does that today, and the failure is
  loud.
- **Computed secret sets.** `sops.secrets` built by a function (no literal
  quoted attribute names) is not enumerated. No module does that.
- **Values are not read.** A key could hold a stale or wrong value; that is
  `sops rotate`, a deploy and a consumer restart — not a static check.
- **The consumers are not checked.** Whether a unit's `EnvironmentFile` names
  the secret it needs is `scripts/test-service-units.py` territory, not this
  suite's.
- **Plaintext files on the host.** Files such as `~/.config/pi-slack-mcp.env`
  live outside the repo, so no static check can see whether the owner deleted
  them after writing their KV paths. See "Moving the homelab's secrets into
  OpenBao" in `docs/secrets.md`.
- **Consumers outside `nix/`.** The consumer rule reads `nix/` only. A script
  elsewhere that opens `~/.config/sops-nix/secrets/<key>` is not seen; none
  does today.
