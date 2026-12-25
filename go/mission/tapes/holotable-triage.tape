Output tapes/out/holotable-triage.gif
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
Type `mission actors register >/dev/null; mission post general "Deploy plan for tonight" --as commander >/dev/null; mission post ops "@aviral can you review the deploy plan?" --as commander >/dev/null; mission post ops "@aviral the canary is green" --as captain-demo >/dev/null; mission post ops "@aviral please sign off on the rollback" --as commander >/dev/null`
Enter
Type `(until mission watch | grep -q '"thread": 1'; do sleep 0.3; done; sleep 1.5; mission reply 1 "Canary first, then the new build." --as commander >/dev/null) & PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission holotable"
Sleep 300ms
Enter
Wait+Screen@15s /Message #general/
Sleep 800ms
Type "gi"
Sleep 800ms
Type " F2"
Sleep 1200ms
Screenshot tapes/out/holotable-triage-mentions.png
Sleep 800ms

Type "ss"
Sleep 600ms
Type "4s"
Sleep 500ms
Enter
Sleep 1200ms
Screenshot tapes/out/holotable-triage-snoozed.png
Sleep 600ms
Type "d"
Sleep 1200ms
Screenshot tapes/out/holotable-triage-done.png
Wait+Screen@10s /review the deploy plan/
Sleep 1200ms
Screenshot tapes/out/holotable-triage-woke.png
Sleep 1500ms

Type "/"
Sleep 500ms
Type "general"
Sleep 500ms
Enter
Sleep 1s
Type "G"
Sleep 600ms
Type " f"
Wait+Screen@10s /★/
Sleep 3s
Screenshot tapes/out/holotable-triage-watch.png
Sleep 1s
Type "/"
Sleep 500ms
Type "Tags"
Sleep 500ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-triage-tags.png
Sleep 1500ms
Ctrl+C
Sleep 800ms

Type `mission watch | jq -c .data.watches; mission inbox --done | jq -c '[.data.entries[].message.text]'`
Sleep 300ms
Enter
Sleep 2s
Screenshot tapes/out/holotable-triage-cli.png
Sleep 1500ms

Hide
Type `cd /; rm -rf $sandbox; clear`
Enter
