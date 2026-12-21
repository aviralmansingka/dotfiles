---
schema_version: 2
mission: mission-review-gate
revision: 2
spec_hash: sha256:0658279823b465a9a8c0e11fecb5a7bf659c031a854a8d919d40c11604ea886b
status: waiting
sortie: 1
sorties:
    - number: 1
      captain: captain-review-gate
      started_at: "2026-12-20T09:01:00Z"
      began: start
      branch: mission/review-gate
pending_checkpoint: C01
steps:
    S01:
        status: passed
        last_attempt: run-1
        attempts: 1
    S02:
        status: pending
checkpoints:
    C01:
        status: pending
        covers_attempt: run-1
attempts:
    - model: gpt-5-codex
      harness: codex
      id: run-1
      sequence: 1
      sortie: 1
      step: S01
      agent: trooper-review-gate-1
      status: succeeded
      started_at: "2026-12-20T09:01:00Z"
      updated_at: "2026-12-20T09:10:00Z"
      ended_at: "2026-12-20T09:10:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events:
        - id: event-run-1-end
          type: run-succeeded
          at: "2026-12-20T09:10:00Z"
          summary: draft on mission/review-gate-S01
---

# Gate a merge on a human review

## Progress
- S01 · passed · Draft the change
- S02 · pending · Ship it

## Human checkpoint C01
Is the draft ready to ship?

## Brief
[[./mission|Mission brief]]

