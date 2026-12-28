#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with missions that wait on the general; `cody` plays the commander on it.
set -euo pipefail
root=$MISSION_STATE/../steer
chat=comms/dotfiles
export PATH=$root/bin:$PATH
as() { MISSION_ACTOR=$1 mission --json "${@:2}"; }

seed() {
	mkdir -p "$root/bin" "$root/repo"
	printf '#!/bin/sh\ncase "$*" in *--help*|*--version*) exit 0;; esac\nwhile [ -e "$0" ]; do sleep 0.2; done\n' >"$root/bin/pi"
	chmod +x "$root/bin/pi"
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
	define old-channels "Hide old channels" "Pick the age" ""
	as captain-old-channels ask dotfiles/old-channels S01 --to general --text "After how long is a channel old?" --option "30 days" --option "90 days"
	for slug in phone-layout typing-spinner; do as "trooper-$slug-1" complete "dotfiles/$slug" S01 --brief "$root/done.md"; done
}

define() {
	local gate=
	[ -z "$4" ] || gate="checkpoints: [{id: C01, after: S01, kind: human, question: '$4'}]"$'\n'
	printf -- '---\ntitle: %s\ngoal: It works.\nkind: research\nsteps:\n- title: %s\n- title: Write it down\n%s---\nWork.\n' "$2" "$3" "$gate" >"$root/brief.md"
	as "" define "dotfiles/$1" --file "$root/brief.md"
	[ "$1" != nightly-backup ] || as "" start dotfiles/nightly-backup --headless >/dev/null 2>&1
	as "trooper-$1-1" claim "dotfiles/$1" S01
}

said() { as "" read "$chat" --last 20 | jq -r --arg t "$1" 'last(.data.messages[] | select(.author == "aviral" and .text == $t) | .id) // empty'; }

cody() {
	local source text=$1
	until source=$(said "$text") && [ -n "$source" ]; do sleep 0.3; done
	sleep "${STEER_PAUSE:-0}"
	if [ $# -eq 1 ]; then
		as commander post "$chat" "Which one: C01 of Fit the phone, or C01 of Name who is typing?"
	else
		as commander post "$chat" "$(as commander "${@:2}" --source "$source" | jq -r '.data.say // .error.message')"
	fi
}

react_only() {
	mkdir -p "$root/quiet"
	cat >"$root/quiet/pi" <<'PI'
#!/bin/sh
sleep 1.5
id=$(MISSION_ACTOR= mission --json read comms/dotfiles --last 1 | jq -r '.data.messages[0].id')
mission --json --as commander react "$id" thumbs_up >/dev/null
PI
	chmod +x "$root/quiet/pi"
	printf 'cwd: %s\nactors:\n  "*": {harness: none}\n  commander: {harness: pi}\n' "$root/repo" >"$root/dispatch.yaml"
	MISSION_ACTOR= MISSION_DISPATCH_CONFIG=$root/dispatch.yaml PATH=$root/quiet:$PATH timeout 60 mission dispatch >"$root/dispatch.log" 2>&1 || true
}

play() {
	local scene question
	question=$(as "" read "$chat" --label kind=decision | jq -r '.data.messages[0].id')
	for scene in ${*:-answer vague approve send-back stop-resume}; do
			case $scene in
			answer) cody "use trigram for the search" answer "$question" --pick 2 ;;
			vague) cody "looks good" ;;
			approve) cody "the phone layout, approve it" accept dotfiles/phone-layout ;;
			send-back) cody "not yet on the spinner, the names are cut off" retry dotfiles/typing-spinner ;;
			receipt) play answer vague ;;
			thanks) react_only ;;
			stop-resume)
				cody "stop the nightly backup" stop dotfiles/nightly-backup
				cody "carry on with the backup" resume dotfiles/nightly-backup
				;;
			esac
	done
}

end() {
	for slug in bus-search phone-layout typing-spinner nightly-backup old-channels; do as "" cancel "dotfiles/$slug" --note "The recording is over"; done
	rm -f "$root/bin/pi"
	sleep 3
}

"$@"
