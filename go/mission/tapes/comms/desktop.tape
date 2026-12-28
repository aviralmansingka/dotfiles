Output tapes/out/comms-desktop.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `tapes/drive/fixtures/comms.sh >/dev/null; clear; mission holotable`
Enter
Wait+Screen@20s /[?] help/
Sleep 500ms
Show
Type "g"
Sleep 1200ms
Type "C"
Wait+Screen@10s /How long should a code last/
Sleep 2500ms
Type "G"
Sleep 800ms
Type "a"
Sleep 1800ms
Type "2"
Sleep 800ms
Enter
Sleep 2500ms
Type "k"
Sleep 800ms
Enter
Sleep 3s
Type "a"
Sleep 1500ms
Type "y"
Sleep 2500ms
Escape
Sleep 800ms
Type "G"
Sleep 1500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
