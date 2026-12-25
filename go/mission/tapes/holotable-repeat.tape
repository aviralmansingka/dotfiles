Output tapes/out/holotable-repeat.gif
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
Env COLORTERM "truecolor"
Env MISSION_HOLOTABLE_MOTION "off"
Env MISSION_CLOCK "2026-01-05T10:00:00"

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config`
Enter
Type `mission post general "Welcome to the bridge." --as commander >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type `mission schedule general "hydrate" --at 2026-01-07T08:00 --every 2h --until 2026-01-09T17:00 | jq -c '.data.schedule | {id, text, next_at, every_s}'`
Sleep 300ms
Enter
Sleep 2s

Type "mission holotable"
Sleep 300ms
Enter
Wait+Screen@15s /Message #general/
Sleep 500ms
Enter
Sleep 600ms
Type "i"
Sleep 300ms
Type "/later every weekday 9:00 standup"
Sleep 400ms
Enter
Sleep 1s
Type "/later every 2h stretch"
Sleep 400ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-repeat-ghost.png
Sleep 800ms
Escape
Sleep 500ms

Type "/"
Sleep 500ms
Type "Scheduled"
Sleep 500ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-repeat-list.png
Sleep 1s
Type " r"
Sleep 800ms
Ctrl+U
Type "day 17:00"
Sleep 500ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-repeat-edited.png
Sleep 2s

Hide
Ctrl+C
Sleep 500ms
Ctrl+C
Sleep 300ms
Type `cd /; rm -rf $sandbox; clear`
Enter
