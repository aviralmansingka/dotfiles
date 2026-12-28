Output tapes/out/merge-phone.gif
Require jq
Set Shell "bash"
Set FontSize 20
Set Width 640
Set Height 780
Set Padding 16
Set Theme "GruvboxDark"
Set Framerate 20
Set TypingSpeed 40ms
Env COLORTERM "truecolor"
Env MISSION_HOLOTABLE_MOTION "off"

Hide
Type `export STAGE=$(mktemp -d); bash tapes/merging/merge.sh play 9 && . $STAGE/env && cd $STAGE/app && PS1='$ ' && clear && echo stage-$((40+2))`
Enter
Wait+Screen@120s /stage-42/
Type "clear"
Enter
Show
Type "mission holotable --no-unfurl"
Enter
Sleep 2s
Type "gm"
Sleep 2s
Enter
Sleep 2s
Wait+Screen@30s /conflicts with main/
Sleep 2500ms
Wait+Screen@30s /fixing a conflict/
Sleep 3s
Wait+Screen@30s /checks running/
Sleep 3s
Wait+Screen@30s /merge queue/
Sleep 3s
Wait+Screen@30s /succeeded|SUCCEEDED|DONE/
Sleep 3s
Ctrl+C
Sleep 500ms
Hide
Type "kill $(cat $STAGE/*.pid); cd /; rm -rf $STAGE; clear"
Enter
Sleep 1s
