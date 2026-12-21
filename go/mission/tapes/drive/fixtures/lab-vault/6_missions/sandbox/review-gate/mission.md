---
id: mission-review-gate
schema_version: 1
repo: sandbox
slug: review-gate
title: Gate a merge on a human review
goal: Gate a merge on a human review
kind: research
created: "2026-12-20T09:00:00Z"
steps:
    - id: S01
      title: Draft the change
      agent: any
      output: step-01.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
    - id: S02
      title: Ship it
      agent: any
      output: step-02.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
checkpoints:
    - id: C01
      after: S01
      kind: human
      question: Is the draft ready to ship?
---


