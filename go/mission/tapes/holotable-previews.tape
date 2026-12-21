Output tapes/out/holotable-previews.gif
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
Type `mkdir -p tapes/out; bin=${MISSION_BIN:-$PWD/tapes/out/mission}; { [ -n "$MISSION_BIN" ] || go build -o "$bin" ./cmd/mission; } && echo setup-$((40+2))`
Enter
Wait+Screen@180s /setup-42/
Type `png=$PWD/tapes/drive/sunset.png; sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/fx; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config MISSION_UNFURL_FIXTURES=$sandbox/fx`
Enter
Type `cd $sandbox/state && cp $png sunset.png && cp $png dawn.png && cp $png noon.png && cp $png $sandbox/fx/sunset.png; printf 'package main\n\nimport "fmt"\n\nfunc main() {\n\tfmt.Println("holotable")\n}\n' >main.go; cd - >/dev/null`
Enter
Type `cd $sandbox/fx && printf '%s' '{"GET https://img.example/sunset.png": "sunset.png", "GET https://api.github.com/repos/aviralmansingka/dotfiles/issues/775": "issue.json", "GET https://api.github.com/repos/aviralmansingka/dotfiles/pulls/775": "pull.json", "GET https://api.github.com/repos/aviralmansingka/dotfiles/commits/c0ffee/check-runs": "checks.json", "GET https://api.github.com/repos/aviralmansingka/dotfiles/pulls/775/reviews": "reviews.json"}' >routes.json; cd - >/dev/null`
Enter
Type `cd $sandbox/fx && printf '%s' '{"title": "holotable: view attachments and unfurl links", "state": "open", "user": {"login": "aviral"}, "pull_request": {}}' >issue.json && printf '%s' '{"merged": false, "draft": false, "head": {"sha": "c0ffee"}}' >pull.json && printf '%s' '{"check_runs": [{"status": "completed", "conclusion": "success"}]}' >checks.json && printf '%s' '[{"user": {"login": "ana"}, "state": "APPROVED"}]' >reviews.json; cd - >/dev/null`
Enter
Type `v=$MISSION_STATE; mission post general "golden hour" --attach $v/sunset.png --as commander >/dev/null; mission post general "review https://github.com/aviralmansingka/dotfiles/pull/775" --as captain-demo >/dev/null; mission post general "same sky https://img.example/sunset.png" --as commander >/dev/null`
Enter
Type `mission post general "three skies" --attach $v/dawn.png --attach $v/noon.png --attach $v/sunset.png --as commander >/dev/null; mission post general "the fix" --attach $v/main.go --as captain-demo >/dev/null; PS1='$ '; clear`
Enter
Sleep 1s
Show

Type "mission holotable"
Sleep 300ms
Enter
Wait+Screen@15s /Message #general/
Sleep 500ms
Enter
Sleep 1500ms
Screenshot tapes/out/holotable-previews-channel.png
Sleep 1s

Type "G"
Sleep 1200ms
Screenshot tapes/out/holotable-previews-grid.png
Sleep 1s

Type "k"
Sleep 500ms
Enter
Sleep 1s
Screenshot tapes/out/holotable-previews-enter.png
Sleep 1s
Type "3"
Sleep 1500ms
Screenshot tapes/out/holotable-previews-viewer.png
Sleep 1500ms
Type "q"
Sleep 800ms

Type "j"
Sleep 400ms
Type "gv"
Sleep 1500ms
Screenshot tapes/out/holotable-previews-code.png
Sleep 1500ms
Type "q"
Sleep 800ms
Type "q"
Sleep 500ms

Hide
Type `cd /; rm -rf $sandbox`
Enter
