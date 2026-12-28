Output tapes/out/commander-report.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `printf '#!/bin/sh\nsleep 3\necho "Import needs your answer: which rows should it skip? Search failed because its index build runs out of memory, so reopen it once a larger machine is free. Login is finished, and sign-in works with a passkey."\n' >$sandbox/bin/claude; chmod +x $sandbox/bin/claude; bash tapes/fixtures/reports.sh >/dev/null 2>&1; (cd $sandbox && MISSION_DISPATCH_HARNESS=claude MISSION_DISPATCH_CWD=$sandbox exec mission dispatch >$sandbox/dispatch.log 2>&1) & echo '{"version":1,"actors":{"aviral":{"last":"comms/widgets"}}}' >$MISSION_HOLOTABLE_STATE; clear; mission holotable`
Enter
Wait+Screen@30s /[?] help/
Sleep 1s
Type "g"
Sleep 200ms
Type "c"
Sleep 1s
Enter
Sleep 1s
Sleep 52s
Show
Wait+Screen@60s /passkey/
Sleep 5s

Hide
Ctrl+C
Sleep 500ms
Type `kill %1; cd /; rm -rf $sandbox; clear`
Enter
