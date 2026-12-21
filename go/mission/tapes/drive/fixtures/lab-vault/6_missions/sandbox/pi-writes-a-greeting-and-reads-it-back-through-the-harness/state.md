---
schema_version: 2
mission: mission-pi-writes-a-greeting-and-reads-it-back-through-the-harness
revision: 2
spec_hash: sha256:f8e2f7b56807bec77270dce05bfacf030cd3f3c4652ded646ec0022a41fa63bc
status: canceled
sortie: 1
sorties:
    - number: 1
      captain: captain-pi-writes-a-greeting-and-reads-it-back-through-the-harness
      started_at: "2026-12-20T10:01:00Z"
      ended_at: "2026-12-20T10:30:00Z"
      outcome: canceled
      began: start
      branch: mission/pi-writes-a-greeting-and-reads-it-back-through-the-harness
closed_at: "2026-12-20T10:30:00Z"
close_note: superseded by harness-smoke
steps:
    S01:
        status: passed
        last_attempt: run-1
        attempts: 1
    S02:
        status: pending
checkpoints: {}
attempts:
    - model: pi
      harness: pi
      id: run-1
      sequence: 1
      sortie: 1
      step: S01
      agent: trooper-pi-greeting-1
      status: succeeded
      started_at: "2026-12-20T10:02:00Z"
      updated_at: "2026-12-20T10:20:00Z"
      ended_at: "2026-12-20T10:20:00Z"
      machine: homelab
      cwd: ""
      spec_hash: ""
      brief_snapshot: ""
      artifact: ""
      events:
        - id: event-run-1-end
          type: run-succeeded
          at: "2026-12-20T10:20:00Z"
          summary: greeting.txt says hello from pi
---

# Pi writes a greeting and reads it back through the harness

## Progress
- S01 · passed · Pi writes a greeting
- S02 · canceled · Pi reads the greeting back

## Brief
[[./mission|Mission brief]]
