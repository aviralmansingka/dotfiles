Output tapes/out/flow-phone.gif
Set Width 560
Set Height 900
Set Framerate 15
Source tapes/shortcuts/setup.tape

Type `bash tapes/fixtures/chat.sh seed >/dev/null; (bash tapes/fixtures/chat.sh cody >/dev/null 2>&1 &); clear; mission holotable`
Enter
Wait+Screen@30s /[?] help|≡/
Type "g"
Sleep 200ms
Type "C"
Wait+Screen@10s /Ask Cody for anything/
Show
Sleep 800ms
Type "i"
Sleep 400ms
Type "has this been updated to the latest"
Sleep 400ms
Enter
Sleep 4s
Escape
Sleep 500ms
Type "i"
Sleep 400ms
Type "what are the ongoing projects we have"
Sleep 400ms
Enter
Sleep 4s
Escape
Sleep 500ms
Type "i"
Sleep 400ms
Type "which tickets are ready to start"
Sleep 400ms
Enter
Sleep 4s
Escape
Sleep 500ms
Sleep 2s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
