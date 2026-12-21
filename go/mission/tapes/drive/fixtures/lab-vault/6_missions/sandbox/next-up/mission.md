---
id: mission-next-up
schema_version: 1
repo: sandbox
slug: next-up
title: Queue the next mission
goal: Queue the next mission
kind: research
created: "2026-12-20T09:00:00Z"
steps:
    - id: S01
      title: Pick the next harness
      agent: any
      output: step-01.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
    - id: S02
      title: Write its brief
      agent: any
      output: step-02.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
---


