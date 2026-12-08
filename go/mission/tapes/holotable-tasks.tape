# Holotable tasks and activity: the Vercel board's task view over mission
# steps, from the prototype's demo task source, and board's activity feed.
# Render from go/mission:  vhs tapes/holotable-tasks.tape
#
# The demo task source changes a step on its own every
# MISSION_DEMO_TASK_EVERY: first ledger-to-bus S01 is claimed, then
# bus-store S03 completes, which this tape watches in the task card.
Output tapes/out/holotable-tasks.gif

Require go

Set Shell "bash"
Set FontSize 14
Set Width 1492
Set Height 856
Set Padding 10
Set Theme "GruvboxDark"
Set TypingSpeed 60ms

Env USER "aviral"
Env MISSION_ACTOR ""
Env MISSION_DEMO_TASK_EVERY "15s"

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

# g t goes to tasks: the open tab, oldest first. Each row is board's five
# columns: state, the step and its title with labels, the one fact for its
# state (a holder's lease counts down each second), the channel, and age.
Type "gt"
Sleep 2500ms
Screenshot tapes/out/holotable-tasks-list.png

# The state tabs: l steps through them, 1-9 picks one.
Type "l"
Sleep 900ms
Type "l"
Sleep 900ms
Type "l"
Sleep 900ms
Type "l"
Sleep 900ms
Type "7"
Sleep 900ms
Type "9"
Sleep 1200ms

# / filters with tokens; each becomes a chip on the tabs row.
Type "/"
Sleep 400ms
Type "channel:bus-store"
Sleep 500ms
Enter
Sleep 1500ms

# enter opens the task card on the claimed step: holder and countdown,
# owner and needs, board's actions (stubbed in the prototype), and the
# event history.
Type "jj"
Sleep 600ms
Enter
Sleep 2500ms
Screenshot tapes/out/holotable-tasks-detail.png
# An action board offers here (a assign…) says it is a prototype stub.
Type "a"
Sleep 1500ms

# The source completes S03 with no key press: the card, the row and the
# history change in place, and the selection stays.
Wait+Screen@40s /result/
Sleep 2500ms

# o opens the step's thread in its channel.
Type "o"
Sleep 2500ms

# g a goes to activity: every channel, oldest at the top, following the
# bottom; "in #ch" or "replied in #ch" on each header.
Type "ga"
Sleep 2000ms
Screenshot tapes/out/holotable-tasks-activity.png
Type "kk"
Sleep 700ms
Enter
Sleep 2500ms
Type "q"
Sleep 600ms
Type "q"
Sleep 800ms
