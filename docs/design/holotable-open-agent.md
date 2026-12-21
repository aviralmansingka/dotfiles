# Holotable `O`: open the agent behind a message

Status: accepted on 2026-12-21, with every recommendation in §7 taken as written.

## The request

> I want a shortcut "O" when I'm hovering over a message. If it's from an agent, I want you to open
> the rex tab that should be running it. If it's for a trooper, revive the trooper and put me in the
> captain tab with the trooper pane maximized. If one doesn't exist, create it where it should be.
> There are likely questions here when the agents are actually running somewhere else.

In one line: `O` on the selected message takes the general to the agent's own terminal. It focuses the
agent if it is live, revives it if it has ended, or says plainly why it can't, and what to run instead.

## 1. What we can drive today

### Holotable

- `O` is free in every view where a message can be selected: channel, thread, inbox, search hits and
  the maximized thread. Lowercase `o` opens a task's thread, and `ctrl+o` goes back. `O` joins the
  `Messages` help group, next to `E`, `D` and `L`.
- The selected message comes from `selectedMsg()` (`attachments.go:130`). It carries `Author`,
  `Channel` and `Labels`; mission posts set `mission.handle`, `mission.step`, `mission.reason` and
  `mission.checkpoint`.
- Side effects go through an injected port, the same way checkpoints do (`WithCheckpoints`,
  `cmd/mission/holotable_checkpoints.go`). `O` gets a `WithAgents(Agents)` port: holotable decides
  nothing about Rex itself.
- Holotable knows whether it runs inside Rex from `REX_SESSION` and `REX_BLOCK`
  (`harness.SeatFromEnv`). The pi missions extension opens it as the "mission desk", a right-hand split
  in the captain's tab (`core.mjs:431`, `rex split --split=right --json -- mission holotable`).

### Rex

Checked against Rex 1.0.1, the pinned stable release, on a scratch server: `rex api list`,
`rex api describe`, and a trial tab with a trooper float.

Rex is driven with `rex api call <method> <json>`, which returns one JSON object (`adapters/rex/rex.go`).
Hierarchy: **session → window (shown as a tab) → layers → blocks (panes)**. Each window has one
`tiled` layer and any number of `floating` layers. A float has `bounds` (fractions x, y, w, h) and a
`state`: `minimized`, or absent when normal.

| Need | Rex call | Used today by |
| --- | --- | --- |
| Which session holds a block | `target.resolve {kinds:["session"], queries:[block]}` | `seat.SessionOf` |
| Sessions by label | `session.list` → `sessions[].{label, session_id}` | `seat.sessions` |
| Tabs, layers and blocks of a session | `session.view {session_id}` → `windows[].{window_id, label, focused_block_id, layers[].{layer_id, kind, state, bounds, blocks[].block_id}}` | `seat.Float` |
| New tab with a command | `session.new_window {session_id, window_label, layout:{block:{flavor, label, options:{command, cwd, shell}}}}` → `window_id`, `block_ids` | captain tab, `mission open` |
| Focus a pane (switches tab) | `session.focus_block {session_id, block_id}` | `mission open`, Lua `mission_focus` |
| New float in a tab | `session.new_layer {session_id, window_id, bounds, focus, layout}` → `layer_id`, `block_ids` | trooper floats |
| Show or hide a float | `session.set_layer_state {session_id, layer_id, state: normal\|minimized, focus}` | trooper floats, `ctrl+a>m` |
| Resize a float | `session.resize_layer {session_id, layer_id, bounds:[x,y,w,h]}` | `init.lua` grow/shrink |
| **Maximize a pane** | `session.zoom_block {session_id, block_id, zoom: true\|false}`; the block takes focus. `session.view` reports `windows[].zoomed_block_id` | nothing yet (`rex zoom BLOCK --on`) |
| Focus a tab | `session.focus_window {session_id, window_id}` | nothing yet |
| Split a tiled pane | `session.new_split {session_id, anchor_id, direction, side, layout, focus}` or `rex split` | `init.lua`, the mission desk |
| A pane's process | `block.method {session_id, block_id, method: "process"}` → `foreground` and `child` `{pid, name, argv0, cwd}`, plus `last_exit` | `init.lua`, `core.mjs` |
| Another machine's Rex | `rex -S <host-label>` or `rex -S ssh://host` before any command; `rex hosts check --json` lists hosts and whether they answer | nothing yet |
| Show a session in the Mac app | `rex [-S host] -C <client> do session.select session_id=… window_id=…`; needs the app's Remote Control, which is off by default | nothing yet |

What the trial showed:

- **Zoom works on a block inside a float.** Raising the float (`set_layer_state normal, focus: true`)
  and then `zoom_block` gives a trooper pane that fills the tab.
- **Minimizing a zoomed float undoes the zoom** and returns focus to the tiled pane, which is
  `ctrl+a>m` and `layer_minimize` in `init.lua`. So the way back already exists.
- **`process` doesn't give the full command line.** It reports `argv0` and the cwd but not the argv,
  so the ledger's recorded block, not a process scan, says which pane is which agent.
- **There is no focus-by-label.** We find the window in `session.view`, or use `target.resolve`
  with a label query, which says whether it matched one, none or several.
- **`rex --version` is an unknown flag in 1.0.1** (it's `rex version`), so `mission version` reports
  Rex as unknown. That's a separate fix, outside this feature.

### Mission

- Every crew member maps to one ledger record:
  - **`trooper|scout|judge-<slug>-<n>`** is one attempt. `n` is the attempt number, so the name is unique.
    The attempt holds `Machine`, `Harness`, `SessionID`, `SessionFile`, `Cwd`, `Branch` and `Seat`
    (`mux, session, window, block, layer`).
  - **`captain-<slug>`** is the latest sortie: `Machine`, `Session`, `Seat`.
  - `dispatch.LedgerCrew.Latest` (#817) already resolves either one into a `Wake`.
- **`mission open <handle> [step]`** (`runs/open.go`) is half of `O` already. It:
  - prints `ssh <machine> mission open …` when the run is remote;
  - focuses the recorded block when the claim is live;
  - otherwise opens a new tab `<slug> <step> <agent>` that resumes the harness session, or shows the
    transcript with `less`.
- **Troopers float, minimized, over the captain's tiled pane** (`seat.Float`). Bounds start at
  0.1 + 0.03·n and the size is 0.7.
- **The captain tab is never reused.** `captainTab` always calls `session.new_window`, so a re-seat
  makes a second `captain <slug>` tab. `O` has to find tabs by recorded seat first and by label
  second, and this design fixes the re-seat too.

## 2. Who a message points at

`O` first resolves the selected message to a **target**, then to an **action**:

1. **The author**, if it is an agent: `RoleOf(profile)` is a captain, trooper, scout or judge, or it is
   `commander`.
2. Otherwise **the labels**: `mission.handle` together with `mission.step` points at that step's latest
   attempt. `mission.handle` alone points at the mission's captain. This covers system posts *about* an
   agent, such as "S02 failed", checkpoint posts and evidence.
3. Otherwise, in an `m/<repo>/<slug>` channel, **the mission's captain**. Only if the general agrees;
   see Q6.
4. Otherwise there is no target: a human's chat message, or a channel that belongs to no mission.

Mentions are not used. A message can tag several agents, and `O` must be predictable.

## 3. State table

Columns:
- **Here** means the agent's `Machine` is the machine holotable runs on.
- **In Rex** means holotable has `REX_SESSION` and `REX_BLOCK`.
- **Live** means the claim is live (`claims.ClaimLive`) and Rex still has its block.

| # | Author or target | Where it runs | `O` does | Flash line |
| --- | --- | --- | --- | --- |
| 1 | captain, live sortie | here, in Rex, block alive | `focus_block` on the captain's block | `captain-foo: focused` |
| 2 | captain, live sortie | here, in Rex, tab closed | Re-seat into a `captain <slug>` tab (existing `Captains.Seat(h, resume)`), then focus | `captain-foo: reopened its tab` |
| 3 | captain, live sortie | headless (no seat) on this machine | Re-seat it in a tab with `--resume`. The headless process is relieved first; see Q3 | `captain-foo: moved into a tab` |
| 4 | captain, sortie ended | here, in Rex | Open or focus the `captain <slug>` tab. The tiled pane is a shell in the mission worktree that prints the resume command; the captain itself is not revived (Q5) | `captain-foo ended (sortie 2 failed): tab opened, not resumed` |
| 5 | trooper, scout or judge, live attempt | here, in Rex | Raise the attempt's float with focus (which switches to the captain tab), then `zoom_block` | `trooper-foo-3: maximized in captain foo` |
| 6 | trooper, ended, its branch checked out in the mission worktree, no other attempt active | here, in Rex | Revive: a new float in the captain tab running the harness resume in the attempt's `Cwd`, maximized | `trooper-foo-3: revived` |
| 7 | trooper, ended, another step holds the worktree | here, in Rex | Revive in a **revive worktree** (§5), maximized float in the captain tab | `trooper-foo-1: revived in a copy of S01 at a1b2c3d` |
| 8 | trooper whose harness can't resume (no `SessionID`) | here, in Rex | Transcript float with `less` (as `mission open` does today) | `trooper-foo-1 can't resume: showing its transcript` |
| 9 | trooper being woken by the dispatcher right now | here | Don't start a second copy. Float that follows the dispatcher job's log | `trooper-foo-1 is answering a tag; following its log` |
| 10a | any crew member | another machine whose Rex answers (`rex hosts check`) | Run the same open on that host: `ssh <machine> mission open --actor <actor>` drives the host's own Rex. Then `rex -S <machine> -C <this app> do session.select` brings that tab up in the app holotable is shown in; see Q4 | `trooper-foo-1 on lab: opened in lab's captain foo` |
| 10b | any crew member | another machine, no answer or no Remote Control | Nothing changes. Copies `ssh <machine> mission open --actor <actor>` with OSC 52 | `trooper-foo-1 runs on lab: command copied (ssh lab mission open …)` |
| 11 | any crew member | Modal sandbox | No terminal to reach. Offer the transcript or session file if the vault has it | `trooper-foo-1 ran in Modal: no terminal; yy copies its transcript path` |
| 12 | Cody (`commander`) | headless dispatcher on the lab | See Q2. Recommended: a float in this tab following the latest dispatch log for Cody, read-only | `commander runs headless on lab: following its log` |
| 13 | any | holotable outside Rex (ssh from the phone) | Never change Rex where nobody is looking. Copy the command that would do it | `not in Rex: command copied (mission open --actor …)` |
| 14 | human (general or another person) | — | Nothing | `O opens an agent: this message is from aviral` |
| 15 | post about a step (labels) | as for the step's attempt | As in rows 5–11 for that attempt | Same, with `(from labels)` |
| 16 | an agent this ledger doesn't know | — | Nothing | `no ledger record for trooper-bar-2` |

## 4. Layouts

These use the existing tab names: `captain <slug>` and `<slug> <step> <agent>`.

**Before:** the general is in holotable, which is the mission desk split in the captain's tab.

```
┌ rex · dotfiles ───────────────────────────────────────────────────────────────┐
│ [captain foo]  [nvim]  [shell]                                                │
├───────────────────────────────────────┬───────────────────────────────────────┤
│ pi · captain-foo                      │ holotable · m/dotfiles/foo            │
│                                       │   captain  dispatching S03            │
│ > mission run S03                     │ ▸ trooper-3  S01 done: tests green    │
│   S03 running as trooper-foo-3        │   aviral   why did S01 skip lint?     │
│                                       │                                       │
│                         ▁ 2 floats ▁  │                     O  open the agent │
└───────────────────────────────────────┴───────────────────────────────────────┘
```

**Rows 5–7:** `O` on a trooper message. Its float covers the whole tab and has focus.

```
┌ rex · dotfiles ───────────────────────────────────────────────────────────────┐
│ [captain foo]  [nvim]  [shell]                                                │
├┤ trooper-foo-1 · S01 · revived · ~/w/dotfiles-foo-S01-revive (a1b2c3d) ├──────┤
│ pi (resumed session 7f3e…)                                                    │
│                                                                               │
│ > why did you skip lint?                                                      │
│   I ran `just lint` before committing; the CI step …                          │
│                                                                               │
│                                                                               │
│ ctrl+a m: back to the captain and holotable                                   │
└───────────────────────────────────────────────────────────────────────────────┘
```

**The way back:**
- `ctrl+a>m` (`layer_minimize`) minimizes the float, which undoes the zoom (checked in the trial).
  `init.lua`'s `focus_back` then returns focus to the block focused before it, which is holotable.
- `ctrl+a>z` only un-zooms, leaving the float up at its normal size.
- The float keeps running minimized, and `O` again re-raises it.
- When the float's process exits, the block closes. A revive worktree with no changes is then removed (§5).

**Row 2 or 4:** the captain tab is gone, so it is created where the captain's seat was. That is the
session of the recorded seat, or of the previous sortie's seat, or holotable's own session.

```
┌ rex · dotfiles ───────────────────────────────────────────────────────────────┐
│ [nvim]  [shell]  [captain foo]●                                               │
├───────────────────────────────────────────────────────────────────────────────┤
│ ~/w/dotfiles-foo (mission/foo)                                                │
│ captain-foo ended: sortie 2 failed at S03.                                    │
│ Resume with: mission captain dotfiles/foo --sortie 2 --resume                 │
│ $ ▌                                                                           │
└───────────────────────────────────────────────────────────────────────────────┘
```

**Holotable in its own tab** (the Lua `Situation Report` tab, say): `O` switches to `captain foo`. It
doesn't move holotable. `ctrl+a>m` minimizes the float, and Rex's tab history (`ctrl+a>;`) returns to
holotable.

**Phone over ssh (row 13):** nothing in Rex changes. The flash line shows the command, and it is copied:

```
╭ #foo · 4 replies ─────────────────────╮
│ ▸ trooper-3  S01 done: tests green    │
│                                       │
│ not in Rex · copied:                  │
│ mission open --actor trooper-foo-1    │
╰───────────────────────────────────────╯
```

## 5. Reviving a trooper safely

The lab found the problem in #817. Every step shares the mission worktree, and each step cuts its own
branch there. A woken S01 trooper ran with S03's branch checked out, next to the live S03 trooper. A
pane revive has the same problem, so `O` revives in place only when that is safe (row 6). Otherwise it
uses a **revive worktree**:

- **Where:** a linked worktree next to the mission worktree, `<mission-cwd>-<step>-revive`. It is
  checked out **detached** at the attempt's tip: the step branch head if the branch exists, else the
  `Evidence` commit the step passed with.
- **Branches:** detached, so no branch moves and no other worktree is disturbed. The resume message
  tells the trooper: "You were revived to answer questions in a detached copy of S01 at a1b2c3d. Don't
  commit. Changes go through the captain with `mission retry`."
- **Claim:** the revived session runs as `MISSION_ACTOR=trooper-foo-1` with `MISSION_RUN` unset. It
  can talk on the bus but can't complete, fail or claim anything.
- **One copy only:** a revive takes the same per-actor lock the dispatcher's crew wake uses. While the
  pane is open, the dispatcher leaves that actor's tags to the pane: the pi missions extension delivers
  bus messages to the live session. A tag arriving while the dispatcher holds the lock gets row 9.
- **Cleanup:** when the float exits, `git worktree remove` runs if the copy has no changes. A dirty
  copy is kept, and `mission doctor` lists it.

One command does all of this, in the CLI rather than in holotable, so the Lua actions and the phone's
copied command share it:

```
mission open --actor trooper-foo-1 [--json]
  → {action: focused|raised|revived|transcript|remote|headless|unavailable,
     command, machine, window, block, layer, worktree, reason}
```

Holotable's `Agents` port calls the same use case in-process, like `holotableCheckpoints` does.

## 6. Error and empty states

| Situation | Flash line, error tone |
| --- | --- |
| No message selected | `select a message first; O opens the agent behind it` |
| Holotable has no ledger (`--demo`, or vault unreadable) | `this holotable has no mission ledger to open agents from` |
| Rex call fails | `rex session.view failed: <reason>` (the `rex_error` problem text) |
| Rex session from the seat is gone | `rex has no session holding captain foo's seat; opening it in this session` (falls through to create) |
| Worktree gone (mission closed) | `trooper-foo-1 couldn't start: its worktree … no longer exists (mission dotfiles/foo is succeeded)`, the same text as dispatch's `gone()` |
| Revive worktree can't be created (no step tip) | `trooper-foo-1 has no commit to revive at: S01 never committed` |
| Two tabs labelled `captain foo` | The one holding the recorded block is used; otherwise the first, with `(2 tabs named captain foo; used the first)` |
| Acting profile isn't the general | `only the general opens agents; you act as captain-foo` (see Q8) |

While the Rex calls run, the flash shows `opening trooper-foo-1…`, since they take tens of milliseconds
each. Holotable never blocks on them: the port runs as a `tea.Cmd`.

## 7. Open questions, with recommendations

1. **Is "the trooper's float, raised and zoomed" what you mean by "the trooper pane maximized"?**
   - *Recommend yes.* Troopers already live as floats in the captain tab. `zoom_block` fills the tab
     with one, and `ctrl+a>m` puts it away and brings holotable back.
   - The alternative is moving the trooper into a tiled split (`session.move_block`) and zooming it.
     That rearranges the captain's tab for good, so I'd avoid it.
2. **What does `O` do for Cody?**
   - *Recommend:* a read-only float following his latest dispatch log when on the lab, and the
     `ssh lab …` command elsewhere.
   - Resuming his pi session in a pane would race the headless dispatcher, which is the conflict #817
     avoids for troopers.
   - Later, a `commander` tab with a lock, like a trooper revive, if you want to talk to him live.
3. **A live captain that runs headless (row 3): move it into a tab, or only follow its log?**
   - *Recommend:* follow the log. Moving means relieving a live process mid-turn.
4. **Remote agents (row 10): drive the other machine, or only copy a command?**
   - Rex 1.0.1 can do the remote half. `rex -S lab` acts on the lab's server, and
     `-C <client> do session.select` shows a session in a given app.
   - *Recommend 10a* when the host answers and the app's Remote Control is on: run the open on the
     host with `ssh <machine> mission open --actor`, so its ledger and worktrees are local to it. Then
     select that session in this app.
   - *Fall back to 10b* (copy the command) otherwise.
   - Needs from you: is Remote Control on in Rex.app on the MacBook? And are the lab's agents in a
     session your Mac app attaches to?
5. **Ended captain (row 4): revive it, or open a tab that only offers the resume command?**
   - *Recommend:* offer the command. Resuming an ended sortie's captain would re-dispatch work.
6. **Should a human's message in a mission channel open that mission's captain?**
   - *Recommend no.* `O` is "the agent behind this message", so a human message flashes row 14.
   - `gc` and the jump palette already reach the captain.
7. **Revive in place vs separate worktree vs refuse (rows 6–7)?**
   - *Recommend:* revive in place only when the attempt's own branch is checked out and nothing is
     active. Otherwise use a detached revive worktree, and never refuse.
   - "Read-only" in a shared tree can't be enforced, and refusing makes `O` useless after the next step.
8. **Who may press `O`?**
   - *Recommend:* any profile may focus.
   - Only the general may revive, because a revive starts an agent. A captain acting in holotable gets
     focus only.
9. **Where to create a missing tab when several Rex sessions qualify?**
   - *Recommend:* use the recorded seat's session, else the previous sortie's, else holotable's own.
     Never pick a session by repository name: labels aren't stable.
10. **Should `O` toggle?** Pressing it again when the float is already up would minimize it.
    - *Recommend no.* After `O`, focus is in the float, not in holotable, so a second `O` can't reach it.
11. **Scouts and judges:** they use the same rows as troopers.
    - Judges run read-only verification, so their revive copy is the attempt's `Verifying` commit, not
      the step tip. Recommend that.
12. **Fix the re-seat duplicate captain tab in the same PR?**
    - *Recommend yes, as its own first PR.* `O` depends on finding the captain tab by recorded seat or
      label.

## 8. Build plan, once approved

1. **`seat`:** add:
   - `FindWindow(session, label)`, through `target.resolve`;
   - `RaiseFloat(session, layer)`, which sets the state to `normal` with focus;
   - `Zoom(session, block)`, through `session.zoom_block`.

   `captainTab` reuses a live `captain <slug>` tab. `rexFake` learns `zoom_block`, `focus_window` and
   `zoomed_block_id`.
2. **Resolve the actor:** a `mission open --actor` use case that reuses `dispatch.LedgerCrew.Latest`
   and `Opener`, with the revive worktree and the per-actor lock.
3. **Holotable:** add `actOpenAgent` bound to `O` in `Messages`, the `WithAgents` port, the flash
   lines, and the narrow layout's message sheet entry.
4. **Tests:**
   - Holotable model tests: each row's flash line, and the port called with the resolved target.
   - `cmd/mission` tests against `rexFake`: focus, raise and maximize, revive with a revive
     worktree, tab created when missing.
   - A tmux screenshot through `holotable_tmux_test.go` of the flash line and the help row.
   - No live pi, nvim or tmux: fake binaries go on `PATH`.
