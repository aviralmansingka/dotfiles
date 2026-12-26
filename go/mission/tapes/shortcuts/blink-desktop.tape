Output tapes/out/blink-desktop.gif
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
Wait+Screen@10s /S02/
Sleep 3000ms
Screenshot tapes/out/blink-desktop-board.png
Type "l"
Sleep 700ms
Type "j"
Sleep 700ms
Enter
Wait+Screen@10s /Reuse an open tab/
Sleep 3000ms
Screenshot tapes/out/blink-desktop-page.png
Sleep 2500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
