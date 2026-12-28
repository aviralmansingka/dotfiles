Output tapes/out/mission-commander.gif
Require go
Require jq
Set Shell "bash"
Set FontSize 15
Set Width 1280
Set Height 760
Set Framerate 15
Set Padding 16
Set Theme "GruvboxDark"
Set TypingSpeed 30ms
Env USER "aviral"
Env MISSION_ACTOR ""

Hide
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `cwd=$PWD; . tapes/fixtures/commander.sh; PS1='$ '; clear; echo ready-$((40+3))`
Enter
Wait+Screen@30s /ready-43/
Type "clear"
Enter
Sleep 500ms
Show

Type `mission post commander 'Start the typing-spinner mission.' | jq .data.message.id`
Sleep 300ms
Enter
Sleep 1s
Type `mission --as commander start dotfiles/typing-spinner --source 1 | jq -c '.data | {outcome, captain, duplicate}'`
Sleep 300ms
Enter
Sleep 2s
Type `mission --as commander start dotfiles/typing-spinner --source 1 | jq -c '.data | {outcome, captain, duplicate}'`
Sleep 300ms
Enter
Sleep 2s
Type `mission post commander 'Start the reboot-check mission.' | jq .data.message.id`
Sleep 300ms
Enter
Sleep 1s
Type `mission --as commander start reboot-check --source 4 | jq -r .error.message`
Sleep 300ms
Enter
Sleep 2500ms
Type `mission post commander 'Ask the typing-spinner captain for an update.' | jq .data.message.id`
Sleep 300ms
Enter
Sleep 1s
Type `mission --as commander delegate --source 6 --mission dotfiles/typing-spinner | jq -c '.data | {target, delivery, duplicate}'`
Sleep 300ms
Enter
Sleep 2s
Type `mission --as commander delegate --source 6 --mission dotfiles/typing-spinner | jq -c '.data | {target, delivery, duplicate}'`
Sleep 300ms
Enter
Sleep 2s
Type `clear; chat commander; echo; chat m/dotfiles/typing-spinner`
Sleep 300ms
Enter
Sleep 3s
Screenshot tapes/out/mission-commander.png
Sleep 3s

Hide
Type `cd /; rm -rf $sandbox; clear`
Enter
Sleep 500ms
