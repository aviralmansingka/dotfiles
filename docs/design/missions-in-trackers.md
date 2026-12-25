# Missions live in GitHub or Linear, not the vault

Status: accepted on 2026-12-21, with every recommendation in §9 taken as written. §8 lists the PRs.

## The request

> let's migrate away from the ledger in the vault. Let's commit to only keeping them in GitHub or
> linear. Linear is preferred for work projects. GitHub is fine for dotfiles or the missions project.

In one line: **the tracker holds what a person reads and edits, the bus holds what agents race on.**
Each field has exactly one writer. People write the spec, in the tracker. The bus writes the
lifecycle (claims, attempts, status), and the tracker shows a projection of it. When a person acts in
the tracker UI, such as closing a checkpoint, that is a *command* applied through the domain on the
bus. It never edits state directly. `vaultfs` goes away.

## 1. What exists today

### The ledger is a directory per mission

`internal/adapters/vaultfs` keeps `~/vault/6_missions/<repo>/<slug>/`:

| File | Holds | Code |
|---|---|---|
| `mission.md` | `mission.Mission` as YAML frontmatter plus the brief as the body | `store.go` `read`, `CreateQueued` |
| `state.md` | `mission.State` as frontmatter: status, steps, checkpoints, attempts, decisions, sorties, runtime binding, **outbox**, ticket | `store.go` `saveFrom` |
| `attempts/NNN.md`, `NNN.events.jsonl` | a read-only projection of each attempt | `store.go` `saveFrom` |
| `journal.jsonl` | one line per write: base revision, new revision, writer, `saved` or `refused` | `store.go` `journal` |
| `artifacts/NNN/…` | step outputs, check logs and evidence files, addressed by `Evidence{Path, Hash}` | `files.go`, `vault.Files` |
| `.step-edit.yml` | a crash-safe journal for `mission define` step edits | `store.go` `EditPath`, `app/define` |
| `<repo>/repository.md` | `mission.Repo`: `TrackerSettings` plus per-machine checkout bindings | `repos.go` |

Concurrency is optimistic: `Update` takes an `flock`, re-reads `state.md`, runs the domain closure,
and refuses to save if `state.Revision` moved (`revision_conflict`). This is the compare-and-swap
that keeps two troopers from claiming the same step. It only works on one machine's filesystem.

### Ports

- `mission.Reader` (`domain/mission/repository.go`): `Read(handle)`, `List()`.
- `ledger.Records` (`app/ledger/ledger.go:13`) adds `Update`, `UpdatePending` and `CreateQueued`.
  `ledger.Outbox` adds `Flush`.
- `vault.Files` (`ports/vault/vault.go`): artifact and brief paths inside the vault, plus `VaultPath`.
  That path reaches agents as `MISSION_VAULT` (`app/ledger/shell.go:21`) and is also the worktree
  owner key (`app/claims/worktree.go:158`).
- `vault.Repos`: the repo registry.

Every use case reaches storage through `ledger.Ledger` (`claims`, `runs`, `define`, `review`,
`verify`, `sortie`, `views`, `tasks`). `cmd/mission/wiring.go:69` passes one `*vaultfs.Store` as
`Records`, `Repos`, `Files` and `Outbox`.

### Trackers are one-way mirrors

- `ports/tracker`: `Tracker = mission.Reader + Mirror`, `Mirror.Sync(tracker.Record, tracker.Event)
  (*Ticket, error)`. `tracker.Project` (`tracker.go:44`) flattens a `mission.Record` into labels,
  steps, checkpoints and comments.
- `app/ledger/tracker.go`: `updateProjected` turns ledger posts into `PendingSync` events. They are
  appended to `State.Outbox` **in the same write** as the state change, which makes it a
  transactional outbox. `Flush` drains it through `Mirror.Sync`.
- `adapters/github/github.go`: one issue per mission. It is found by the `mission` label and a
  `[handle] ` title prefix. Labels are `state:*`, `harness:*` and so on. The body is a managed block
  between `<!-- mission:begin -->` and `<!-- mission:end -->`, rendered by `ticketmd`. Comments are
  deduplicated with a hidden `mission:event` marker.
- `adapters/linear/linear.go`: one issue per mission, with a **deterministic UUID**
  (`stableID("mission:"+team+":"+handle)`), the same for comments. Mission statuses map to workflow
  states (`defaults`, overridable by `TrackerSettings.LinearStates`). Label groups are used for
  facets (`team.go`).
- `githubsync`, `linearsync`: separate pollers that bridge tracker comments with bus channels, both
  ways, through `ports/bus/mirror`.
- `trackertest`: a conformance suite. `TestVaultConformance` and `TestFakeConformance` run it.

Nothing ever flows from the tracker back into the ledger. Editing the issue does nothing.

### The fixture we will migrate

`tapes/drive/fixtures/lab-vault/6_missions/sandbox/harness-smoke` mirrors the owner's mission:

- four steps, all `harness: codex`;
- checkpoint `C01` after `S02`, accepted by `aviral` ("beats look steady");
- S01 and S02 passed (run-1, run-2);
- **S03 is running** (run-3, `active_attempt: run-3`), and S04 is pending;
- repo `sandbox`, `tracker: vault`, checkout `homelab:/srv/sandbox`.

## 2. Source of truth per field

| Field | Owner | Lives in | The other side has |
|---|---|---|---|
| title, goal, brief (`Mission.Body`) | person | tracker: mission issue title and body | bus: cached spec snapshot + `spec_hash` |
| kind, mission labels (`attempts`, `sorties`, `update_every`) | person | tracker labels (`kind:research`, `attempts:3`) | bus cache |
| step: title, instructions, acceptance, checks, labels | person | tracker: step sub-issue title, body and labels | bus cache |
| step order | person | sub-issue order | bus cache |
| checkpoint: id, after, question | person | tracker: checkpoint sub-issue | bus cache |
| `Mission.ID`, `Repo`, `Slug`, `Created`, `Schema`, step IDs | machine, written once | tracker: hidden metadata (GitHub: an HTML comment in the body; Linear: deterministic issue ids) | bus row key |
| mission status, step statuses, checkpoint statuses | **bus** (domain `Transition`) | bus `missions.state` | tracker: labels or workflow state, open/closed, status comment |
| claims: `Active`, attempt `running`, `HeartbeatAt`, `TakenOverBy` | **bus** | bus, CAS on `revision` | tracker: `state:running` label only |
| attempts: events, progress, reports, verifications, seat, session, cwd, branch, PID | **bus** | bus `missions.state` | tracker: one comment per attempt, edited in place, throttled by `update_every` |
| decisions (accept/revise, actor, note, evidence hash) | person, applied by the bus | bus | tracker: a decision comment, and the checkpoint closed or reopened |
| sorties, runtime binding, captain | bus | bus | tracker: status comment |
| evidence bytes (artifacts, check logs) | agent | blob store (R2 in the cloud, a directory locally), by SHA-256 | bus: `Evidence{Path, Hash}`; tracker: name, hash and a short excerpt |
| outbox (pending tracker writes) | bus | bus `mission_outbox`, written in the same transaction as the state | — |
| step-edit journal, write journal | bus | bus `mission_journal` | — |
| repo registry: `TrackerSettings`, remote | person | bus `mission_repos` | — |
| checkout bindings (machine → path) | machine | bus `mission_checkouts` | — |
| ticket ids and URLs, sync cursors, last-seen tracker `updated_at` | sync worker | bus | — |

Rules that follow from the table:

1. **No hot path touches the tracker.** Claiming, heartbeats, progress, check runs, completion and
   accept/revise read and write the bus only. Tracker writes leave through the outbox.
2. **Claims are safe because the tracker is never asked.** `Ledger.Update` becomes one bus
   transaction: lock the row (`SELECT … FOR UPDATE` in Postgres, `BEGIN IMMEDIATE` in SQLite), decode
   the record, run the domain closure, then write `state` with `revision = revision + 1 WHERE revision
   = $read`, and insert the outbox rows. Both writes commit together. That is the same CAS that
   `saveFrom` does today, now shared by every machine through pgbus/httpbus. Stale claims still
   expire through heartbeats and `RetryTarget`. The tracker's `state:running` label or assignee is
   decoration.
3. **The machine never rewrites a person's field.** Outbound sync writes labels, open/closed or the
   workflow state, its own status comment and its own attempt comments. It does not touch the issue
   body or the sub-issue bodies after creating them, with two exceptions: `mission define --file`
   (the owner editing through the CLI, see §6), and reverting an edit the domain refused (§6). So a
   person's edit can't be lost to a projection race, even though neither tracker offers
   compare-and-swap.
4. **The domain stays as it is.** `mission.Record`, `State`, `Transition`, `Redefine` and the rest
   keep their shapes. `State` is stored as one JSON document per mission, as `state.md` is today, so
   `Update(handle, fn)` keeps its meaning. `State.Outbox` and `State.Ticket` move out of `State` into
   their own columns.

## 3. GitHub mapping

| Mission concept | GitHub |
|---|---|
| mission | an issue in `TrackerSettings.GitHubRepo`, label `mission` |
| handle | unchanged: `<repo-slug>/<slug>`, stored in the hidden metadata and the bus index. The title has no `[handle]` prefix anymore. `dotfiles#912` works as an alias on the CLI. |
| step | a **sub-issue** titled `S01 · <title>`, label `mission-step`, facet labels (`harness:codex`, `model:…`, `attempts:2`). Its body holds instructions, `## Acceptance` and `## Checks`. |
| step order | sub-issue order (`PATCH …/sub_issues/priority`) |
| checkpoint | a **sub-issue** titled `C01 · <question>`, label `checkpoint`, placed right after its step. When it becomes pending, it is assigned to the owner, which sends a GitHub notification. |
| mission status | label `state:<status>`, as today. `succeeded` closes as completed; `canceled` and `failed` close as not planned. |
| step status | `pending`/`running`/`needs_changes`/`failed` → open with `state:*`; `passed` → closed as completed |
| checkpoint status | `not_reached`/`pending`/`changes_requested` → open with `state:*`; `accepted` → closed as completed |
| attempt | one bot comment on the step sub-issue, edited in place: agent, harness, model, machine, times, status, latest report, check verdicts, evidence names and hashes |
| decision | a comment on the checkpoint sub-issue (`accept · aviral · "beats look steady"`), then close or reopen |
| live status | one bot comment on the mission issue, edited in place: status, sortie, captain, branch, a steps table, pending review |
| metadata | `<!-- mission {"id":…,"handle":…,"schema":3} -->` at the end of each body |

The REST API covers all of it, through the GitHub App installation token: issues, labels, comments,
`/issues/{n}/sub_issues` and its priority endpoint. Projects v2 would need GraphQL and buys a board
view only, so it is left for later (§9, Q6).

Inbound commands from the GitHub UI, applied as the GitHub user mapped to a mission actor
(`githubsync` `Users`). An unmapped user gets a reply comment, and nothing changes.

| A person does | Becomes |
|---|---|
| edits the mission body, a step body or a title, or adds or removes a label | `Redefine` with the parsed spec. If the domain refuses it (`step_merged`, `busy`), the bot reverts the edit and comments with the reason and the refused text. |
| closes a checkpoint as completed, or comments `/accept <note>` | `Decide(C01, accept)` |
| comments `/revise <note>` on a checkpoint | `Decide(C01, revise)` |
| closes the mission as not planned | `Cancel` |
| adds a sub-issue to a mission | a new step with the next free ID (the bot renames it `S05 · …`), if no later step has started |
| comments anything else | posted to channel `m/<handle>` (or the step thread), as `githubsync` does today |

### Worked example: `sandbox/harness-smoke` on GitHub

Assume `sandbox` routes to `aviralmansingka/dotfiles` (see §9, Q18 for a separate repo). The issue
numbers are illustrative.

```text
#900  Smoke-test the trooper harnesses                       open
      labels: mission  state:running  kind:research  repo:sandbox
      └─ sub-issues (in order)
         #901  S01 · Probe each harness binary                closed (completed)  mission-step harness:codex
         #902  S02 · Claim and heartbeat a step               closed (completed)  mission-step harness:codex
         #903  C01 · Do the claim and heartbeat look right?   closed (completed)  checkpoint
         #904  S03 · Run a step end to end with Codex         open   state:running mission-step harness:codex
         #905  S04 · Report what broke                        open   state:pending mission-step harness:codex
```

`#900` body (person-owned after creation):

```markdown
## Goal
Smoke-test the trooper harnesses

<!-- mission {"id":"mission-harness-smoke","handle":"sandbox/harness-smoke","created":"2026-12-20T09:00:00Z","schema":3} -->
```

`#900` status comment (bot-owned, edited in place):

```markdown
**running** · sortie 1 · captain `captain-harness-smoke` · branch `mission/harness-smoke`

| | Step | State | Attempts |
|---|---|---|---|
| S01 | Probe each harness binary | passed | 1 of 3 |
| S02 | Claim and heartbeat a step | passed | 1 of 3 |
| C01 | Do the claim and heartbeat look right? | accepted by aviral: "beats look steady" | |
| S03 | Run a step end to end with Codex | running (run-3) | 1 of 3 |
| S04 | Report what broke | pending | 0 of 3 |

<!-- mission:status -->
```

`#904` body (S03):

```markdown
Run a step end to end with Codex

## Checks
- `nonempty-artifact`

<!-- mission {"step":"S03"} -->
```

`#901` attempt comment:

```markdown
**run-1** · succeeded · `trooper-harness-smoke-1` · codex `gpt-5-codex` · homelab
09:02 → 09:20 UTC

> claude, codex and pi answer --help

<!-- mission:attempt run-1 -->
```

`#903` decision comment: `**accept** · aviral · "beats look steady" · covers run-2`, then closed as
completed.

The deprecated `agent: any` and `output: step-NN.md` fields are not written: `NormalizeMission`
regenerates them on read.

## 4. Linear mapping

| Mission concept | Linear |
|---|---|
| mission | a **parent issue** in `TrackerSettings.LinearTeam`, label `mission`. It goes in `LinearProject` when one is set (new optional field). |
| handle | unchanged; Linear's `LAB-41` works as an alias |
| step | a sub-issue (`parentId`) titled `S01 · <title>`. Facets become label groups (`harness › codex`), as `team.go` does today. |
| step order | `subIssueSortOrder` |
| checkpoint | a sub-issue `C01 · <question>`, label `checkpoint`. When pending it moves to **In Review** and is assigned to the owner, so it lands in their Linear inbox. |
| mission status | a workflow state, through `defaults` and `LinearStates`, as today: ready/stopped → Todo, running/retrying → In Progress, waiting → In Review, succeeded → Done, failed/canceled → Canceled |
| step status | pending → Todo, running → In Progress, passed → Done, failed/needs_changes → Todo with label `mission › failed` or `mission › needs-changes` |
| checkpoint status | not_reached → Backlog, pending → In Review (assigned), accepted → Done, changes_requested → Todo |
| attempt | one comment per attempt, edited in place (`commentUpdate`), with deterministic ids (`stableID(issue+":attempt:"+run)`) |
| decision | a comment, plus the state change |
| live status | one comment on the parent, edited in place |
| metadata | none on the issue. The ids below identify every issue, and the bus row holds the handle. (The draft proposed an attachment; building it showed the ids make it redundant.) |
| ids | deterministic, as today: parent `stableID("mission:"+team+":"+handle)`, step `stableID(parent+":step:"+S01)`, checkpoint `stableID(parent+":checkpoint:"+C01)`. Creates are idempotent without a lookup. |
| cycles, estimates, priority, due dates | never written. They belong to the person. |

Why a parent issue and not a project: a mission lasts hours to days and has a few steps. A Linear
project is a multi-week container with its own status updates and milestones. Missions inside a
project (one per repo or per initiative) keep the owner's roadmap readable.

Linear's agent sessions (an app as the actor, with activities per run) fit attempts well. They are a
follow-up once the OAuth app work lands (§9, Q13).

Inbound commands are the same as on GitHub. Moving a checkpoint to Done accepts it. Moving it back
to In Progress or Todo, or commenting `/revise <note>`, revises it. Moving the parent to Canceled
cancels the mission.

### Worked example: `sandbox/harness-smoke` on Linear

Assume the team key is `LAB`.

```text
LAB-41  Smoke-test the trooper harnesses              In Progress   mission · kind › research
        └─ LAB-42  S01 · Probe each harness binary            Done         harness › codex
           LAB-43  S02 · Claim and heartbeat a step           Done         harness › codex
           LAB-44  C01 · Do the claim and heartbeat look right?  Done      checkpoint   assignee: Aviral
           LAB-45  S03 · Run a step end to end with Codex     In Progress  harness › codex
           LAB-46  S04 · Report what broke                    Todo         harness › codex
```

The descriptions and comments are the same markdown as on GitHub, without the HTML-comment metadata.

## 5. Routing

- The repo registry moves to the bus (`mission_repos`, `mission_checkouts`), since it can no longer
  live next to the ledger. `TrackerSettings.Tracker` is `github`, `linear`, or `none` (an explicit
  opt-out for scratch work that stays on the bus). `vault` is gone, and `mission define` refuses a
  repo whose tracker was never chosen, which is how `mission migrate` brings vault repos over.
- `mission repo add <slug> --tracker github --github-repo owner/name` or
  `--tracker linear --linear-team LAB [--linear-project …]`. When `--tracker` is omitted on a new
  repo, a `--remote` under `MISSION_GITHUB_OWNER` infers GitHub in that repo and says so. Anything
  else is refused with the choices, because a Linear team can't be inferred from a remote.
- A mission routes by its repo, and the tracker and ticket are written on its bus row at creation.
  Changing a repo's tracker later does not move existing missions. The existing `tracker_in_use`
  guard (`repos.go`) stays.
- Agents never choose. They name a handle, and the bus row says where it lives.

## 6. Hexagonal shape

```text
internal/domain/mission            unchanged, except Outbox and Ticket leave State
internal/ports/missions            new
  missions.go                      Runtime, Specs, Artifacts, Repos
  missionstest/                    conformance: RunRuntime(t, Runtime), RunSpecs(t, Specs, Fake)
internal/adapters/sqlitebus        + Runtime (tables below)
internal/adapters/pgbus            + Runtime
internal/adapters/httpbus          + Runtime over /v1/call/missions.*
internal/ports/bus/bustest         + Runtime fake
internal/adapters/github           Specs over REST (replaces the Mirror)
  githubfake/                      httptest server: issues, sub_issues, labels, comments
internal/adapters/linear           Specs over GraphQL (replaces the Mirror)
  linearfake/                      httptest GraphQL fake: issues, comments, states, labels
internal/adapters/blobstore        Artifacts by SHA-256 (already exists for the bus)
internal/app/missionstore          Runtime + Specs, routed by repo → implements ledger.Records
internal/app/trackersync           outbound drain + inbound apply; absorbs ledger/tracker.go
internal/app/migrate               one-shot vault import; deleted after the cutover
deleted: ports/vault, ports/tracker (Mirror), trackertest's vault case; vaultfs is read-only for migrate
```

The ports, sketched:

```go
package missions

type Row struct {
	Record   mission.Record
	Revision int
	Ticket   *mission.Ticket
	Synced   SpecVersion
}

type Runtime interface {
	Create(ctx context.Context, r mission.Record, out []Outbound) error
	Load(ctx context.Context, handle string) (Row, error)
	List(ctx context.Context, f Filter) ([]Row, error)
	Update(ctx context.Context, handle string, fn func(*Row) ([]Outbound, error)) (Row, error)
	Claim(ctx context.Context, limit int, lease time.Duration) ([]Outbound, error)
	Ack(ctx context.Context, id string, ticket *mission.Ticket) error
	Retry(ctx context.Context, id string, after time.Time, cause error) error
	Repos
}

type Specs interface {
	Publish(ctx context.Context, s Spec, t *mission.Ticket) (mission.Ticket, error)
	Fetch(ctx context.Context, t mission.Ticket, since time.Time) (Snapshot, error)
	Project(ctx context.Context, t mission.Ticket, v View) error
	Changed(ctx context.Context, since time.Time) ([]string, error)
}

type Artifacts interface {
	Put(ctx context.Context, data []byte) (mission.Evidence, error)
	Open(ctx context.Context, ev mission.Evidence) (string, error)
	Scratch(handle, attempt string) (string, error)
}
```

`ledger.Records` keeps its four methods, and `missionstore` implements them on `Runtime`, so the
use cases don't change. The spec snapshot in `Row.Record.Mission` is the bus's cached copy of the
tracker. `Read` and `List` never call the tracker, which keeps the Tasks page and every agent
command fast and working during a tracker outage.

As built, `vault.Files` became `ports/artifacts.Files`, served by `adapters/statefs` under
`$MISSION_STATE/missions/<repo>/<slug>/` (default `$XDG_STATE_HOME/mission`, flag `--state-dir`).
A trooper still writes `MISSION_ARTIFACT` to a local path there. After each save, `missionstore`
puts every newly recorded evidence file whose bytes match its hash into the bus blob store, so
`mission evidence sha256:HEX` fetches it on any host and the tracker sync reads briefings by hash
for checkpoint comments. `MISSION_STATE` replaces `MISSION_VAULT` in `StateEnv`. `mission migrate
--vault PATH` copies each mission's artifacts from the vault into the state directory.

Bus tables (the same in SQLite and Postgres, all text `COLLATE "C"`):

```text
missions          handle PK, mission_id UNIQUE, repo, tracker, ticket_id, ticket_url,
                  spec JSON, spec_hash, spec_version, state JSON, status, revision, updated_at
mission_outbox    id PK, handle, seq, kind, payload JSON, base_spec_hash, tries, next_at, lease_until, error
mission_journal   handle, revision, base, writer, result, at
mission_repos     slug PK, tracker, github_repo, linear_team, linear_project, linear_states JSON, remote
mission_checkouts repo, machine, path, PK(repo, machine)
tracker_cursors   tracker, scope, cursor, PK(tracker, scope)
```

`status` and `updated_at` are denormalized so the Tasks page lists without decoding every state.

`missionstest` runs one suite against the SQLite bus, pgbus (with `MISSION_TEST_POSTGRES`), httpbus
and the fake. It covers CAS under concurrent `Update`, outbox atomicity, lease expiry and repo
routing. The `Specs` suite runs the GitHub adapter against `githubfake` and the Linear adapter
against `linearfake`. It checks idempotent publish (run twice → one issue, one set of sub-issues),
the spec round trip (`Publish` then `Fetch` returns an equal spec hash), a projection that never
touches bodies, parsing inbound changes and revert. No test talks to the real GitHub or Linear.

### Sync worker

There is no separate sync process. `mission serve` reads the trackers when it starts and every minute
after; Holotable on a local bus does the same. Every open issue labeled `mission` is a mission, so the
spec on the bus is a cache that an empty bus refills. `mission tracker sync` runs one pass by hand.

- **Outbound**: claim outbox rows with a lease, group them per mission, and apply them in `seq` order
  through `Specs.Project`. Ack on success. On failure, back off exponentially (1 m doubling to 1 h)
  and keep the error on the row, so holotable and `mission doctor` show how many writes are waiting. Events collapse: attempt comments and the status comment are edited in place, with at most
  one edit per `update_every` per comment. Terminal events (completed, failed, decided) always
  flush.
- **Inbound**: polling only, no webhooks. `mission serve` asks each tracker once a minute what changed
  since its cursor (`updated_at`), with a minute of overlap. Each change is `Fetch`ed, parsed and
  applied through the domain in a bus transaction: `Redefine`, `Decide` or `Cancel`. Outbound work is
  queued in that same transaction.
- **CLI edits**: `mission define --file` with an existing handle writes the spec to the bus at once,
  queues a `define`, and publishes it to the tracker.
- **Spec conflicts**: the ticket row keeps the hash of the tracker's spec and of the bus's spec from
  the last time they matched. If only one side moved, that side wins. If both moved, neither is
  overwritten: the ticket gets `spec_conflict` with both versions, one comment on the issue shows
  them, and holotable puts the mission under Your call. The mission keeps running its own version.
  `/keep tracker` or `/keep mission` on the issue, or `mission tracker keep`, settles it. So does
  editing either side back.
- `githubsync` and `linearsync` keep bridging non-mission issues. Comments on mission issues route
  to `m/<handle>` and step threads through the bus metadata.

```mermaid
sequenceDiagram
    autonumber
    actor Owner
    participant CLI as mission CLI / holotable
    participant Bus as bus (pgbus via httpbus)
    participant Sync as tracker sync
    participant T as GitHub / Linear
    actor Trooper

    Owner->>CLI: mission define sandbox/harness-smoke --file brief.md
    CLI->>Bus: tx: insert missions row (spec, state rev 1) + outbox[define]
    Bus-->>CLI: handle, ticket pending
    Bus-)Sync: wake
    Sync->>T: create issue + step and checkpoint sub-issues (idempotent)
    Sync->>Bus: ack, store ticket ids + spec_version
    Note over Bus,T: the tracker now owns the spec; the bus keeps a cached copy

    Trooper->>Bus: mission claim (tx: CAS revision, Active=run-1) + outbox[claim]
    Bus-->>Trooper: claim, brief, MISSION_ARTIFACT
    Sync->>T: S01 label state:running, attempt comment
    loop every 30 s
        Trooper->>Bus: heartbeat / progress (bus only)
    end
    Trooper->>Bus: put artifact (blob, by sha)
    Trooper->>Bus: mission complete (tx: CAS, run checks, S01 passed) + outbox[step-completed]
    Sync->>T: edit attempt comment, close S01, edit status comment

    Note over Bus: S02 passes, so C01 becomes pending
    Sync->>T: C01 → state:pending / In Review, assign the owner
    Bus-)CLI: checkpoint on the Tasks page and in m/sandbox/harness-smoke

    alt accept in holotable or the CLI
        Owner->>CLI: A / mission accept sandbox/harness-smoke C01 --note "…"
        CLI->>Bus: tx: Decide(accept) + outbox[checkpoint-decided]
    else accept in the tracker UI
        Owner->>T: close C01 as completed
        Sync->>T: poll (every minute)
        Sync->>T: Fetch C01
        Sync->>Bus: tx: Decide(accept, actor=aviral) + outbox[checkpoint-decided]
    end
    Sync->>T: decision comment, close C01, edit status comment
```

## 7. Offline and latency

| Failure | Effect |
|---|---|
| GitHub or Linear slow or down | Nothing waits. Claims, heartbeats, reports, checks, accept and the Tasks page use the bus. The outbox grows, and holotable and `mission doctor` show "GitHub OWNER/REPO is behind by N writes" with the last error. When the tracker comes back, the worker drains in order. |
| `mission define` while the tracker is down | The mission is created on the bus and runs from the bus copy of the spec. The issue appears when the tracker returns. `define` waits up to 10 s for the URL, then prints `ticket pending`. |
| A tracker edit made during an outage of the bus or the API | The next poll finds the change through `updated_at` when the bus returns. |
| The bus is down | Agents stop, as they do today when the vault is unreachable from the cloud. The tracker stays readable to people. |
| Rate limits | The installation token allows 5 000 requests an hour. In-place edits, throttled by `update_every`, keep a mission at a few dozen writes. The worker honours `Retry-After` and `X-RateLimit-Reset`, and Linear's complexity headers. |
| Duplicate deliveries or retries | Every write is idempotent: deterministic Linear ids, GitHub metadata markers, and the bus `ticket_id`. |

## 8. Migration

`mission migrate --vault ~/vault [--dry-run] [--only sandbox/harness-smoke] [--include-active] [--route sandbox=github:aviralmansingka/dotfiles]`

1. **Read** the vault with a frozen, read-only copy of the `vaultfs` parser
   (`app/migrate/vaultread`), deleted together with the command.
2. **Route**: register each vault repo on the bus. Repos whose `repository.md` says `tracker: vault`
   need a `--route`, or the run stops before writing anything and lists them.
3. **For each mission**, in a fixed order:
   1. Put every artifact, check log and evidence file into the blob store. Hashes are already
      recorded, and a mismatch is reported as a problem, not fixed.
   2. Create or adopt the tracker issue, sub-issues and metadata with `Publish`, which is idempotent.
   3. Insert the bus row: spec, state (without `Outbox` and `Ticket`), revision and journal. If the
      row exists with the same `mission_id`, compare and skip. If it exists with a different id,
      stop.
   4. Backfill one comment per past attempt and decision, with markers, as `backfill` does today.
      Closed missions get one summary comment instead, and are created closed.
   5. Project the current status.
4. **Active claims**: a mission with an `active_attempt` (harness-smoke's run-3) is refused unless
   `--include-active` is given. With it, the claim carries over, and the lease counts from the last
   heartbeat, so a live trooper continues on its next beat through the bus, and a dead one goes
   stale normally. The default advice is to stop or release the run first.
5. **Verify**: after each mission, `Load` it back from the new store and compare it with the vault
   record (`DefinitionHash`/`SpecHash`, steps, checkpoints, attempts, decisions). Any difference
   fails the run.
6. **Dry run** writes nothing anywhere. It prints a plan per mission (create, adopt or skip; issue
   and sub-issue titles; comments; blobs and bytes; warnings), and renders every body and comment
   into `--out DIR` for review.
7. **Receipt**: `6_missions/MIGRATED.md` lists handle → ticket URL. The command never deletes
   anything from the vault. Once the owner has checked it, they remove `6_missions` with git in the
   vault.
8. Running it again is safe: every step above is idempotent.

### PR plan

1. **Runtime on the bus.** `ports/missions`, tables in sqlitebus/pgbus, httpbus calls, the fake,
   `missionstest`. Not wired yet.
2. **Specs adapters.** GitHub and Linear `Specs` with `githubfake` and `linearfake`, a spec ↔
   markdown codec built on `ticketmd`, and the conformance suite.
3. **Cutover.** `missionstore` wired into `cmd/mission/wiring.go`, `Artifacts`, the repo registry on
   the bus, `trackersync` (outbound, inbound), Modal `tracker_sync`, holotable sync status.
   Tests and tapes seed a SQLite bus and the fakes in place of `lab-vault`.
4. **`mission migrate`** with dry run, verify and the receipt. The owner runs it.
5. **Delete** `vaultfs`, `ports/vault`, `tracker.Mirror`, `migrate` and the `lab-vault` fixture.

## 9. Open questions

1. **Who owns lifecycle state?** Recommend: the bus. The tracker holds the spec plus a projection,
   and tracker UI actions are commands. The alternative, writing claims and attempts into the
   tracker as the record, has no compare-and-swap and puts every heartbeat on a rate limit.
2. **Steps as sub-issues or a task list in one body?** Recommend sub-issues on both trackers. Each
   step gets its own state, comments and editable body, and checkpoints can be assigned. The cost is
   five or six issues per mission. A task list would be cheaper but pushes every attempt comment
   onto one issue.
3. **Checkpoints as sub-issues, labels or states?** Recommend a sub-issue, assigned to the owner when
   it becomes pending, so it shows up in their GitHub notifications or Linear inbox.
4. **Handle.** Recommend keeping `<repo>/<slug>` (channels `m/<handle>`, tapes and scripts depend on
   it), with `dotfiles#912` and `LAB-41` accepted as aliases.
5. **Where does machine metadata live?** An HTML comment on GitHub. On Linear, the deterministic
   issue ids carry it, so no attachment is needed (changed while building).
6. **Status via labels or a Projects v2 field?** Recommend labels now: REST only, filterable, and
   already used. A Projects v2 board can come later as a view.
7. **Attempt noise.** Recommend one comment per attempt, edited in place, plus a status comment on
   the mission. Events, progress and heartbeats stay on the bus.
8. **Evidence links.** Recommend no public URLs. Comments show the name, a short hash and an excerpt
   of up to 4 KB of text; `mission evidence <sha>` and holotable open the bytes. An authenticated
   `/v1/evidence/<sha>` link on the API could come later.
9. **Inbound transport.** Decided 2026-12-25: a one-minute poll, no webhooks. The bus is reachable
   only on the tailnet, so GitHub and Linear can't deliver to it without a public endpoint, webhook
   secrets and a relay to run. A poll already covers outages, which webhooks would need anyway, and
   costs a few of the 5 000 requests an hour. The price is up to a minute of delay.
10. **UI command vocabulary and permissions.** Recommend: close a checkpoint (GitHub) or move it to
    Done (Linear) → accept; `/revise <note>` → revise; close the mission as not planned → cancel.
    Only mapped users count, through the `Users` map in githubsync and linearsync, and roles are
    checked with `mission.Allow`.
11. **Routing default.** Recommend an explicit setting per repo, inferred at `repo add` from the
    remote owner (yours → GitHub, others → Linear) and printed.
12. **Linear: parent issue or project?** Recommend a parent issue, optionally inside a configured
    project.
13. **Linear agent sessions for attempts.** Recommend comments in v1, and agent sessions as a
    follow-up once the OAuth app can act as the app user.
14. **Migration scope.** Recommend migrating every mission, closed ones included (created closed, one
    summary comment each), so the vault holds nothing the trackers lack. The alternative is to move
    only open missions and leave history in the vault, read-only.
15. **harness-smoke's live run-3.** Recommend stopping or releasing run-3 before the migration. If you
    want it carried over, the command takes `--include-active`.
16. **Retention.** Recommend keeping bus rows forever for now; one JSON document per mission is small.
    Compacting old attempt events can come later.
17. **The local SQLite bus.** Recommend: the cloud pgbus is the only home for real missions. SQLite
    stays for tests and for working offline on one machine, and missions there are not synced
    elsewhere.
18. **Where `sandbox` missions go.** Recommend a separate private repo (for example
    `aviralmansingka/mission-sandbox`) so smoke tests don't fill the dotfiles issue list. The
    alternative is dotfiles with a `repo:sandbox` label. Which do you want, and which repo do the
    real missions in `6_missions` map to?
19. **Editing steps in the UI.** Recommend: adding a sub-issue adds a step, closing a step that hasn't
    started as not planned removes it, and editing a merged or running step is reverted with an
    explanation (the `Redefine` rules).
20. **`mission define --file` round trip.** Recommend keeping the brief-file format (YAML frontmatter
    plus a body) as the CLI input, and rendering it into the tracker. `mission show --brief` renders
    the tracker spec back into that format, so edits from a local file keep working.
