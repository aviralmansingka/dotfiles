Output tapes/out/mission-github.gif
Require go
Require python3
Require curl
Require jq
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
Type `sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/config/mission $sandbox/api; ln -s "$bin" $sandbox/bin/mission; export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state MISSION_HOLOTABLE_STATE=$sandbox/holotable.json XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config GITHUB_TOKEN=fake GITHUB_API_URL=http://127.0.0.1:18798`
Enter
Type `printf 'interval: 2s\nrepos:\n  - {repo: acme/app, channel: github/app}\nusers: {aviral-gh: aviral}\n' >$sandbox/config/mission/github.yaml; api() { mkdir -p "$(dirname "$sandbox/api$1")"; printf '%s' "$2" >"$sandbox/api$1"; }; now=$(date -u +%FT%TZ); r=/repos/acme/app`
Enter
Type `api $r/issues/index.html '[{"number": 12, "title": "Stream deploy logs to the bus", "body": "Tails the deploy log into #ops so the captain sees it live.", "state": "open", "html_url": "https://github.com/acme/app/pull/12", "user": {"login": "ana"}, "labels": [{"name": "deploy"}], "assignees": [{"login": "aviral-gh"}], "pull_request": {}, "updated_at": "'$now'"}]'`
Enter
Type `api $r/issues/12/comments '[{"id": 1, "body": "Looks close. Can we keep the old endpoint for a week?", "user": {"login": "aviral-gh"}}]'; api $r/pulls/12/index.html '{"number": 12, "merged": false, "head": {"sha": "abc1234"}}'; api $r/pulls/index.html '[{"number": 12, "head": {"sha": "abc1234"}}]'; api $r/pulls/12/reviews '[]'`
Enter
Type `api $r/pulls/12/comments '[{"id": 9, "body": "nit: close the reader on error", "path": "internal/logs/stream.go", "line": 42, "user": {"login": "bo"}}]'; api $r/commits/abc1234/check-runs '{"check_runs": [{"id": 1, "name": "test", "status": "in_progress", "conclusion": "", "html_url": "https://github.com/acme/app/actions/runs/1"}]}'`
Enter
Type `(cd $sandbox/api && exec python3 -m http.server --bind 127.0.0.1 18798 >$sandbox/api.log 2>&1) & api_pid=$!; for i in $(seq 50); do curl -sf -o /dev/null http://127.0.0.1:18798$r/pulls/12/reviews && break; sleep 0.1; done`
Enter
Type `PS1='$ '; clear`
Enter
Sleep 1s
Show

Type `mission github run --once >/dev/null && mission read github/app | jq -c '.data.messages[] | {id, author, text: (.text | split("\n")[0]), labels}'`
Sleep 300ms
Enter
Sleep 4s
Screenshot tapes/out/mission-github-cli.png
Sleep 500ms

Hide
Type `mission github run >$sandbox/github.log 2>&1 & poller=$!; (sleep 10; api $r/pulls/12/reviews '[{"id": 7, "state": "APPROVED", "body": "Ship it once CI is green.", "user": {"login": "bo"}}]'; api $r/commits/abc1234/check-runs '{"check_runs": [{"id": 1, "name": "test", "status": "completed", "conclusion": "failure", "html_url": "https://github.com/acme/app/actions/runs/1"}]}') & clear`
Enter
Sleep 300ms
Type "mission holotable"
Enter
Sleep 300ms
Show
Wait+Screen@15s /Open a channel|Message #/
Sleep 500ms
Ctrl+K
Sleep 500ms
Type "github/app"
Sleep 600ms
Enter
Sleep 1500ms
Screenshot tapes/out/mission-github-root.png
Sleep 800ms
Enter
Sleep 1500ms
Screenshot tapes/out/mission-github-thread.png
Wait+Screen@30s /approved: Ship it/
Sleep 2500ms
Type "G"
Wait+Screen@15s /CI failed/
Sleep 2s
Screenshot tapes/out/mission-github-ci.png
Sleep 2s

Hide
Ctrl+C
Sleep 500ms
Type `kill $poller $api_pid; cd /; rm -rf $sandbox; clear`
Enter
