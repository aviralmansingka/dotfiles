Output tapes/out/untagged-phone.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `bash tapes/drive/fixtures/untagged.sh $sandbox >/dev/null; clear; mission holotable`
Enter
Wait+Screen@30s /[?] help|≡/
Sleep 1s
Type "g"
Sleep 200ms
Type "c"
Sleep 500ms
Enter
Wait+Screen@10s /Message the captain/
Show
Sleep 1s
Type "i"
Sleep 300ms
Type "what are you waiting for?"
Sleep 1200ms
Screenshot tapes/out/untagged-phone-parked.png
Enter
Wait+Screen@15s /1 reply/
Sleep 500ms
Enter
Wait+Screen@15s /still parked/
Sleep 2s
Escape
Sleep 300ms
Type "]"
Wait+Screen@10s /with trooper-2/
Sleep 1s
Type "i"
Sleep 300ms
Type "how far are we?"
Sleep 1200ms
Enter
Wait+Screen@15s /1 reply/
Sleep 500ms
Enter
Wait+Screen@15s /S01 is done and/
Sleep 2s
Screenshot tapes/out/untagged-phone-running.png
Escape
Sleep 300ms
Type "gg"
Sleep 300ms
Type "j"
Sleep 300ms
Enter
Wait+Screen@10s /Reply to trooper-2/
Sleep 1s
Type "i"
Sleep 300ms
Type "does it work?"
Sleep 1200ms
Screenshot tapes/out/untagged-phone-trooper.png
Enter
Wait+Screen@15s /testing errors/
Sleep 2s
Escape
Sleep 300ms
Type "gg"
Sleep 300ms
Enter
Wait+Screen@10s /Reply to the captain/
Sleep 1s
Type "i"
Sleep 300ms
Type "why this layout?"
Sleep 1200ms
Screenshot tapes/out/untagged-phone-finished.png
Enter
Wait+Screen@15s /Captain here/
Sleep 3s

Hide
Ctrl+C
Sleep 500ms
Type `kill $(cat $sandbox/dispatch.pid); cd /; rm -rf $sandbox; clear`
Enter
