#!/usr/bin/env bash
# Paths: go/mission/**, scripts/holo-drive
set -euo pipefail
repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
for tool in go tmux perl pgrep; do
	command -v "$tool" >/dev/null || { echo "FAIL: $tool is required for the holotable UI scenarios" >&2; exit 1; }
done
cd "$repo_root/go/mission"
MISSION_E2E=1 go test ./internal/e2e -count=1
