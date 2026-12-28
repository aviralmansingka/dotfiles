#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with one project's commander chat: four missions, a decision and a checkpoint.
set -euo pipefail
work=$MISSION_STATE/../shop
mkdir -p "$work"
export MISSION_ACTOR=

git init -q "$work/repo"
mission repo add shop --checkout "$work/repo" --tracker none
mission repo add docs --checkout "$work/repo" --tracker none
mission project add shop --repo shop

define() {
	local handle=$1 title=$2 more=$3
	shift 3
	{
		printf -- '---\ntitle: %s\ngoal: It works for every customer.\nkind: research\nsteps:\n' "$title"
		printf -- '- title: %s\n' "$@"
		printf -- '%s---\nWork.\n' "$more"
	} >"$work/brief.md"
	mission define "$handle" --file "$work/brief.md"
}
printf '## Outcome\nDone.\n\n## Summary\nDid the step.\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' >"$work/done.md"
finish() {
	MISSION_ACTOR=$3 mission claim "$1" "$2"
	MISSION_ACTOR=$3 mission complete "$1" "$2" --brief "$work/done.md"
}

define shop/login "Sign in with a code" "" "Send the code" "Check the code" "Remember the device"
define shop/search "Faster search" $'checkpoints:\n- {id: C01, after: S02, kind: human, question: "Is the new search fast enough?"}\n' "Measure it" "Index the names" "Switch over"
define shop/emails "Receipts by email" "" "Send them"
define docs/guide "A getting started guide" "" "Write it"

finish shop/login S01 trooper-login-1
MISSION_ACTOR=trooper-login-2 mission claim shop/login S02
finish shop/search S01 trooper-search-1
finish shop/search S02 trooper-search-2
finish shop/emails S01 trooper-emails-1

mission post comms/shop "How are the two missions doing?" --as ""
mission post comms/shop "Both are moving. shop/login is on its second step: codes go out by email, and the page that checks them is being built. shop/search answers in **40 ms**, down from 900, and waits for your go-ahead." --as commander
mission post m/shop/login "Codes go out by email now. Next is the page that checks them." --as captain-login
mission ask shop/login S02 --as captain-login --to general --text "How long should a code last?" --option "Ten minutes; safer" --option "One hour; fewer resends" --recommend 1
