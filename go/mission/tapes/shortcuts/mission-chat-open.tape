Output tapes/out/keys-mission-chat-open.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `bash tapes/drive/fixtures/finished-missions.sh >/dev/null; clear; mission holotable`
Enter
Wait+Screen@30s /[?] help|≡/
Sleep 500ms
Show
Sleep 1200ms
Type "g"
Sleep 200ms
Type "m"
Wait+Screen@10s /YOUR CALL|RUNNING|READY/
Sleep 1200ms
Enter
Wait+Screen@10s /Do it/
Sleep 1200ms
Type "?"
Wait+Screen@10s /open the chat/
Sleep 2800ms
Escape
Sleep 800ms
Type "c"
Wait+Screen@10s /Working on/
Sleep 2200ms
Type "g"
Sleep 200ms
Type "o"
Wait+Screen@10s /Do it/
Sleep 2000ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
