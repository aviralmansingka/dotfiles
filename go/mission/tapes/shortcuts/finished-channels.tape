Output tapes/out/finished.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `bash tapes/drive/fixtures/finished-missions.sh >/dev/null; clear; mission holotable`
Enter
Wait+Screen@30s /3 finished/
Sleep 500ms
Show
Sleep 2500ms
Type "G"
Sleep 1500ms
Enter
Sleep 2500ms
Type "j"
Sleep 1500ms
Type "j"
Sleep 1500ms
Type "kk"
Sleep 800ms
Enter
Sleep 2500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
