#!/usr/bin/env bash
# Paths: writes tapes/out/steer-SCENE-SIZE.tape for each scene and size, and records them two at a time.
set -euo pipefail
cd "$(dirname "$0")/../.."
mkdir -p tapes/out

says() {
	printf 'Type "i"\nSleep 500ms\nType "%s"\nSleep 700ms\nEnter\nWait+Screen@15s /%s/\nSleep 2500ms\nEscape\nSleep 700ms\n' "$1" "$2"
}
goes() { printf 'Type "g"\nSleep 200ms\nType "%s"\nSleep 700ms\n' "$1"; }
chat() { goes C; }

scene() {
	case $1 in
	answer)
		says "use trigram for the search" "Answered #"
		goes d
		printf 'Type " "\nSleep 200ms\nType "A"\nSleep 700ms\nType "l"\nWait+Screen@10s /through Cody/\nSleep 3500ms\n'
		;;
	vague)
		says "looks good" "Which one"
		goes m
		printf 'Sleep 3000ms\n'
		;;
	approve)
		says "the phone layout, approve it" "Approved C01"
		goes m
		printf 'Sleep 3000ms\n'
		;;
	send-back)
		says "not yet on the spinner, the names are cut off" "Sent S01"
		goes m
		printf 'Sleep 3000ms\n'
		;;
	receipt)
		says "use trigram for the search" "Answered #"
		says "looks good" "Which one"
		printf 'Sleep 2000ms\n'
		;;
	thanks)
		printf 'Type "i"\nSleep 500ms\nType "thanks, that was quick"\nSleep 700ms\nEnter\nWait+Screen@20s /👍/\nSleep 9000ms\nEscape\nSleep 1500ms\n'
		;;
	stop-resume)
		says "stop the nightly backup" "Stopped Back"
		goes m
		printf 'Sleep 2500ms\n'
		chat
		says "carry on with the backup" "Resumed Back"
		goes m
		printf 'Sleep 2500ms\n'
		;;
	esac
}

tape() {
	printf 'Output tapes/out/steer-%s-%s.gif\nSet Width %s\nSet Height %s\nSet Framerate 15\nSource tapes/shortcuts/setup.tape\n' "$1" "$2" "$3" "$4"
	printf 'Type `bash tapes/fixtures/steer.sh seed >/dev/null; (STEER_PAUSE=1.2 bash tapes/fixtures/steer.sh play %s >/dev/null 2>&1 &); clear; mission holotable`\nEnter\n' "$1"
	printf 'Wait+Screen@30s /[?] help|≡/\nSleep 500ms\n'
	chat
	printf 'Wait+Screen@10s /dotfiles · Cody/\nShow\nSleep 1500ms\n'
	scene "$1"
	printf 'Hide\nCtrl+C\nSleep 500ms\nType `cd /; rm -rf $sandbox; clear`\nEnter\n'
}

for scene in ${*:-answer vague approve send-back stop-resume}; do
	tape "$scene" desktop 1440 860 >"tapes/out/steer-$scene-desktop.tape"
	tape "$scene" phone 560 900 >"tapes/out/steer-$scene-phone.tape"
	vhs -q "tapes/out/steer-$scene-desktop.tape" &
	vhs -q "tapes/out/steer-$scene-phone.tape" &
	wait
done
