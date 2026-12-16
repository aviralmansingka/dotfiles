#!/usr/bin/env bash
# Paths: go/mission/**, pi/.pi/agent/extensions/missions/**, pi/.pi/agent/extensions/interactive-subagents/**, agents/.agents/skills/missions/**, scripts/mission-chat-latency
set -euo pipefail
repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
command -v go >/dev/null || { echo 'FAIL: Go 1.26+ is required for mission CLI tests' >&2; exit 1; }
build_dir=$(mktemp -d)
trap 'rm -rf "$build_dir"' EXIT
cd "$repo_root/go/mission"
go test ./...
go vet ./...
go build -o "$build_dir/mission" ./cmd/mission
MISSION_TEST_BIN="$build_dir/mission" node --test "$repo_root/pi/.pi/agent/extensions/missions/missions.test.mjs" "$repo_root/pi/.pi/agent/extensions/missions/chat.test.mjs"
