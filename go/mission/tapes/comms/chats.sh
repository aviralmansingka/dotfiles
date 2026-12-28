#!/usr/bin/env bash
# Paths: defines a stand-in agent and chat CHANNEL, for tapes/comms/chats.tape.
mkdir -p $sandbox/home; export HOME=$sandbox/home MISSION_DISPATCH_CWD=$sandbox
printf '#!/bin/sh\nfor a; do case "$a" in @*) grep -qi "canary" "${a#@}" && { echo "The canary has been green for an hour."; exit; }; esac; done\necho "Nothing is running here. What should I start?"\n' > $sandbox/bin/pi; chmod +x $sandbox/bin/pi
mission --as commander actors register >/dev/null
mission dispatch --once >/dev/null 2>&1
chat() {
	printf '\n%s\n' "$1"
	mission read "$1" | jq -r '.data.messages[] | "  \(.author): \(.text)"'
}
