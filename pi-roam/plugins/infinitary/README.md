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
| `infinitary_land` | main only | Merge a task's branch after the captain chooses to merge. |

The three task tools are in the Code Mode namespace `aviral__infinitary__task`.

A crewmate gets the task namespace, `infinitary_emit_card`, `read`, `write`, `edit` and `bash`.
It gets only the tools that the session offers. `infinitary_dispatch` accepts a different `tools` list.
The brief tells the crewmate to stay in its worktree, commit, prove the result and raise one card.
The crewmate does not merge or push.

## Cards

A card is one of two types:

- **Decision:** 2 or 3 actions, at most one marked as default. The protocol requires exactly one.
- **Note:** no actions. You acknowledge it with **Got it**.

`infinitary_emit_card` works like this:

1. A note returns at once with status `open`.
2. A decision parks the calling turn until the captain answers or declines.
3. The asking agent receives `{ request, status, action?, reply? }`.

A `declined`, `expired` or `closed` status is not a yes. The agent continues without that choice.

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

```text
task → worktree.mjs → branch task/<key>-<slug> → crewmate → card → land
```

The worktree is at `~/.local/share/rex/worktrees/<repo>/task-<key>-<slug>`.
The task records the branch, worktree, crewmate, model and repository.

`infinitary_land` merges the branch into the default branch with `--no-ff`. It does not push.
It refuses a dirty repository or worktree, a different checked-out branch, or a merge conflict.
The protocol permits it only after you choose **Merge** on a card. The tool does not check this.

## Requirements

- Pi Roam with the plugins `pi.harness`, `pi.subagents` and `pi.coding` enabled.
- git.
- The worktree helper `~/.config/pi/worktree.mjs` on the machine.

## Known limits

- If you stop a parked `infinitary_emit_card` call, its card stays open on the deck.
- A parked decision holds the asking agent's turn while the card waits.
- A declined card returns no reply text to the agent, although the form sends it as the reason.
- A card has no thread. The only text back is the answer's reply.
- A new card does not set the task's `card` field. An agent must set it to link the task page.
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
| `test/` | Server, tool and page tests. |

## Credits

Inspired by Kun Chen's [Infinitary](https://github.com/infinitary-labs/infinitary-apps)
([docs](https://docs.getinfinitary.com)).
