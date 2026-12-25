Output tapes/out/holotable-search.gif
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

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config`
Enter
Type `mission post general "Lunch at noon?" --as commander >/dev/null; mission post ops "Deploying the $(printf "caf\303\251") build tonight" --as commander >/dev/null; mission reply 2 "The deploy log is green: https://ci.example/run/7" --as captain-demo >/dev/null; mission reply 2 "Rolling back if the canary fails." --as commander >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type `mission search deplo | jq -r '.data.hits[] | "#\(.message.id) \(.snippet)"'`
Sleep 300ms
Enter
Sleep 1500ms
Type `mission search 'cafe in:#ops from:@commander' | jq -r '.data.hits[] | "#\(.message.id) \(.snippet)"'`
Sleep 300ms
Enter
Sleep 2s
Screenshot tapes/out/holotable-search-cli.png
Sleep 1s

Type "mission holotable --no-unfurl"
Sleep 300ms
Enter
Wait+Screen@15s /Message #general/
Sleep 500ms
Enter
Sleep 800ms
Type "/"
Sleep 600ms
Type "deplo"
Sleep 1500ms
Screenshot tapes/out/holotable-search-sheet.png
Sleep 800ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-search-jumped.png
Sleep 1500ms
Type "k"
Sleep 1200ms
Screenshot tapes/out/holotable-search-moved.png
Sleep 800ms
Type "/"
Sleep 600ms
Type "cafe"
Sleep 1200ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-search-root.png
Sleep 1500ms
Escape
Sleep 1s

Hide
Ctrl+C
Sleep 500ms
Ctrl+C
Sleep 300ms
Type `cd /; rm -rf $sandbox; clear`
Enter
