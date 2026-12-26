Output tapes/out/finished-phone.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `bash tapes/drive/fixtures/finished-missions.sh >/dev/null; clear; mission holotable`
Enter
Wait+Screen@30s /≡/
Sleep 500ms
Show
Sleep 1s
Type "g"
Sleep 200ms
Type "c"
Sleep 2500ms
Type "G"
Sleep 1s
Enter
Sleep 2500ms
Enter
Sleep 2s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
