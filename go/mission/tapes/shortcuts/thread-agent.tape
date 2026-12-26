Output tapes/out/keys-thread-agent.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Hide
Type `unset REX_BLOCK REX_SESSION; cd $sandbox/repo; mission actors register >/dev/null; mission post general "Captain on deck" --as captain-demo >/dev/null; mission reply 1 "S01 done: tests green" --as trooper-demo-1 >/dev/null; clear; mission holotable`
Enter
Wait+Screen@15s /Captain on deck/
Sleep 500ms
Show
Sleep 1200ms
Enter
Sleep 600ms
Enter
Wait+Screen@10s /tests green/
Sleep 1000ms
Type "j"
Sleep 600ms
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
