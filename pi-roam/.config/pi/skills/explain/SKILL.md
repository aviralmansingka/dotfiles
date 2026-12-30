---
name: explain
description: Ask for an explanation in the learner's words in Pi Roam. Use for /explain or a professor retrieval check.
---

Read `../learning/SKILL.md`. Set `kind:'explain'`, `title`, one mechanism question
in `body`, optional `details`, and `expected` with required claims, terms and common errors.
On `answered`, compare `text` to those claims. Give a letter grade A–F and a verdict:
correct, partially_correct or incorrect. Quote loose words and give the exact terms.
Pass that feedback as `verdict` when recording. Show the feedback to the learner.
Treat an empty answer as `dontKnow`. Never grade it.
