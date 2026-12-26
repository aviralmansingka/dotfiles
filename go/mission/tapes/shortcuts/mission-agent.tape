Output tapes/out/keys-mission-agent.gif
Set Width 1440
Set Height 860
Source tapes/shortcuts/setup.tape

Hide
Type `mkdir -p $sandbox/home; unset REX_BLOCK REX_SESSION; export HOME=$sandbox/home; cd $sandbox/repo; git init -q -b main; git -c user.name=Demo -c user.email=demo@example.invalid -c commit.gpgsign=false commit -q --allow-empty -m base`
Enter
Sleep 300ms
Type `printf '%s\n' '---' 'title: Demo opener' 'kind: implementation' 'goal: Show the selected step agent opener.' 'steps:' '  - id: S01' '    title: First step' '    instructions: Do the thing.' '    acceptance: It is done.' '    checks: ["nonempty-artifact"]' '---' 'Context for the demo.' > $sandbox/brief.md`
Enter
Sleep 300ms
Type `mission repo add demo --checkout $sandbox/repo --tracker none >/dev/null; mission define demo/o-test --file $sandbox/brief.md >/dev/null; mission --as trooper-demo-1 claim demo/o-test S01 >/dev/null`
Enter
Sleep 500ms
Type `clear; mission holotable`
Enter
Wait+Screen@15s /[?] help|≡/
Sleep 500ms
Show
Sleep 1200ms

Type "g"
Sleep 200ms
Type "m"
Wait+Screen@10s /Demo opener/
Sleep 300ms
Enter
Wait+Screen@10s /First step/
Sleep 1200ms
Type "?"
Wait+Screen@10s /open the agent/
Sleep 3000ms
Escape
Sleep 900ms
Type "o"
Wait+Screen@10s /not in Rex · copied: mission open --actor trooper-demo-1/
Sleep 2500ms

Hide
Ctrl+C
Sleep 500ms
Type `cd /; rm -rf $sandbox; clear`
Enter
