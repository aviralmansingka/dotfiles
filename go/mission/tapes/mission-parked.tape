Output tapes/out/mission-parked.gif
Require go
Require jq
Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 40ms
Env USER "aviral"
Env MISSION_ACTOR ""

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/repo; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config; cd $sandbox/repo; mission repo add dotfiles --checkout $sandbox/repo --tracker none >/dev/null`
Enter
Type `printf -- '---\ntitle: Waiting target\ngoal: Finish before the other mission.\nkind: research\nsteps:\n- title: Inspect\n---\nBrief\n' >$sandbox/target.md; printf -- '---\ntitle: Merge first\ngoal: Wait for the other mission.\nkind: research\nsteps:\n- title: Inspect\n---\nBrief\n' >$sandbox/brief.md; mission define dotfiles/waiting-target --file $sandbox/target.md >/dev/null; mission define dotfiles/merge-first --file $sandbox/brief.md >/dev/null`
Enter
Type `attempt=$(mission claim dotfiles/merge-first S01 --as trooper-dotfiles-1 --json | jq -r .data.attempt.id); mission progress dotfiles/merge-first --status blocked --summary "Waiting for the other mission" --blocker "waits for dotfiles/waiting-target" --event-id blocked-1 --attempt "$attempt" --actor trooper-dotfiles-1 --as trooper-dotfiles-1 >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission park dotfiles/merge-first --on dotfiles/waiting-target --note 'wait for the other mission' --as general"
Sleep 300ms
Enter
Sleep 1200ms
Type "mission list"
Sleep 300ms
Enter
Sleep 1800ms
Screenshot tapes/out/mission-parked-list.png
Sleep 800ms
Type "mission unpark dotfiles/merge-first --note 'go on by hand' --as general"
Sleep 300ms
Enter
Sleep 1200ms
Type "mission list"
Sleep 300ms
Enter
Sleep 1800ms
Screenshot tapes/out/mission-parked-unparked.png
Sleep 1200ms

Hide
Type `cd /; rm -rf $sandbox; clear`
Enter
Sleep 500ms
