---
id: mission-flaky-check
schema_version: 1
repo: sandbox
slug: flaky-check
title: Chase a flaky lease test
goal: Chase a flaky lease test
kind: research
created: "2026-12-20T09:00:00Z"
steps:
    - id: S01
      title: Reproduce the flake
      agent: any
      output: step-01.md
      labels:
        harness: codex
      checks:
        - nonempty-artifact
---


