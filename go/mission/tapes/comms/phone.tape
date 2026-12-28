Output tapes/out/comms-phone.gif
Set Width 540
Set Height 960
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `tapes/drive/fixtures/comms.sh >/dev/null; tapes/comms/taps.sh 2>/dev/null & clear; printf 'set -g status off\nset -g default-terminal tmux-256color\nset -ga terminal-overrides ",*:Tc"\nset -s escape-time 0\n' >$sandbox/tmux.conf; tmux -u -L comms -f $sandbox/tmux.conf new-session "mission holotable"`
Enter
Wait+Screen@20s /≡/
Sleep 500ms
Type "g"
Sleep 200ms
Type "C"
Wait+Screen@10s /How long should a code last/
Sleep 300ms
Show
Sleep 24s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
