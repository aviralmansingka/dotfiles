Output tapes/out/holotable-board.gif

Require go

Set Shell "bash"
Set FontSize 14
Set Width 1492
Set Height 856
Set Padding 10
Set Theme "GruvboxDark"
Set TypingSpeed 60ms

Env USER "aviral"
# Truecolor, so the frames show the theme's exact hexes, not the nearest
# of 256 colours.
Env COLORTERM "truecolor"
Env MISSION_ACTOR ""
Env MISSION_DEMO_BOARD_EVERY "15s"

# Build once, off camera.
Hide
Type "go build -o tapes/out/mission ./cmd/mission && clear && echo built"
Enter
Wait+Screen@120s /built/
Type "clear"
Enter
Sleep 300ms
Show

Type "tapes/out/mission holotable --demo"
Sleep 400ms
Enter
Sleep 2000ms

Type "gb"
Sleep 2500ms
Screenshot tapes/out/holotable-board-list.png

Type "/"
Sleep 400ms
Type "channel:bus-store"
Sleep 500ms
Enter
Sleep 1500ms

Type "jj"
Sleep 600ms
Enter
Sleep 2500ms
Screenshot tapes/out/holotable-board-detail.png

# The source completes S03 with no key press: the card, the row and the
# history change in place, and the selection stays.
Wait+Screen@40s /result/
Sleep 2500ms

# o opens the step's thread in its channel.
Type "o"
Sleep 2500ms

Ctrl+O
Sleep 2500ms

# q closes the card, then quits.
Type "q"
Sleep 600ms
Type "q"
Sleep 800ms
