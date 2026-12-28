Output tapes/out/missions-board.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `clear; mission holotable --demo`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms

Type "g"
Sleep 200ms
Type "m"
Wait+Screen@10s /YOUR CALL/
Sleep 300ms
Show
Sleep 2000ms
Type "l"
Sleep 2500ms
Type "j"
Sleep 2500ms
Type "h"
Sleep 1500ms
Type "a"
Wait+Screen@5s /Approve C01/
Sleep 1500ms
Type "y"
Sleep 4000ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
