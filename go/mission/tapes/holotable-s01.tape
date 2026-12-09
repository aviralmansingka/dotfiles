# Holotable S01: the shell, layout, keymap, and demo store.
# Render from go/mission:  vhs tapes/holotable-s01.tape
Output tapes/out/holotable-s01.gif

Require go

Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 60ms

Env USER "aviral"
# Truecolor, so the frames show the theme's exact hexes, not the nearest
# of 256 colours.
Env COLORTERM "truecolor"
Env MISSION_ACTOR ""

# Build once, off camera, so the tape shows the program and not the compiler.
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
Sleep 2s
Screenshot tapes/out/holotable-s01-main.png

# Startup previews #general with focus in the sidebar, marking nothing;
# enter opens it.
Enter
Sleep 600ms

# Walk the #general messages, then open one in the thread flyout.
Type "k"
Sleep 400ms
Type "k"
Sleep 400ms
Type "t"
Sleep 1s

# Move focus across the panes: thread, then sidebar.
Tab
Sleep 600ms
Tab
Sleep 600ms

# In the sidebar, j and k walk the sections' channels and open each one.
Type "G"
Sleep 800ms
Type "k"
Sleep 800ms
Ctrl+L
Sleep 600ms
Type "gg"
Sleep 600ms
Type "jj"
Sleep 600ms
Enter
Sleep 1s
Screenshot tapes/out/holotable-s01-thread.png

# The help overlay is generated from the keymap table.
Type "?"
Sleep 2s
Screenshot tapes/out/holotable-s01-help.png
Escape
Sleep 600ms

# Toggle the thread pane closed, back focus to the sidebar, and quit.
Type "t"
Sleep 800ms
Ctrl+H
Sleep 600ms
Type "q"
Sleep 1s
