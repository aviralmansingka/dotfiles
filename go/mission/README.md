# Mission CLI

Vault-backed mission and attempt ledger, with JSON as the default agent interface.
The optional Charm UI is available with `mission ui`. Requires Go 1.26+ on macOS or
Linux. This source continues the earlier mission prototype; existing vault records
remain readable and the process-managed `run` contract remains available.

From the dotfiles checkout:

```sh
./scripts/install-missions
mission --json help
```

The agent protocol is in the [missions skill](../../agents/.agents/skills/missions/SKILL.md).

Data lives under `$MISSION_VAULT/6_missions/<repo>/<mission-slug>/` (default
`~/vault`). `mission repo add` registers a checkout per host. Each mission stores
its brief, ordered steps, human checkpoints, attempt history, structured progress,
check evidence, and transcript snapshots. The local vault lock is single-host;
synced copies do not provide a distributed claim protocol.

Use title-only `--step` arguments when creating work, then `steps` and `step edit`
to customize it. Presets are `nonempty-artifact`, `json-valid`, `go-test`, `cmd:<command>`,
and `advisory:<check>`.
Checks run outside the vault lock and bind their evidence to the artifact and
declared source fingerprint. They do not make arbitrary shell commands hermetic.
Do not change the brief or edit generated state while an attempt is active.

`workspace` prepares or adopts one linked worktree per mission. It accepts a local
base branch, records the starting commit, and never creates a mux session.
`close` retires a mission record: it sets `status: closed` with `closed_at` and a
note, refuses open work unless you add `--force`, and reports `already: true` on a
second close. A closed mission refuses every command that needs live work, so it
never offers work or revives its deleted checkout. `/cleanup` calls it.
`attach` binds an existing Pi session after checking its file header and worktree.
`progress` stores status, summary, next action, blocker, and hashed evidence using
stable event IDs. A `ready` report does not pass a step. `finish` reports completion;
the Pi 1.5+ adapter later calls `settle` at its final settlement boundary, and the CLI runs checks.

`record` is the owner's way to log a step done outside the runner, such as a
merged PR or a commit: it takes `--evidence REF` and `--note`, writes an attempt
with execution `record` and no token or process, and runs the step's checks. Use a
runner or Pi attempt when an agent does the work; use `record` when the work is
already done. `finish --owner`, `fail --owner --note`, and `abandon --owner` let
the owner close an attempt without its token or from another host. A check
written `advisory:<check>` records its verdict and log but never blocks a step.

Claims are local capabilities, not an OS security boundary. Same-user processes
can read the vault and credential cache. The `--human` flag records an explicit
attestation; it does not authenticate a human. Required checks and runtime hooks
assume a trusted local adapter. This version does not automatically recover a
lost credential, replace an owner, clear a crashed verifier, or retry an ambiguous
launch. Preserve the ledger and inspect the existing owner first.

Every save carries the revision it was loaded from and refuses to replace a
ledger that already moved; the failure code is `revision_conflict`. The mission
directory keeps `journal.jsonl`, one line per save with the command, base revision,
new revision, and attempt count. `mission repair` replays an interrupted step edit
and re-admits `attempts/NNN.md` projections that the ledger lost, with the owning
attempt and step restored.

Run `bash scripts/test-missions.sh` from the repository root for Go tests, vet,
and the Pi adapter contract tests using a real CLI and isolated Git worktrees.
No model request or live multiplexer process is required.

## Chat bus

The CLI also carries a chat bus for agents and humans on one host. It uses its
own SQLite store, `$MISSION_BUS` or `~/.local/state/mission/bus.db`, never the
vault. Each command prints one JSON envelope with `data.next` (`tail` streams).

```sh
mission whoami | actors                    # identity: $USER/PROFILE via --as or $MISSION_ACTOR
mission channels [prefix] | channels create PATH [--private]
mission post CHANNEL|ID TEXT [--file F] [--label k=v]... [--idempotency-key K]
mission reply ID TEXT [--file F] [--label k=v]... [--idempotency-key K]
mission read [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID] [--before ID] [--limit N] [--last N] [--mark]
mission tail [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID | --last N] [--json]
mission wait [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID] [--timeout 30m]
mission inbox [--unread] [--reason mention|thread|channel] [--wait D] [--after ID] [--limit N]
mission inbox mark ID [--unread] | inbox mark --through ID
mission inbox follow CHANNEL|ID | inbox unfollow CHANNEL|ID | inbox follows
```

`@name` mentions `$USER/name` when that profile exists, else the bare user
`name` (`@aviral` reaches the human); an unknown mention rejects the post and
names the closest actors. Wrap a literal `@word` in backticks. `read --last N`
shows the newest N messages. Mark only the inbox entries you handled. Message
ids only increase and may have gaps, so compare cursors with "greater than".
`wait` exits 1 on timeout; `inbox --wait` returns `timed_out: true`. Private
channels are hidden from listings, not access-controlled. The agent loop is in the missions skill § Comms.
