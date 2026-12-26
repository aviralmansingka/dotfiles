Output tapes/out/finished-live.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `bash tapes/drive/fixtures/finished-missions.sh >/dev/null; (sleep 8; MISSION_ACTOR= mission cancel dotfiles/tape-count --note "Counted by hand" >/dev/null 2>&1) & clear; mission holotable`
Enter
Wait+Screen@30s /3 finished/
Show
Wait+Screen@20s /4 finished/
Sleep 3s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
