# bao-exec — CI test suite

## Purpose

This suite guards `bao-exec PATH -- COMMAND` (mission
openbao-secret-delivery, S03). It answers one question against a real
OpenBao: does the command get exactly the KV keys it asked for, and nothing
else, and does every failure stop it from running?

## Overview

`nix/packages/bao-exec/bao-exec.sh` is the body of the `bao-exec` package. It
logs in with the host's AppRole access file, reads `secret/data/PATH`, exports
its keys, and execs the command. It fails closed with a distinct exit code per
cause; the table is at the top of the script. The Pi wrapper uses it on the
lab, and `nix/lib/bao-exec.nix` (`service`) is the unit shape S04 moves the
daemons onto.

A leak or a fallback builds and deploys cleanly, so only a run against a server
catches it. The suite starts a throwaway `bao server -dev` on a random
loopback port, with a file audit device. It creates an AppRole, a policy and a
few KV entries, runs the script against them, and kills the server. Every run
goes through a `curl` shim that logs its argv.

## What the suite covers

- **Happy path.** The child sees `OPENGATEWAY_API_KEY` with the stored value. A
  multi-line value with quotes, `$` and backticks arrives byte for byte, and a
  number arrives as its text. A parent bash that ran `bao-exec` does not see
  the key. The child's argv is exactly the command, and the command's own exit
  code (42) comes back.
- **Child environment.** `BAO_TOKEN`, `VAULT_TOKEN` and every `BAO_EXEC_*` are
  stripped. `BAO_ADDR` and `PATH` pass through unchanged. No role_id, secret_id
  or token is anywhere in it.
- **Disk.** The private temp dir is gone before exec (the child sees an empty
  `TMPDIR`), and no run, success or failure, leaves one behind.
- **Audit.** One start is exactly one audited read of the path and one audited
  AppRole login.
- **Fail closed.** For each case, the suite checks the exit code, that stderr
  names the address and the cause, and that the command (it would touch a
  marker) never ran:

  | Case | Exit |
  |---|---|
  | closed port, under 10 s | 69 |
  | socket that never answers, under 10 s | 69 |
  | 502 from the proxy in front (what Serve answers when OpenBao is stopped) | 69 |
  | 403 read | 72 |
  | 404 | 73 |
  | empty entry | 74 |
  | invalid key | 75 |
  | reserved key (`LD_PRELOAD`) | 75 |
  | bad SecretID | 71 |
  | truncated JSON | 66 |
  | JSON without `secret_id` | 66 |
  | missing file | 65 |
  | no address | 64 |
  | `BAO_EXEC_ADDR` winning over `BAO_ADDR` | 69 |
  | seven bad PATHs (`..`, a leading `/`, whitespace, `//`, `?`, empty) | 64 |
  | no `--` | 64 |
  | no command | 64 |
  | sealed (`bao operator seal`) | 70 |
- **Nesting (S04).** `bao-exec test/app -- <dir>/bao-exec test/inner -- CMD`:
  both entries' keys reach the command and the inner one wins a shared name;
  one audited read of each path and two logins; no `BAO_EXEC_*`, token,
  role_id or secret_id in the final environment; the inner layer still finds
  the address when the caller set only `BAO_EXEC_ADDR` (the unit shape); an
  inner 404 exits 73 without running the command; and an inherited, spent
  `BAO_EXEC_DEADLINE_MS` fails closed with 69, so the chain keeps one budget.
- **Nothing printed, nothing in argv.** Across every run, stdout and stderr hold
  neither the secret value, the secret_id nor the role_id. No curl argument
  holds them, a token, or an `X-Vault-Token` header. Every curl call has
  `--connect-timeout 3` and `--max-time` of at most 8.
- **Unit helper.** `nix/lib/bao-exec.nix` is evaluated with
  `nix-instantiate`, a stub lib and a stub package, offline. `service` renders
  `ExecStart = …/bao-exec PATH -- COMMAND`, `Restart=on-failure`,
  `RestartSec=10`, and a start limit a 10 s retry loop never reaches, with
  `BAO_EXEC_ADDR` set to the Serve name. `outerPaths` adds one bao-exec layer
  per path outside the unit's own path. A bad path, own or outer, fails the
  evaluation.

## How to run

    scripts/test-bao-exec.sh
    STRICT=1 scripts/test-bao-exec.sh   # a missing bao/jq/curl/python3 or nix fails
    BAO_EXEC_BIN=<built>/bin/bao-exec scripts/test-bao-exec.sh

`bao` comes from PATH, `~/.nix-profile/bin` or
`/nix/var/nix/profiles/default/bin` (`nix profile install nixpkgs#openbao`).
`BAO_EXEC_BIN` runs the suite against the Nix-built binary. The curl-argv
checks are skipped there, because the binary puts its own curl first.

## Runtime and SLA

About 11 s, 8 s of which is the never-answering socket. It uses loopback and
temp dirs only, with HOME pointed at one, and touches no real host and no sops
file. The budget is 60 s.

## Coverage result

75/75 pass with OpenBao 2.7.3, and 71/71 (with the curl checks skipped)
against the built binary. Each of these breaks fails it with named checks:

- a read failure falling back to running the command with an empty
  environment;
- `BAO_TOKEN` no longer stripped;
- the outer layer no longer handing `BAO_EXEC_ADDR` to an inner bao-exec.

## Known gaps

- CI has no `bao`, so in CI the suite SKIPs. It is a local pre-merge gate.
- Dev mode is plain HTTP on loopback. The TLS path through `tailscale serve`,
  and the host role's /32 binding behind it, are live checks (S03 acceptance
  (3)–(5)).
- The Pi wrapper's nesting is checked by evaluation in
  `scripts/test-bao-units.py` (docs/ci-tests/bao-units.md).
