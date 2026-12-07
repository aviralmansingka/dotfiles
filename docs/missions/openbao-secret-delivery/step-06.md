# S06 — Outage and reboot drill

Mission: `dotfiles/openbao-secret-delivery`.

**Status:** the drill itself is entirely live and **pending owner**. Nothing was rebooted or stopped from the cloud.

**What this PR carries:**
- The drill runbook below.
- One fix found while preparing it, which the commander decided to make. Without it, acceptance (5) would fail: a stopped or crashed OpenBao would come back sealed, and every consumer would loop on exit 70 until a human acted.

## The fix: unseal on every server start

Before this PR, `openbao-unseal.service` was a boot-time oneshot (`RemainAfterExit`, `WantedBy=default.target`). Nothing re-ran it when `openbao.service` was started again, or auto-restarted after a crash.

| File | Change |
|---|---|
| `nix/services/openbao.nix` | `openbao.service` gains `ExecStartPost=-…/env BAO_ADDR=http://127.0.0.1:8200 OPENBAO_INIT_FILE=%h/.config/sops-nix/secrets/openbao-init.json OPENBAO_UNSEAL_WAIT=30 /bin/bash …/openbao-unseal` and `TimeoutStartSec=90`. The leading `-` means an unseal failure never fails the server. The server's own `Environment` is still only `PATH`. `env` carries one path and two settings, never a share or token. The boot oneshot is kept and runs the same command with the same environment. |
| `nix/services/openbao-unseal.sh` | Audit hardening. `set +x` before anything is read, so a traced run cannot print a share. The wait drops from 90 s to 30 s. `bao status` is bounded by `BAO_CLIENT_TIMEOUT=5`, and the share POSTs by `--max-time 5`, so the worst case is about 58 s, under the 90 s start timeout. jq's stderr is dropped while it parses the escrow, because a jq type error quotes the value. Its output is only `progress n/t sealed X`, `already unsealed` or `unsealed`. |
| `scripts/test-openbao-listeners.py` | New check 5 (32 checks in all), detailed below. |
| `scripts/test-openbao-unseal.sh` (new), `docs/ci-tests/openbao-unseal.md` | The dev-mode proof against a real non-dev server. |
| `docs/secrets.md`, `docs/ci-tests/{README,openbao-listeners}.md` | "A restart re-seals" becomes "a restart unseals itself". |

Check 5 asserts that:
- exactly one `ExecStartPost` runs openbao-unseal, and it starts with `-`;
- it runs the same command as the oneshot, with the same `BAO_ADDR`, `OPENBAO_INIT_FILE` and `OPENBAO_UNSEAL_WAIT`;
- its `BAO_ADDR` is the local listener `127.0.0.1:8200`, not 8210;
- the wait is ≤ 30 s in both units, and `TimeoutStartSec` is above it;
- no environment carries anything beyond `PATH` and those three variables;
- the oneshot is still `WantedBy=default.target`.

**Why the two paths don't fight.** A `Type=simple` unit is not "started" until its `ExecStartPost` returns, and the oneshot is `After=openbao.service`. At boot, the oneshot therefore runs after the post step. It is either a no-op, or it does the unseal itself when the escrow was not yet published, since sops-nix is not ordered before the server. Concurrent runs are safe: OpenBao ignores a share it already holds, and the test proves it.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `STRICT=1 python3 scripts/test-openbao-listeners.py` | 0 | `passed 32, failed 0` |
| `STRICT=1 scripts/test-openbao-unseal.sh` | 0 | `passed 10, failed 0 (42 s)` |
| `STRICT=1 scripts/test-bao-exec.sh` | 0 | `75 passed, 0 failed` |
| `FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py` | 0 | `64 passed, 0 failed` |
| `python3 scripts/test-repo-parity.py` | 0 | `3/3` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK` |

These were first run on S06's branch, based on the S05 tip.

### Re-run after merging main (#642, S05)

Every command exited 0:

| Command | Tail |
|---|---|
| `STRICT=1 python3 scripts/test-openbao-listeners.py` (rex stub) | `passed 32, failed 0` |
| `STRICT=1 scripts/test-openbao-unseal.sh` | `passed 10, failed 0 (45 s)` |
| `STRICT=1 scripts/test-bao-exec.sh` | `75 passed` |
| `FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py` | `64 passed` |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | `107 passed` |
| `STRICT=1 bash scripts/test-bao-fleet.sh` | `56 passed` |
| `python3 scripts/test-sops-secrets.py` | `5 check(s) passed` |
| `python3 scripts/test-repo-parity.py` | `3/3` |
| `python3 scripts/test-tasktrace.py` | `6/6` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | `OK (devbox, fleet, homelab, macbook)` (no baseline delta: the unit changes don't alter names, WantedBy or home files) |
| `bash scripts/test-nix-layers.sh layers` / `core` / `fleet` | `15/15`, `16/16`, `15/15` |
| `node scripts/test-ci-self.mjs` | exit 0 (the new suite is discovered) |

### Dev-mode proof (`scripts/test-openbao-unseal.sh`)

The test runs a real non-dev `bao server`: raft storage in a temp dir, a random loopback port, TLS off. It initialises it with 5 shares and threshold 3 into a 0600 escrow. This container has no user systemd manager, so the test runs the exact `ExecStartPost` command line directly. It reads the wait and the variable names from `openbao.nix`.

```
PASS init: 5 shares, threshold 3, root token, in a 600 file
PASS 1 first unseal: exit 0, sealed=false   (progress 1/3, 2/3, 0/3 sealed false; unsealed)
PASS 2 idempotent: exit 0, already unsealed
PASS 3 sealed by bao operator seal
PASS 3 restart: ExecStartPost alone unsealed the restarted server, exit 0, sealed=false, 1249 ms after the start   (SIGKILL + restart; no oneshot)
PASS 4 concurrent: both runs exit 0 (a=0 b=0), sealed=false
PASS 4b traced: under bash -x, exit 0, sealed=false, tracing stopped at 'set +x' (4 trace lines)
PASS 5 missing escrow: exit 1 in 6 ms, nothing posted
PASS 6 no listener: exit 1 after 30 s (bound 30 s + 10 s slack)
PASS 7 no leak: none of 5 b64 shares, 5 hex shares or the root token in 21 captured files
passed 10, failed 0 (42 s)
```

This proves the post step unseals a restarted server. That systemd actually runs `ExecStartPost` on every start, including automatic restarts, is proved only by the live drill.

### Deliberate-break proofs

Each break was reverted afterwards, and the suites were green again at 32/32 and 10/10.

| Break | Result |
|---|---|
| Drop the `-` prefix | listeners exit 1: `ExecStartPost … has no leading '-'` |
| `unsealWait = 90` | listeners exit 1: `OPENBAO_UNSEAL_WAIT = 90; want 1..30` (both units), plus `TimeoutStartSec 90 s does not exceed the unseal wait 90 s` |
| `TimeoutStartSec = 20` | listeners exit 1: `start timeout` |
| The script echoes the share body | unseal exit 1: `FAIL 7 no leak: 15 line(s) hold a share or the token`, with the matching lines withheld from the output |

## Live drill — pending owner

**Prerequisites:**
- The S01–S05 live steps are done.
- On the lab, after this PR merges: `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch'`. Do NOT pull or switch the devbox, because acceptance (3) requires no change there.
- `ssh homelab 'systemctl --user cat openbao | grep -E "^(ExecStartPost|TimeoutStartSec)="'` should show the two new lines.
- The switch itself restarts `openbao.service`, so `ssh homelab 'bao status -format=json | jq .sealed'` should already show `false` with nobody acting. That is the first live proof of the fix.

Record every command's exit code and the timings asked for.

### (1) Reboot, then boot-to-unsealed time

The login user has no sudo, so the owner runs this on the lab itself:

```sh
sudo systemctl reboot
```

Once it is back:

```sh
ssh homelab 'bao status >/dev/null; echo "bao status exit=$?"; bao status -format=json | jq .sealed'   # expect exit=0, false
ssh homelab 'b=$(date -d "$(uptime -s)" +%s)
  l=$(journalctl --user -b -u openbao -u openbao-unseal -o short-unix --no-pager | grep -m1 -E "openbao-unseal: (unsealed|already unsealed)")
  echo "$l"; echo "boot->unsealed: $(( ${l%%.*} - b )) s"
  systemctl --user show openbao-unseal -p ActiveState -p Result -p ExecMainStatus'
```

Record the boot-to-unsealed seconds, `bao status` exit 0, and `ActiveState=active Result=success ExecMainStatus=0`.

At boot, the server's post step may log `OPENBAO_INIT_FILE is unset or unreadable`, because sops-nix has not published the escrow yet. The `-` ignores that failure, and the oneshot then logs `progress …` and `unsealed`. Either `unsealed` line counts.

### (2) The five daemons are active again

```sh
ssh homelab 'systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp semianalysis-sync.timer; echo exit=$?'   # active ×4, exit=0
ssh homelab 'systemctl --user start semianalysis-sync; echo exit=$?; systemctl --user show semianalysis-sync -p Result'   # exit=0, Result=success
ssh homelab 'pi --version; echo exit=$?'   # Pi through its bao-exec wrapper, exit=0
```

### (3) Devbox Pi prompt, devbox unchanged

```sh
ssh devbox 'git -C ~/dotfiles rev-parse HEAD'   # same commit as before the drill
ssh devbox 'pi -p "Reply with the single word ok" --model <the Fireworks model from S05>; echo exit=$?'   # a reply, exit=0
```

### (4) OpenBao stopped

```sh
ssh homelab 'systemctl --user stop openbao; echo exit=$?; systemctl --user is-active openbao'   # exit=0, inactive (a manual stop does not auto-restart)
ssh homelab 'wc -l < ~/.local/state/openbao/audit.log'   # note it as A0
ssh devbox 'time pi -p "Reply with the single word ok"; echo exit=$?'
#   expect within 10 s: bao-exec: https://homelab.tail1b3b66.ts.net:8200: unreachable (HTTP 502 from the proxy in front of OpenBao …); not running …   exit=69
ssh homelab 'systemctl --user restart pi-telegram; sleep 3; systemctl --user status pi-telegram --no-pager | head -5
  journalctl --user -u pi-telegram --since -1min -o cat --no-pager | grep bao-exec
  systemctl --user show pi-telegram -p ExecMainStatus -p NRestarts'
#   expect: activating (auto-restart); the bao-exec unreachable line; ExecMainStatus=69; NRestarts climbing every ~10 s
ssh homelab 'wc -l < ~/.local/state/openbao/audit.log'   # equals A0
```

The audit count equal to A0 shows no request reached OpenBao, so no secret value was used. bao-exec printed `not running <command>` and never exec'd the daemon. Daemons that were already running keep running, because they read their secrets at start.

### (5) OpenBao back: recovery without human action, within 2 × RestartSec = 20 s

```sh
ssh homelab 'time systemctl --user start openbao; echo exit=$?'   # returns once ExecStartPost has run; exit=0
ssh homelab 'bao status -format=json | jq .sealed; journalctl --user -u openbao --since -2min -o cat --no-pager | grep openbao-unseal:'   # false; progress 1/3, 2/3, unsealed
ssh homelab 's=$(date +%s); until systemctl --user is-active -q pi-telegram; do sleep 1; done; echo "pi-telegram active after $(( $(date +%s)-s )) s"'   # ≤ 20 s
ssh devbox 'pi -p "Reply with the single word ok"; echo exit=$?'   # exit=0, with no change on devbox
ssh homelab 'jq -c "select(.type==\"request\" and .request.path==\"secret/data/host/homelab/pi-telegram\") | .time" ~/.local/state/openbao/audit.log | tail -1'   # one read, after the start
```

**Timing.** The unseal finishes about 1–3 s after the start (1.25 s in the dev proof). The daemon retries every 10 s, so the worst case is about 13 s. A retry that lands during the unseal fails with exit 70 (sealed), and the next one succeeds.

**Start limits.** The daemons have `StartLimitIntervalSec=300` and `StartLimitBurst=40`. That is at most about 30 starts per 300 s, so a long outage never trips the limit. If one ever does, run `systemctl --user reset-failed <unit>`.

**Optional crash-path check:**

```sh
ssh homelab 'systemctl --user kill -s KILL openbao; sleep 12; bao status -format=json | jq .sealed'   # false: Restart=always plus ExecStartPost, with no one acting
```
