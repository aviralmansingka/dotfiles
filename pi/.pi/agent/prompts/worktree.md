---
description: Open an isolated Pi tab seeded with the topic, then wait for the human
argument-hint: "[branch or theme]"
---
Choose the dispatch surface from the current checkout. When the current
checkout is `main`, prefer the `worktree` tool: it opens the owning tab. When
the current checkout is already a linked worktree, do not open another tab.
Dispatch an interactive subagent with `cwd` set to that checkout. Follow the
repository's checkout rules.

The text after the command is: ${@:-the changes discussed in this conversation}

Decide the details yourself. Do not ask the user to choose a branch, a type,
or a base.

- If the text names a branch or worktree (`feat/x`, `fix/y`, `dark-mode`), use
  that name.
- Otherwise derive `<type>/<slug>` from the text and the conversation. Pick the
  type from feat, fix, explore, chore, task.
- Call the worktree tool with `base: "main"`, `mode: "context"`, and a
  required, non-empty `task`. In that `task`, write the context of the thing
  being worked on: the topic, what is already known, and the parts of the code
  it touches. Do not write a job brief, a scope, a plan, or checks.
- Pass `mode: "work"` only when the user asks for the work to start now.

A context-mode tab greets the human with the branch, the path, and the tab, and
then waits. That is the intended result. Do not send it an instruction, do not
watch it, and do not do the work here.

Report the branch, the path, and the tab, then stop and wait for the user's
first instruction. If the user does ask for work now, use the returned steer
line to send it; otherwise work at `details.cwd`, never in the parent checkout.
