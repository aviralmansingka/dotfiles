# S03 — bao-exec in the core, failing closed

Mission: `dotfiles/openbao-secret-delivery`.

**Status:** the offline half is done; live items (3)–(5) are **pending owner**.

**Where bao-exec lives:** the core module, `nix/modules/core/default.nix`. It first shipped from `nix/modules/shared` and was ported to core when #636 (nix-common-core) renamed that module.

**What it replaces:** an earlier wrapper that existed only on the homelab and was never merged (`~/.local/bin/bao-exec`, a `bao` stow package from mission openbao-foundation-and-first-consumer). It is rewritten from scratch, on the AppRole login + KV read pattern of `openbao-agents.sh`. One detail is kept from the old wrapper: the private temp dir for the token.

## Changes

| File | Change |
|---|---|
| `nix/packages/bao-exec/{bao-exec.sh,default.nix}` | **New.** `bao-exec PATH -- COMMAND [ARGS…]`. See "How bao-exec runs" below. |
| `nix/lib/bao-exec.nix` | **New.** Holds the package, `addr` (the Serve name) and the unit helper `service { path; command; restartSec ? 10; … }`. The helper renders `ExecStart = bao-exec PATH -- CMD`, `Restart=on-failure`, `RestartSec=10`, `StartLimitIntervalSec=300`, `StartLimitBurst=40` (at most 31 starts per 300 s, so it keeps retrying through an outage) and `BAO_EXEC_ADDR=<serve>`. S04 uses it; no daemon is migrated here. |
| `nix/modules/core/default.nix` | bao-exec is added to `home.packages` on every host. `nix/modules/remote/pi.nix` sets core's `fleet.pi.package` to the homelab's bao-exec-wrapped Pi build. |
| `nix/packages/pi/default.nix`, `nix/modules/remote/pi.nix`, `nix/modules/remote/homelab.nix` | The Pi wrapper's `sopsEnvFile` hook is replaced by `baoExecPath`. On the homelab, `fleet.pi.openGatewayKvPath = "shared/opengateway"`, so the wrapper runs `bao-exec shared/opengateway -- node …cli.js`. Every other host keeps the empty default, and its wrapper is unchanged. The `pi-opengateway.env` sops key and its declaration are **kept**; deleting them waits for C02/S04. |
| `nix/services/openbao-host-shared.json`, `openbao.nix`, `openbao-host-policy.hcl` | Per-host shared-path grants, kept as data: exact paths, read only, globs and `..` refused at evaluation. Only `host-homelab` gets `secret/data/shared/opengateway` (and its metadata). S05 grants devbox, the Mac and the fleet. |
| `scripts/test-bao-exec.sh`, `docs/ci-tests/bao-exec.md` | **New.** The mission check: a dev-mode suite (see Checks). |
| `scripts/test-bao-hosts.sh` | Nine new checks, now 77: homelab reads `shared/opengateway`; devbox gets 403 on it; neither host can read another shared path or list `shared/`; every grant is an exact path. |
| `tests/nix-baseline/*.json` | Re-baselined, per the rule from nix-common-core. See below. |
| Docs | `docs/secrets.md` (a new "Reading a secret: `bao-exec`" section), `docs/ci-tests/README.md`, `docs/ci-tests/bao-hosts.md`. |

### How bao-exec runs

1. It logs in with the access file `BAO_EXEC_CREDENTIAL_FILE`. The default is the sops-nix `openbao-approle.json`, which holds `{role_id, secret_id}`.
2. It reads `secret/data/PATH` from `BAO_EXEC_ADDR`, or `BAO_ADDR` if that is unset.
3. The token and the request bodies stay in a private 0700 `mktemp -d` directory, which is removed before exec.
4. The child gets only the KV keys. `BAO_TOKEN`, `VAULT_TOKEN` and `BAO_EXEC_*` are stripped from its environment.
5. Reserved keys are refused rather than skipped: `PATH`, `LD_*`, `DYLD_*`, `BAO_*`, `IFS`, `BASH_ENV` and similar.
6. Every call uses curl `--connect-timeout 3 --max-time 8`, inside a 9 s overall budget.

On the homelab, bao-exec too must use the Serve name, `https://homelab.tail1b3b66.ts.net:8200`. The S02 roles are bound to the tailnet /32 as seen through Serve. The lab's own `BAO_ADDR` stays `127.0.0.1`.

### Exit codes

When it cannot run the command, bao-exec exits with one of these codes. The message on stderr always names the address and the cause.

| Code | Cause |
|---|---|
| 64 | usage, a bad PATH, or no/malformed address |
| 65 | the access file is missing |
| 66 | the access file is malformed |
| 69 | unreachable: connection refused, a timeout, TLS, or a 502/504 from Serve |
| 70 | sealed |
| 71 | login denied |
| 72 | read denied (403) |
| 73 | not found (404) |
| 74 | empty entry |
| 75 | an invalid or reserved key, or a non-scalar value |
| 76 | an unexpected answer |
| 77 | the temp dir could not be created |

Once the command runs, the exit code is the command's own.

### Fleet credential file: S05 has to decide its format

bao-exec cannot use the provisioner's file as it stands:

- `ops/provision/internal/adapters/openbao/bootstrap.go` writes a single-use response-wrapping token, `<bootstrap_dir>/<id>/approle-wrap-token`, with a 10-minute TTL.
- It is written on the provisioning machine, not on the fleet host, and it carries no role_id.
- Unwrapping it consumes it, so bao-exec would burn it on the first start.
- `docs/provisioning.md` §5 mentions a 0600 file on the host, but no code writes one.

bao-exec supports only `{role_id, secret_id}`. S05 has to define a host-side file in that format, and decide who unwraps the bootstrap token into it.

## Checks

All commands were run from the repo root, after merging main.

| Command | Exit | Tail |
|---|---|---|
| `STRICT=1 scripts/test-bao-exec.sh` (**mission check**; OpenBao 2.7.3 dev mode) | 0 | `bao-exec: 58 passed, 0 failed (11s)` |
| `BAO_BIN=/nonexistent/bao scripts/test-bao-exec.sh` | 0 | `SKIP bao-exec: missing bao` (exits 1 under `STRICT=1`) |
| `BAO_EXEC_BIN=<nix-built>/bin/bao-exec scripts/test-bao-exec.sh` | 0 | `54 passed` (the curl-argv shim checks do not apply to the built binary) |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | 0 | `bao-hosts: 77 passed, 0 failed` |
| `just secrets-check && python3 scripts/test-sops-secrets.py` | 0 | `5 check(s) passed` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline`, after `--write` | 0 | `OK (macbook, remote, remote-devbox, remote-mumbai, remote-probe)` |
| `python3 scripts/test-repo-parity.py` | 1 | The same 48 P4 failures as `origin/main`; S03 adds none. Two of them, the literal `secrets/devbox.yaml` and `secrets/macbook.yaml` in `docs/secrets.md`, are being reworded in #633. |
| `scripts/test-pi-dev.sh` | 0 | `passed 19 checks` |
| `nix-build` of bao-exec (its shellcheck runs during the build) | 0 | — |
| `nix-store --realise` of homelab's pi wrapper | 0 | `export BAO_EXEC_ADDR='https://homelab.tail1b3b66.ts.net:8200'; exec …/bao-exec shared/opengateway -- …/node …/cli.js "$@"` |

Two defects were found and fixed while testing:

- The Nix bash has no `compgen`, so the first `BAO_EXEC_*` strip silently did nothing. Only the run against the built binary caught it; the strip now uses `${!BAO_EXEC_@}`.
- When OpenBao is stopped, Serve answers 502. That is now treated as unreachable (exit 69) and tested.

### Nix baseline delta (`scripts/nix-profile-dump --write tests/nix-baseline`, rex evaluated with the stub)

| Output | Change |
|---|---|
| macbook, remote-devbox, remote-mumbai, remote-probe | packages `+ bao-exec` |
| remote (homelab) | packages `+ bao-exec`, `+ openbao-hosts`<br>homeFiles `+ .config/openbao/policies/host-{devbox,homelab,macbook}.hcl`, `+ .config/systemd/user/openbao-serve.service`, `+ .config/systemd/user/default.target.wants/openbao-serve.service`<br>systemdUserUnits `+ openbao-serve.service: ["default.target"]` |

The `remote` entries other than bao-exec are the drift from S01/S02 (#629, #634) that the commander flagged. `approved-deltas.json` is unchanged (`{}`).

The flake inputs were evaluated offline. The pinned nixpkgs, home-manager and sops-nix revisions were added to the store as their locked NARs, using `nix-store --add-fixed --recursive sha256` on `git archive` of each pinned rev, and each store path equals the `narHash` path in `flake.lock`.

### Deliberate-break proofs

Each break was reverted, and the suite was green again afterwards.

| Break | Result |
|---|---|
| On a 403/404 read, run the command with an empty environment | exit 1: `forbidden … got exit 0, marker RAN`, `missing … marker RAN` |
| Drop `unset BAO_TOKEN` | exit 1: `FAIL BAO_TOKEN is stripped from the child` |
| Also grant devbox `shared/opengateway` | bao-hosts exit 1, 3 failures |
| Grant homelab `shared/*` | bao-hosts exit 1, 3 failures, and the Nix assert refuses it |

### `scripts/test-bao-exec.sh` output (STRICT=1)

```
bao-exec: OpenBao v2.7.3 (refs/tags/v2.7.3), committed 1970-01-01T00:00:00Z (cgo), dev server on http://127.0.0.1:59901
PASS one start is exactly one audited read of secret/data/test/app (1)
PASS one start is exactly one audited AppRole login (1)
PASS OpenBao up: bao-exec exits 0 and runs the command (exit 0)
PASS the child sees OPENGATEWAY_API_KEY with the stored value
PASS a multi-line value with quotes, $ and backticks arrives byte for byte
PASS a number is exported as its text
PASS BAO_TOKEN is stripped from the child
PASS VAULT_TOKEN is stripped from the child
PASS every BAO_EXEC_* is stripped from the child
PASS BAO_ADDR passes through unchanged
PASS PATH passes through unchanged (no runtime-input prefix)
PASS neither role_id nor secret_id is anywhere in the child's environment
PASS no OpenBao token (s./hvs./hvb.) is in the child's environment
PASS the child's argv is exactly the command given
PASS the private temp dir was gone before exec (child saw an empty TMPDIR)
PASS no temp dir is left behind after the run
PASS bao-exec printed nothing on success
PASS the parent shell does not see the key (rc=0 key=<unset>)
PASS the command's own exit code comes back (42, got 42)
PASS unreachable: exit 69, names http://127.0.0.1:40249 and 'connection refused', command not run
PASS unreachable (closed port) fails in under 10 s (28 ms)
PASS hang: exit 69, names http://127.0.0.1:41497 and 'timed out', command not run
PASS a server that never answers fails in under 10 s (8033 ms)
PASS bad-gateway: exit 69, names http://127.0.0.1:51005 and 'unreachable (HTTP 502 from the proxy in front of OpenBao', command not run
PASS forbidden: exit 72, names http://127.0.0.1:59901 and 'read of secret/data/test/other denied (HTTP 403', command not run
PASS missing: exit 73, names http://127.0.0.1:59901 and 'secret/data/test/missing not found (HTTP 404)', command not run
PASS empty: exit 74, names http://127.0.0.1:59901 and 'holds no keys', command not run
PASS badkey: exit 75, names http://127.0.0.1:59901 and '"not-an-identifier"', command not run
PASS reserved: exit 75, names http://127.0.0.1:59901 and '"LD_PRELOAD"', command not run
PASS bad-secret-id: exit 71, names http://127.0.0.1:59901 and 'AppRole login denied (HTTP 400', command not run
PASS malformed-json: exit 66, names http://127.0.0.1:59901 and 'malformed credential file', command not run
PASS malformed-shape: exit 66, names http://127.0.0.1:59901 and 'malformed credential file', command not run
PASS no-credential: exit 65, names http://127.0.0.1:59901 and 'cannot read the credential file', command not run
PASS no-addr: exit 64, names BAO_ADDR and 'neither BAO_EXEC_ADDR nor BAO_ADDR is set', command not run
PASS exec-addr-wins: exit 69, names http://127.0.0.1:40249 and 'connection refused', command not run
PASS path '../etc/passwd': exit 64, names  and 'refusing PATH', command not run
PASS path '/test/app': exit 64, names  and 'refusing PATH', command not run
PASS path 'test/app ': exit 64, names  and 'refusing PATH', command not run
PASS path 'test/../app': exit 64, names  and 'refusing PATH', command not run
PASS path 'test//app': exit 64, names  and 'refusing PATH', command not run
PASS path 'test/app?x=1': exit 64, names  and 'refusing PATH', command not run
PASS path '': exit 64, names  and 'refusing PATH', command not run
PASS no-separator: exit 64, names  and 'usage:', command not run
PASS no-command: exit 64, names  and 'usage:', command not run
PASS sealed: exit 70, names http://127.0.0.1:59901 and 'OpenBao is sealed', command not run
PASS no temp dir is left behind by any failure
PASS no run printed the secret value, the secret_id or the role_id
PASS no run printed the multi-line value
PASS curl was called (the argv log is not empty)
PASS no curl argument holds the role_id, the secret_id or the value
PASS no curl argument holds a token or an X-Vault-Token header
PASS curl's timeouts are --connect-timeout 3 and at most --max-time 8
PASS the helper evaluates offline (exit 0)
     unit: {"Service":{"Environment":["BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200"],"ExecStart":"/nix/store/00000000000000000000000000000000-bao-exec/bin/bao-exec host/homelab/pi-telegram --
PASS ExecStart is bao-exec PATH -- COMMAND
PASS Restart=on-failure and RestartSec=10
PASS the start limit never stops a 10 s retry loop (burst > interval/RestartSec)
PASS BAO_EXEC_ADDR is the Serve name, not loopback
PASS the helper refuses a bad path at evaluation time

bao-exec: 58 passed, 0 failed (11s)
```

### Re-run after merging main with #633 and #636

Each command below exited 0:

| Command | Tail |
|---|---|
| `STRICT=1 scripts/test-bao-exec.sh` | `bao-exec: 58 passed, 0 failed (10s)` |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | `bao-hosts: 77 passed, 0 failed (8s)` |
| `python3 scripts/test-sops-secrets.py` | `sops-secrets: 5 check(s) passed, 0 skipped` |
| `python3 scripts/test-repo-parity.py` | `repo-parity suite: 3/3 checks passed, 0 failed` |
| `python3 scripts/test-tasktrace.py` | `6/6 checks passed` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | `OK (macbook, remote, remote-devbox, remote-mumbai, remote-probe)` |
| `bash scripts/test-nix-layers.sh core` | `nix-layers core: 18 passed, 0 failed` |

The baselines needed no `--write`: the merge combined the `+ bao-exec` entries with main's re-baselined files, and `approved-deltas.json` is main's, unchanged.

## Live verification — pending owner

### Prerequisites, in this order

Pi on the homelab fails closed once this generation is switched in. It exits 65 until the access file exists and 73 until the KV value exists. So do steps 1–3 **before** step 4, the switch.

1. The S01 and S02 live steps are done. Serve is up, the C01 grant is applied, `openbao-hosts converge` has run, and `just bao-rotate homelab` has added `openbao-approle.json` to homelab's sops file.
2. Declare the access file in `nix/modules/control-plane/default.nix` with `sops.secrets."openbao-approle.json".mode = "0400";`, committed with the rotate output. Adding it before the key exists would break activation.
3. Write the Open Gateway key into KV on the lab. The value goes in on stdin, never in argv:
   ```sh
   ssh homelab 'sed -n "s/^OPENGATEWAY_API_KEY=//p" ~/.config/sops-nix/secrets/pi-opengateway.env | tr -d "\n" |
     BAO_TOKEN=$(jq -r .root_token ~/.config/sops-nix/secrets/openbao-init.json) bao kv put secret/shared/opengateway OPENGATEWAY_API_KEY=-'
   ```
   If the env file quotes the value, strip the quotes first.
4. Switch the homelab to this generation and load the policy: `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch'`, then `ssh homelab openbao-hosts converge homelab`.
5. After the switch, remove the old wrapper that exists only on the homelab: `~/.local/bin/bao-exec` and the `bao` stow link (`stow -D bao` from the dotfiles checkout on the lab).

### (3) The key is only in the child's environment

S04 migrates the daemons, so this uses a transient unit:

```sh
systemd-run --user --unit=bao-exec-probe -p Restart=on-failure -p RestartSec=10 \
  -E BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200 ~/.nix-profile/bin/bao-exec shared/opengateway -- sleep 3600
PID=$(systemctl --user show -p MainPID --value bao-exec-probe)
tr '\0' '\n' </proc/$PID/environ | grep -c '^OPENGATEWAY_API_KEY='    # expect 1
for p in /proc/[0-9]*; do grep -qaz '^OPENGATEWAY_API_KEY=' $p/environ 2>/dev/null && echo ${p#/proc/}; done   # expect only $PID
```

### (4) OpenBao stopped

```sh
systemctl --user stop openbao
time pi --version; echo exit=$?
systemctl --user show -p SubState,NRestarts bao-exec-probe
systemctl --user start openbao
```

Expected:

- `pi` exits 69 in under 10 s, with `bao-exec: https://homelab.tail1b3b66.ts.net:8200: unreachable (HTTP 502 from the proxy in front of OpenBao…`.
- The probe unit shows `SubState=auto-restart`, with NRestarts climbing every ~10 s.
- Once `openbao` and the unseal oneshot are back, the unit recovers.

### (5) Exactly one audited read per unit start

```sh
c(){ jq -c --arg p "$1" 'select(.type=="request" and .request.path==$p)' ~/.local/state/openbao/audit.log | wc -l; }
r0=$(c secret/data/shared/opengateway); l0=$(c auth/approle/login)
systemctl --user restart bao-exec-probe; sleep 3
echo $(( $(c secret/data/shared/opengateway)-r0 )) $(( $(c auth/approle/login)-l0 ))   # expect "1 1"
systemctl --user stop bao-exec-probe
```

## Notes

- **Token lifetime.** The token bao-exec gets lives up to its 15-minute TTL. It never touches disk after exec, but the host policy has no `revoke-self`, because the roles set `token_no_default_policy`, so bao-exec cannot revoke it. Adding `auth/token/revoke-self` to the host policy would allow an immediate revoke. That is left as a possible follow-up.
- **Pre-existing eval failure.** The tracked symlink `agents/.agents/skills/terminal-browser` still breaks a pure eval of `homeConfigurations.remote.activationPackage` on Linux. This was already reported.
