Output tapes/out/holotable-board-s03.gif
Require go
Set Shell "bash"
Set FontSize 14
Set Width 1492
Set Height 856
Set Padding 10
Set Theme "GruvboxDark"
Set TypingSpeed 1ms

Hide
Type `sandbox=$(mktemp -d) || exit 1; trap 'rm -rf -- "$sandbox"' EXIT`
Enter
Type `go build -o "$sandbox/mission" ./cmd/mission && clear && echo S03-''built`
Enter
Wait+Screen@120s /S03-built/
Type `mission() { env -i HOME="$sandbox" USER=aviral PATH="$sandbox:$PATH" TERM="$TERM" COLORTERM=truecolor MISSION_BUS="$sandbox/bus.db" MISSION_VAULT="$sandbox/vault" MISSION_HOLOTABLE_STATE="$sandbox/state.json" "$sandbox/mission" "$@"; }`
Enter
Type `mission demo --vault "$sandbox/vault" >/dev/null && clear && echo S03-''seeded`
Enter
Wait+Screen@10s /S03-seeded/
Type "mission holotable"
Enter
Wait+Screen@10s /Board/
Set TypingSpeed 60ms
Show
Type "gb"
Wait+Screen@10s /lifecycle-hooks/
Enter
Wait+Screen@10s /instructions/
Sleep 1s
Screenshot tapes/out/holotable-board-s03-detail.png
Type "?"
Wait+Screen@10s /restart the step/
Sleep 1s
Type "?R"
Type "Inspect the check log"
Sleep 1s
Escape
Type "x"
Wait+Screen@10s /mission stop/
Wait+Screen@10s /stopped/
Sleep 1s
Screenshot tapes/out/holotable-board-s03-command.png
Type "qq"
Hide
Set TypingSpeed 1ms
Type `rm -rf -- "$sandbox" && trap - EXIT && echo S03-''clean`
Enter
Wait+Screen@10s /S03-clean/
