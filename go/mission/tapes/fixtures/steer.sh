#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with missions that wait on the general; `cody` plays the commander on it.
set -euo pipefail
root=$MISSION_STATE/../steer
as() { MISSION_ACTOR=$1 mission --json "${@:2}"; }

seed() {
	mkdir -p "$root/bin" "$root/repo"
	git -C "$root/repo" init -q -b main
	git -C "$root/repo" -c user.name=a -c user.email=a@b commit -q --allow-empty -m init
	as "" actors register
	as commander actors register
	as "" repo add dotfiles --checkout "$root/repo" --tracker none
	printf '## Outcome\nDone.\n\n## Summary\nDid the step.\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' >"$root/done.md"
	define bus-search "Search the whole bus" "Pick the index" ""
	define phone-layout "Fit the phone" "Draw the layout" "Is the layout right?"
	define typing-spinner "Name who is typing" "Draw the spinner" "Do the names read well?"
	define nightly-backup "Back up the bus every night" "Copy the bus" ""
	as captain-bus-search ask dotfiles/bus-search S01 --to general --text "Which index should search use?" --option "FTS5; whole words" --option "Trigram; any part of a word"
	for slug in phone-layout typing-spinner; do as "trooper-$slug-1" complete "dotfiles/$slug" S01 --brief "$root/done.md"; done
}

define() {
	local gate=
	[ -z "$4" ] || gate="checkpoints: [{id: C01, after: S01, kind: human, question: '$4'}]"$'\n'
	printf -- '---\ntitle: %s\ngoal: It works.\nkind: research\nsteps:\n- title: %s\n- title: Write it down\n%s---\nWork.\n' "$2" "$3" "$gate" >"$root/brief.md"
	as "" define "dotfiles/$1" --file "$root/brief.md"
	as "trooper-$1-1" claim "dotfiles/$1" S01
}

said() { as "" read commander --last 20 | jq -r --arg t "$1" 'last(.data.messages[] | select(.author == "aviral" and .text == $t) | .id) // empty'; }

cody() {
	local source text=$1
	until source=$(said "$text") && [ -n "$source" ]; do sleep 0.3; done
	sleep "${STEER_PAUSE:-0}"
	if [ $# -eq 1 ]; then
		as commander post commander "Which one: C01 of Fit the phone, or C01 of Name who is typing?"
	else
		as commander post commander "$(as commander "${@:2}" --source "$source" | jq -r '.data.say // .error.message')"
	fi
}

play() {
	local question
	question=$(as "" read commander --label kind=decision | jq -r '.data.messages[0].id')
	cody "go with option 2" answer "$question" --pick 2
	cody "looks good"
	cody "the phone layout, approve it" accept dotfiles/phone-layout
	cody "not yet on the spinner, the names are cut off" retry dotfiles/typing-spinner
	cody "stop the nightly backup" stop dotfiles/nightly-backup
	cody "carry on with the backup" resume dotfiles/nightly-backup
}

"$@"
