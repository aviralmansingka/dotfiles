---
id: mission-pi-writes-a-greeting-and-reads-it-back-through-the-harness
schema_version: 1
repo: sandbox
slug: pi-writes-a-greeting-and-reads-it-back-through-the-harness
title: Pi writes a greeting and reads it back through the harness
goal: Pi writes a greeting and reads it back through the harness
kind: research
created: "2026-12-20T10:00:00Z"
steps:
    - id: S01
      title: Pi writes a greeting
      agent: any
      output: step-01.md
      labels:
        harness: pi
      checks:
        - nonempty-artifact
    - id: S02
      title: Pi reads the greeting back
      agent: any
      output: step-02.md
      labels:
        harness: pi
      checks:
        - nonempty-artifact
---

