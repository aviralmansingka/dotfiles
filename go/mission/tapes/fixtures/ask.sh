#!/usr/bin/env bash
# Paths: used by go/mission/tapes/ask-*.tape
set -euo pipefail

printf '#!/bin/sh\ncase "$*" in *--help*|*--version*) exit 0;; esac\nsleep 60\n' >"$sandbox/bin/pi"
chmod +x "$sandbox/bin/pi"
git -C "$sandbox/repo" init -q -b main
git -C "$sandbox/repo" -c user.name=a -c user.email=a@b commit -q --allow-empty -m init
cd "$sandbox/repo"
mission repo add dotfiles --checkout "$sandbox/repo" --tracker none >/dev/null

brief() {
	printf -- '---\ntitle: %s\ngoal: %s.\nkind: research\nsteps:\n- title: Inspect\n---\nBrief\n' "$1" "$1" >"$sandbox/brief.md"
}
cody() { mission --as commander "$@"; }
next() {
	local m
	while ! m=$(mission read commander --after "$1" | jq -er '[.data.messages[] | select(.author == "aviral")][0].id' 2>/dev/null); do sleep 0.3; done
	MISSION_ACTOR=commander mission typing commander >/dev/null
	echo "$m"
}
launch() {
	local h=$1 title=$2
	shift 2
	brief "$title"
	cody define "$h" --file "$sandbox/brief.md" "${@/#/--source=}" >/dev/null
	cody start "$h" --source "$1" >/dev/null
}

cody post commander "The lab is up to date." >/dev/null
if [ "$1" = both ]; then
	for h in login-expired-links board-flicker; do
		brief "$h"
		mission define "dotfiles/$h" --file "$sandbox/brief.md" >/dev/null
		mission start "dotfiles/$h" >/dev/null
	done
fi
floor=$(mission read commander --last 1 | jq '.data.messages[-1].id')

(
	ask=$(next "$floor")
	sleep 2
	case $1 in
	clear)
		launch dotfiles/login-expired-links "Fix login on expired links" "$ask"
		launch dotfiles/settings-dark-mode "Dark mode for settings" "$ask"
		cody post commander $'Started two missions:\n- `dotfiles/login-expired-links`: Fix login on expired links, `captain-login-expired-links`\n- `dotfiles/settings-dark-mode`: Dark mode for settings, `captain-settings-dark-mode`'
		;;
	question)
		cody post commander "Which bucket gets the backup of #$ask: \`lab-backup-eu\` or \`lab-backup-us\`? I'd pick \`lab-backup-eu\`, because today's bucket is in the EU. Nothing is started yet."
		answer=$(next "$ask")
		sleep 2
		launch dotfiles/backup-bucket "Move the nightly backup" "$ask" "$answer"
		cody post commander 'Started `dotfiles/backup-bucket`: Move the nightly backup, `captain-backup-bucket`.'
		;;
	both)
		cody delegate --source "$ask" --mission login-expired-links --mission board-flicker
		sleep 2
		for h in login-expired-links board-flicker; do
			delivery=$(mission read "m/dotfiles/$h" | jq '[.data.messages[] | select(.labels.kind == "delegation")][-1].id')
			mission --as "captain-$h" reply "$delivery" "S01 is running, nothing is blocked."
			sleep 1.5
		done
		;;
	esac
) >/dev/null 2>"$sandbox/cody.log" &
