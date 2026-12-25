#!/usr/bin/env bash
# Usage: live.sh MISSION_BINARY HARNESS MODEL WORKDIR   (separate bus; rex hidden; nothing live is touched)
set -euo pipefail
bin=$(readlink -f "$1") harness=$2 model=$3 work=$4
[ -e "$work" ] && { echo "refusing: $work exists"; exit 1; }
for v in $(env | grep -oE '^(MISSION|REX)_[A-Z_]*' || true); do unset "$v"; done
mkdir -p "$work/bin" "$work/state" "$work/repo"
ln -s "$bin" "$work/bin/mission"
printf '#!/bin/sh\nexit 1\n' > "$work/bin/rex"; chmod +x "$work/bin/rex"
export PATH=$work/bin:$PATH MISSION_BUS=$work/bus.db MISSION_STATE=$work/state USER=${USER:-tester}
cd "$work/repo"
git init -q -b main; git config user.name "Stop check"; git config user.email stop@example.invalid; git config commit.gpgsign false
git commit -q --allow-empty -m base
cat > "$work/brief.md" <<B
---
title: Count for half a minute
goal: ticks.txt holds 25 timestamps.
kind: implementation
labels: {captain_model: "${CAPTAIN_MODEL:-sonnet}"}
steps:
  - title: Count
    instructions: |
      Run exactly this one command in the foreground, then commit ticks.txt and complete the step:
      for i in \$(seq 25); do date +%s >> ticks.txt; sleep 1; done
    acceptance: ticks.txt has at least 25 lines and is committed.
    checks: ["cmd:test \$(wc -l < ticks.txt) -ge 25"]
    labels: {harness: $harness${model:+, model: "$model"}}
---
Nothing else is needed.
B
H=demo/count
export MISSION_ACTOR=general
mission repo add demo --checkout "$work/repo" --tracker none --json >/dev/null
mission define $H --file "$work/brief.md" --json >/dev/null
q() { mission steps $H --record --json | python3 -c "
import json,sys
d=json.load(sys.stdin); s=d.get('data',d)['state']; a=(s.get('attempts') or [{}])[-1]
print($1)"; }
ticks() { cat "$(q "(s.get('runtime') or {}).get('cwd','')")/ticks.txt" 2>/dev/null | wc -l || true; }
wait_for() { local n=0; until eval "$1"; do n=$((n+1)); [ $n -gt "${2:-240}" ] && { echo "timed out: $1"; exit 1; }; sleep 0.5; done; }
printf '== %s · %s %s\n' "$(hostname)" "$harness" "$model"
MISSION_ACTOR=captain-count mission workspace $H --root "$work/tree" --json > "$work/out.json" || { cat "$work/out.json"; exit 1; }
mission start $H --json > "$work/out.json" || { cat "$work/out.json"; exit 1; }
wait_for '[ "$(ticks)" -ge 3 ]' 600
pid=$(q "a['pid']"); echo "trooper pid $pid is counting: $(ticks) ticks"
echo '$ mission stop '$H; t0=$(date +%s.%N); mission stop $H --note "live check" --json >/dev/null
echo "answered after $(python3 -c "import time;print(round(time.time()-$t0,1))")s"
wait_for '! kill -0 '"$pid"' 2>/dev/null' 120
echo "trooper gone after $(python3 -c "import time;print(round(time.time()-$t0,1))")s, $(ticks) ticks"
n=$(ticks); sleep 35
echo "35s later: status $(q "s['status']"), step $(q "s['steps']['S01']['status']"), ticks $n -> $(ticks)"
[ "$(q "s['status']")" = stopped ] || { echo "RESULT: the stopped mission moved"; exit 2; }
echo '$ mission resume '$H; mission resume $H --json >/dev/null
wait_for '[ "$(q "s[\"status\"]")" = succeeded ]' 600
echo "RESULT: stayed stopped, then $(q "s['status']") after resume with $(ticks) ticks"
