# S04: the real bus-backed binary receives a live mention, opens it from
# Inbox, marks one entry read/unread, then marks through the selected id.
# From go/mission: PATH=/opt/homebrew/bin:$PATH vhs tapes/holotable-s04.tape
Output tapes/out/holotable-s04.gif
Require go
Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 40ms
Env USER "aviral"
Env MISSION_ACTOR ""
Env COLORTERM "truecolor"

Hide
Type "mkdir -p tapes/out; go build -o tapes/out/mission ./cmd/mission && echo built"
Enter
Wait+Screen@120s /built/
Type "sandbox=$(mktemp -d); export MISSION_BUS=$sandbox/bus.db MISSION_HOLOTABLE_STATE=$sandbox/holotable.json; bin=$PWD/tapes/out/mission"
Enter
Type "$bin post general 'Welcome to S04.' >/dev/null; $bin inbox follow ops >/dev/null; $bin post ops 'Channel delivery: release is ready.' --as commander >/dev/null; $bin post general 'S04 review thread' >/dev/null; $bin reply 3 'Thread delivery: review is ready.' --as commander >/dev/null; clear"
Enter
Sleep 500ms
# The writer is finite and its PID is reaped after the TUI exits. The bus
# and UI state live in one temporary directory, removed after wait.
Type "(sleep 5; $bin post ops '@aviral live mention: please review S04.' --as commander >$sandbox/live.json) & sender=$!; $bin holotable; wait $sender; rm -rf $sandbox; echo S04-clean-exit"
Enter
Sleep 1200ms
Show
Sleep 5s
Screenshot tapes/out/holotable-s04-live.png

Type "gi"
Sleep 700ms
Screenshot tapes/out/holotable-s04-inbox.png
# Filter to mentions, then navigate to its channel and thread.
Type " F2"
Sleep 500ms
Enter
Sleep 900ms
Screenshot tapes/out/holotable-s04-open.png
Escape
Sleep 300ms
Type "gi"
Sleep 500ms
# Single read, then unread again. The selected entry stays selected.
Type " m"
Sleep 700ms
Screenshot tapes/out/holotable-s04-single-read.png
Type " u"
Sleep 500ms
# All reasons; G selects the newest mention; M marks every older entry
# through that id, including the thread and channel deliveries.
Type " F1"
Sleep 500ms
Type "G"
Sleep 300ms
Type " M"
Sleep 700ms
Screenshot tapes/out/holotable-s04-through-read.png
Type " Fu"
Sleep 700ms
Screenshot tapes/out/holotable-s04-unread-empty.png
Ctrl+C
Wait+Screen@10s /S04-clean-exit/
Sleep 500ms
