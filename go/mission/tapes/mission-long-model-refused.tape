Output tapes/out/mission-long-model-refused.gif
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
Env MISSION_HOLOTABLE_MOTION "off"

Hide
Type `mkdir -p tapes/out; go build -o tapes/out/mission ./cmd/mission && go build -o tapes/out/fakegithub ./tapes/fixtures/testdata/fakegithub && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/config/mission $sandbox/repo; ln -s "$PWD/tapes/out/mission" $sandbox/bin/mission; ln -s "$PWD/tapes/out/fakegithub" $sandbox/bin/fakegithub; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config GITHUB_TOKEN=fake; fakegithub -repo acme/app -url-file $sandbox/github.url -refuse "POST issues" >$sandbox/github.log 2>&1 & fake=$!; for i in $(seq 100); do [ -s $sandbox/github.url ] && break; sleep 0.1; done; export MISSION_GITHUB_API_URL=$(cat $sandbox/github.url); git init -q $sandbox/repo`
Enter
Type `cd $sandbox/repo; mission repo add dotfiles --checkout $sandbox/repo --tracker github --github-repo acme/app >/dev/null; mission project add dotfiles --repo dotfiles >/dev/null; printf -- '---\ntitle: Ship the model pick\ngoal: Keep a long model name on the step.\nkind: research\nsteps:\n- title: Save the long model\n  labels: {harness: claude}\n  acceptance: The step keeps its model.\n---\nKeep the long name in the hidden line.\n' >$sandbox/brief.md; mission define dotfiles/long-model --file $sandbox/brief.md >/dev/null; PS1='$ '; clear; echo ready-$((40+2))`
Enter
Wait+Screen@60s /ready-42/
Sleep 500ms
Show

Type "mission holotable"
Enter
Wait+Screen@20s /[?] help|≡/
Sleep 800ms
Type "g"
Sleep 200ms
Type "m"
Wait+Screen@10s /Ship the model pick/
Wait+Screen@10s /Validation Failed/
Sleep 1800ms
Screenshot tapes/out/mission-long-model-refused.png
Sleep 1800ms

Hide
Ctrl+C
Sleep 500ms
Type "clear"
Enter
Sleep 300ms
Show
Type "mission doctor"
Enter
Wait+Screen@20s /Label name invalid/
Sleep 1500ms
Screenshot tapes/out/mission-long-model-refused-doctor.png
Sleep 1500ms
Hide
Type `kill $fake; cd /; rm -rf $sandbox; clear`
Enter
