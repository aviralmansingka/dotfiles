Output tapes/out/holotable-parked-phone.gif
Require go
Set Shell "bash"
Set FontSize 20
Set Width 640
Set Height 780
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 40ms
Env USER "aviral"
Env MISSION_ACTOR ""
Env COLORTERM "truecolor"
Env MISSION_HOLOTABLE_MOTION "off"
Env MISSION_CLOCK "2026-01-05T10:00:00"

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/repo; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config; unset MISSION_HANDLE MISSION_RUN MISSION_ATTEMPT MISSION_STEP MISSION_BRIEF MISSION_ARTIFACT MISSION_USER; cd $sandbox/repo; git init -q .; git config user.email t@example.com; git config user.name t; git commit -q --allow-empty -m seed; mission repo add sandbox --checkout $sandbox/repo --tracker none >/dev/null`
Enter
Type `printf -- '---\ntitle: Land the first change\ngoal: Land the first small change.\nkind: research\nsteps:\n- title: Inspect the first change\n  acceptance: The first change is checked.\n  checks: ["cmd: true"]\n---\nFirst brief.\n' >$sandbox/first.md; printf -- '---\ntitle: Wait for the first change\ngoal: Start after the first change lands.\nkind: research\nsteps:\n- title: Inspect the target\n  acceptance: The target is running.\n  checks: ["cmd: true"]\n- title: Apply the change\n  needs: []\n  acceptance: The change is applied.\n  checks: ["cmd: true"]\n---\nWait for the first mission before applying.\n' >$sandbox/second.md; mission define sandbox/first --file $sandbox/first.md --as general >/dev/null; mission define sandbox/second --file $sandbox/second.md --as general >/dev/null; attempt=$(mission claim sandbox/second S01 --as trooper-second-1 --json | jq -r .data.attempt.id); mission progress sandbox/second --status blocked --summary "Waiting for the first mission" --blocker "waits for sandbox/first" --event-id blocked-1 --attempt "$attempt" --actor trooper-second-1 --as trooper-second-1 >/dev/null; mission park sandbox/second --on sandbox/first --note "wait for the first mission" --as captain-second >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission holotable --no-unfurl"
Sleep 300ms
Enter
Sleep 2500ms
Type "gm"
Sleep 1500ms
Screenshot tapes/out/holotable-parked-phone-board.png
Sleep 1500ms
Ctrl+C
Sleep 800ms
Hide
Type "cd /; rm -rf $sandbox; clear"
Enter
