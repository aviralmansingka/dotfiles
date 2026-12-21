#!/usr/bin/env bash
set -euo pipefail
root=$MISSION_STATE/..
slug=$1
if [ ! -d "$root/sandbox" ]; then
	mission actors register --as "" >/dev/null
	git init -q "$root/sandbox"
	mission repo add sandbox --checkout "$root/sandbox" --tracker none >/dev/null
fi
printf '%s\n' '---' "title: $slug" 'kind: research' 'goal: Settle a decision' 'steps:' '    - {id: S01, title: Decide, acceptance: "the answer is recorded"}' '---' "$slug" >"$root/$slug.md"
mission define "sandbox/$slug" --file "$root/$slug.md" >/dev/null
mission claim "sandbox/$slug/S01" --as "captain-$slug" --agent codex >/dev/null
