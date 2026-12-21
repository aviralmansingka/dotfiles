#!/usr/bin/env bash
# Paths: JOURNEY_ROOT holds src/dotfiles and src/mohzi (git checkouts); JOURNEY_TRACKER is github or none.
set -euo pipefail
root=$JOURNEY_ROOT
briefs=$(mktemp -d)
trap 'rm -rf "$briefs"' EXIT

as() { MISSION_ACTOR=$1 mission "${@:2}" >/dev/null; }
general() { MISSION_ACTOR= mission "$@" >/dev/null; }

if [[ ${JOURNEY_TRACKER:-none} == github ]]; then
	general repo add dotfiles --checkout "$root/src/dotfiles" --tracker github --github-repo "$JOURNEY_GITHUB_REPO"
else
	general repo add dotfiles --checkout "$root/src/dotfiles" --tracker none
fi
general repo add mohzi --checkout "$root/src/mohzi" --tracker none

printf '## Outcome\nDone.\n\n## Summary\nDid the step.\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' >"$briefs/done.md"
printf '## Outcome\nFailed.\n\n## Summary\nTestConflict failed.\n\n## Changes\nNone.\n\n## Evidence\nThe log.\n\n## Cause\nTestConflict.\n\n## What was tried\nOne fix.\n\n## Next time\nPin the case.\n' >"$briefs/failed.md"

define() {
	local handle=$1
	cat >"$briefs/brief.md"
	general define "$handle" --file "$briefs/brief.md"
}

define dotfiles/tracker-sync <<YAML
---
title: Tracker edits flow back to the bus
goal: A person edits a mission's issue and the bus picks up the new spec within a minute.
kind: research
steps:
- title: Poll issue and sub-issue updated_at
  labels: {harness: codex, model: gpt-5-codex}
- title: Apply the edit through Redefine
  labels: {harness: claude, model: claude-opus-5-5}
  acceptance: An edit to a running step is refused and reverted.
  checks: ["cmd: test -f $root/conflict-fixed"]
- title: Revert refused edits with a comment
  labels: {harness: codex, model: gpt-5-codex}
  acceptance: The revert comment says why.
checkpoints:
- {id: C01, after: S01, kind: human, question: 'Is the diff granular enough?'}
---
Make tracker edits reach the bus.
YAML
as trooper-tracker-sync-1 claim dotfiles/tracker-sync S01
as trooper-tracker-sync-1 complete dotfiles/tracker-sync S01 --brief "$briefs/done.md"
general accept dotfiles/tracker-sync C01 --note "granular enough"
as trooper-tracker-sync-2 claim dotfiles/tracker-sync S02
as trooper-tracker-sync-2 fail dotfiles/tracker-sync S02 --brief "$briefs/failed.md"
as trooper-tracker-sync-2 claim dotfiles/tracker-sync S02
as trooper-tracker-sync-2 complete dotfiles/tracker-sync S02 --brief "$briefs/done.md" || true

define dotfiles/judge-panel <<'YAML'
---
title: Judges vote on step output
goal: Two judges score a step's output; a split vote asks the captain.
kind: research
steps:
- title: Judge seat and prompt
  labels: {harness: pi, model: claude-opus-5-5}
- title: Show votes on the checkpoint post
checkpoints:
- {id: C01, after: S01, kind: human, question: 'Is a 1-1 split the right point to ask you?'}
---
Judges.
YAML
as trooper-judge-panel-1 claim dotfiles/judge-panel S01
as trooper-judge-panel-1 complete dotfiles/judge-panel S01 --brief "$briefs/done.md"

define dotfiles/missions-view <<'YAML'
---
title: A Missions page in holotable
goal: See every mission by repo and edit it.
kind: research
steps:
- title: Read missions from the bus
  labels: {harness: codex, model: gpt-5-codex}
---
Missions.
YAML

define dotfiles/bus-cutover <<'YAML'
---
title: The ledger lives on the bus
goal: Every mission reads and writes the bus.
kind: research
steps:
- title: Cut over
---
Cutover.
YAML
as trooper-bus-cutover-1 claim dotfiles/bus-cutover S01
as trooper-bus-cutover-1 complete dotfiles/bus-cutover S01 --brief "$briefs/done.md"

define mohzi/access-review <<'YAML'
---
title: Quarterly access review
goal: Every production grant has an owner.
kind: research
steps:
- title: Match grants to owners
  labels: {harness: claude, model: claude-opus-5-5}
---
Access review.
YAML
as trooper-access-review-1 claim mohzi/access-review S01
