---
description: Open a Git worktree in a native Pi subagent view
---
Open a worktree for this topic: $ARGUMENTS

Use the current discussion if the topic is empty. Use the project repository, not a scratch folder.
If the repository is unclear, ask for its path. Respect its checkout rules.
Keep an explicit branch or derive feat/slug, fix/slug, explore/slug, chore/slug or task/slug.
Use only lowercase letters, digits, dots, underscores and hyphens in the slug.
Run `node ~/.config/pi/worktree.mjs 'type/slug'` in the repository. Pass an explicit local base
as a second quoted argument only if requested. Never interpolate free text into the command.
Stop on error. Use the returned branch and path. For status linked, stay in that checkout.

Use `pi__subagents__tools` in code mode. List active agents first. Reuse the owner at that path.
Never send a task to an agent at another path. If the owner is busy, report it without interrupting.
Otherwise spawn only if necessary, with a unique branch-based name, `location: {folder: path}`,
fresh context and no `once` or `wait`. Keep the native view open. Do not make another session.

By default send background only: topic, known facts, relevant files, branch and path.
Tell the agent: “Report your branch and folder, then wait for me. Do not inspect, plan or edit.”
If the user explicitly requests immediate work, send the task instead. Never edit the parent checkout.
Report the branch, path and agent name. Stop. If dispatch fails, report the checkout for reuse.
