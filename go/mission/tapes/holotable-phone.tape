Output tapes/out/holotable-phone.gif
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
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config`
Enter
Type `mission post general "Welcome to the bridge." --as commander >/dev/null; mission post general "Deploying the $(printf "caf\303\251") build tonight" --as captain-demo >/dev/null; mission reply 2 "The deploy log is green: https://ci.example/run/7" --as commander >/dev/null; mission reply 2 "Rolling back if the canary fails." --as captain-demo >/dev/null; mission post general "Lunch at noon?" --as commander >/dev/null`
Enter
Type `mission schedule general "hydrate" --at 2026-01-07T08:00 --every 2h --until 2026-01-09T17:00 >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission holotable --no-unfurl"
Sleep 300ms
Enter
Wait+Screen@15s /general/
Sleep 1500ms
Screenshot tapes/out/holotable-phone-channel.png
Sleep 800ms

Type "/"
Sleep 600ms
Type "deplo"
Sleep 1500ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-phone-thread.png
Sleep 2s
Escape
Sleep 800ms
Escape
Sleep 800ms

Type "/"
Sleep 600ms
Type "Scheduled"
Sleep 600ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-phone-scheduled.png
Sleep 2s

Hide
Ctrl+C
Sleep 500ms
Ctrl+C
Sleep 300ms
Type `cd /; rm -rf $sandbox; clear`
Enter
