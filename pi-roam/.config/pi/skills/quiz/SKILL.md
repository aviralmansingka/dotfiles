---
name: quiz
description: Ask one graded choice question in a Pi Roam widget. Use for /quiz, cold probes and professor checks.
---

Read `../learning/SKILL.md` and use its card and reply flow.
Set `kind:'quiz'`, `title`, one question in `body`, and `options` as parallel strings.
Put source paths and the cold probe cue in `details` when relevant.
Vary the correct position. Set `correct` to an array of one-based indices.
Set `multiSelect:true` for multiple answers. Add `explanation` for the verdict only.
Read the learner's reasons in `text`. Record the reply. Report the exact-set grade,
correct answer and reason. Correct loose terms. Change the cue for a retry.
