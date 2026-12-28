Output tapes/out/ask-clear-phone.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `export sandbox; bash tapes/fixtures/ask.sh clear; clear; mission holotable`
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
Type "fix login on expired links, and add dark mode to settings"
Sleep 400ms
Enter
Wait+Screen@30s /captain-settings/
Sleep 5s
Screenshot tapes/out/ask-clear-phone.png
Sleep 1s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; pkill -f $sandbox/bin/pi; rm -rf $sandbox; clear`
Enter
