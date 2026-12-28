#!/usr/bin/env bash
# Paths: taps holotable by the text on its screen, for tapes/comms/phone.tape.
set -euo pipefail
tmux() { command tmux -L comms "$@"; }
tap() {
	local y=0 line before
	for _ in {1..50}; do
		y=0
		while IFS= read -r line; do
			y=$((y + 1))
			if [[ $line == *"$1"* ]]; then
				before=${line%%"$1"*}
				tmux send-keys -l $'\e'"[<0;$((${#before} + 2));${y}M"
				sleep 0.08
				tmux send-keys -l $'\e'"[<0;$((${#before} + 2));${y}m"
				sleep "${2:-2}"
				return
			fi
		done < <(tmux capture-pane -p)
		sleep 0.1
	done
	echo "no $1 on screen" >&2
	exit 1
}
until tmux capture-pane -p 2>/dev/null | grep -q "How long should a code last"; do sleep 0.2; done
sleep 3
tap "2 One hour" 1.6
tap "Answer 2. One hour" 2.2
tap "1 Approve" 1.6
tap "y Approve C01" 2.4
tap "Sign in with a code" 3
tap "‹" 1.5
mission post comms/shop "The new search is live for everyone, and shop/search is switching the last page over now." --as commander >/dev/null
sleep 3.5
tap "Message Cody" 0.8
tmux send-keys -l "nice, thanks"
sleep 0.8
tap "➤" 2
