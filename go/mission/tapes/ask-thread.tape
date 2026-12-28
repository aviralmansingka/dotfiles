Output tapes/out/ask-thread.gif
Set Width 1280
Set Height 760
Source tapes/shortcuts/setup.tape

Type `export sandbox; bash tapes/fixtures/ask.sh question; clear; mission holotable`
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
Type "move the nightly backup to the new bucket"
Sleep 400ms
Enter
Wait+Screen@20s /Nothing is started/
Sleep 2500ms
Enter
Sleep 1500ms
Type "i"
Sleep 300ms
Type "The EU one."
Sleep 400ms
Enter
Wait+Screen@30s /captain-backup-bucket/
Sleep 5s
Screenshot tapes/out/ask-thread.png
Sleep 1s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; pkill -f $sandbox/bin/pi; rm -rf $sandbox; clear`
Enter
