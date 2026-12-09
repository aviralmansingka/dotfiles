#!/usr/bin/env bash

set -uo pipefail

if [ $# -lt 3 ]; then
	echo "usage: compare.sh <task> <n> <variant-dir> [variant-dir...]" >&2
	exit 2
fi

task=$1
n=$2
shift 2
variants=("$@")

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
runs=()

for _ in $(seq 1 "$n"); do
	for v in "${variants[@]}"; do
		out=$(EVAL_MAX_CALLS="${EVAL_MAX_CALLS:-80}" "$here/run.sh" "$task" "$v" 2>/dev/null | sed -n 's/^run: //p')
		[ -n "$out" ] && runs+=("$out")
	done
done

node "$here/summarize.mjs" "${runs[@]}"
