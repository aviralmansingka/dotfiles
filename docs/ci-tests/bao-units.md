# bao-units — CI test suite

## Purpose

This suite guards the consumer switch of mission openbao-secret-delivery, S04:
every homelab unit that used to read a sops-deployed `EnvironmentFile` (or a
credential file by path) now starts through `bao-exec`, and nothing in the
profile still reads those files.

## Overview

`scripts/test-bao-units.py` runs one `nix eval --offline` of
`.#homeConfigurations.homelab`, the homelab profile, with the fleet
provisioning stack forced on through `extendModules` (the lab keeps it off),
and checks the rendered units, not module text. Nothing is built.

## What the suite covers

- **ExecStart.** Each migrated unit's ExecStart is this profile's
  `<bao-exec>/bin/bao-exec PATH --`, one layer per KV path, the unit's own path
  innermost, then the original command:

  | Unit | KV paths, outermost first |
  |---|---|
  | pi-stt-worker | `host/homelab/pi-stt-tokens`, `host/homelab/pi-stt-worker` |
  | pi-telegram | `host/homelab/pi-stt-client`, `host/homelab/pi-telegram` |
  | pi-whatsapp | `host/homelab/pi-whatsapp` |
  | semianalysis-sync | `host/homelab/pi-semianalysis-cookie` |
  | fleet-provision-postgres | `host/homelab/fleet-provision-postgres` |
  | fleet-provision-temporal-schema, fleet-provision-temporal | `host/homelab/fleet-provision-temporal` |

- **No sops-nix read.** No migrated unit has an `EnvironmentFile` or an
  `ExecStartPre`, so one start is one bao-exec run. No unit in the profile has
  an `EnvironmentFile` under `sops-nix/secrets`.
- **Retry shape.** `Restart=on-failure`, a `RestartSec`, start limits that a
  retry loop never reaches, and `BAO_EXEC_ADDR` set to the Serve name.
- **Pi.** The wrapper runs `bao-exec host/homelab/pi-mcp-oauth -- bao-exec
  shared/opengateway -- node …`, with `BAO_EXEC_ADDR` set once. No zsh startup
  text sources a sops-deployed `pi-*` file.
- **Still started.** On the homelab, pi-stt-worker, pi-telegram and
  pi-whatsapp are `WantedBy=default.target` (the control-plane layer's
  `fleet.controlPlane.piDaemons.enable` adds it; `nix/services` ships none), and
  the semianalysis-sync timer is `WantedBy=timers.target`.

## How to run

    python3 scripts/test-bao-units.py
    FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py

Rex follows the `scripts/nix-profile-dump` rule: `FLEET_REX_STUB=1` uses
`tests/stubs/rex`, `0` never does, unset uses the locked input when it is in
the store.

## Runtime and SLA

About 20 s on a cold evaluation cache, about 2 s warm. Offline, no build, no
host. Budget is 110 s.

## Coverage result

64/64 pass. Restoring an `EnvironmentFile` on pi-telegram fails it with two
named checks.

## Known gaps

- CI has no Nix, so in CI the suite SKIPs. It is a local pre-merge gate.
- Whether the daemons start is a live check (S04 acceptance (2) and (5)).
- The `google_workspace` MCP server in the linked `~/.pi/agent/mcp.json`
  runs bao-exec when Pi starts it, not as a unit, so the suite does not see
  it; see docs/secrets.md.
