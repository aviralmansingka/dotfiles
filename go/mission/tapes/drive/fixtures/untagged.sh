#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with a running and a parked mission, and answers as a stand-in pi through mission dispatch.
set -euo pipefail
work=$1
export MISSION_ACTOR=
cat >"$work/bin/pi" <<'P'
#!/bin/sh
case "$*" in *--help* | *--version*) exit 0 ;; esac
sleep 2
case "$MISSION_DISPATCH_ACTOR" in
*/captain-login-page) echo "Captain here: S01 is done and trooper-2 is on S02." ;;
*/captain-cache-rules) echo "Captain here: still parked until the login page lands." ;;
*/trooper-*) echo "Trooper here: the form works, I'm testing errors now." ;;
*) echo "Commander here." ;;
esac
P
chmod +x "$work/bin/pi"
git -C "$work/repo" init -q -b main
git -C "$work/repo" -c user.name=a -c user.email=a@example.com commit -q --allow-empty -m init
mission repo add web --checkout "$work/repo" --tracker none

define() {
	{
		printf -- '---\ntitle: %s\ngoal: It works.\nkind: research\nsteps:\n' "$2"
		printf -- '- title: %s\n' "${@:3}"
		printf -- '---\nWork.\n'
	} >"$work/brief.md"
	mission define "web/$1" --file "$work/brief.md"
}
define login-page "Build the login page" "Draw the form" "Check the form"
define cache-rules "Set the cache rules" "Write the rules"
printf '## Outcome\nDone.\n\n## Summary\nDrew the form.\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' >"$work/done.md"
cd "$work/repo"
MISSION_ACTOR=trooper-login-page-1 mission claim web/login-page S01
MISSION_ACTOR=trooper-login-page-1 mission complete web/login-page S01 --brief "$work/done.md"
MISSION_ACTOR=trooper-login-page-2 mission claim web/login-page S02
attempt=$(mission claim web/cache-rules S01 --as trooper-cache-rules-1 --json | jq -r .data.attempt.id)
mission progress web/cache-rules --status blocked --summary "Waiting for the login page" --blocker "waits for web/login-page" \
	--event-id blocked-1 --attempt "$attempt" --actor trooper-cache-rules-1 --as trooper-cache-rules-1
MISSION_ACTOR=captain-cache-rules mission park web/cache-rules --on web/login-page --note "needs the login page"
mission post m/web/login-page "S01 is done. S02 is with trooper-2." --as captain-login-page
mission post m/web/cache-rules "Parked until the login page lands." --as captain-cache-rules
nohup mission dispatch >"$work/dispatch.log" 2>&1 &
echo $! >"$work/dispatch.pid"
