#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with one project's chat; `cody` plays the commander on it with mission reply.
set -euo pipefail
chat=comms/shop
as() { MISSION_ACTOR=$1 mission --json "${@:2}"; }

seed() {
	git init -q "$MISSION_STATE/../repo"
	as "" repo add shop --checkout "$MISSION_STATE/../repo" --tracker none
	as "" project add shop --repo shop
	as commander actors register
}

line() {
	case $1 in
	*latest*) echo "Yes. This machine runs \`bc961cc\`, the newest build." ;;
	*projects*) echo "Two are going: **shop**, with sign in by code on its second step, and **docs**, with the getting started guide." ;;
	*start*) echo "Three tickets are ready: Faster search, Receipts by email, and Remember the device." ;;
	*first*) echo "Faster search. It blocks the other two." ;;
	*here*) echo "In this thread then. Faster search takes about two days." ;;
	esac
}

cody() {
	local seen=0 id text
	while [ -e "$MISSION_BUS" ]; do
		while IFS=$'\t' read -r id text; do
			seen=$id
			as commander typing "$chat" >/dev/null
			sleep 1.2
			as commander reply "$id" "$(line "$text")" >/dev/null
		done < <(as "" read "$chat" --last 20 | jq -r --argjson s "$seen" '.data.messages[] | select(.author == "aviral" and .id > $s) | "\(.id)\t\(.text)"')
		sleep 0.3
	done
}

"$@"
