#!/usr/bin/env bash
# Paths: posts to #general on the bus of MISSION_BUS, then types there as more and more agents for about 16 s.
set -euo pipefail

mission post general "Ship it tonight?" --as commander >/dev/null
mission post general "Ready for review." --as captain-docs >/dev/null

types() {
	local who
	for who in "$@"; do MISSION_ACTOR=$who mission typing general; done
}

(
	sleep 6
	types commander
	sleep 2
	types commander captain-docs trooper-docs-1
	sleep 3
	types commander captain-docs trooper-docs-1 trooper-docs-2 scout-docs-1 judge-docs-1 judge-docs-2
	sleep 3
	types commander captain-docs
	mission post general "Reviewed, looks good." --as commander
) >/dev/null 2>&1 &
