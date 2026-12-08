# Holotable S03: compose posts and replies. A root post with a label and a
# completed mention, a reply in its thread, and an unknown mention that is
# not sent.
# Render from go/mission:  vhs tapes/holotable-s03.tape
Output tapes/out/holotable-s03.gif

Require go

Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 50ms

Env USER "aviral"
# Truecolor, so the frames show the theme's exact hexes, not the nearest
# of 256 colours.
Env COLORTERM "truecolor"
Env MISSION_ACTOR ""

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
Sleep 2500ms

# Open #general, then ] to #bus-store, the next channel with unread.
Enter
Sleep 600ms
Type "]"
Sleep 1500ms

# i writes in the channel's composer. /label adds a label to the draft;
# it shows over the composer.
Type "i"
Sleep 400ms
Type "/label step=S03"
Sleep 400ms
Enter
Sleep 900ms

# @ completes over the actors, the acting user's profiles first, each with
# its role pill; tab picks.
Type "S03 composer is in, @judge"
Sleep 1200ms
Screenshot tapes/out/holotable-s03-complete.png
Tab
Sleep 500ms
Type "please review."
Sleep 500ms
Enter
# The post arrives through the live follow, selected; the composer clears.
Sleep 1800ms

# r opens the selected post's thread with the cursor in Reply.
Escape
Sleep 300ms
Type "r"
Sleep 900ms
# alt+enter breaks the line; the Reply box grows and shows both lines.
Type "Tape attached:"
Alt+Enter
Type "tapes/holotable-s03.tape"
Sleep 900ms
Screenshot tapes/out/holotable-s03-multiline.png
Enter
Sleep 1800ms
Screenshot tapes/out/holotable-s03-reply.png

# An unknown mention is not sent: the error shows under the composer with
# the closest actors, and the draft stays.
Escape
Sleep 300ms
Ctrl+H
Sleep 400ms
Type "i"
Sleep 300ms
Type "Also @judge-bus-stor, see the thread."
Sleep 400ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-s03-error.png
Sleep 1500ms

Escape
Sleep 300ms
Type "q"
Sleep 400ms
Type "q"
Sleep 800ms
