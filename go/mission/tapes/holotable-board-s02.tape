Output tapes/out/holotable-board-s02.gif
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
Type `go build -o "$sandbox/mission" ./cmd/mission && clear && echo S02-''built`
Enter
Wait+Screen@120s /S02-built/
Type `mission() { env -i HOME="$sandbox" USER=aviral TERM="$TERM" COLORTERM=truecolor MISSION_BUS="$sandbox/bus.db" MISSION_VAULT="$sandbox/vault" MISSION_HOLOTABLE_STATE="$sandbox/state.json" "$sandbox/mission" "$@"; }`
Enter
Type `mission demo --vault "$sandbox/vault" >/dev/null && clear && echo S02-''seeded`
Enter
Wait+Screen@10s /S02-seeded/
Type "mission holotable"
Enter
Wait+Screen@10s /Board/
Set TypingSpeed 60ms
Show
Type "gb"
Wait+Screen@10s /worktree-ownership/
Sleep 1500ms
Screenshot tapes/out/holotable-board-s02-live.png
Type "/group:blocked"
Enter
Wait+Screen@10s /group blocked/
Wait+Screen@10s /lifecycle-hooks/
Sleep 1500ms
Screenshot tapes/out/holotable-board-s02-blocked.png
Type "q"
Hide
Set TypingSpeed 1ms
Type `rm -rf -- "$sandbox" && trap - EXIT && echo S02-''clean`
Enter
Wait+Screen@10s /S02-clean/
