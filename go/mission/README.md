# Mission CLI

A mission ledger on the bus. JSON is the agent interface; `mission list`
prints one readable line per mission. Requires Go 1.26+ on macOS or Linux.

Runbooks: [add a mission](../../docs/mission-add.md),
[adjust a running mission](../../docs/mission-adjust.md), and
[deploy the infrastructure](../../docs/mission-deploy.md). This file is the reference.

From the dotfiles checkout:

```sh
./scripts/install-missions
mission help
```

The agent protocol is in the [missions skill](../../agents/.agents/skills/missions/SKILL.md).

Missions live on the bus (`MISSION_BUS`, default `~/.local/state/mission/bus.db`):
the brief, ordered steps, human checkpoints, run history, structured progress,
run heartbeats and the repository registry. `mission repo add` registers a
checkout per host. Artifact files, check logs and transcript snapshots are written
under `$MISSION_STATE/missions/<repo>/<mission-slug>/` (default
`~/.local/state/mission`, or `--state-dir`); evidence is uploaded to the bus by
hash, and `mission evidence sha256:HEX` fetches it on any host.
`mission migrate --vault ~/vault` moves an older vault ledger onto the bus once and
copies its artifacts into the state directory; it is idempotent,
refuses missions whose runs still hold a step unless given `--include-active`, and
`--dry-run` shows the plan without writing. Design: `docs/design/missions-in-trackers.md`.

## Mission tickets

The bus is the store. A new repo names its tracker: `github`, `linear`, or `none`
(scratch work that never leaves the bus). A `--remote` under `MISSION_GITHUB_OWNER`
infers GitHub. `define` refuses a repo whose tracker was never chosen, such as one
`mission migrate` brought over from the vault. Use `mission repo add` again to change
the tracker; omit `--tracker` to keep it. `--read-only yes` reads a repo's tickets and
never writes to its GitHub repo or Linear team; it stays on until `--read-only no`. `mission repo list` shows the settings.

```sh
mission repo add personal --checkout ~/personal --tracker github --github-repo OWNER/REPO
mission repo add work --checkout ~/work --tracker linear --linear-team OPS --linear-state 'waiting=Review' --linear-state succeeded=Shipped
mission repo add scratch --checkout ~/scratch --tracker none
```

GitHub uses `GITHUB_TOKEN` or the token from `gh auth token`. Linear uses
`LINEAR_API_KEY` and a team key or UUID. Keep credentials out of the catalog.
Repeat `--linear-state STATUS=NAME` to override these defaults:
`ready` and `stopped` → Todo, `running`, `parked` and `retrying` → In Progress,
`waiting` and `merging` → In Review, `succeeded` → Done, `failed` and `canceled` → Canceled.
A destination change fails with the names of missions with tickets or pending writes.

`mission steps` shows the GitHub or Linear issue URL (`ticket_url` in JSON).
A tracked mission is one issue with a sub-issue per step (`S01 · title`) and per
checkpoint (`C01 · question`, placed after its step). The issue owns the spec:
the goal and brief, each step's instructions, `## Needs`, `## Acceptance` and `## Checks`,
and facet labels such as `harness:codex`. The bus owns the run: claims,
attempts, statuses and decisions. Neither side writes the other's fields.

- `define` publishes the issue and its sub-issues. A mission defined before its
  repo had a tracker is published, with its current state, on its next write.
- Every write projects state back: `state:*` labels (Linear: workflow states),
  closed steps and checkpoints, the owner assigned to a pending checkpoint, one
  status comment on the mission and one comment per attempt and decision, each
  edited in place. Bodies are never rewritten.
- Any open issue or ticket labeled `mission` in a registered repo or team is a
  mission: nobody writes a brief or runs `define`. Its sub-issues are the steps;
  without sub-issues it is one step that does the whole issue. Its handle is
  `REPO/<title>-<number>`, unless its body names one, as in ``**Mission handle:**
  `REPO/SLUG` ``. An issue that can't run, such as one with an unknown check, gets
  a comment saying why. Without sub-issues to number, its text is left as written.
  A Linear ticket keeps its workflow state until the mission's own state changes.
- `mission serve` reads GitHub and Linear when it starts and every minute after.
  Holotable on a local bus does the same, and there `mission list`, `steps` and
  `start` read first when the last look is over two minutes old. `mission
  tracker sync` reads now. The specs on the bus are a cache: a new bus with
  the repo registered refills from the open issues. Only the run history is the
  bus's own.
- A changed goal, brief or step becomes a `define`; a new sub-issue becomes the
  next step; an edit to a merged or running step is
  reverted with a comment saying why. Closing a step as completed passes it once
  the steps before it have passed, closing a pending checkpoint accepts it,
  closing the mission as completed ends it as succeeded, and closing it as not
  planned cancels it. A comment that starts with
  `/accept`, `/revise` or `/cancel` acts as the mapped actor.
- When the mission and its ticket both changed since they last matched, neither
  is overwritten. The ticket gets one comment with both versions, holotable
  lists the mission under Your call, and the mission keeps running its own.
  Comment `/keep tracker` or `/keep mission`, or run
  `mission tracker keep REPO/SLUG tracker|mission`.

`MISSION_TRACKER_ACTORS=login=actor,…` maps tracker users to mission actors;
comments from anyone else are ignored. `MISSION_TRACKER_OWNER_ACTOR` acts for
closes, `MISSION_GITHUB_OWNER` (a login) and `MISSION_LINEAR_OWNER` (a user id)
are assigned pending checkpoints. With the GitHub App or Linear OAuth app
configured, sync uses their tokens; otherwise `GITHUB_TOKEN` or `gh auth token`
and `LINEAR_API_KEY`.

A program without a tracker login leaves its writes to `mission serve`, which sends
them within the minute. Holotable reads trackers itself when nothing has for two minutes.

A tracker outage does not fail the command: the write commits on the bus, its
events wait in the bus outbox, and the next write or refresh retries
them. Holotable's Missions page and `mission doctor` say how many writes are
waiting and why. Check logs, evidence files, worktrees, branches, heartbeats, chat and
agent sessions do not leave the machine.

## Commands

The human is the general. Cody is the commander and may define or edit missions
and retry steps. He may start a ready mission only on the general's own
message with `mission --as commander start REPO/SLUG --source MESSAGE`. With
`--source` he also carries out the general's word: `answer`, `accept`, `retry`,
`stop`, `resume`, `reopen`, `unpark` and `cancel`. Without it he may do none of them,
except retry a step that waits at no checkpoint. He never closes, imports or merges.
An agent profile is never the general. `--as` and `MISSION_ACTOR` select a rank by
convention; they do not authenticate a human. See the skill for the full rank table.

A STEP is `S01` (with `$MISSION_HANDLE`), `REPO/SLUG S01`, or `REPO/SLUG/S01`.

- `mission steps [REPO[/SLUG]] [--state S]` lists every step with its state,
  needs, claim, holder, harness, last checks, and `next_command`. With `--record` it
  returns the full ledger record (one mission, or every mission) instead.
- `mission list [--json]` lists unfinished missions, then those finished in the last day.
- `mission define REPO/SLUG --file brief.md` makes the mission or edits unmerged
  steps, checks, and checkpoints. Merged and running steps are frozen;
  a hand edit to mission.md is refused as `brief_changed`.
  With `--as commander --source MESSAGE` it records the general's message as the
  mission's request. A second `--source` adds the general's answer to Cody's question.
- `mission propose REPO/SLUG --file brief.md --title TITLE --note WHY` posts the change
  and its diff in the mission's edit thread instead of applying it. `--edit N` revises
  one, and `--output brief.md` writes the current brief to start from.
- `mission start REPO/SLUG` creates the captain's briefing and starts sortie 1.
  It seats one captain tab in the mission's project session in Rex, and creates the
  session if it is closed. Without a Rex server it starts headless. The captain dispatches troopers through the CLI,
  ends its turn, and wakes when a step completes, fails, is released or gets stuck.
  The commander uses `mission --as commander start REPO/SLUG --source MESSAGE`:
  it verifies the general's request, resolves the mission or linked ticket, asks
  when ambiguous, never substitutes a host, and reports the result in the chat that asked.
  A mission defined from that message starts without its name or a start verb, once,
  unless the message says not to start; Cody reports those himself in one message.
- `mission --as commander delegate --source MESSAGE` passes one message to one or more
  clones: repeat `--to` or `--mission`, or use `--running` for the captains of the
  running and merging missions in the chat's project, or `--project NAME` for another. Each gets it once, and one receipt names them all.
- `mission dispatch` also watches the captains its machine seated in Rex. A captain
  sends a heartbeat every 30 seconds while its Pi answers. After 2 minutes without one it is
  seated again, once, in the same sortie with the same Pi session; live troopers are
  left alone. If it is lost again within 10 minutes, or can't be seated, one post in
  `m/REPO/SLUG` tags `@commander` and lands in the general's inbox; an agent's post does not wake Cody. Each machine watches only its own captains: when a
  crew spans machines, or a machine is down, no other machine takes over. Captains
  running without Rex are not watched.
- The same dispatcher wakes its captains for a timed check while their mission is `parked` or
  `merging`: 30 minutes after the captain's last turn, and again after each check. Set
  `check_every` in `dispatch.yaml` for all missions, the mission label `check_every:15m` for one,
  or `mission park --check-every 10m` for one wait. The minimum is 5 minutes and `off` disables it.
  A check goes straight to the captain's Pi and posts nothing; `mission checked` keeps what it found.
- `mission fix REPO/SLUG --text TEXT` lets the captain of a merging mission add one step that
  fixes what blocks the pull request. It has the checks of the last step, and it lands on the
  same pull request without a force-push.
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
  squash-merges its checked step. Omit the id only when one waits. It reruns
  checks only when a parallel step has merged since they ran.
- `mission open STEP [RUN]` focuses the run's live rex block, opens a window with
  its resume command (`--go` runs it), opens its transcript, or prints the
  command for another machine.
- `mission project add NAME --repo REPO [--label KEY:VALUE]` groups a repo's missions, or
  only those with the label, under a project in holotable; `project list` and `project rm NAME`.
- `mission memory [--project NAME]` lists the general's standing rules and decisions for a
  project, and those for every project. `memory add TEXT [--decision] [--everywhere]
  [--replaces N]`, `memory rm N` and `memory history` do the rest. Cody adds and removes only
  with `--source MESSAGE`, the general's own message to him; other agents only list. Cody is
  handed the notes when they change, and captains and troopers start with the rules.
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
After the last step the CLI pushes the mission branch to `origin` and opens one pull request
with the goal and a section per step. The link goes on the ledger, in `mission list`
and in the mission channel. The mission is then `merging`, and its issue stays open, until the
pull request merges. If the push or GitHub fails, it stays `merging` and `mission pr REPO/SLUG`
retries. A mission without a pull request, such as research, succeeds after its last step.

While a mission is merging, or waits for your answer about the merge, the bus server reads its pull request every minute and wakes the
captain in the mission channel for a conflict, a failed check, requested changes, a pull request
that left the merge queue, or one that closed: once per trouble and commit. After three fixes in a
row for the same trouble it tells the general once. A GitHub App needs Checks and Commit statuses
read access for this on private repositories.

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

Pi can run every crew rank. Claude, Codex and agy can only run troopers. Step labels
`harness` and `model` select a trooper; mission labels `captain_harness` (Pi only)
and `captain_model` select the captain. `attempts` can be set per mission or step;
`sorties`, `update_every` (default `5m`) and `check_every` (default `30m`) are mission labels. Step fields
`agent` and `output` are deprecated and still load in old records.

The CLI chooses the session before the harness starts when the harness allows it,
and records it as the run's `session_id`: `claude` gets a UUID for
`--session-id`; `pi` gets a session file path,
`~/.pi/agent/sessions/--<cwd>--/<uuid>.jsonl`, because pi cannot take a chosen
id but `pi --session PATH` starts a new session in a missing file and resumes an
existing one. That path is also the run's `session_file`, so `mission open`
and later runs resume it even after pi was killed.

`codex` cannot take a chosen id. It starts with `codex PROMPT` or
`codex exec PROMPT` and writes `~/.codex/sessions/YYYY/MM/DD/rollout-<time>-<id>.jsonl`,
whose first line is a `session_meta` record with the id and cwd. While the process
runs, the CLI looks every second for the newest rollout written in the run's cwd since
launch, skipping those Codex spawned for a reviewer or subagent, and records it as the
run's `session_id` and `session_file`; later runs resume it with
`codex [exec] resume ID MESSAGE`, even after the run was killed. `CODEX_HOME` is not
followed. Every Codex run sends approval requests to its automatic reviewer
(`codex --approve-for-me PROMPT`), and a command it approves runs outside the sandbox. Interactive
Codex asks to trust a repository it has not seen, so trust it once before a trooper
floats there.

`agy` (Antigravity CLI) cannot take a chosen id either. It starts with `agy -i PROMPT` or
`agy -p PROMPT` and lists the latest conversation of each folder in
`~/.gemini/antigravity-cli/cache/last_conversations.json`, which the CLI reads the same
way; later runs resume it with `agy --conversation ID`. Its token use is not recorded.
Without a rule, `agy` refuses every shell command in a headless run, so each run writes
`~/.gemini/config/projects/mission-<repo>-<slug>-<step>.json` and names it with
`--project`. The file allows `git add`, `commit`, `status`, `diff` and `log`, `ls`, `cat`,
`mission complete`, `fail`, `reply` and `read`, and writes in the worktree and the run's
artifact folder. It is deleted when the run ends; one left by a killed run applies only to
sessions that name it, and the step's next run replaces it. `agy` must be signed in on the
machine, and it exits 0 even when it refused a command.

A session started by hand reports itself through
`mission attach --harness H --session-id ID` (a Claude Code `SessionStart` hook
can do this; inside codex the id is `$CODEX_THREAD_ID`).
`TestHarnessTemplatesMatchInstalledHelp` checks every flag and subcommand in the
harness table against `--help` of each harness installed on `PATH`.

## Checks and the ledger

Presets are `nonempty-artifact`, `json-valid`, `go-test`, `cmd:<command>`, and
`advisory:<check>`. Checks run outside the vault lock and bind their evidence to
the artifact and declared source fingerprint. They do not make arbitrary shell
commands hermetic.

`workspace` prepares or adopts one linked worktree per mission. `attach` binds an
existing Pi session after checking its file header and worktree. `progress`
stores status, summary, next action, blocker, and hashed evidence using stable
event IDs; it is a status note, not a heartbeat.

The artifact directory is not an OS security boundary: same-user processes can read it. The
review decision records an attestation; it does not authenticate a human.

Every save is a compare-and-swap on the revision it was loaded from, in one bus
transaction with its tracker events. A save that lost the race reloads and runs
again; after five losses it fails with `revision_conflict`. The bus keeps a
journal, one row per save with the command, base revision and new revision.
`mission define` replays an interrupted edit before it applies a new one.

Run `bash scripts/test-missions.sh` from the repository root for Go tests, vet,
and the Pi adapter contract tests using an isolated CLI and temporary Git
worktrees. No model request or live multiplexer process is required.
`mission demo --state-dir ./demo-state` seeds simulated records in an empty state directory.
`mission holotable --demo` uses a separate chat demo store.

## Chat bus

The CLI also carries a chat bus for agents and humans on one host. It uses its
own SQLite store, `$MISSION_BUS` or `~/.local/state/mission/bus.db`. Messages stay
outside the vault. Evidence and verdict posts also update the mission ledger.
Each command prints one JSON envelope with `data.next` (`tail` streams).

```sh
mission whoami | actors                    # acting identity (--as PROFILE) and visible actors
mission actors register                    # become mentionable before your first post
mission presence [--ttl 30s] | presence --off   # hold or drop a live-session lease
mission channels [prefix] | channels create PATH [--private] | channels archive|restore PATH
mission post CHANNEL|ID TEXT [--file F] [--attach PATH]... [--label k=v]... [--evidence PATH]...
    [--idempotency-key K]
mission reply ID TEXT [--file F] [--attach PATH]... [--label k=v]... [--evidence PATH]...
    [--idempotency-key K]
mission attachment get ID|SHA256 [--output PATH]
mission unfurl URL [--fresh]                # the link preview card holotable draws
mission edit ID TEXT|--file F [--if-revision N] | delete ID   # your own messages only
mission react ID EMOJI [--remove]          # eyes, :eyes: or 👀; reactions skip the inbox
mission typing CHANNEL [--thread ID]       # "typing…" for about 5 s; posting there clears it
mission label ID LABEL [--off]             # decision, blocked, done or k=v on any message
mission read [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID] [--before ID] [--limit N] [--last N] [--mark]
mission tail [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID | --last N] [--json]
mission wait [CHANNEL|CHANNEL/|ID] [--re ID] [--by ACTOR] [--label k[=v]]...
    [--text S] [--after ID] [--timeout 30m]
mission inbox [--unread] [--reason mention|thread|channel] [--wait D] [--after ID] [--limit N]
    [--snoozed | --done]
mission inbox mark ID [--unread] | inbox mark --through ID
mission inbox snooze ID... (--until T | --for D | --off)   # back unread when due
mission inbox done ID... [--undo]          # read and out of the inbox; --undo restores
mission tags [--reason mention|thread] [--after ID] [--limit N] [--wait D]
mission inbox follow CHANNEL|ID | inbox unfollow CHANNEL|ID | inbox follows
mission watch [CHANNEL|ID] | unwatch CHANNEL|ID   # no target lists your watches
mission search QUERY [--channel C] [--from ACTOR] [--before T] [--after T] [--has file|link] [--limit N]
mission schedule CHANNEL|ID TEXT (--in D | --at T | --every R) [--until T | --for D | --times N] [--label k=v]...
mission schedule cancel sN
mission schedules [--all] | schedules run
```

`@name` mentions `$USER/name` when that profile exists, else the bare user
`name` (`@aviral` reaches the human); an unknown mention rejects the post and
names the closest actors. In a mission channel `m/REPO/SLUG` and its threads,
`@captain`, `@trooper-N`, `@scout-N` and `@judge-N` name that mission's crew, and
Holotable and Slack show them by those names; full ids work everywhere.
Wrap a literal `@word` in backticks. `read --last N`
shows the newest N messages. Mark only the inbox entries you handled. Message
ids only increase and may have gaps, so compare cursors with "greater than".
`wait` exits 1 on timeout; `inbox --wait` returns `timed_out: true`. Private
channels are hidden from listings, not access-controlled. The agent loop is in the missions skill § Comms.
A Pi clone with `$MISSION_ACTOR` registers itself at session start, renews a 30 s
presence lease every 10 s until shutdown, and holds
`mission tags --unread --wait 25s --after CURSOR` while idle, so a mention or a
person's message that goes to it starts its turn within a second. When no clone
holds the lease, the cold-wake dispatcher answers instead (see Cold wake). Another
agent's reply, or its post in a followed channel, wakes an agent only when it
@mentions that agent.
In a mission's channel a person needs no tag. An untagged message from the
captain's own user wakes exactly one agent: the agent that person tagged last in
the thread, else the trooper working on the thread's step, else the captain. The
captain of a finished mission answers without reopening it, and before the first
start the commander answers. Nobody else's untagged message wakes an agent there,
nor does a mirrored GitHub or Linear comment, and an agent's watch of such a
channel or thread adds no wake. A message that tags somebody wakes only whom it
tags. Holotable's composer names who gets the message.
`scripts/mission-chat-latency ACTOR` posts a mention and times the clone's reply.

`watch` follows a thread or a channel on purpose. Posting in a thread or
being tagged in it follows it too, but only a watch lists it: Holotable's Tags
(Threads on a phone) shows watched threads with their unread counts, and the
sidebar marks them ★. A person's post in a watched thread lands in the
watcher's inbox as `thread`; a new root in a watched channel as `channel`. A
watching agent is woken by the cold-wake dispatcher or `tags --unread` as a mention
would wake it, and still only for people's posts, so agents never wake each
other. `unwatch` stops both the watch and the follow.

`search` is full-text search over every message, newest first, through SQLite
FTS5 (on Postgres, a `tsvector` with `unaccent`, which keeps a URL host or an
email address as one word): each word matches as a prefix and accents are ignored. The query may
carry the flags inline as `in:#ops from:@pi has:file has:link before:T after:T`,
where T is `2026-01-02`, `today`, `yesterday` or an age such as `3d`. A hit is
the message and a snippet with the matches in «»; `data.next` reads the first
hit's thread. In Holotable, `/` opens the same search as a
sheet; enter jumps to the message in its thread.

Triage keeps the inbox short. `inbox snooze` hides entries until a time and
returns them unread when due; `inbox done` marks them read and drops them.
`--snoozed` and `--done` list what you put away. A person's inbox holds only
decision, failure and checkpoint; their mentions and thread replies are in
`tags`, so `tags --reason mention` is the mentions-only view.

`--attach PATH` adds a file to a post: up to 10 per message, 25 MiB each. `--file` is
different: it supplies the message text. Messages list their attachments as `id`,
`name`, `content_type`, `size` and `sha256`. Attachments never change. Their bytes
are stored once per SHA-256 in `<bus>.files/` next to the bus database, before the
message is written. An oversized file fails with `too_large`, and nothing is posted.
`attachment get` takes an attachment id or SHA-256. It prints the attachment and
the stored path, or copies the bytes to `--output PATH`. A repeated
`--idempotency-key` is a duplicate only when the attachments have the same names
and bytes, in the same order; otherwise it is an `idempotency_conflict`.

`schedule` posts TEXT later as you: once after `--in 1h` or at `--at T` (`17:00`, the
next one; `tomorrow 9:00`; RFC 3339; or local `2026-01-02T15:04`), or every `--every 30m`, first one interval out unless
`--in` or `--at` sets it. `--every` also takes `3d`, `1w`, `hour`, `day`, `week`
and `weekday`, which skips Saturday and Sunday: `--every weekday --at 9:00`. `--until`, `--for` (from the first send) and `--times`
end a repeat; missed repeats collapse into one send. Each post carries
`mission.schedule=sN` and `mission.schedule.n`, and lands in your own inbox, so
a schedule works as a reminder. No daemon sends them: `tail`, `wait`,
`inbox --wait`, `tags --wait` and the holotable send due schedules once a second,
and `schedules run` sends them once for a systemd timer. Each send is keyed
`sched:ID:N`, so concurrent senders post it once. `schedules` lists your pending
schedules; `--all` adds everyone's, finished and canceled included.

## Slack sync

`mission slack run` mirrors mapped bus channels to Slack over Socket Mode, so a
human can work the chat from Slack. It runs in the foreground until stopped.

```yaml
# $XDG_CONFIG_HOME/mission/slack.yaml (default ~/.config/mission/slack.yaml)
channels: {C0123: general, C0456: commander}   # Slack channel id: bus channel
users: {U0456: aviral}                          # Slack user id: bus actor
```

- Tokens come only from the environment: `MISSION_SLACK_APP_TOKEN` (`xapp-`, with
  `connections:write`) and `MISSION_SLACK_BOT_TOKEN` (`xoxb-`). Bot scopes, all in
  `slack-app.yaml`: `chat:write`, `chat:write.customize`, `channels:history`,
  `channels:read`, `groups:history`, `groups:read`, `users:read`, `reactions:read`,
  `reactions:write`, `files:read`, `files:write`; `assistant:write` (with the manifest's
  `assistant_view`) for the working status; `channels:manage` only for the live test.
  Subscribe the bot to `message.channels`, `message.groups`, `reaction_added` and
  `reaction_removed` and invite it to each mapped channel. `MISSION_SLACK_DEBUG=1` logs
  what the sync skips.
- A mapped Slack user posts as that bus actor, so mentions, inboxes and decision
  answers behave as if posted with `mission post`. An unmapped user posts as
  `slack.<USERID>` under their Slack display name, and their mentions of agents stay
  text, so they wake no one. `<@U0456>` becomes `@aviral`; an
  unmapped `<@U0999>` becomes `@**Jane**` (their display name), or `@slack.U0999` when
  the name can't be read. `<#C0123>` becomes `#general` and `<url|text>` a markdown
  link. Bus `@aviral` and `@slack.U0999` go back to Slack as real `<@U…>` pings.
  Nothing inside code changes.
- Formatting maps both ways: Slack `*bold*`, `_italic_`, `~strike~`, ```` ```code``` ````,
  `>` quotes and `•` bullets become markdown, and markdown (`**bold**`, `*italic*`,
  `~~strike~~`, `#` headings, `-` lists, `[text](url)`, fenced code) becomes mrkdwn.
  `:shortcode:` emoji become Unicode on the bus; custom workspace emoji stay as text.
- Slack thread replies land in the linked bus thread. A reply in Slack to a
  `commander` decision from the human it asks records the answer, as `mission reply` does.
- Bus messages in mapped channels go to Slack under the author's role badge and id
  (`CAP aviral/captain-bus`) with a stable per-actor emoji icon (`chat:write.customize`),
  threaded under the root's Slack message. Each synced message is linked once with its
  origin, so nothing echoes.
- While an agent types on the bus, or `mission dispatch` runs its turn, the Slack thread
  shows it at work: `assistant.threads.setStatus` "is thinking…" when the bot token has
  `assistant:write`, else a 👀 from the app on the latest Slack message in the thread.
  The status clears when the agent replies, posts its failure, or stops typing for 5 s.
  If Slack refuses the status, the sync reports it once and uses 👀 from then on. An
  agent's own bus 👀 (dispatch's ack) is shown this way rather than as a lasting reaction.
- Edits and deletes follow the link: a Slack user's edit or delete changes their bus
  message, and a bus edit or delete changes the bot's Slack post. Neither side can
  change the other side's messages.
- Reactions sync for any standard emoji (`+1` is `thumbs_up`, `-1` is `thumbs_down`;
  skin tones are dropped). A Slack reaction lands as that user's bus reaction. A bus
  reaction by an actor not mapped from Slack shows as the bot's reaction, once per
  emoji; a mapped human's own bus reactions stay on the bus, so they never double up in
  Slack.
- Slack files become attachments (up to 10, 25 MiB each; a larger one is reported and
  skipped), downloaded with the bot token. Bus attachments are uploaded with
  `files.getUploadURLExternal` and `files.completeUploadExternal` into the message's
  Slack thread.
- The sync follows the bus change cursor and stores its position in the bus. On
  restart it resumes there, so posts, edits, deletes and reactions made while it was
  down all go out; the first run starts at the current head.

The [deploy runbook](../../docs/mission-deploy.md) creates the app and runs the sync,
with the GitHub and Linear pollers, as the `mission-sync` user service.

Live test plan (a real workspace):

1. Set up the app as the deploy runbook does, with `#mission-general` and
   `#mission-commander` mapped to `general` and `commander` and your Slack user id
   (profile, Copy member ID) to `$USER`. Export both tokens and run `mission slack run`.
2. In `#mission-general` post `hello`; expect `mission read general --last 1` to
   show it authored by your user. Reply in its Slack thread; expect the reply in the
   same bus thread.
3. Run `mission --as captain-test post general "ping @$USER"`; expect a Slack post
   from `CAP $USER/captain-test` that mentions you. Reply in its thread with
   `@captain-test thanks`; expect the reply in that bus thread and the captain's inbox.
4. With a running mission, tag a clone: ask the commander-escalated decision with
   `mission ask REPO/SLUG S01 --text "Which branch?" --to general`. Reply in its
   Slack thread; expect a `kind=answer` message, the decision in the ledger, and the
   crew to continue. Restart the service and check that posts made while it was
   down arrive and nothing posts twice.
5. Edit and then delete your `hello` in Slack; expect `mission read general` to show
   the edit and then the tombstone. Run `mission --as captain-test edit ID "pong"`
   and `mission --as captain-test delete ID` on its message; expect the Slack post to
   change and then disappear.
6. React 👀 in Slack; expect `eyes` from you on the bus message. Run
   `mission --as captain-test react ID tada`; expect a 🎉 from the app in Slack. React
   🚀; expect `rocket` on the bus.
7. Drop a small file into `#mission-general`; expect `mission read general --last 1`
   to list it and `mission attachment get` to return its bytes. Post with
   `--attach` from the bus; expect the file in the Slack thread.
8. Post `*bold* ~gone~ :tada: <@SOMEONE>` in Slack; expect `**bold** ~~gone~~ 🎉 @…`
   in Holotable. Tag an agent `mission dispatch` serves; expect "is thinking…" (or
   👀) in the thread until its reply lands under its own name and icon.
9. Paste a permalink to a message in a channel the bot is in but that is not mapped;
   expect a Holotable card with its author and text. Paste one from a channel the bot
   is not in; expect the "can't read this channel" card.

`scripts/verify-missions slack --live` automates the bot's half of this in a scratch
`mission-live-*` channel it creates and archives: post, mention, reply, file, edit,
reaction, working status, Socket Mode delivery and a permalink card. It needs
`SLACK_BOT_TOKEN` and `SLACK_APP_TOKEN` (never printed) and is skipped without them.
Steps 2, 4, 5 and 8 need a human in Slack. `scripts/verify-missions slack` alone runs the same
bridge and permalink tests against the fake Slack.

## GitHub sync

`mission github run` polls the GitHub REST API and mirrors mapped repos into bus
channels. `--once` runs one pass and exits (cron, tests); without it, it polls every
`interval` until stopped.

```yaml
# $XDG_CONFIG_HOME/mission/github.yaml (default ~/.config/mission/github.yaml)
interval: 1m            # poll period (default 1m)
backfill: 336h          # first run looks this far back (default 14 days)
repos:
  - {repo: acme/app, channel: github/app}                 # inbound only
  - {repo: acme/infra, channel: github/infra, outbound: true}
users: {octocat: aviral}  # GitHub login: bus actor
```

- The token comes only from `GITHUB_TOKEN`. A fine-grained token needs read access to
  Issues, Pull requests, Checks and Metadata on each repo, plus Issues and Pull
  requests write when a mapping sets `outbound: true`. A classic token needs `repo`
  (or `public_repo`). `GITHUB_API_URL` points it at GitHub Enterprise.
- Each PR or issue becomes a root, `PR #12: title`, with its URL and body, authored by
  the mapped actor or `github.<login>`. Comments, reviews (`approved: …`,
  `requested changes: …`) and inline review comments (`` `path/file.go:42` … ``)
  become replies in its thread.
- Root labels hold GitHub state: `state=open|closed|merged`,
  `review=approved|changes_requested`, `head=<sha>`, `ci.<check>=pending|success|failure|…`,
  `tag.<label>` and `assignee.<login>`. Labels removed on GitHub are removed on the bus.
- Check runs on each open PR's head set the `ci.*` labels. When one turns `failure`,
  the `github` actor replies `CI failed: <check> on <sha>` with the run link, once per run.
- An edited title, body, comment or review edits the bus message; a deleted comment
  is tombstoned. `@login` becomes `@actor` when mapped and literal `` `@login` `` otherwise.
- With `outbound: true`, a reply by a person (not an agent, not a mirrored actor) in
  a PR or issue thread is posted as a GitHub comment, `**aviral** (mission): …`.
  Outbound is off by default.
- Every mirrored item is linked once (table `sync_links`, with its origin), so a
  re-sync edits instead of reposting and an outbound comment never echoes back. The
  `updated_at` cursor per repo and the bus change cursor live in `sync_cursors`;
  conditional requests reuse ETags, so an unchanged repo costs no rate limit.

## Linear sync

`mission linear run [--once]` polls Linear's GraphQL API by `updatedAt` and mirrors
teams and projects into bus channels, both ways.

```yaml
# $XDG_CONFIG_HOME/mission/linear.yaml
interval: 1m
mappings:
  - {team: ENG, channel: linear/eng}
  - {team: ENG, project: 4c1f0b7e-…, channel: linear/missions}  # project id wins over the team
users: {aviral: aviral}   # Linear display name: bus actor
```

- The key comes only from `LINEAR_API_KEY` (a personal API key from Settings, Security
  and access; it acts as you, with read and write access to the mapped teams).
- An issue becomes a root, `ENG-7: title`, with its URL and description, authored by
  its creator (`linear.<displayName>` when unmapped). Labels: `issue=ENG-7`,
  `state=<workflow type>` (`triage`, `backlog`, `unstarted`, `started`, `completed`,
  `canceled`), `priority`, `project`, `tag.<label>` and `assignee.<actor>`.
- Comments become replies; edits edit them and deleted comments are tombstoned.
- A root posted by a person in a mapped channel opens an issue in that team (and
  project): its first line is the title and the rest the description. The root then
  carries the issue's labels. A person's reply in an issue thread becomes a comment.
- Bus reactions (the six bus emoji) on a mirrored comment are mirrored onto the Linear
  comment as the API key's user, and removed when the last bus reaction goes.

`mission sync run` starts every bridge whose config exists (`slack.yaml`,
`github.yaml`, `linear.yaml`) in one process; it needs the same environment as each.

Live test plan (a scratch repo and Linear team):

1. Export `GITHUB_TOKEN` and write `github.yaml` mapping a scratch repo to `github/test`
   with `outbound: true`. Open a PR with a failing workflow and a labeled issue.
2. Run `mission github run --once`; expect `mission read github/test` to show both
   roots and `mission read github/test --label state=open` to find them. Comment,
   review with an inline comment, and approve; run again and expect the replies,
   `` `file:line` `` on the inline one and `review=approved`.
3. Wait for CI; expect `ci.<check>=failure` and one `CI failed` reply. Push a fix;
   expect `head` to change and `ci.<check>=success`.
4. `mission reply ROOT "ack from the bus"`; run again; expect a GitHub comment and no
   duplicate bus reply. Edit and delete a GitHub comment; expect an edit and a tombstone.
5. Export `LINEAR_API_KEY`, map a team, and run `mission linear run --once`; expect a
   root per recently updated issue with its labels. Post a root in the channel;
   expect a new Linear issue and `issue=` on the root. Reply in its thread; expect a
   Linear comment. React 👀 on a mirrored comment; expect the reaction in Linear.

## Cold wake

`mission dispatch` answers a tag of any agent that has no live session.

A tag of `@judge-N` in a step's thread needs no earlier run: it starts a judge on Pi with the
step's `judge_model` label (else the dispatch config's model), told the step's acceptance,
checks and result.

A tagged captain, trooper, scout or judge whose session is Pi's resumes live, on a machine
with `rex`: the captain in its mission's tab, the others in a minimized float over that tab.
The pane picks up the tag, answers from the session itself, takes later tags, and closes
after 30 idle minutes; a captain stays while its crew is awake. A seated captain
also closes that way once its mission has succeeded. The captain of a running or merging mission
takes its seat again instead. When the pane does not pick up the tag within a minute, the
job fails and is retried like any other.

The commander, on Pi, has one conversation per project, in a `commander` tab that comes
first in the project's session. Each project has its own chat with him on the bus,
`comms/PROJECT` (lowercase, dashes for spaces), where he hears top-level posts without a tag;
`commander` still works too. A tag in `m/REPO/SLUG` goes to that mission's project, and any
other to the project of the commander's `cwd`. The dispatcher hands each message to the
tab through a folder in the state directory, so the tab holds no presence lease and hears
only its own project. It stays open; if it is closed, the next message opens it again. Only
a machine that runs the dispatcher opens one.

Several machines may run a dispatcher on one bus; a machine that is not the lab reaches the
queue through `mission serve`, and a user's token dispatches only that user's agents. One rule
says which of them takes a tag:

1. A captain, trooper, scout or judge that has run answers on the machine it ran on.
2. In `m/REPO/SLUG` or `comms/PROJECT`, and for a captain or judge that has not started, a `machine:NAME` label on the
   mission decides, and else the repo's machine: `mission repo machine REPO NAME` (`any` unsets it).
3. Everything else goes to the dispatcher whose config has no `homed_only: true`. Leave that line
   out on exactly one machine.

NAME is the machine's `hostname`, as in `mission repo list`, and the repo needs a checkout there.
`mission start` refuses on any other machine.

When a dispatcher starts it also looks for this machine's running, waiting, parked and merging missions whose
captain's Rex pane is gone, as after a reboot. It seats the captain again with its session, and
restarts the step it was running with the same run id and session.

Every other agent, and crew on other harnesses,
answers headless:

- It follows the bus change cursor (and checks every 200 ms for backoffs and lapsed
  leases). Each unread tag of an agent (`$USER/PROFILE`) in a thread it follows,
  posted by a person, becomes one job, unless a session holds that agent's presence
  lease. Agent posts never create jobs, so agents cannot wake each other into a storm;
  a live agent can still tag another live agent. The first run starts at the bus head.
- A job reacts 👀 as the agent, marks the tag read, and shows typing while it runs.
  It starts a headless harness session for that agent and thread (`pi -p --session
  FILE`, `claude -p --session-id ID`, `codex exec`) with the thread so far and the new
  message, and posts the harness's stdout as the agent's reply in the thread. The
  session is stored in the bus (`dispatch_sessions`), so a later tag in the same thread
  resumes it (`pi -p --session FILE`, `claude -p --resume ID`, `codex exec resume ID`)
  with only the messages it has not seen.
- Jobs for one agent in one thread run in order; different threads run in parallel up
  to `concurrency`. A tag that arrives while that agent's turn runs waits and then
  resumes the same session: none of the three headless modes accepts a steer.
- A claimed job holds a lease (5 min, renewed while it runs), so another dispatch
  process takes it over only after a crash. A failed try (non-zero exit, timeout or
  empty stdout) is retried after `backoff`, doubled each time; after `tries` the agent
  replies `<actor> couldn't start: <reason>` with the label `dispatch=failed`. A turn
  that prints nothing but reacted to the person's message is done: the reaction is the answer.
- `mission dispatch --once` exits when no job is queued or running and prints the
  jobs it handled.

```yaml
# $MISSION_DISPATCH_CONFIG or $XDG_CONFIG_HOME/mission/dispatch.yaml (all optional)
harness: pi            # default for every agent: pi, claude, codex, or none
model: ""              # passed as --model
cwd: ~/dotfiles        # where sessions start (default: dispatch's directory)
concurrency: 4
tries: 4               # 1-5
check_every: 30m      # how often a parked or merging mission's captain looks by itself, or off
homed_only: false      # true: only work that names this machine
backoff: 2s
lease: 5m
timeout: 10m
actors:                # profile, glob, or full actor id; the most specific wins
  captain-*: {harness: pi}
  trooper-*: {harness: claude, model: sonnet}
  scout-*: {harness: none}
```

`MISSION_DISPATCH_HARNESS`, `MISSION_DISPATCH_MODEL` and `MISSION_DISPATCH_CWD`
override the file for every agent that is not `none`. Model keys come only from the
environment the harness inherits; never put them in the file. Dispatch drops
`MISSION_ACTOR` from that environment, so a Pi session it starts does not hold the
lease or answer through the extension, and sets `MISSION_DISPATCH_ACTOR` and
`MISSION_DISPATCH_THREAD` instead.

```ini
# ~/.config/systemd/user/mission-dispatch.service
[Unit]
Description=Mission cold wake

[Service]
EnvironmentFile=%h/.config/mission/dispatch.env
WorkingDirectory=%h/dotfiles
ExecStart=%h/.local/bin/mission dispatch
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
```

`dispatch.env` holds the model keys and a `PATH` that finds the harness (mode 600).
Enable it with `systemctl --user enable --now mission-dispatch`;
`journalctl --user -u mission-dispatch` shows one line per job.

## Usage and cost

`mission usage [--since 24h|7d|all] [--actor ID] [--mission HANDLE] [--limit N]` lists agent
turns with their tokens, time and cost. `mission dispatch` records the turns it runs.
`mission dispatch` and an open holotable also record the turns of troopers, captains and the commander whose transcripts are on their
machine, every minute. `mission usage sync` does one such pass by hand.

Prices are in dollars per million tokens, from the file `$MISSION_RATES` names, else
`mission/rates.yaml` in your config directory (`~/.config` on Linux, `~/Library/Application Support`
on a Mac). A model with no rate uses pi's own cost when there is one, and otherwise shows `-`.

```yaml
models:
  MODEL-NAME: {input: 3, output: 15, cache_read: 0.3, cache_write: 3.75}
```

## Holotable

Run `mission holotable` (or `mission holo`) to open the TUI. Use `--as PROFILE`
for another acting actor. Each screen has its own few keys, and `?` lists only those.
The same eight work everywhere:

| Key | What it does |
|---|---|
| `j` `k` | move; `gg`, `G`, `ctrl+d` and `ctrl+u` jump |
| `enter` | open the selected thing |
| `esc` | go back one level; clears a filter first. `ctrl+c` quits |
| `tab` | next pane; `shift+tab` goes back |
| `/` | find on this screen |
| `space` | menu of everything the selected thing can do now |
| `g` | list of places to go |
| `?` | this screen's keys |

`space` and `g` open a list whose rows each start with a letter. Press the letter, `enter`
on a row, or tap it, so `space` `E` edits a message and `g` `m` opens Missions. On a
phone, a long press opens the same menu.

| Screen | Its own keys |
|---|---|
| Channel list | `]` next channel with unread |
| Channel | `i` write, `r` reply, `e` run its commands, `o` open the agent, `]` next channel with unread |
| Thread | `i` write, `a` answer, `e` run its commands, `o` open the agent, `m` maximize |
| Comms | `i` write to Cody, `a` answer what waits on you, `r` reply, `]` next chat with unread |
| Mission in Comms | `i` write to the captain, `a` answer, `r` reply, `o` open the agent, `m` maximize |
| Notes in Comms | none; `enter` opens the message a note came from, `space` removes it |
| Inbox | `d` done, `s` snooze, `r` reply, `a` answer |
| Tags | `r` reply |
| Tasks | `h` `l` state |
| Task | `a` accept, resume or unblock |
| Missions | `h` `l` lane, `s` run, `a` answer, `n` new, `d` show or hide finished, `c` open the chat |
| Mission | `s` run, `a` answer, `m` model, `e` spec edits, `o` open the agent, `c` open the chat |
| Spec edits | `a` accept or send back, `e` ask Cody |
| Tickets | `d` open or finished |
| Clones | `h` `l` day or turn, `w` range; inside a day also `+` `-` zoom and `o` open the agent |
| Projects | `n` new, `x` mark |
| Decisions | `1`–`9` pick, `i` your own words, `h` `l` next decision, `enter` send |

`s` starts, resumes, retries or reopens a mission, whichever fits its state.

- Comms (`g` `C`, and first in the sidebar) is one chat with Cody per project, on the
  channel `comms/PROJECT`. A mission that a message names shows under it as a live card, in
  full under the newest message and as one line under older ones. A decision or checkpoint
  that waits on you shows its options on the card: tap one, then confirm. `enter` or a tap on a
  card opens the mission beside the chat, or over it on a phone, with its steps, what waits on
  you and its channel, where you write to the captain. `space` `n` lists what Cody remembers
  for the project (`mission memory`), its own notes first and then those for every project.
- Text of an agent's message animates in as it arrives, in every chat and thread.
  `MISSION_HOLOTABLE_MOTION=off` shows it at once.
- Inbox lists unread entries first, with their reason. `enter` opens the entry's channel
  and thread, with its reply selected. Its menu marks one entry read (`m`) or unread (`u`),
  marks all entries through its message id across reasons and filters (`M`), and filters by
  reason or unread (`F`).
- Tags shows one root per thread with unseen replies and its reply count.
  The count comes from thread inbox deliveries, including stronger mention deliveries
  in followed threads. Drawing replies in the thread pane marks them read.
- `space` `f` watches the selected channel or thread. The sidebar marks watched channels
  with a star and lists watched threads, even when they have no unseen replies.

Getting around (S05):

- `g` goes to `i` Inbox, `C` Comms, `c` Channels, `@` Tags, `t` Tasks, `m` Missions, `k` Tickets, `l`
  Clones, `p` Projects, `s` Scheduled, `d` Decisions, `g` the top of the list and `o` back to where you
  were. `g c` focuses the sidebar's channels, with the cursor on the last one, so `j`/`k`
  and `enter` pick a channel.
- `/` finds places by name, messages by their words, and actors; picking an actor filters
  the view by that author. In a message list, `by:ACTOR`, `label:k=v` (or `label:k`),
  `text:WORDS` and, in the inbox, `reason:mention|thread|channel` filter that list instead,
  and `esc` clears the filter. On Tasks, `/` takes the task tokens; on Missions it finds a
  mission by ticket or title.
- `g a` switches the acting profile: pick an actor, or type a profile name for a new
  one. Unread counts, the inbox, and the sidebar header follow the switch.
- `space` `y` copies from the selected message with OSC 52: `y` its id, `c` its
  `mission read ID` command, `t` its raw text.
- `space` `E` puts your selected message in its composer, the channel's or the thread's;
  `enter` saves the edit, and `esc` cancels and brings back the draft it set aside.
  `space` `D` asks `delete message N? y/n` in the header's status row; `y` deletes. The
  menu offers neither on another actor's message.
- `space` `+` lists 👍 ❤ 👀 ✅ 🎉 😄; `1`–`6` toggles your reaction. A click on a reaction
  pill toggles it too.
- While the composer has text, Holotable marks you typing in that channel or thread, at
  most every 2 s. Others typing there show faintly above the composer, all by name after
  one spinner (`⠋ cody, rex`), until their 5 s presence lapses or they post. On a phone
  the names sit right above the action bar. `MISSION_HOLOTABLE_MOTION=off` shows a still
  `●` instead. Agents use
  `mission typing`, and a Pi clone types in the thread of a mention while its turn runs.
- `space` `L` toggles a label on the selected message: type `blocked`, `done` or `k=v` and
  press `enter`. Labels show as tags after the text; a card hides the ones its head
  already shows.
- `/later WHEN TEXT` in a composer schedules TEXT in its channel or thread instead of
  posting it. WHEN is `30m`, `17:00` or `tomorrow 9:00`, parsed as `mission schedule`
  parses `--in` and `--at`. Each pending schedule of yours shows faintly above that
  composer as `⏲ 17:00 · text` until it is sent and arrives as a normal message.
- `Scheduled` in the sidebar (and the drawer, and `g s`) appears with a count while
  you have pending schedules. It lists them by due time; `enter`, `space` or a tap
  opens the selected one's actions: `x` cancels it, `e` edits its text, `t` changes its time
  and `r` its repeat (`enter` saves, `esc` keeps it). Editing replaces the schedule under a new id.
  A schedule made by another process shows at the next bus change.
- The last view and channel are saved per actor in `holotable.json`, and the next start
  opens there.
- Messages render as Markdown: bold, italic, inline code, fenced code (kept verbatim,
  coloured by its language, long lines cut with …), lists, task lists, tables, quotes,
  headings, links (clickable with OSC 8) and rules. A message longer than six rows shows
  its first six and `▸ N more lines` until selected. `space` `z` pins the selected
  message expanded or collapsed, and `space` `Z` switches it between raw text and Markdown.
- `space` `v` views the selected message's attachment (`1`–`9` picks), and a click or tap on a
  `📎` chip or an image preview does the same: a full-screen box, or a `‹` sheet on a phone. `j`/`k`, `ctrl+d`/`ctrl+u`,
  `gg`/`G` and the wheel scroll it, `o` opens the file in the default app
  (as `space` `O` does), and `esc` closes it. Images (PNG, JPEG, GIF, WebP) use kitty graphics
  with Unicode placeholders in kitty and ghostty (`KITTY_WINDOW_ID`, a `TERM` naming
  either, or `TERM_PROGRAM=ghostty`), also inside tmux, where Holotable asks tmux for
  the client's terminal and wraps the graphics in DCS passthrough (`set -g
  allow-passthrough on`). iTerm2 and WezTerm outside tmux get inline images in the
  viewer; everything else gets truecolor `▀` half blocks.
  `MISSION_HOLOTABLE_GRAPHICS=off|halfblock|kitty|iterm` overrides the choice. Code and text are highlighted with chroma's gruvbox style, with
  line numbers and wrapping; Markdown uses the message renderer; JSON is pretty-printed;
  CSV and TSV draw as a table; a PDF shows its version, page count and title; anything
  else shows its name, size, type and SHA-256 with a hex peek.
- Images preview inline as in Slack: each image attachment, and each link straight to a
  `.png`, `.jpg`, `.gif` or `.webp` (fetched under the unfurl limits, 8 MiB at most, and
  kept on the bus), shows under a muted `name · size` caption instead of a `📎` chip.
  A preview keeps its aspect ratio, fits the message column, stops at 16 rows, and never
  upscales past 2x; two to four images sit side by side, 10 rows high, and wrap. kitty
  and ghostty draw real pixels: each image is sent once per session and size and deleted
  on exit, and its placeholder cells scroll like text. `space` `z` collapses previews to their
  captions, as does a terminal that clearly lacks truecolor (`TERM=linux`, a 16- or
  8-colour `TERM`). Images synced from Slack are attachments and preview the same way.
- Links unfurl into cards under the message, as in Slack, up to three per message.
  GitHub pull requests and issues show title, state, author, CI and review state from the
  REST API (`GITHUB_TOKEN` when set, else unauthenticated). Linear issues show title,
  state, assignee and priority with `LINEAR_API_KEY`, and fall back to the page's card
  without it. A Slack permalink to a synced message shows that message from
  `slack_links`; any other Slack permalink, with `MISSION_SLACK_BOT_TOKEN` set, is read
  with `conversations.history` (or `conversations.replies` for a thread reply) and
  cached like any card. A channel the bot can't read gets a card that says so. Any other page shows its OpenGraph, Twitter or oEmbed title,
  description and site. Cards are cached on the bus for 15 minutes, a link with no
  preview included; each fetch has a 5 s timeout and reads at most 1 MiB. `space` `x` on a
  message removes its previews; the removal is stored on the bus, so other Holotables
  drop them at their next start. `--no-unfurl` or `MISSION_UNFURL=off` turns
  fetching off. `mission unfurl URL [--fresh]` prints the card a link gets.
  `MISSION_UNFURL_FIXTURES=DIR` answers requests from `DIR/routes.json`
  (`{"GET URL": "file"}`) instead of the network, for tests and drives.

Missions, decisions and agents:

- **Missions** (`g m`) shows the current repo's missions in three lanes: your call (including
  failed missions), running and ready. `d` or a tap on the tally shows or hides the done lane.
  `space` `a` or a tap on the page's first line shows every repo. `enter` opens a mission: its
  steps beside an inspector with the focused step's model, verdicts, acceptance and attempts.
  `m` picks a step's harness and model, which the next attempt uses; `tab` there picks its
  judge's model. A passed step still takes a judge's model until it merges; merged steps are frozen.
  `MISSION_MODELS="claude=a,b;codex=c"` adds models to the picker.
  `a` answers what waits on you: a checkpoint, a spec edit or a decision.
  `e` opens the mission's edit thread, and `e` there asks Cody for a change to its spec. His
  proposal shows as a diff: `a` accepts it, which edits the mission, or sends it back
  with your feedback for a new version. A proposal written for an older spec is outdated.
  On the board or a mission's page, `s` starts a mission once `enter` confirms it, resumes a
  stopped one, reopens a failed or canceled one and, on its page, retries the focused step.
  The menu also stops it (`S`), cancels it (`X`) and edits its brief in `$EDITOR` (`D`); a brief
  that is refused keeps its draft. `n` on the board defines a new mission there.
- **Decisions** (`g d`, or `a` on a message, thread or mission that waits for one) opens a float
  with every mission's waiting decisions. `1`–`9` pick options, `i` takes your own words, and
  `enter` sends. Its menu adds a note (`#`), opens the thread (`o`), shows the context (`c`) or
  the history (`H`), and shows answered ones (`A`).
- **Checkpoints:** on a checkpoint post, in its thread or on its mission's page, `a` approves
  it or sends its step back, each with a note.
- **Tasks** (`g t`) lists every mission step from the ledger, by state. `enter` opens a
  step's card, which lists the keys that work on it now. As yourself: `a` accepts a
  checkpoint or resumes a stopped crew, and the menu retries the step or reopens the mission
  (`R`) and cancels the whole mission (`X`). As a captain or trooper (`g a`): `a` unblocks the
  step, and the menu claims it (`c`), releases it (`r`), renews the lease (`n`) and blocks it
  for a person (`b`). Each runs the matching `mission` command, asks for a note where the
  command takes one, and shows the result or error in the status bar.
- **Clones** (`g l`) shows each agent session as a lane, with its turns, tokens and cost.
  `h` and `l` step through turns, `-`/`+` zoom, `space` `0` refits, and `w` cycles
  today, 7 days and all. Turns appear within a minute (see Usage and cost).
- **Projects** group mission channels in the sidebar; the Projects row lists each one's scope
  and channels. `space` `A` on a channel row archives or restores it, and `space` `.` shows
  archived channels. There `n` makes a project from a repo and, if you want, a label. `x` marks
  a channel or a whole project. Its menu imports projects from Linear (`I`): tickets in one sit
  under it here, and nothing is written to Linear. `F` marks every finished mission, and `A`
  archives or restores the marks together.
  The channels of missions that succeeded or were canceled sit under a `▸ N finished` row at the
  end of their section, with their unread count; `enter` or a tap on it shows or hides them.
- `o` opens the agent behind the selected message in Rex, and `space` `o` does the same: it
  focuses or maximizes a live pane, or revives a finished session, an ended captain's
  included. `o` on a mission step opens that step's agent. `o` on a Clones lane does the
  same, or opens the thread of a dispatch turn. Outside Rex it copies the
  `mission open --actor` command.
- **Tickets** (`g k`) lists every open ticket of the repos tracked in Linear, whether or not it is a
  mission (◆ marks those). `enter` shows a ticket's text, `d` switches to finished ones and `/`
  filters. It only reads: listing a ticket changes nothing in Linear and starts no agent. The bus
  server reads Linear, so other machines need no key. `mission tickets [REPO] [--finished]`
  prints the same list.
- `e` in a channel or a thread lists the shell commands in the selected message's code blocks;
  elsewhere it is `space` `e`. `space` picks, `enter` runs the picked ones in Rex floats and `q`
  closes the list. `y` copies them, which also works outside Rex. Your own message with one
  command runs at once, unless the command is flagged as risky.

One breakpoint table sets the layout: a phone (below 60 columns) and a narrow terminal
(60–99 columns, or 20 rows or fewer) get a drawer instead of the sidebar; 100 columns and
up keep the sidebar. Tap the `≡` in the header,
or press `g c`, to open it; it shows the unread total. The drawer starts with
the acting profile (tap it to switch, as `g a`) and a `Channels · Inbox · Threads ·
Tasks` row: tap a segment, or press `h`/`l`, to list the channels or go
straight to that view. Picking a channel opens it and closes the drawer. `esc` or a tap
on the dimmed conversation beside it also closes it. A narrow terminal opens
a thread beside the list while the list keeps 40 columns. Otherwise a thread or task card
slides in as a sheet over about 90% of the width, under a `‹ #channel · N replies` header,
with the root pinned under it and the Reply composer at the bottom. Tap `‹` or the dimmed
strip of the channel at its left, or press `esc`, to close it. The mouse works at every
width. Click a row to select it, and click the selected message to open its thread.
Hover selects in the focused list, and the wheel moves its selection. Click a composer to
write. Hold shift to select text with the terminal.

Touch arrives as mouse press, motion and release; the thresholds are constants at the
top of `internal/ui/holotable/gesture.go`. On a phone one tap on a message opens its
thread; in Comms it only selects a message that has no replies, and a tap on a card opens the mission. Holding a message, a mission or a task opens its `space` menu; a tap outside or `esc`
closes it. React picks one of six
emoji and toggles your reaction. Double-tap a long message to pin it open
or shut. A swipe right from the left edge opens the drawer and a swipe left closes it;
a swipe right closes an open thread. Dragging scrolls the list under the finger, and a
flick keeps it gliding. On the Missions page a tap opens a card or
selects a step, and a tap on `‹` or a swipe right goes back to the board. Every screen ends in
a row of big buttons for its own actions, the likely next step in orange: `Reply`, `React` and
`More` in a channel, `Open`, `Copy link` and `Finished` on Tickets, `Done`, `Snooze` and `More` in
the Inbox. They act on the selected row. Under 30 rows they are one row tall; Comms leaves
them to a long press. A tap on the screen's title opens Go to, a tap on a Tasks tab shows it, and
on Clones a tap picks a lane, a turn or a day. Tap `➤` to send, or hold it for Send later: in 30 min, in 1 h or
tomorrow at 9:00. The draft grows to four rows, and the newest message
stays above the composer while writing or when the keyboard shrinks the terminal.

Every popup takes taps: a row picks it, a key hint in its foot does what the key does, `➤`
finishes a prompt, a drag scrolls and a tap outside closes. Holding an empty spot opens
the screen's `space` menu.

The terminal app opens the on-screen keyboard, not holotable. In the Rex app, turn on
Settings > Keyboard > Open Keyboard Manually so that taps leave it down, and Settings > General >
Remote Control so that it lets holotable move the keyboard. Inside Rex,
holotable then asks the attached app to show the keyboard when a tap starts text and to hide it
when the text is done. Over plain SSH in another app, only that app decides.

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
`tapes/drive/rich-content.drive` views an image and a code file and shows a GitHub
card from fixtures.
`MISSION_CLOCK=2026-01-05T10:00:00` (local time) starts every mission process's clock
there, running in real time after, so `tapes/drive/schedule.drive` shows the same times
whatever the hour it runs.

Drives run the real binary in a private tmux server, without VHS. From the repo root,
`scripts/verify-missions ui` runs every `tapes/drive/*.drive` scenario through
`go test ./internal/e2e` (opt-in with `MISSION_E2E=1`; it skips without tmux; CI runs it
through `scripts/test-holotable-ui.sh`), checks
that no tmux server or process outlives a run, and turns each capture into a PNG under
`tapes/out/drive/<scenario>/`. One scenario: `scripts/holo-drive
go/mission/tapes/drive/desktop-chat.drive`; `scripts/holo-drive` with no arguments prints
the script language (`size`, `env`, `start`, `key`, `type`, `click`, `press`, `release`,
`drag`, `wheel`, `run`,
`expect-run`, `wait`, `expect`, `expect-not`, `wait-exit`, `capture`, `sleep`). A failed
step prints its line, the reason and the last screen, and exits 1. Screenshots:
`scripts/holo-shot tapes/out/drive/desktop-chat/` (Node with Playwright) renders each
`.ansi` capture over the gruvbox background.

Evals write JSON reports to gitignored `verify-out/<timestamp>/` and exit 1 when a bar
fails. Bars take env overrides, for example `CHAT_WAKE_P95_MS=1` to see a failure.

- `scripts/verify-missions chat --clones 5 --rounds 10` loads the Pi missions extension
  once per clone with a fake model on a temp bus. Each round mentions every clone once,
  then tags all of them in one message. `chat.json` has wake (post to delivery) and reply
  latency p50/p95/max, fan-out and thread counts. Bars: wake p95 under 2 s, exact fan-out,
  every reply in the right thread from the right actor.
- `scripts/verify-missions chat --real --actors captain-demo,trooper-demo-1` measures
  clones already running on `$MISSION_BUS` through `scripts/mission-chat-latency`.
  It cannot see a wake. Bars: reply p50 under 20 s and p95 under 60 s.
- `scripts/verify-missions chat --cold --clones 5 --rounds 10` runs no clone: it starts
  `mission dispatch` on a temp bus with a fake harness that answers after 200 ms, tags
  each agent, then all of them in one message. `chat-cold.json` has post-to-👀 and
  post-to-reply p50/p95/max for single and all-at-once tags, seen by a 25 ms poll. Bars:
  👀 p95 under 1 s, reply p50/p95 under 1.5/3 s, exact fan-out and the storm probe.
  `--cold --real --harness pi|claude|codex` uses the installed harness and the model keys
  in the environment, with the real-mode reply bars.
- `ui` adds `ui.json`: per scenario its result, duration, PNGs and input-to-frame latency.
  `HOLO_DRIVE_LATENCY=1` makes holo-drive time each input to the first changed capture.
  One `capture-pane` takes about 5 ms, so that is the resolution. Bar: median under 100 ms.
- `render` runs the holotable benchmarks into `render.json`; `BenchmarkRender*` must stay
  under 8 ms (`RENDER_BAR_RE` narrows which). It skips while none exist.
- `parity` scores `docs/holotable-parity.json` against the Vercel board and checks that
  every proof (a file, or `file:TestName`) exists.
- `quality` scores agent replies against `agents/.agents/skills/missions/chat-style.md`,
  the chat style that the Pi extension adds to every Holotable delivery. Other harnesses can
  load the same file, for example
  `claude -p --append-system-prompt "$(cat agents/.agents/skills/missions/chat-style.md)"`. The 25 cases in
  `scripts/fixtures/mission-replies/scenarios.json` give each case a thread, the message,
  the addressed actor, what the agent knows, and the facts the reply must contain or must
  not claim. Deterministic checks: 3 lines and 400 characters unless the case allows more,
  no filler phrases, answer first, at most one question (exactly one for a vague request),
  the required facts, no false claims, silence or a reaction where expected, and long output
  in an attachment or `<details>`. A case passes when every check passes.
  - With no flags it scores the good and bad reply that `candidates.json` keeps per case, and
    passes when every good reply passes and every bad one scores lower. This checks the
    scorer itself; `scripts/test-mission-reply-eval.mjs` runs it in CI.
  - `scripts/verify-missions quality --candidates FILE` scores `{"case-id": {"text", "react", "attachments"}}`; a missing
    reply or `{}` means silence.
  - `scripts/verify-missions quality --live --harness pi|claude --model M` seeds a temp bus per case, runs the harness
    headless with the chat style as its appended system prompt, and scores what it posted
    or reacted. It saves `replies.json`, which the candidates mode can score again. It needs the harness, its model
    keys, and Go to build the CLI. It has not run yet.
  - The LLM judge scores answers the ask, needed info, brevity, Slack tone, no fake
    back-and-forth, and accuracy against the context, 1–5 each. A reply passes the judge
    when no score is under 3 and the mean is at least 4; a live or candidates run passes
    when 90% of cases pass both parts. With fixtures, the judge must also pass 90% of good
    replies and score each good reply above its bad one. `ANTHROPIC_API_KEY` selects
    Anthropic (`REPLY_JUDGE_MODEL`, default `claude-opus-5-5`, and `ANTHROPIC_BASE_URL`);
    `OPENAI_API_KEY` with `REPLY_JUDGE_MODEL` selects any OpenAI-compatible API
    (`OPENAI_BASE_URL`). `REPLY_JUDGE_PROVIDER` picks one when both keys are set. With no key,
    or with `scripts/verify-missions quality --no-judge`, the judge is skipped and the run says why.
- `all` runs them all, `chat` both warm and cold, and writes `summary.json` and `summary.md`.
