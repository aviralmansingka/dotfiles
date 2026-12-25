Output mission-headless-claude.gif
Require ssh
Set Shell "bash"
Set FontSize 17
Set Width 1280
Set Height 800
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 35ms
Env COLORTERM "truecolor"

Hide
Type `ssh -t homelab bash --norc`
Enter
Sleep 4s
Type `cd ~/tmp-882 && . ./env.sh && NAME=proof2 && export PATH=$S/bin-fix:$S/stubs:$PATH && ./tape-setup.sh $NAME && cd worktrees/$NAME/mission-hello && (setsid $S/watch-argv.sh $PWD $S/tape.argv >/dev/null 2>&1 &)  && PS1='$ ' && clear && echo setup-$((40+2))`
Enter
Wait+Screen@30s /setup-42/
Type "clear"
Enter
Show

Type "# A real Claude trooper, headless, with the fixed mission binary"
Enter
Type "mission steps proof2/hello"
Sleep 300ms
Enter
Sleep 2s
Type "mission --as captain-hello run proof2/hello S01 --headless | tail -4; echo exit ${PIPESTATUS[0]}"
Sleep 400ms
Enter
Wait+Screen@90s /exit [0-9]/
Sleep 3s
Type "clear"
Enter
Type "cat ~/tmp-882/tape.argv   # read from /proc while it ran"
Sleep 300ms
Enter
Sleep 2500ms
Type "mission steps proof2/hello"
Sleep 300ms
Enter
Sleep 2500ms
Type "git reflog | grep commit:   # the step commit, then its squash merge"
Sleep 300ms
Enter
Sleep 2s
Type "git log --oneline --stat -1 mission/hello"
Sleep 300ms
Enter
Sleep 2s
Type "git show mission/hello:notes/hello.md"
Sleep 300ms
Enter
Sleep 4s
Screenshot mission-headless-claude.png
Sleep 1s
Hide
Type "exit"
Enter
Sleep 1s
