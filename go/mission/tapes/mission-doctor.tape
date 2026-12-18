Output tapes/out/mission-doctor.gif
Require go
Require curl
Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 35ms
Env USER "aviral"
Env MISSION_ACTOR ""

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config; mission post general "Welcome to the bridge." --as commander >/dev/null`
Enter
Type `(MISSION_BUS_TOKENS='{"aviral":"t0ken"}' exec mission serve --listen 127.0.0.1:18797 >$sandbox/serve.log 2>&1) & serve=$!; for i in $(seq 100); do curl -sf http://127.0.0.1:18797/healthz >/dev/null && break; sleep 0.1; done; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission doctor"
Sleep 300ms
Enter
Wait+Screen@20s /cleanup/
Sleep 2s
Type "export MISSION_BUS=http://127.0.0.1:18797 MISSION_BUS_TOKEN=t0ken"
Sleep 300ms
Enter
Sleep 500ms
Type "mission doctor"
Sleep 300ms
Enter
Sleep 5s
Type `MISSION_BUS_TOKEN=wrong mission doctor; echo "exit status $?"`
Sleep 300ms
Enter
Wait+Screen@20s /exit status [0-9]/
Sleep 1500ms
Screenshot tapes/out/mission-doctor.png
Sleep 2s

Hide
Type `kill $serve; wait $serve 2>/dev/null; cd /; rm -rf $sandbox; clear`
Enter
