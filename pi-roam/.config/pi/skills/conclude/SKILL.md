---
name: conclude
description: Close an active Pi Roam revision problem and show its solution. Use for /conclude, a solve or a stop request.
---

Read `../learning/SKILL.md`. Require a pending problem. Save its `widget` and `card` locally
before recording. Choose `outcome` from solved, unsolved or dismissed. Give one observation
as `verdict`. Run `const body = await record({widget,outcome,verdict})` to log and close.
Use the learning template with `{kind:'conclusion',title:card.title,body}` only.
Replace the original form via `tools.pi__html_widgets__widget__write({widget,html})` and reopen it.
Do not create another entry. If display fails, recover the solution from the journal.
Apply the reviser's review rules once per target. State the outcome and observation.
Stop. Wait for explicit permission before the next problem.
