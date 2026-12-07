# openbao-unseal — CI test suite

## Purpose

This suite guards how the homelab's OpenBao comes back after a restart. It
answers one question against a real server. When the server process is
killed and started again, does the unseal step that `openbao.service` runs
on every start (its `ExecStartPost`) unseal it on its own? And does that step
stay bounded, idempotent, safe to run twice at once, and silent about every
share and the root token?

## Overview

Before mission openbao-secret-delivery S06, only the boot oneshot
`openbao-unseal.service` unsealed the node. A oneshot with `RemainAfterExit`
runs once per boot. So a `systemctl --user stop/start openbao`, or a
`Restart=always` after a crash, left the node sealed, and every bao-exec
consumer failed with exit 70 until a human acted. Now `openbao.service` runs
the same script as `ExecStartPost=-env BAO_ADDR=… OPENBAO_INIT_FILE=…
OPENBAO_UNSEAL_WAIT=… /bin/bash <openbao-unseal>`. The boot oneshot stays.

The suite starts a real, non-dev `bao server`: raft storage in a temp dir,
one TCP listener on a random 127.0.0.1 port, `tls_disable`. It runs
`bao operator init` (5 shares, threshold 3) into a 0600 `init.json`, the same
shape as the sops escrow. The script under test is
`nix/services/openbao-unseal.sh`, wrapped as `writeShellApplication` wraps
it. It is called with the unit's argv shape. The wait comes from
`unsealWait` and the variable names from `unsealEnv` in
`nix/services/openbao.nix`. The server is killed at the end.

No systemd user manager is used, so the ExecStartPost is driven directly,
right after the server process is forked, as systemd does for a
`Type=simple` unit.

Entry: `scripts/test-openbao-unseal.sh`. Its `# Paths:` header names the
script, the module, the suite and this doc.

## What the suite covers

- **Init.** 5 shares, threshold 3 and a root token, in a mode 600 file.
- **1. First unseal.** Exit 0, `sealed=false`. The output is progress counts
  only.
- **2. Idempotent.** A run on an unsealed node prints "already unsealed" and
  exits 0.
- **3. Restart.** The node is sealed with `bao operator seal`, the server is
  killed (SIGKILL) and started again, and the ExecStartPost line runs alone.
  It exits 0 and the node reads `sealed=false`. The boot oneshot plays no
  part.
- **4. Concurrent.** After another kill and start, two runs at once both exit
  0, and the node ends unsealed. OpenBao ignores a share it already holds
  for the current attempt.
- **4b. Traced.** The same after a restart under `bash -x`. The script turns
  tracing off before it reads the escrow.
- **5. Missing escrow.** Exits non-zero within 2 s, posts nothing, and names
  the missing file.
- **6. No listener.** Exits non-zero within `unsealWait` + 10 s.
- **7. No leak.** None of the 5 base64 shares, the 5 hex shares or the root
  token appears in any captured stdout or stderr, the server log included.
  The needles reach `grep` from a 0600 file, never through argv. A line that
  holds one is withheld from the printed output.

## How to run

    scripts/test-openbao-unseal.sh
    STRICT=1 scripts/test-openbao-unseal.sh

`bao`, `jq`, `curl` and `python3` must be on PATH, or `bao` in
`~/.nix-profile/bin`. `BAO_BIN` overrides the binary. To run a built store
script instead of the wrapped source, set
`OPENBAO_UNSEAL_BIN=/nix/store/…-openbao-unseal/bin/openbao-unseal`.

## Runtime and SLA

About 45 s, and 30 s of that is check 6 waiting out `unsealWait`. Loopback
only, no build, no live session, and `$HOME` is not touched. The budget is
2 min.

## Coverage result

10/10 checks pass on the shipped tree. Making the script echo the body it
posts fails check 7 (15 lines hold a share). Two breaks of the unit are
caught by `scripts/test-openbao-listeners.py` instead: dropping the `-` from
the ExecStartPost, and raising `unsealWait` to 90.

## Known gaps

- CI has no `bao`, so in CI the suite SKIPs (dual mode). It is a local
  pre-merge gate for changes to the unseal script. `STRICT=1` makes a
  missing tool a failure.
- It runs no systemd unit. The unit's rendered lines are locked by
  `scripts/test-openbao-listeners.py`: the `-`, the shared script, the local
  `BAO_ADDR`, the wait and `TimeoutStartSec`. That the user manager really
  runs ExecStartPost after a start is a live check on the lab (mission S06).
