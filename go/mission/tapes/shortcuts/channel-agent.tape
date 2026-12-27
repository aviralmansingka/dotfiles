Output tapes/out/keys-channel-agent.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Hide
Type `unset REX_BLOCK REX_SESSION; cd $sandbox/repo; mission actors register >/dev/null; mission post general "Captain on deck" --as captain-demo >/dev/null; clear; mission holotable`
Enter
Wait+Screen@15s /Captain on deck/
Sleep 500ms
Show
Sleep 1200ms
Type "?"
Wait+Screen@10s /open the agent/
Sleep 2500ms
Escape
Sleep 800ms
Type "o"
Wait+Screen@10s /not in Rex/
Sleep 2200ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
