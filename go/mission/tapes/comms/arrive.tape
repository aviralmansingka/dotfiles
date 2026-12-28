Output tapes/out/comms-arrive.gif
Set Width 1200
Set Height 640
Source tapes/shortcuts/setup.tape
Env MISSION_HOLOTABLE_MOTION "on"

Type `tapes/drive/fixtures/comms.sh >/dev/null; clear; (sleep 6; mission post comms/shop "Good news: the new search is **live for everyone**, and nobody saw a slow page while it switched. Three things changed on the way: names are indexed as they are saved, old pages keep working, and shop/search now checks its own speed every hour." --as commander >/dev/null; sleep 4; mission post comms/shop "Next I'll start docs/guide, unless you want something else first." --as commander >/dev/null) & mission holotable`
Enter
Wait+Screen@20s /[?] help/
Type "g"
Sleep 100ms
Type "C"
Wait+Screen@10s /How long should a code last/
Type "G"
Show
Sleep 11s

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
