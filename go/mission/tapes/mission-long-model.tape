Output tapes/out/mission-long-model.gif
Require go
Require curl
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
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/config/mission $sandbox/repo; ln -s "$PWD/tapes/out/mission" $sandbox/bin/mission; ln -s "$PWD/tapes/out/fakegithub" $sandbox/bin/fakegithub; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config GITHUB_TOKEN=fake MISSION_MODELS='claude=example-vendor-very-long-model-name-number-01-extra'; fakegithub -repo acme/app -url-file $sandbox/github.url >$sandbox/github.log 2>&1 & fake=$!; for i in $(seq 100); do [ -s $sandbox/github.url ] && break; sleep 0.1; done; export MISSION_GITHUB_API_URL=$(cat $sandbox/github.url); git init -q $sandbox/repo`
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
Sleep 1800ms
Screenshot tapes/out/mission-long-model-board.png
Sleep 800ms

Type "l"
Sleep 500ms
Enter
Wait+Screen@10s /RUNS ON/
Sleep 1200ms
Type "m"
Wait+Screen@10s /writes the step's harness/
Sleep 1200ms
Type "j"
Wait+Screen@10s /example-vendor-very-long/
Sleep 1200ms
Screenshot tapes/out/mission-long-model-pick.png
Sleep 600ms
Enter
Wait+Screen@10s /claude · example-vendor-very-long-model-name-number-01-extra/
Sleep 2200ms
Screenshot tapes/out/mission-long-model-saved.png
Sleep 1200ms
Escape
Wait+Screen@10s /Ship the model pick/
Wait+Screen@10s /example-vendor-very-long/
Sleep 2200ms
Screenshot tapes/out/mission-long-model-board-after.png
Sleep 2000ms

Hide
Ctrl+C
Sleep 500ms
Type `kill $fake; cd /; rm -rf $sandbox; clear`
Enter
