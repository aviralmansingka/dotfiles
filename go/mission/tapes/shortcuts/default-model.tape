Output tapes/out/default-model.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `clear; mission holotable --demo`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms

Type "g"
Sleep 200ms
Type "m"
Wait+Screen@10s /YOUR CALL/
Sleep 400ms
Show
Wait+Screen@10s /S03 default/
Sleep 2500ms
Screenshot tapes/out/default-model-board.png
Type "l"
Sleep 800ms
Enter
Wait+Screen@10s /RUNS ON/
Sleep 1000ms
Wait+Screen@10s /default now/
Sleep 2500ms
Screenshot tapes/out/default-model-page.png
Sleep 1500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
