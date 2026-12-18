Output tapes/out/mission-snooze-wait.gif
Require go
Require jq
Set Shell "bash"
Set FontSize 16
Set Width 1280
Set Height 560
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 35ms
Env USER "aviral"
Env MISSION_ACTOR ""

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config TIMEFORMAT='took %1Rs'; mission --as trooper-demo-1 actors register >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type `mission post ops "@trooper-demo-1 can you check the canary?" | jq -c '.data.message | {id, text}'`
Sleep 300ms
Enter
Sleep 1500ms
Type `mission --as trooper-demo-1 inbox snooze 1 --for 7s | jq -c '.data | {changed}'`
Sleep 300ms
Enter
Sleep 1s
Type@10ms `time mission --as trooper-demo-1 inbox --wait 15s | jq -c '.data | {timed_out: (.timed_out // false), entries: [.entries[]?.message.text]}'`
Sleep 300ms
Enter
Wait+Screen@25s /took/
Sleep 1500ms
Screenshot tapes/out/mission-snooze-wait.png
Sleep 1500ms

Hide
Type `cd /; rm -rf $sandbox; clear`
Enter
