---
schema_version: 2
mission: mission-flaky-check
revision: 2
spec_hash: sha256:8b7d192bcfe54a4c281d6260c69981f3cea65fec44bafaa27603c98abe377aa7
status: failed
sortie: 1
sorties:
    - number: 1
      captain: captain-flaky-check
      started_at: "2026-12-20T09:01:00Z"
      ended_at: "2026-12-20T09:30:00Z"
      outcome: failed
      began: start
      branch: mission/flaky-check
closed_at: "2026-12-20T09:30:00Z"
steps:
    S01:
        status: failed
        last_attempt: run-1
        attempts: 1
checkpoints: {}
attempts:
    - model: gpt-5-codex
      harness: codex
      id: run-1
      sequence: 1
      sortie: 1
      step: S01
      agent: trooper-flaky-check-1
      status: failed
      started_at: "2026-12-20T09:01:00Z"
      updated_at: "2026-12-20T09:30:00Z"
      ended_at: "2026-12-20T09:30:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events:
        - id: event-run-1-end
          type: run-failed
          at: "2026-12-20T09:30:00Z"
          summary: TestLease passed 200 runs; no flake reproduced
---

# Chase a flaky lease test

## Progress
- S01 · failed · Reproduce the flake

## Brief
[[./mission|Mission brief]]

