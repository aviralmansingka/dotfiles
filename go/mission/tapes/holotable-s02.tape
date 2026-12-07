# Holotable S02: the channel tree, unread counts, threads, and live posts.
# Render from go/mission:  vhs tapes/holotable-s02.tape
#
# The demo store lives at a known path so a second process can post to it:
# MISSION_DEMO_BUS makes `holotable --demo` seed that new file (and keep it)
# instead of a private temporary store. A background job, started off camera,
# posts through `mission post` once the TUI is up.
Output tapes/out/holotable-s02.gif

Require go

Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 60ms

Env USER "aviral"
Env MISSION_ACTOR ""
Env MISSION_DEMO_BUS "/tmp/holotable-s02/bus.db"

# Build once, off camera, and start the background poster. In a fresh demo
# store, message 28 is the channel-tree thread in #m/dotfiles/holotable-comms
# and 29 its first reply, which the live reply quotes.
Hide
Type "go build -o tapes/out/mission ./cmd/mission && rm -rf /tmp/holotable-s02 && mkdir -p /tmp/holotable-s02 && clear && echo built"
Enter
Wait+Screen@120s /built/
Type "(sleep 30; export MISSION_BUS=$MISSION_DEMO_BUS; tapes/out/mission --as captain-holotable-comms reply 29 'Live from another process: @aviral the S02 tape is rendering.'; sleep 2; tapes/out/mission --as commander post m/dotfiles/holotable-comms 'Live: S02 is in review. Judge, you are up.') >/dev/null 2>&1 &"
Enter
Type "clear"
Enter
Sleep 300ms
Show

Type "tapes/out/mission holotable --demo"
Sleep 400ms
Enter
Sleep 2500ms
Screenshot tapes/out/holotable-s02-main.png

# ] jumps to the next channel with unread messages, on its first unread
# thread. Roots on screen count as read; a thread whose replies are new says
# "N new" and keeps the channel unread until the thread pane shows them.
Type "]"
Sleep 2000ms
Type "jj"
Sleep 700ms
Enter
Sleep 1800ms
Type "q"
Sleep 800ms

# The channel tree folds by path segment: za (or enter on a group).
Ctrl+H
Sleep 500ms
Type "k"
Sleep 700ms
Type "za"
Sleep 1200ms
Type "za"
Sleep 900ms
Ctrl+L
Sleep 500ms

# ] again: the next channel with unread is #m/dotfiles/holotable-comms.
Type "]"
Sleep 1500ms

# Open the newest thread, the channel tree: its root and replies.
Type "G"
Sleep 600ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-s02-thread.png

# Another process posts a reply (quoting a message) into this thread and a
# new root into the channel. Both appear without a key press; the selection
# stays on the thread.
Wait+Screen@30s /Live from another process/
Sleep 800ms
Wait+Screen@10s /Live: S02 is in review/
Sleep 1500ms
Screenshot tapes/out/holotable-s02-live.png
Sleep 1500ms

Type "q"
Sleep 600ms
Type "q"
Sleep 800ms
