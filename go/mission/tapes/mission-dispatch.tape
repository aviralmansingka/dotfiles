Output tapes/out/mission-dispatch.gif
Require go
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
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/vault; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_VAULT=$sandbox/vault MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config`
Enter
Type `printf '#!/bin/sh\nsleep 3\necho "Yes, the canary is green: error rate 0.02%%, p95 latency flat. I will keep watching it until the new build ships."\n' >$sandbox/bin/claude; chmod +x $sandbox/bin/claude`
Enter
Type `mission --as trooper-demo-1 actors register >/dev/null; mission post general "Deploy plan for tonight" --as commander >/dev/null; (cd $sandbox && MISSION_DISPATCH_HARNESS=claude MISSION_DISPATCH_CWD=$sandbox exec mission dispatch >$sandbox/dispatch.log 2>&1) & dispatch=$!; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission holotable"
Sleep 300ms
Enter
Wait+Screen@15s /Message #general/
Sleep 500ms
Enter
Sleep 600ms
Type "i"
Sleep 300ms
Type "@trooper-demo-1 is the canary green?"
Sleep 400ms
Enter
Sleep 300ms
Escape
Sleep 1200ms
Screenshot tapes/out/mission-dispatch-ack.png
Wait+Screen@30s /1 reply/
Sleep 1s
Enter
Sleep 1500ms
Screenshot tapes/out/mission-dispatch-reply.png
Sleep 2500ms
Ctrl+C
Sleep 800ms

Type "mission doctor --agent trooper-demo-1 --wait 30s"
Sleep 300ms
Enter
Wait+Screen@40s /cleanup/
Sleep 1500ms
Screenshot tapes/out/mission-dispatch-doctor.png
Sleep 2s

Hide
Type `kill $dispatch; wait $dispatch 2>/dev/null; cd /; rm -rf $sandbox; clear`
Enter
