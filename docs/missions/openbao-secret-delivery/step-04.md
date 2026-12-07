# S04 — Move the homelab's secrets into OpenBao

Mission: `dotfiles/openbao-secret-delivery`.

**Status.** The offline half is done. Every in-repo consumer of the homelab's secrets now starts
through `bao-exec`. Three things remain **pending owner**: the KV writes, the live checks, and the
sops key deletions.

**C02** was decided by the commander, for the owner. S04 switches each consumer in Nix and ships
a per-key deletion runbook. No encrypted key is deleted here: the owner unsets each key only after
its consumer is verified live.

## Consumer inventory

| Secret | KV path (under `secret/`) | Consumer | How it is switched |
|---|---|---|---|
| sops `pi-stt-worker.env` | `host/homelab/pi-stt-worker` | `pi-stt-worker.service` | `bao-exec …/pi-stt-tokens -- bao-exec …/pi-stt-worker -- …/pi-stt-worker-run` |
| plaintext `~/.config/pi-stt-tokens`, read by path | `host/homelab/pi-stt-tokens`, key `PI_STT_TOKENS` | `pi/bin/pi-stt-worker.py` | Reads the env var first and falls back to the file only when it is unset. Validation is unchanged. |
| sops `pi-telegram.env` | `host/homelab/pi-telegram` | `pi-telegram.service` | `bao-exec …/pi-stt-client -- bao-exec …/pi-telegram -- daemon`. The daemon's own entry is read last, so it wins a name both entries define. |
| plaintext `pi-stt-client.env` | `host/homelab/pi-stt-client` | the telegram daemon's voice command | The outer layer of the pi-telegram unit. No repo code ever read the file itself. |
| sops `pi-whatsapp.env` | `host/homelab/pi-whatsapp` | `pi-whatsapp.service` | `bao-exec …/pi-whatsapp -- …` |
| sops `pi-mcp-oauth.env` | `host/homelab/pi-mcp-oauth` | the MCP adapter inside Pi | Pi's wrapper nests it (see below). The zsh `envExtra` that sourced it into every shell is removed. |
| sops `pi-opengateway.env` | `shared/opengateway` (since S03) | Pi's wrapper | Switched in S03. |
| sops `fleet-provision-postgres.env` | `host/homelab/fleet-provision-postgres` | `fleet-provision-postgres` | bao-exec runs the start script, which writes the 0600 password file the image needs. `ExecStartPre` and `EnvironmentFile` are gone. |
| sops `fleet-provision-temporal.env` | `host/homelab/fleet-provision-temporal` | `fleet-provision-temporal-schema`, `fleet-provision-temporal` | `temporal-db.env` is gone; `docker run --env NAME` passes names only. The schema tool gets `--env SQL_PASSWORD` instead of `--password` in argv. |
| plaintext `~/.config/pi-semianalysis-cookie`, read by path | `host/homelab/pi-semianalysis-cookie`, key `PI_SEMIANALYSIS_COOKIE` | `semianalysis-sync.service`, `scripts/semianalysis_sync.py` | Reads the env var, with the file only as a fallback. |
| plaintext `pi-google-workspace.env` | `host/homelab/pi-google-workspace` | the `google_workspace` MCP server | `pi/.pi/agent/mcp.json.example` uses `bao-exec`. The live config on the host needs the same edit. |
| plaintext `pi-browserbase.env`, `pi-slack-mcp.env` | `host/homelab/pi-browserbase`, `host/homelab/pi-slack-mcp` | **no consumer in the repo** | They are presumably read by the host's untracked MCP config. The owner edits each server's command to `BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200 exec bao-exec host/homelab/<name> -- <cmd>`. |

**Unit settings.** Every switched unit gets:
- `ExecStart = <bao-exec> PATH -- CMD`
- `Restart=on-failure`, `RestartSec=10`, `StartLimitIntervalSec=300`, `StartLimitBurst=40`
- `BAO_EXEC_ADDR` set to the Serve name
- `After=`/`Wants=sops-nix.service`, because the access file comes from sops-nix

Before this step the Pi daemons ran with `Restart=always` and `RestartSec=5`. The fleet-provision
options `*PasswordFile` become `postgresPasswordKvPath` and `temporalPasswordKvPath`.

**The five Pi daemons:** `pi-stt-worker`, `pi-telegram`, `pi-whatsapp`, `semianalysis-sync`, and
Pi itself through its wrapper. `whatsapp-bridge` reads no secret.

**Nesting in `bao-exec`.** Pi needs two entries, `pi-mcp-oauth` and `shared/opengateway`, so the
wrapper runs `bao-exec host/homelab/pi-mcp-oauth -- bao-exec shared/opengateway -- node cli.js`.
- When the child is `bao-exec` itself, the outer layer passes exactly three variables: `BAO_EXEC_ADDR`, `BAO_EXEC_CREDENTIAL_FILE` (a path) and `BAO_EXEC_DEADLINE_MS`. They are set before any KV key is exported, and `BAO_*` keys are reserved, so KV data cannot override them.
- The inner layer's deadline can only be shorter than the outer one, so the whole chain stays within one 9 s budget. That keeps S03's acceptance (4) under 10 s.
- The final child gets no `BAO_EXEC_*` and no token.
- **Cost:** a Pi start makes 2 logins and 2 audited reads.

## Tightened rule (C02)

`scripts/test-sops-secrets.py`: `HOMELAB_NOT_YET_MIGRATED` is renamed to
`HOMELAB_PENDING_OWNER_DELETION`. It holds the same seven keys.

- A key on that list is allowed in homelab's file only while **no file under `nix/` consumes it**.
- A consumer is any non-comment line matching `sops-nix/secrets/<key>` or `sops.secrets."<key>".path`.
- A bare `sops.secrets."<key>"` declaration is not a consumer. It must stay until the key is unset, because sops-nix needs the key to exist.
- Once the list is empty, homelab's file must hold exactly `openbao-approle.json`, `openbao-init.json` and `openbao-snapshot-token`. The owner's final deletion PR empties the list.

The selftest grows from 11 to 16 cases:
- a key still consumed through `EnvironmentFile` fails, naming `file:line`;
- a key still consumed through `.path` fails;
- a declaration plus a comment passes;
- an empty list with a leftover key fails;
- an empty list without the approle fails.

## Checks

Run from the repo root on the merged tree, which includes the #635 head `517c4c99`.

| Command | Exit | Tail |
|---|---|---|
| `python3 scripts/test-sops-secrets.py` (**mission check**) | 0 | `5 check(s) passed` (7 keys pending owner deletion, none consumed) |
| `python3 scripts/test-sops-secrets.py --selftest` | 0 | `16/16 case(s) as expected` |
| `just secrets-check` | 0 | admin recipient on every rule |
| `STRICT=1 scripts/test-bao-exec.sh` | 0 | `bao-exec: 75 passed, 0 failed` (58 before; nesting cases added) |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | 0 | `bao-hosts: 102 passed, 0 failed` (adds the seed round trip) |
| `FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py` (new) | 0 | `bao-units: 60 passed, 0 failed` |
| `python3 scripts/test-pi-stt.py` | 0 | `pi-stt: ok` (adds env-token cases) |
| `python3 scripts/test-semianalysis-sync.py` (new) | 0 | `11 passed, 0 failed` |
| `python3 -m unittest discover -s pi/bin -p 'test_*.py'` | 0 | `OK` (239 tests) |
| `bash scripts/test-provision.sh` | 0 | `7 pass, 0 fail of 7 steps` |
| `python3 scripts/test-repo-parity.py` | 0 | `3/3 checks passed` |
| `python3 scripts/test-tasktrace.py` | 0 | `6/6 checks passed` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK`. No baseline delta: package names, unit `WantedBy`, sops names and home files are unchanged. |
| `bash scripts/test-nix-layers.sh core` | 0 | `18 passed, 0 failed` |
| `bash scripts/test-pi-dev.sh` | 0 | `passed 19 checks` |

`scripts/test-service-units.py` exits 0 but checks nothing: it scans the stow `systemd/`
directory, which no longer exists. The unit assertions live in the new `test-bao-units.py`.

`test-bao-*` need `bao` and Nix, which CI lacks, so they SKIP in CI. They are local gates.

### Deliberate-break proofs

Each break was reverted afterwards, and the suites were green again.

| Break | Result |
|---|---|
| `EnvironmentFile = %h/.config/sops-nix/secrets/pi-telegram.env` restored on pi-telegram | bao-units exit 1 (`pi-telegram: no EnvironmentFile`, `no unit … EnvironmentFile under sops-nix`). sops-secrets exit 1 (`pi-telegram.env is pending owner deletion but still consumed by nix/services/default.nix:182`). |
| The outer layer stops passing `BAO_EXEC_ADDR` to an inner bao-exec | bao-exec exit 1: `FAIL nested … exit 64 … neither BAO_EXEC_ADDR nor BAO_ADDR is set` |

### Re-run after merging main (#635 and #639, the layer split)

#639 moved the homelab module to `nix/modules/control-plane/default.nix` and Pi to `nix/modules/linux/pi.nix`. S04's changes are ported to both.

- The daemons keep main's enablement model: `fleet.controlPlane.piDaemons.enable` adds `WantedBy`.
- `scripts/test-bao-units.py` now evaluates `homeConfigurations.homelab`. It also asserts that `pi-stt-worker`, `pi-telegram` and `pi-whatsapp` are `WantedBy=default.target` there, and that the semianalysis timer is `timers.target`. On devbox none are enabled.

Every command below exited 0:

| Command | Tail |
|---|---|
| `python3 scripts/test-sops-secrets.py` (+ `--selftest`) | `5 check(s) passed`; `16/16` |
| `STRICT=1 scripts/test-bao-exec.sh` | `75 passed, 0 failed` |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | `102 passed, 0 failed` |
| `FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py` | `64 passed, 0 failed` |
| `python3 scripts/test-pi-stt.py`, `test-semianalysis-sync.py`, pi/bin unittests | ok, `11 passed`, `OK` |
| `bash scripts/test-provision.sh` | `7 pass, 0 fail` |
| `python3 scripts/test-repo-parity.py` | `3/3 checks passed` |
| `python3 scripts/test-tasktrace.py` | `6/6` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | `OK (devbox, homelab, macbook, remote-mumbai, remote-probe)`, no baseline delta |
| `bash scripts/test-nix-layers.sh layers` / `core` | `15 passed` / `18 passed` |
| `bash scripts/test-pi-dev.sh`, `test-openbao-listeners.py`, `test-child-stdio.py`, `test-rataflow.py`, `test-pi-live-config.mjs` | all pass |

`test-pi-live-config.mjs` needed GNU Stow on PATH, which this container lacks. It was run with a temporary stow from nixpkgs.

## Owner runbook

**Order:** write each KV path from stdin first, then switch, then verify live, then unset the sops key.

**Switching before the KV path is written makes that daemon fail closed.** One generation switches every unit at once, so write *all* the paths first.

Prerequisites: the S01–S03 live steps are done. That includes the homelab's access file being declared, as in step-03.md.

### 1. Seed KV on the lab

Root token from the escrow; no value goes in argv.

```sh
ssh homelab
cd ~/dotfiles && git pull --ff-only
openbao-hosts seed homelab        # the 7 sops env keys, through `sops exec-file`; prints path, version and field names only
for n in pi-browserbase pi-google-workspace pi-slack-mcp pi-stt-client; do
  openbao-hosts put-env "host/homelab/$n" < "$HOME/.config/$n.env"
done
openbao-hosts put-value host/homelab/pi-stt-tokens PI_STT_TOKENS < ~/.config/pi-stt-tokens
IFS= read -rs c && printf 'passport_session_id=%s' "$c" | openbao-hosts put-value host/homelab/pi-semianalysis-cookie PI_SEMIANALYSIS_COOKIE; unset c   # paste a FRESH cookie: this fixes the 403
```

`seed` refuses the whole batch, before any write, if any key is missing or has a field `bao-exec` would reject.

### 2. Switch

```sh
ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch'
```

Then edit the host's untracked MCP config: change the browserbase, Slack and Google Workspace servers to `bao-exec`, as in the inventory above.

### 3. Verify live: acceptance items (2)–(5)

```sh
c(){ jq -c --arg p "$1" 'select(.type=="request" and .request.path==$p)' ~/.local/state/openbao/audit.log | wc -l; }
# (2) active, with one audited read of its own path per start
for u in pi-stt-worker pi-telegram pi-whatsapp; do p=secret/data/host/homelab/$u
  r0=$(c $p); systemctl --user restart $u; sleep 5; echo "$u $(systemctl --user is-active $u) reads=$(( $(c $p)-r0 ))"; done   # expect: active reads=1
r0=$(c secret/data/host/homelab/pi-semianalysis-cookie); systemctl --user start semianalysis-sync
echo $(( $(c secret/data/host/homelab/pi-semianalysis-cookie)-r0 ))   # expect 1; Result=success
r0=$(c secret/data/host/homelab/pi-mcp-oauth); g0=$(c secret/data/shared/opengateway); pi --version
echo $(( $(c secret/data/host/homelab/pi-mcp-oauth)-r0 )) $(( $(c secret/data/shared/opengateway)-g0 ))   # expect "1 1"
# (3) after shredding the migrated plaintext files
ls ~/.config/*.env 2>/dev/null | grep -E 'pi-(browserbase|google-workspace|slack-mcp|stt-client|stt-worker|telegram|whatsapp|mcp-oauth|opengateway)\.env'; echo $?   # expect 1 (none)
# (4) after the fresh cookie is written
journalctl --user -u semianalysis-sync --since -5min --no-pager | grep -c 'auth 403'   # expect 0
# (5) restart each daemon
for n in pi-stt-worker pi-telegram pi-whatsapp; do systemctl --user restart $n; done; sleep 10
systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp   # expect: active ×3
```

Also expect one extra read of `host/homelab/pi-stt-tokens` per pi-stt-worker start, and one of
`host/homelab/pi-stt-client` per pi-telegram start: these are the outer layers.

**Acceptance (2), "the provisioning stack is active", does not apply as written.** The stack is
disabled on the homelab (`fleet.services.fleetProvision.enable = false`), because the fleet was
decommissioned. Its units are switched to bao-exec. When the owner re-enables the stack,
`fleet-provision-postgres`, `fleet-provision-temporal-schema` and `fleet-provision-temporal`
should be active, with one audited read each of `host/homelab/fleet-provision-{postgres,temporal}`.

### 4. Delete the sops copies

Do this per key, only after that key's consumer is verified. In one change:
- `sops unset secrets/homelab.yaml '["<key>"]'`
- remove its `sops.secrets` entry from `nix/modules/control-plane/default.nix`
- remove its name from `HOMELAB_PENDING_OWNER_DELETION`

| Key | Where its `sops.secrets` entry is |
|---|---|
| `pi-stt-worker.env` | the `sops.secrets = { … }` block |
| `pi-telegram.env` | the same block |
| `pi-whatsapp.env` | the same block |
| `pi-mcp-oauth.env` | the same block |
| `pi-opengateway.env` | the same block |
| `fleet-provision-postgres.env` | its `lib.mkIf … enable` declaration |
| `fleet-provision-temporal.env` | its `lib.mkIf … enable` declaration |

When the list is empty, the check demands exactly the three OpenBao keys. `openbao-approle.json`
must therefore already be in the file.

Then shred these plaintext files on the lab:
- `~/.config/pi-{browserbase,google-workspace,slack-mcp,stt-client}.env`
- `~/.config/pi-stt-tokens`
- `~/.config/pi-semianalysis-cookie`

## Notes

- **pi-whatsapp's own pi children bypass bao-exec.** The daemon is pinned to `~/.local/bin/pi`, not the Nix wrapper. This predates S04. pi-telegram finds `pi` on its PATH, so its children now go through the nested wrapper and get the MCP OAuth key.
- **The old `agents` list in `openbao.nix`** still declares a `pi-browserbase` AppRole that reads `secret/data/pi-browserbase`. That role is superseded by `host-homelab` and is left for a cleanup with `openbao-agents revoke`.
- **The `Claude-Session` line in the S04 commit trailer** names no model. It is left as is.
