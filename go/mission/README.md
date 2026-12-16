# Mission CLI

A vault-backed mission ledger. JSON is the agent interface; `mission list`
prints one readable line per mission. Requires Go 1.26+ on macOS or Linux.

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

## Mission tickets

The vault remains the store. By default (`vault`), no ticket leaves the machine.
Use `mission repo add` again to set a tracker for all checkouts of a repository.
Omit `--tracker` to keep the current settings. `mission repo list` shows them.

```sh
mission repo add personal --checkout ~/personal --tracker github --github-repo OWNER/REPO
mission repo add work --checkout ~/work --tracker linear --linear-team OPS --linear-state 'waiting=Review' --linear-state succeeded=Shipped
mission repo add local --checkout ~/local --tracker vault
```

GitHub uses `GITHUB_TOKEN` or the token from `gh auth token`. Linear uses
`LINEAR_API_KEY` and a team key or UUID. Keep credentials out of the catalog.
Repeat `--linear-state STATUS=NAME` to override these defaults:
`ready` and `stopped` → Todo, `running` and `retrying` → In Progress,
`waiting` → In Review, `succeeded` → Done, `failed` and `canceled` → Canceled.
A destination change fails with the names of missions with tickets or pending writes.

`mission steps` shows the GitHub or Linear issue URL (`ticket_url` in JSON).
Each mission has one issue. After a vault write, the CLI updates the marked
block with the goal, status, steps, checks and checkpoints. Keep notes outside
that block. The CLI restores a damaged block and posts a repair comment.
Only state, role, harness, model and group become native tracker labels.

- `define` creates or updates the issue and posts a definition comment.
  For an older mission, the next write creates the issue with the current
  checklist and a summary comment for each previously passed step.
- `start`, `stop`, `resume` and `cancel` post state changes. `retry` and
  `reopen` post a retry. `claim` and `run` post the agent, machine, harness and model.
- `complete` runs checks first. A required failure keeps the claim and sends
  nothing. Successful `complete` and `fail` post the briefing, commit, check
  verdicts, durations, log hashes and evidence names and hashes. `fail` may
  include a short log excerpt. Keep secrets out of briefings and check output.
- `accept` posts the decision, note and evidence hash. Final success or failure
  posts a result. GitHub closes finished issues. Linear sets the workflow state.
- Other writes, including `release`, `progress`, `verify` and `attach`, can
  refresh the block without a comment. Reads and heartbeats do not sync.

An outage does not fail the command. The next write retries queued events from
`state.md`. Full check logs, evidence files, worktrees, branches, claim
heartbeats, chat and agent sessions stay local.

## Commands

The human is the general. Cody is the commander and may define or edit missions
and retry steps, but not start, stop, resume, reopen, accept, or cancel. An
agent profile is never the general. `--as` and `MISSION_ACTOR` select a rank by
convention; they do not authenticate a human. See the skill for the full rank table.

A STEP is `S01` (with `$MISSION_HANDLE`), `REPO/SLUG S01`, or `REPO/SLUG/S01`.

- `mission steps [REPO[/SLUG]] [--state S]` lists every step with its state,
  claim, holder, harness, last checks, and `next_command`. With `--record` it
  returns the full ledger record (one mission, or every mission) instead.
- `mission list [--json]` lists unfinished missions, then those finished in the last day.
- `mission define REPO/SLUG --file brief.md` makes the mission or edits unmerged
  steps, checks, and checkpoints. Merged and running steps are frozen;
  a hand edit to mission.md is refused as `brief_changed`.
- `mission start REPO/SLUG` creates the captain's briefing and starts sortie 1.
  Inside Rex it seats one captain tab in the existing repository session. Outside
  Rex it starts headless. The captain dispatches troopers through the CLI.
- `mission stop REPO/SLUG [--note TEXT]` stops the crew without releasing claims.
  `mission resume REPO/SLUG` resumes the same sortie, using the recorded sessions.
- `mission run STEP [--harness H] [--model M] [--headless] [--fresh]` claims
  the step, writes `brief.md`, starts the harness with the briefing (in a minimized
  float in the captain's tab inside rex); without `--harness` the step's labels
  name the harness and model, heartbeats while it lives, and resumes the same harness's
  session on a later run. `mission run STEP -- COMMAND` runs any command.
- `mission claim STEP [--take]` and `mission release STEP` hold and drop a claim.
- `mission complete STEP --brief FILE [--evidence REF]...` runs the declared
  checks and adds their results to the briefing in the vault. Required failures
  keep the claim. Commit changes on the step branch before completing. Complete
  squash-merges the step unless a checkpoint follows it.
- `mission fail STEP --brief FILE` records a failed attempt. Both briefings need
  headings Outcome, Summary, Changes, and Evidence. A failure also needs Cause,
  What was tried, and Next time. Keep the files cited under Evidence in the vault.
- `mission retry STEP --note TEXT` starts a fresh attempt from the step's base.
  It refuses a live claim or an exhausted attempt budget. `mission reopen REPO/SLUG`
  starts a new sortie for a failed or canceled mission.
- `mission reopen REPO/SLUG --from scratch` starts a fresh sortie from the
  recorded base, in the same worktree. `mission cancel REPO/SLUG --note TEXT`
  cancels a mission without deleting its history.
- `mission accept REPO/SLUG [C02] --note TEXT` accepts a checkpoint and
  squash-merges its checked step. Omit the id only when one waits. It never reruns checks.
- `mission open STEP [RUN]` focuses the run's live rex block, opens a window with
  its resume command (`--go` runs it), opens its transcript, or prints the
  command for another machine.
- `mission attach REPO/SLUG --harness H --session-id ID` registers a session
  started outside `run`.
- `mission progress REPO/SLUG --status working --summary TEXT --event-id ID`
  records progress; `mission heartbeat REPO/SLUG` updates liveness for `$MISSION_RUN`.

Attempts are step tries (default three per step). Sorties are mission tries
(default three per mission). The CLI starts another sortie after the last step
attempt fails if budget remains. The general can reopen a failed or canceled
mission with fresh budgets. Implementation steps work on `mission/<slug>-SNN`
and squash-merge onto the mission branch; scratch reopen cuts
`mission/<slug>-sortie-N`. A pending checkpoint holds the merge until acceptance.
On success the captain opens the mission PR; deterministic opening is #699.

The captain's 30-second watcher only alerts about local stale or quiet troopers.
Stale means no heartbeat for two minutes; quiet means no progress for three times
`update_every` despite a live heartbeat. The alert is on the Holotable step
thread and includes an inspection command. It never tags the commander, changes
the ledger, or takes recovery action, even on the last attempt. Nothing watches
the captain (#700).

A claim never expires: it is live while its run heartbeats (or its pid lives on
this host), stale once the beats stop, unknown when it never beat, and released
after complete, fail, or release. A stale claim is taken over and the takeover is
recorded on the old run; an unknown one needs `--take`; a run that lost its claim
gets `claim_lost`.

## Harnesses

Pi can run every crew rank. Claude can only run troopers. Step labels `harness`
and `model` select a trooper; mission labels `captain_harness` (Pi only) and
`captain_model` select the captain. `attempts` can be set per mission or step;
`sorties` and `update_every` (default `5m`) are mission labels. Step fields
`agent` and `output` are deprecated and still load in old records.

The CLI chooses the session before the harness starts and records it as the
run's `session_id`: `claude` gets a UUID for
`--session-id`; `pi` gets a session file path,
`~/.pi/agent/sessions/--<cwd>--/<uuid>.jsonl`, because pi cannot take a chosen
id but `pi --session PATH` starts a new session in a missing file and resumes an
existing one. That path is also the run's `session_file`, so `mission open`
and later runs resume it even after pi was killed. A session started by hand reports
itself through `mission attach --harness H --session-id ID` (a Claude Code
`SessionStart` hook can do this).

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
revision, new revision, and run count. `mission define` replays an interrupted
edit before it applies a new one.

Run `bash scripts/test-missions.sh` from the repository root for Go tests, vet,
and the Pi adapter contract tests using an isolated CLI and temporary Git
worktrees. No model request or live multiplexer process is required.
`mission demo --vault ./demo-vault` seeds simulated records in an empty vault.
`mission holotable --demo` uses a separate chat demo store.

## Chat bus

The CLI also carries a chat bus for agents and humans on one host. It uses its
own SQLite store, `$MISSION_BUS` or `~/.local/state/mission/bus.db`. Messages stay
outside the vault. Evidence and verdict posts also update the mission ledger.
Each command prints one JSON envelope with `data.next` (`tail` streams).

```sh
mission whoami | actors                    # acting identity (--as PROFILE) and visible actors
mission channels [prefix] | channels create PATH [--private]
mission post CHANNEL|ID TEXT [--file F] [--label k=v]... [--evidence PATH]... [--idempotency-key K]
mission reply ID TEXT [--file F] [--label k=v]... [--evidence PATH]... [--idempotency-key K]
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

## Slack sync

`mission slack run` mirrors mapped bus channels to Slack over Socket Mode, so a
human can work the chat from Slack. It runs in the foreground until stopped.

```yaml
# $XDG_CONFIG_HOME/mission/slack.yaml (default ~/.config/mission/slack.yaml)
channels: {C0123: general, C0456: commander}   # Slack channel id: bus channel
users: {U0456: aviral}                          # Slack user id: bus actor
```

- Tokens come only from the environment: `MISSION_SLACK_APP_TOKEN` (`xapp-`, with
  `connections:write`) and `MISSION_SLACK_BOT_TOKEN` (`xoxb-`). Bot scopes:
  `chat:write`, `chat:write.customize`, `channels:history`, `users:read`. Subscribe
  the bot to the `message.channels` event and invite it to each mapped channel.
- A mapped Slack user posts as that bus actor, so mentions, inboxes and decision
  answers behave as if posted with `mission post`. An unmapped user posts as
  `slack.<USERID>`. `<@U0456>` becomes `@aviral` and back; a mention without a
  mapping stays plain text, and so does anything inside code.
- Slack thread replies land in the linked bus thread. A reply in Slack to a
  `commander` decision from the human it asks records the answer, as `mission reply` does.
- Bus messages in mapped channels go to Slack under the author's role badge and id
  (`CAP aviral/captain-bus`), threaded under the root's Slack message. Each synced
  message is linked once, so nothing echoes. On restart it resends what it missed
  since the newest linked message among each channel's last 100.

```ini
# ~/.config/systemd/user/mission-slack.service
[Unit]
Description=Mission bus to Slack sync

[Service]
EnvironmentFile=%h/.config/mission/slack.env
ExecStart=%h/.local/bin/mission slack run
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

`slack.env` holds the two `MISSION_SLACK_*` lines (mode 600). Enable it with
`systemctl --user enable --now mission-slack`.

Live test plan (a real workspace):

1. At api.slack.com/apps create an app from scratch. Enable Socket Mode and create an
   app-level token with `connections:write`.
2. Add the four bot scopes above, subscribe to the bot event `message.channels`,
   install the app, and copy the bot token.
3. Create `#mission-general` and `#mission-commander`, `/invite` the app to both,
   and note their channel ids and your user id (profile, Copy member ID).
4. Write `slack.yaml` mapping them to `general` and `commander` and your id to your
   bus user (`$USER`). Export both tokens and run `mission slack run`.
5. In `#mission-general` post `hello`; expect `mission read general --last 1` to
   show it authored by your user. Reply in its Slack thread; expect the reply in the
   same bus thread.
6. Run `mission --as captain-test post general "ping @$USER"`; expect a Slack post
   from `CAP $USER/captain-test` that mentions you. Reply in its thread with
   `@captain-test thanks`; expect the reply in that bus thread and the captain's inbox.
7. With a running mission, tag a clone: ask the commander-escalated decision with
   `mission ask REPO/SLUG S01 --text "Which branch?" --to general`. Reply in its
   Slack thread; expect a `kind=answer` message, the decision in the ledger, and the
   crew to continue. Restart the service and check that posts made while it was
   down arrive and nothing posts twice.

## Holotable inbox and follows

Run `mission holotable` (or `mission holo`) to open the chat TUI. Use `--as PROFILE`
for another acting actor. Press `?` for all keys.

- `g i` opens Inbox. Unread entries come first, with mention, thread or channel badges.
- `U` toggles unread-only. `1` shows all reasons; `2`, `3`, `4` select mention, thread, channel.
- `enter` opens the selected entry's channel and thread, with its reply selected.
- `m` marks one entry read. `u` marks it unread. `M` marks all entries through its
  message id, across reasons and filters. These keys act in the main Inbox pane.
- Threads shows one root per thread with unseen replies and its reply count.
  The count comes from thread inbox deliveries, including stronger mention deliveries
  in followed threads. Drawing replies in the thread pane marks them read.
- Outside Tasks, `f` toggles follow. Select a channel in the sidebar, or select a
  message in the main or thread pane. The sidebar marks followed channels with a star
  and lists followed threads, even when they have no unseen replies.

Getting around (S05):

- `ctrl+k` (or `ctrl+p`) opens a fuzzy jump over views (Inbox, Threads, Tasks), channels,
  recent threads, and actors. Picking an actor filters the view by that author.
  `g i` and `g t` go to the inbox and tasks. `g c` focuses the sidebar's channels, with
  the cursor on the last one, so `j`/`k` and `enter` pick a channel.
- `/` filters the current view with `by:ACTOR`, `label:k=v` (or `label:k`), `text:WORDS`,
  and, in the inbox, `reason:mention|thread|channel`. The tokens go to the bus read
  filters. `x` drops the last chip; `esc` clears the filter. Tasks keep their own tokens.
- `ctrl+a` switches the acting profile: pick an actor, or type a profile name for a new
  one. Unread counts, the inbox, and the sidebar header follow the switch.
- `y` yanks the selected message id, and `y y` its `mission read ID` command, to the
  clipboard with OSC 52.
- The last view and channel are saved per actor in `holotable.json`, and the next start
  opens there.

New mentions of the acting actor emit BEL and an OSC 9 desktop notification. Old
mentions at startup and self-mentions do not notify. Both signals default to on.
Change them independently in `$MISSION_HOLOTABLE_STATE`, or
`$XDG_STATE_HOME/mission/holotable.json` (default `~/.local/state/mission/holotable.json`):

```json
{
  "version": 1,
  "actors": {
    "aviral": {
      "notifications": { "bell": false, "osc9": true }
    }
  }
}
```

Use the full actor id as the key, for example `aviral/commander`. Restart Holotable
for config changes. Terminal support determines whether OSC 9 displays a notification.
Its text is fixed; untrusted message text never enters a terminal control sequence.

S04 and S05 acceptance tests: `cd go/mission && go test ./internal/ui/holotable -run '^TestS0[45]'`.
Recording: `cd go/mission && vhs tapes/holotable-s04.tape`. The tape builds the real
binary, uses a temporary bus, receives a live mention from a finite writer process,
and waits for that process before cleanup. Output goes to gitignored `tapes/out/`.
`tapes/holotable-s05.tape` jumps across channels, filters by label and author, switches
to the commander profile, and yanks a command.
