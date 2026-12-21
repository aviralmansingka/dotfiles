---
id: mission-harness-smoke
schema_version: 1
repo: sandbox
slug: harness-smoke
title: Smoke-test the trooper harnesses
goal: Smoke-test the trooper harnesses
kind: research
created: "2026-12-20T09:00:00Z"
steps:
    - id: S01
      title: Probe each harness binary
      agent: any
      output: step-01.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
    - id: S02
      title: Claim and heartbeat a step
      agent: any
      output: step-02.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
    - id: S03
      title: Run a step end to end with Codex
      agent: any
      output: step-03.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
    - id: S04
      title: Report what broke
      agent: any
      output: step-04.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
checkpoints:
    - id: C01
      after: S02
      kind: human
      question: Do the claim and heartbeat look right?
---


