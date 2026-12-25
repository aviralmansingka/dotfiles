Output tapes/out/keys-inbox.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Type `mission actors register >/dev/null; mission post general "Welcome to the bridge." --as commander >/dev/null; mission post ops "@aviral can you review the deploy plan?" --as commander >/dev/null; mission post ops "@aviral the canary is green" --as captain-demo >/dev/null; mission post ops "@aviral please sign off on the rollback" --as commander >/dev/null; clear; mission holotable`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms

Type "g"
Sleep 200ms
Type "i"
Wait+Screen@10s /all reasons/
Sleep 300ms
Show
Sleep 1200ms
Type "?"
Wait+Screen@10s /On every screen/
Sleep 3500ms
Escape
Sleep 900ms
Type " "
Sleep 900ms
Type "F"
Sleep 1800ms
Type "2"
Sleep 1200ms
Type "j"
Sleep 1200ms
Type "s"
Sleep 2400ms
Escape
Sleep 900ms
Type "d"
Sleep 1600ms
Type " "
Sleep 3000ms
Escape
Sleep 900ms
Type "g"
Sleep 200ms
Type "@"
Wait+Screen@10s /Tags/
Sleep 300ms
Sleep 1200ms
Type "?"
Wait+Screen@10s /On every screen/
Sleep 3500ms
Escape
Sleep 900ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
