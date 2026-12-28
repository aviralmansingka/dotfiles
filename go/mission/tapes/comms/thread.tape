Output tapes/out/thread.gif
Set Width 1300
Set Height 860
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
Type "which tickets are ready to start"
Sleep 400ms
Enter
Sleep 4s
Escape
Sleep 500ms
Type "G"
Sleep 500ms
Type "r"
Sleep 800ms
Type "which one first"
Sleep 400ms
Enter
Sleep 4500ms
Type "i"
Sleep 400ms
Type "@commander answer in here please"
Sleep 400ms
Enter
Sleep 5s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
