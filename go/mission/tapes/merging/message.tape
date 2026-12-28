Output tapes/out/message.gif
Require jq
Set Shell "bash"
Set FontSize 18
Set Width 1200
Set Height 320
Set Padding 16
Set Theme "GruvboxDark"
Set Framerate 20
Set TypingSpeed 30ms

Hide
Type `export STAGE=$(mktemp -d); bash tapes/merging/merge.sh && . $STAGE/env && cd $STAGE/app && PS1='$ ' && clear && echo stage-$((40+2))`
Enter
Wait+Screen@120s /stage-42/
Type "clear"
Enter
Show
Type "mission list | cut -c1-42"
Enter
Sleep 2s
Type `mission post commander "Tell every running mission: main is frozen." | jq .data.message.id`
Enter
Sleep 2s
Type `mission --as commander delegate --source 8 --running --project app | jq -r .data.mission`
Enter
Sleep 2s
Type "mission read m/app/search --last 1 | jq -r .data.messages[].text"
Enter
Sleep 4s
Hide
Type "kill $(cat $STAGE/*.pid); cd /; rm -rf $STAGE; clear"
Enter
Sleep 1s
