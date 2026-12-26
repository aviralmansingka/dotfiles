Output tapes/out/run.gif
Set Width 560
Set Height 900
Source tapes/shortcuts/setup.tape

Type `cd $sandbox/repo; mission actors register >/dev/null; mission post general "Welcome to the bridge." --as commander >/dev/null; mission post general $'Ready to merge. Run these first:\n\n~~~bash\ngo build ./...\n~~~\n~~~bash\ngo test ./...\n~~~\n~~~bash\ngit push --force-with-lease\n~~~' --as captain-demo >/dev/null; mission reply 2 $'Then deploy it:\n\n~~~bash\njust switch\n~~~' --as captain-demo >/dev/null; clear; mission holotable`
Enter
Wait+Screen@15s /Ready to merge/
Sleep 500ms
Type "G"
Sleep 300ms
Show
Sleep 1500ms
Type "?"
Wait+Screen@10s /On every screen/
Sleep 3000ms
Escape
Sleep 900ms
Type "e"
Wait+Screen@10s /Run commands/
Sleep 2200ms
Type "j"
Sleep 400ms
Type "j"
Sleep 400ms
Type " "
Sleep 1500ms
Type "q"
Sleep 1200ms
Enter
Wait+Screen@10s /Then deploy it/
Sleep 1200ms
Type "j"
Sleep 900ms
Type "e"
Wait+Screen@10s /just switch/
Sleep 2200ms
Enter
Wait+Screen@10s /runs need Rex/
Sleep 1800ms
Type "y"
Wait+Screen@10s /yanked/
Sleep 2200ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
