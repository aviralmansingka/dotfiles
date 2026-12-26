#!/usr/bin/env bash
# Paths: seeds the bus of MISSION_BUS with two completed missions, one canceled, and two still open.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export MISSION_ACTOR=

mission repo add dotfiles --checkout "$work" --tracker none
mission project add dotfiles --repo dotfiles
mission post general "Welcome to the bridge." --as commander

for slug in bus-store nix-profiles zsh-startup tape-count inbox-search; do
	printf -- '---\ntitle: Finish %s\ngoal: It works.\nkind: research\nsteps:\n- title: Do it\n---\nWork.\n' "$slug" >"$work/brief.md"
	mission define "dotfiles/$slug" --file "$work/brief.md"
	mission post "m/dotfiles/$slug" "Working on $slug." --as "captain-$slug"
	MISSION_ACTOR="trooper-$slug-1" mission claim "dotfiles/$slug" S01
done
printf '## Outcome\nDone.\n\n## Summary\nDid the step.\n\n## Changes\nNone.\n\n## Evidence\nThe checks.\n' >"$work/done.md"
for slug in bus-store nix-profiles; do
	MISSION_ACTOR="trooper-$slug-1" mission complete "dotfiles/$slug" S01 --brief "$work/done.md"
done
mission cancel dotfiles/zsh-startup --note "Not worth it"
