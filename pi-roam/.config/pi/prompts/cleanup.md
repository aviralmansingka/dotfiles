---
description: Preview removal of a clean, merged Roam worktree and its local branch
---
Clean up this Roam worktree: $ARGUMENTS

Only the main agent may run this command. From the primary checkout, list the session's
subagents and find the single idle owner of the requested worktree. If the branch is unclear,
ask. Refuse active, mission-bound or unowned checkouts. Require a validated type/slug.
Run `node ~/.config/pi/worktree.mjs --cleanup 'type/slug'` to preview. Stop on any error.
Match the path to the owner's location. Show the branch, path and commit. Ask for explicit
confirmation to delete this checkout and its local branch, and archive its agent. Wait.
After approval, check that the owner remains idle. Run the same command with the preview's
full commit hash as the last argument. Only on status removed, stop the owner with archive:true.
Never force removal or delete a remote branch. Report any failure, including partial removal.
