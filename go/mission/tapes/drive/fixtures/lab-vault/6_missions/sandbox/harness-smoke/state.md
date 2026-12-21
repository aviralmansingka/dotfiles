---
schema_version: 2
mission: mission-harness-smoke
revision: 2
spec_hash: sha256:dd4731bd735ab8e69998ac43387adf06c15a268efeaa9f3d905f3a7818463bf4
status: running
sortie: 1
sorties:
    - number: 1
      captain: captain-harness-smoke
      started_at: "2026-12-20T09:01:00Z"
      began: start
      branch: mission/harness-smoke
current_step: S03
active_attempt: run-3
steps:
    S01:
        status: passed
        last_attempt: run-1
        attempts: 1
    S02:
        status: passed
        last_attempt: run-2
        attempts: 1
    S03:
        status: running
        last_attempt: run-3
        attempts: 1
    S04:
        status: pending
checkpoints:
    C01:
        status: accepted
        covers_attempt: run-2
        actor: aviral
        note: beats look steady
attempts:
    - model: gpt-5-codex
      harness: codex
      id: run-1
      sequence: 1
      sortie: 1
      step: S01
      agent: trooper-harness-smoke-1
      status: succeeded
      started_at: "2026-12-20T09:02:00Z"
      updated_at: "2026-12-20T09:20:00Z"
      ended_at: "2026-12-20T09:20:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events:
        - id: event-run-1-end
          type: run-succeeded
          at: "2026-12-20T09:20:00Z"
          summary: claude, codex and pi answer --help
    - model: gpt-5-codex
      harness: codex
      id: run-2
      sequence: 2
      sortie: 1
      step: S02
      agent: trooper-harness-smoke-2
      status: succeeded
      started_at: "2026-12-20T09:21:00Z"
      updated_at: "2026-12-20T09:40:00Z"
      ended_at: "2026-12-20T09:40:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events:
        - id: event-run-2-end
          type: run-succeeded
          at: "2026-12-20T09:40:00Z"
          summary: claim held 18m on 36 heartbeats
    - model: gpt-5-codex
      harness: codex
      id: run-3
      sequence: 3
      sortie: 1
      step: S03
      agent: trooper-harness-smoke-3
      status: running
      started_at: "2026-12-20T09:50:00Z"
      updated_at: "2026-12-20T09:50:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events: []
decisions:
    - checkpoint: C01
      decision: accept
      attempt: run-2
      evidence_hash: ""
      actor: aviral
      note: beats look steady
      at: "2026-12-20T09:45:00Z"
---

# Smoke-test the trooper harnesses

## Progress
- S01 · passed · Probe each harness binary
- S02 · passed · Claim and heartbeat a step
- S03 · running · Run a step end to end with Codex
- S04 · pending · Report what broke

## Brief
[[./mission|Mission brief]]

