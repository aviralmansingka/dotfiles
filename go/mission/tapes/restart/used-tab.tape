Output tapes/out/used-tab.gif
Set Shell "bash"
Set FontSize 18
Set Padding 16
Set Width 1100
Set Height 560
Set Framerate 15
Set Theme "GruvboxDark"
Set TypingSpeed 40ms
Env COLORTERM "truecolor"

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; box=$(mktemp -d); bash tapes/restart/used-tab.sh $box "$bin"; clear; tmux -S $box/tmux attach -t shop:commander`
Enter
Wait+Screen@120s /My own notes/
Show
Sleep 2500ms
Ctrl+B
Type "0"
Sleep 800ms
Type `mission post comms/shop "what are the ongoing projects?" >/dev/null`
Enter
Sleep 800ms
Type "clear; mission dispatch --once >/dev/null 2>&1; mission tail comms/shop --last 5"
Enter
Wait+Screen@30s /Two are going/
Sleep 2500ms
Ctrl+B
Type "1"
Sleep 2500ms
Ctrl+B
Type "2"
Sleep 3s

Hide
Ctrl+B
Type ":kill-server"
Enter
Sleep 500ms
Type "rm -rf $box; clear"
Enter
