# Infinitary

An Infinitary-style studio in Pi Roam (plugin `aviral.infinitary`).

- The **captain** (you) talks to one **first mate**: the session's main agent.
- The first mate turns an ask into **tasks** with keys such as `WEB-12`.
- A **crewmate** (a Pi Roam subagent) does each task in its own git worktree.
- A **card** brings you a decision or a note. A card never reports progress.

## What it adds

- **Task** thing kind (`aviral.infinitary.task`) and its task page.
- **Card** request type (`aviral.infinitary.card`).
- **Cards** deck app (`?app=aviral.infinitary.deck`), a Home tile and a count in the Coding rail.
- A first-mate protocol in the prompt of each session where the plugin is on.

### Agent tools

| Tool | Who | When to use it |
| --- | --- | --- |
| `aviral__infinitary__task__create` | all | Make a task: `title`, `project`, and a `goal`. |
| `aviral__infinitary__task__update` | all | Change status, priority or other task fields. |
| `aviral__infinitary__task__list` | all | Find tasks, by status or project. |
| `infinitary_emit_card` | all | Ask the captain for a decision, or show a result. |
| `infinitary_crew_status` | all | See each crewmate's state. Do not poll with it. |
| `infinitary_dispatch` | main only | Send a crewmate to do a task. |
| `infinitary_steer_crew` | main only | Send a crewmate new facts, a correction or an answer. |
| `infinitary_land` | main only | Merge a task's branch after the captain clicks Merge. |

The three task tools are in the Code Mode namespace `aviral__infinitary__task`.

By default, a crewmate gets the task namespace, `infinitary_emit_card`, `infinitary_crew_status`,
`read`, `write`, `edit` and `bash`. It gets only the tools that the session offers.
A custom `tools` list must include the task namespace, `infinitary_emit_card`, `read` and `bash`.
The crewmate commits its work and raises its own card. It does not merge or push.

## Cards

A card is one of two types:

- **Decision:** 2 or 3 actions with unique ids and exactly one default.
- **Note:** no actions. It offers only **Got it**.

`infinitary_emit_card` works like this:

1. A note returns at once with status `open`.
2. A decision parks the calling turn until the captain answers or declines.
3. The asking agent receives `{ request, status, action?, reply? }`.

A typed reply goes only with a chosen action. **Decline** sends no text.
A `declined`, `expired` or `closed` status is not a yes. The agent continues without that choice.

While a decision is open on a task, the task status is `waiting`. Its `card` field holds the request id.
When the asking call receives the result, it clears `card`. It restores the previous status if the status is still `waiting`.
A task has at most one open decision. Notes do not park or link to a task.

The card body is semantic HTML. The page draws only known tags and attributes.
It drops scripts, styles, forms, frames and SVG. Links must use `http`, `https` or `mailto`.
Images must be PNG, JPEG, GIF or WebP `data:` URLs.

### The deck

- Show cards one at a time (**Stack**) or as rows (**List**). Use ← and → to move in the stack.
- Cards sort by priority, then age. A card takes its task's priority unless the agent gives one.
- **Put aside** hides a card in this page only. Bring it back, or reload the page.
- You can also answer a card in the session transcript or the Inbox.

## Dispatch and landing

One task has one crewmate and one branch with its worktree.

`~/.config/pi/worktree.mjs` makes the branch `task/<key>-<slug>`. The worktree is at
`~/.local/share/rex/worktrees/<repo>/task-<key>-<slug>`.
The task records the branch, worktree, crewmate, model (also an inherited one) and repository.

`infinitary_dispatch` accepts only `backlog` or `queued` tasks. It claims the task before the spawn,
so one task cannot get two crews. It checks that the provider offers a requested model.
If the spawn fails, it restores the task fields and keeps the worktree.

### Merge approval

`infinitary_land` succeeds only after the captain chooses Merge:

1. The crewmate commits, then raises a decision for the task.
2. The decision has an action with id `merge` and a label that starts with **Merge**.
3. The card shows the branch and commit below the actions.
4. You click **Merge**. A typed reply is not approval.

The approval applies to that task, repository, branch and commit, in that session only.
If the branch gets a new commit, the crewmate must raise a new decision.

The merge goes into the default branch with `--no-ff`. It does not push.
It refuses a dirty repository or worktree, a different checked-out branch, or a merge conflict.

## Requirements

- Pi Roam with the plugins `pi.harness`, `pi.subagents` and `pi.coding` enabled.
- git.
- The worktree helper `~/.config/pi/worktree.mjs` on the machine.

## Known limits

- If you stop a parked `infinitary_emit_card` call, its card can stay open and the task stays
  `waiting`. Decline the stale card. Then set `card` to `""` and `status` to `idle` with
  `aviral__infinitary__task__update`.
- A parked decision holds the asking agent's turn while the card waits.
- A card has no thread. The only text back is the reply with a chosen action.
- No project setting permits a merge without a question.
- This is the core only: first mate, tasks, crewmates, cards and deck. It does not include the
  automations, memory or browser of the full Infinitary app.

## Develop

Use Node 26.15.1 or later. An older Node cannot run the tests or `pi-roam plugin check`.

```sh
npm install --ignore-scripts
npm run format
npm run check
npm test
npm run test:page
```

`npm run test:page` needs Chrome or Chromium. Set `CHROMIUM_BIN` if the test does not find it.

| Files | Contents |
| --- | --- |
| `plugin.json`, `plugin.ts` | Manifest and name maker. |
| `contract.ts`, `messages.ts` | Task kind, card request type and their texts. |
| `server.ts`, `store.ts` | Task server, task table and key counters. |
| `worker.ts`, `tools.ts`, `worktree.ts` | Tools, card gate, prompts, worktrees and merge. |
| `web.tsx`, `web-messages.ts`, `*.module.css` | Page contributions, texts and styles. |
| `card-form.tsx`, `deck-app.tsx`, `deck-data.ts` | Card form, deck app and card order. |
| `task-view.tsx`, `rail.tsx`, `home-tile.tsx` | Task page, rail count and Home tile. |
| `test/` | 31 server and harness tests, 9 Chrome page tests. |

## Credits

Inspired by Kun Chen's [Infinitary](https://github.com/infinitary-labs/infinitary-apps)
([docs](https://docs.getinfinitary.com)).
