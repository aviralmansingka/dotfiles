Output tapes/out/holotable-board-s01.gif
Require go
Set Shell "bash"
Set FontSize 14
Set Width 1492
Set Height 856
Set Padding 10
Set Theme "GruvboxDark"
Set TypingSpeed 60ms
Env USER "aviral"
Env COLORTERM "truecolor"
Env MISSION_ACTOR ""
Env MISSION_DEMO_BUS ""

Hide
Type "go build -o tapes/out/mission ./cmd/mission && clear && echo built"
Enter
Wait+Screen@120s /built/
Type "tapes/out/mission holotable --demo"
Enter
Wait+Screen@10s /Board/
Show

Type "gt"
Sleep 1200ms
Screenshot tapes/out/holotable-board-s01-tags.png
Type "?"
Sleep 1200ms
Type "?"
Type "gb"
Sleep 1200ms
Type "?"
Sleep 1200ms
Screenshot tapes/out/holotable-board-s01-help.png
Type "?"
Type "/channel:bus-store"
Enter
Sleep 800ms
Type "x"
Sleep 800ms
Backspace
Sleep 800ms
Enter
Sleep 1200ms
Type "q"
Ctrl+K
Sleep 1200ms
Screenshot tapes/out/holotable-board-s01-jump.png
Escape
Type "q"
Sleep 600ms
