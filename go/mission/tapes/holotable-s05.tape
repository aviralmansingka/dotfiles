# S05: the real bus-backed binary jumps across channels with ctrl+k,
# filters by label and author, switches to the commander profile with
# ctrl+a, and yanks a mission read command with y y.
# From go/mission: PATH=/opt/homebrew/bin:$PATH vhs tapes/holotable-s05.tape
Output tapes/out/holotable-s05.gif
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
Env COLORTERM "truecolor"

Hide
Type "mkdir -p tapes/out; go build -o tapes/out/mission ./cmd/mission && echo built"
Enter
Wait+Screen@120s /built/
Type "sandbox=$(mktemp -d); export MISSION_BUS=$sandbox/bus.db MISSION_HOLOTABLE_STATE=$sandbox/holotable.json; bin=$PWD/tapes/out/mission"
Enter
Type "$bin post general 'Welcome to S05.' >/dev/null; $bin post m/dotfiles/bus-store 'Store schema is frozen.' --as commander >/dev/null; $bin post ops 'Release 0.5 is cut.' --label kind=release --as commander >/dev/null; $bin post ops 'Release notes draft.' --label kind=release >/dev/null; $bin post ops 'Decision: ship Friday.' --label kind=decision --as commander >/dev/null; $bin post ops '@commander please review the release.' >/dev/null; clear"
Enter
Sleep 500ms
# The bus and the UI state live in one temporary directory, removed on exit.
Type "$bin holotable; rm -rf $sandbox; echo S05-clean-exit"
Enter
Sleep 1500ms
Show
Sleep 1s

# Jump across channels: the fuzzy list ranks as you type.
Type "/"
Sleep 400ms
Type "bus"
Sleep 700ms
Screenshot tapes/out/holotable-s05-jump.png
Enter
Sleep 900ms
Type "/"
Type "ops"
Sleep 500ms
Enter
Sleep 900ms
Screenshot tapes/out/holotable-s05-ops.png

# Filter by label, then by label and author.
Type "/"
Sleep 300ms
Type "label:kind=release"
Sleep 400ms
Enter
Sleep 900ms
Screenshot tapes/out/holotable-s05-label.png
Type "/"
Type "by:aviral/commander"
Enter
Sleep 900ms
Screenshot tapes/out/holotable-s05-label-author.png
Escape
Sleep 500ms

# Switch to the commander profile: its unread counts and inbox follow.
Type "ga"
Sleep 400ms
Type "commander"
Sleep 600ms
Screenshot tapes/out/holotable-s05-profile.png
Enter
Sleep 1200ms
Type "gi"
Sleep 900ms
Screenshot tapes/out/holotable-s05-commander-inbox.png

# Yank the selected message's mission read command (OSC 52).
Type " yc"
Sleep 700ms
Screenshot tapes/out/holotable-s05-yank.png
Ctrl+C
Wait+Screen@10s /S05-clean-exit/
Sleep 500ms
