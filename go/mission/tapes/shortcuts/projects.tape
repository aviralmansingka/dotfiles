Output tapes/out/keys-projects.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `clear; mission holotable --demo`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms

Type "g"
Sleep 200ms
Type "p"
Wait+Screen@10s /Projects/
Sleep 300ms
Show
Sleep 1200ms
Type "?"
Wait+Screen@10s /On every screen/
Sleep 3500ms
Escape
Sleep 900ms
Type "j"
Sleep 1200ms
Type "j"
Sleep 1200ms
Type "x"
Sleep 1200ms
Type "x"
Sleep 1200ms
Type " "
Sleep 3000ms
Escape
Sleep 900ms
Type "n"
Sleep 2200ms
Escape
Sleep 900ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
