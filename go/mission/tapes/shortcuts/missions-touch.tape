Output tapes/out/missions-touch.gif
Set Width 560
Set Height 960
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `t() { command tmux -u -f /dev/null -S $sandbox/tmux.sock "$@"; }; tap() { sleep $1; t send-keys -l "$(printf '\e[<0;%d;%dM' $2 $3)"; sleep 0.05; t send-keys -l "$(printf '\e[<0;%d;%dm' $2 $3)"; }`
Enter
Type `t new-session -d -x $COLUMNS -y $LINES 'mission holotable --demo' \; set -g status off \; set -ga terminal-overrides ',*:Tc'; sleep 3; t send-keys g; sleep 0.3; t send-keys m; sleep 1; echo size $LINES`
Enter
Wait+Screen@20s /size \d+/
Type `clear; { tap 4 18 14; tap 6 20 8; tap 3 10 9; tap 3 3 2; } & t attach`
Enter
Wait+Screen@15s /YOUR CALL/
Sleep 300ms
Show
Sleep 18s

Hide
Ctrl+B
Type "d"
Sleep 500ms
Type `t kill-server; cd /; rm -rf $sandbox; clear`
Enter
