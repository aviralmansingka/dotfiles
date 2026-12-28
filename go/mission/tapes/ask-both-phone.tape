Output tapes/out/ask-both-phone.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `export sandbox; bash tapes/fixtures/ask.sh both; clear; mission holotable`
Enter
Wait+Screen@30s /[?] help|≡/
Sleep 700ms
Type "g"
Sleep 200ms
Type "c"
Sleep 500ms
Enter
Wait+Screen@10s /up to date/
Show
Sleep 1s
Type "i"
Sleep 300ms
Type "ask both captains for a status"
Sleep 400ms
Enter
Wait+Screen@30s /Acknowledged/
Sleep 5s
Screenshot tapes/out/ask-both-phone.png
Sleep 1s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; pkill -f $sandbox/bin/pi; rm -rf $sandbox; clear`
Enter
