Output tapes/out/parked.gif
Require jq
Set Shell "bash"
Set FontSize 14
Set Width 1492
Set Height 856
Set Padding 10
Set Theme "GruvboxDark"
Set Framerate 20
Set TypingSpeed 40ms
Env COLORTERM "truecolor"
Env MISSION_HOLOTABLE_MOTION "off"

Hide
Type `export STAGE=$(mktemp -d); bash tapes/merging/parked.sh && . $STAGE/env && cd $STAGE/app && PS1='$ ' && clear && echo stage-$((40+2))`
Enter
Wait+Screen@420s /stage-42/
Type "clear"
Enter
Show
Type "mission holotable --no-unfurl"
Enter
Sleep 2s
Type "gm"
Sleep 2s
Wait+Screen@30s /next check/
Sleep 2s
Wait+Screen@120s /0\/3/
Sleep 5s
Ctrl+C
Sleep 500ms
Type "mission read m/app/adopt --json | jq -r '.data.messages[].text'"
Enter
Sleep 5s
Hide
Type "kill $(cat $STAGE/*.pid); cd /; rm -rf $STAGE; clear"
Enter
Sleep 1s
