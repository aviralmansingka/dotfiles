# openbao-listeners — CI test suite

## Purpose

This suite guards how the homelab's OpenBao is exposed. It answers one
question from the rendered config: is every listener on loopback, and does
exactly one of them trust X-Forwarded-For — the one `tailscale serve` forwards
to — while every local client stays on a listener that does not?

## Overview

OpenBao listens on two loopback ports (`nix/services/openbao.nix`):
`127.0.0.1:8200` for clients on the host, and `127.0.0.1:8210` for Tailscale
Serve, which publishes it as `https://<homelab tailnet name>:8200`. The
forwarded listener refuses any request without X-Forwarded-For, so a local
client pointed at it gets 400, and a forwarded-for setting on the local
listener would let any local process choose its own audited address. Both
mistakes are one-line edits that a build does not catch. This suite catches
them from one `nix eval` of `.#homeConfigurations.homelab`.

## What the suite covers

- **Loopback only.** Every `listener "tcp"` in the rendered `openbao.hcl`
  binds 127.0.0.1, and so does every `cluster_address`.
- **One forwarded listener, locked down.** Exactly one listener carries
  `x_forwarded_for_*` keys: `authorized_addrs = "127.0.0.1"`,
  `reject_not_present = true`, `reject_not_authorized = true`, and
  `hop_skips` unset or 0.
- **Serve targets it.** `openbao-serve.service` publishes HTTPS port 8200,
  targets exactly that listener, runs the start action, and is ordered after
  `openbao.service`.
- **Local clients stay local.** The session `BAO_ADDR`, the unseal and
  snapshot units' `BAO_ADDR`, and `api_addr` each name a listener without
  forwarded-for settings, never the forwarded one.

- **Every server start unseals (S06).** `openbao.service` has exactly one
  `ExecStartPost` that runs the unseal script. It starts with `-`, so an
  unseal failure never fails the server. It runs the same command as the
  boot oneshot, with the same `BAO_ADDR` (the local listener),
  `OPENBAO_INIT_FILE` and `OPENBAO_UNSEAL_WAIT`. The wait is at most 30 s in
  both, and the server's `TimeoutStartSec` exceeds it. Neither environment,
  nor the server's own, carries anything beyond `PATH` and those three
  variables. `openbao-unseal.service` is still a oneshot in
  `default.target`.

It reads the HCL from the file's `text` and the Serve mapping from the unit's
`Environment`, so the evaluation builds nothing.

## How to run

    python3 scripts/test-openbao-listeners.py

It evaluates with `--offline`, so the flake's locked inputs must already be
in the store (any earlier `just switch` or build of the homelab profile puts
them there). Extra flags, such as `--override-input`, come from
`OPENBAO_TEST_NIX_FLAGS`.

## Runtime and SLA

About 4 s warm (one `nix eval`). No network, no build, no service started,
no `$HOME` mutation. Budget is 10 s.

## Coverage result

32/32 checks pass on the shipped tree. Each of these breaks fails it with a
named check: the forwarded listener on 0.0.0.0, `reject_not_present`
removed, the unseal and snapshot units pointed at 8210, Serve pointed at
8200, the `-` dropped from the unseal `ExecStartPost`, `unsealWait` raised to
90, and `TimeoutStartSec` set below the wait. The script behind the
`ExecStartPost` is run against a real server by
`scripts/test-openbao-unseal.sh` (docs/ci-tests/openbao-unseal.md).

## Known gaps

- The CI runner has no Nix, so in CI the suite SKIPs (dual mode). It is a
  local pre-merge gate for changes to `nix/services/openbao.nix`; `STRICT=1`
  makes a missing Nix or missing inputs a failure.
- It checks the rendered config, not the live host: whether tailscaled really
  sets X-Forwarded-For, and the tailnet ACL, are live checks
  (docs/secrets.md, "OpenBao on the tailnet").
