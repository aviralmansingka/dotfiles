#!/usr/bin/env bash
# Paths: go/mission/**, pi/.pi/agent/extensions/missions/**, pi/.pi/agent/extensions/interactive-subagents/**, agents/.agents/skills/missions/**, scripts/mission-chat-latency, scripts/mission-reply-eval.mjs, scripts/fixtures/mission-replies/**
set -euo pipefail
export USER="${USER:-fixture}" # the CLI needs an identity; containers often leave USER unset
unset MISSION_USER MISSION_STATE MISSION_STATE_DIR MISSION_ACTOR MISSION_HANDLE MISSION_SORTIE MISSION_RUN MISSION_ATTEMPT MISSION_STEP MISSION_BRIEF MISSION_ARTIFACT MISSION_BUS MISSION_BUS_TOKEN MISSION_SPOOL MISSION_REVIVED MISSION_QUIET_EXIT MISSION_BIN
repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
command -v go >/dev/null || { echo 'FAIL: Go 1.26+ is required for mission CLI tests' >&2; exit 1; }
build_dir=$(mktemp -d)
trap 'rm -rf "$build_dir"' EXIT
cd "$repo_root/go/mission"
go test ./...
go vet ./...
go build -o "$build_dir/mission" ./cmd/mission
if [ -z "${JITI_PATH:-}" ]; then # CI sets these; elsewhere bootstrap like ci.yml's pi-tests job
  npm install --silent --prefix "$build_dir/jiti-root" jiti@2 typebox@1.3.27 >/dev/null
  export JITI_PATH="$build_dir/jiti-root/node_modules/jiti/lib/jiti.cjs" NODE_PATH="$build_dir/jiti-root/node_modules"
fi
MISSION_TEST_BIN="$build_dir/mission" node --test "$repo_root/pi/.pi/agent/extensions/missions/missions.test.mjs" "$repo_root/pi/.pi/agent/extensions/missions/chat.test.mjs" "$repo_root/scripts/test-mission-reply-eval.mjs"
