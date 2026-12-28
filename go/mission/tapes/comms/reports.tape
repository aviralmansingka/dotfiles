Output tapes/out/comms-reports.gif
Set Width 1300
Set Height 920
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `printf '#!/bin/sh\necho "Login is finished. Search failed because its index build runs out of memory. Import has a question for you."\n' >$sandbox/bin/claude; chmod +x $sandbox/bin/claude; bash tapes/fixtures/reports.sh >/dev/null 2>&1; (cd $sandbox && MISSION_DISPATCH_HARNESS=claude MISSION_DISPATCH_CWD=$sandbox exec mission dispatch --once >/dev/null 2>&1) & clear; mission holotable`
Enter
Wait+Screen@20s /[?] help/
Type "g"
Sleep 200ms
Type "C"
Wait+Screen@10s /Which rows should the import skip/
Sleep 48s
Show
Wait+Screen@60s /Login is finished/
Sleep 4s
Type "a"
Sleep 1800ms
Type "1"
Sleep 800ms
Enter
Sleep 4s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
