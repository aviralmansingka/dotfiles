#!/usr/bin/env bash
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export MISSION_ACTOR=

mission actors register >/dev/null
mission repo add widgets --checkout "$work" --tracker none
mission project add widgets --repo widgets
mission dispatch --once
mission post comms/widgets "Tell me when the widgets missions need me."

for slug in login search import; do
	printf -- '---\ntitle: Finish %s\ngoal: It works.\nkind: research\nlabels:\n  attempts: "1"\n  sorties: "1"\nsteps:\n- title: Do it\n---\nWork.\n' "$slug" >"$work/brief.md"
	mission define "widgets/$slug" --file "$work/brief.md"
	MISSION_ACTOR="trooper-$slug-1" mission claim "widgets/$slug" S01
done
brief() { printf '## Outcome\n%s\n\n## Summary\n%s\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' "$1" "$1" >"$work/done.md"; }
brief "Sign-in works with a passkey."
MISSION_ACTOR=trooper-login-1 mission complete widgets/login S01 --brief "$work/done.md"
printf '## Outcome\nFailed.\n\n## Summary\nThe index build runs out of memory.\n\n## Changes\nNone.\n\n## Evidence\nThe log.\n\n## Cause\nThe index build runs out of memory.\n\n## What was tried\nSmaller batches.\n\n## Next time\nBuild on a larger machine.\n' >"$work/failed.md"
MISSION_ACTOR=trooper-search-1 mission fail widgets/search S01 --brief "$work/failed.md"
MISSION_ACTOR=captain-import mission ask widgets/import S01 --to general --text "Which rows should the import skip?" \
	--option "Duplicates; keep the newest of each" --option "Nothing; import every row" --recommend 1
