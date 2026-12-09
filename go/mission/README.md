# Mission CLI

A vault-backed mission ledger behind a small step vocabulary. JSON is the agent
interface; a terminal gets one readable line per result, and `mission ui` is the
optional Charm desk. Requires Go 1.26+ on macOS or Linux.

From the dotfiles checkout:

```sh
./scripts/install-missions
mission help
```

The agent protocol is in the [missions skill](../../agents/.agents/skills/missions/SKILL.md).

Data lives under `$MISSION_VAULT/6_missions/<repo>/<mission-slug>/` (default
`~/vault`). `mission repo add` registers a checkout per host. Each mission stores
its brief, ordered steps, human checkpoints, run history, structured progress,
check evidence, and transcript snapshots. Run heartbeats live in the bus store
(`~/.local/state/mission/bus.db`), not the vault.

## Commands

A STEP is `S01` (with `$MISSION_HANDLE`), `REPO/SLUG S01`, or `REPO/SLUG/S01`.

- `mission steps [REPO[/SLUG]] [--state S]` lists every step with its state,
  claim, holder, harness, last checks, and `next_command`. With `--record` it
  returns the full ledger record (one mission, or every mission) instead.
- `mission create REPO/SLUG --file brief.md [--reset]` makes the mission or edits
  its steps, checks, and checkpoints. A step that already ran changes only with
  `--reset`; a hand edit to mission.md is refused as `brief_changed`.
- `mission run STEP --harness claude|codex|pi|agy [--headless] [--fresh]` claims
  the step, writes `brief.md`, starts the harness with the briefing (in a new rex
  window inside rex), heartbeats while it lives, and resumes the same harness's
  session on a later run. `mission run STEP -- COMMAND` runs any command.
- `mission claim STEP [--take]` and `mission release STEP` hold and drop a claim.
- `mission complete STEP [--evidence REF]...` runs the step's declared checks and
  completes it only when every required check passes; a failure keeps the claim.
  On an implementation step it refuses with `uncommitted_changes` until the
  checkout's changes are committed.
  Without a claim it is the owner's direct path.
- `mission fail STEP --note TEXT`, `mission reopen STEP`, and
  `mission cancel REPO/SLUG --note TEXT`.
- `mission review STEP accept|revise --note TEXT` decides the checkpoint after
  STEP, bound to the evidence hash.
- `mission open STEP [RUN]` focuses the run's live rex block, opens a window with
  its resume command (`--go` runs it), opens its transcript, or prints the
  command for another machine.
- `mission attach REPO/SLUG --harness H --session-id ID` registers a session
  started outside `run`.

A claim never expires: it is live while its run heartbeats (or its pid lives on
this host), stale once the beats stop, unknown when it never beat, and released
after complete, fail, or release. A stale claim is taken over and the takeover is
recorded on the old run; an unknown one needs `--take`; a run that lost its claim
gets `claim_lost`.

## Harnesses

`cmd/mission/harness.go` holds one table entry per harness: its name, its
binary, an interactive and a headless start template, a resume template, and an
optional transcript path. Templates use `{brief_text}`, `{brief_file}`,
`{session}`, and `{message}`. Add a harness by adding one entry; leave `Resume`
empty for a harness that cannot resume, and it always gets fresh runs. A
`PresetSession` template makes `run` choose the session before the harness
starts and record it as the run's `session_id`: `claude` gets a UUID for
`--session-id`; `pi` gets a session file path,
`~/.pi/agent/sessions/--<cwd>--/<uuid>.jsonl`, because pi cannot take a chosen
id but `pi --session PATH` starts a new session in a missing file and resumes an
existing one. That path is also the run's `session_file`, so `mission open`
and later runs resume it even after pi was killed. codex and agy report their
sessions through `mission attach --harness H --session-id ID` (a Claude Code
`SessionStart` hook can do the same for sessions started by hand).

## Checks and the ledger

Presets are `nonempty-artifact`, `json-valid`, `go-test`, `cmd:<command>`, and
`advisory:<check>`. Checks run outside the vault lock and bind their evidence to
the artifact and declared source fingerprint. They do not make arbitrary shell
commands hermetic.

`workspace` prepares or adopts one linked worktree per mission. `attach` binds an
existing Pi session after checking its file header and worktree. `progress`
stores status, summary, next action, blocker, and hashed evidence using stable
event IDs; it is a status note, not a heartbeat.

The vault is not an OS security boundary: same-user processes can read it. The
review decision records an attestation; it does not authenticate a human.

Every save carries the revision it was loaded from and refuses to replace a
ledger that already moved; the failure code is `revision_conflict`. The mission
directory keeps `journal.jsonl`, one line per save with the command, base
revision, new revision, and run count. `mission create` replays an interrupted
edit before it applies a new one.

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
