Output tapes/out/blink-phone.gif
Set Width 560
Set Height 900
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
Sleep 2500ms
Type "jj"
Sleep 700ms
Enter
Wait+Screen@10s /Reuse an open/
Sleep 3000ms
Screenshot tapes/out/blink-phone.png
Sleep 2500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
