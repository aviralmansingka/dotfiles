set -euo pipefail
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
stage=${STAGE:?}
mkdir -p "$stage"/{bin,home,state,config/mission,gh}
[ -n "${MISSION_BIN:-}" ] && cp "$MISSION_BIN" "$stage/bin/mission" || (cd "$root" && go build -o "$stage/bin/mission" ./cmd/mission)
(cd "$root" && go build -o "$stage/bin/fakegithub" ./tapes/fixtures/testdata/fakegithub)

cat >"$stage/bin/gh" <<'EOF'
#!/bin/sh
case "$*" in
*"--method POST"*) cat >/dev/null
	echo '{"html_url":"https://github.com/acme/app/pull/7","number":7,"state":"open","head":{"sha":"x"}}' | tee "$STAGE/gh/pull.json" ;;
*) [ -e "$STAGE/gh/pull.json" ] && echo "[$(cat "$STAGE/gh/pull.json")]" || echo '[]' ;;
esac
EOF
chmod +x "$stage/bin/gh"

cat >"$stage/bin/rex" <<'EOF'
#!/bin/sh
case "$1" in version|--version) echo fake-rex; exit 0 ;; esac
block='{"block_id":"block:captain","label":"captain"}'
case "$3" in
session.list) echo '{"sessions":[{"label":"app","session_id":"session:app"}]}' ;;
session.view) [ -e "$STAGE/seated" ] && echo '{"windows":[{"label":"captain adopt","window_id":"window:captain","layers":[{"kind":"tiled","blocks":['"$block"']}]}]}' || echo '{"windows":[]}' ;;
session.new_window)
	touch "$STAGE/seated"
	line=$(printf '%s' "$4" | jq -r '.layout.block.options.command[3]')
	REX_BLOCK=block:captain setsid sh -c "$line" >"$STAGE/captain.log" 2>&1 </dev/null &
	echo '{"window_id":"window:captain","block_ids":["block:captain"]}' ;;
target.resolve) [ -e "$STAGE/seated" ] && echo '{"results":[{"status":"resolved","target":{"session_id":"session:app","window_id":"window:captain","block_id":"block:captain"}}]}' || echo '{"results":[]}' ;;
*) echo '{}' ;;
esac
EOF

cat >"$stage/bin/pi" <<'EOF'
#!/bin/sh
mkdir -p "$MISSION_CHECKUPS"
echo idle >"$MISSION_CHECKUPS/turn"
while :; do
	if [ -e "$MISSION_CHECKUPS/check.json" ]; then
		echo busy >"$MISSION_CHECKUPS/turn"
		mv "$MISSION_CHECKUPS/check.json" "$STAGE/check-$(date +%s).json"
		sleep 4
		if git -C "$STAGE/origin/acme/app.git" cat-file -e main:index.conf 2>/dev/null; then
			mission unpark "$MISSION_HANDLE" --note "Timed check: the new index is on main already, so I am going on." >/dev/null
		else
			mission checked "$MISSION_HANDLE" --note "The pull request is still open." >/dev/null
		fi
		echo idle >"$MISSION_CHECKUPS/turn"
	fi
	sleep 1
done
EOF
chmod +x "$stage/bin/rex" "$stage/bin/pi"

cat >"$stage/env" <<EOF
export STAGE=$stage PATH=$stage/bin:\$PATH USER=aviral MISSION_ACTOR= MISSION_BUS=$stage/bus.db MISSION_STATE=$stage/state
export MISSION_HOLOTABLE_STATE=$stage/holotable.json XDG_STATE_HOME=$stage/state XDG_CONFIG_HOME=$stage/config GITHUB_TOKEN=fake HOME=$stage/home
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
unset MISSION_HANDLE MISSION_RUN MISSION_ATTEMPT MISSION_STEP MISSION_BRIEF MISSION_ARTIFACT MISSION_USER MISSION_BIN
EOF
. "$stage/env"
rm -f "$stage/github.url"
nohup fakegithub -repo acme/app -url-file "$stage/github.url" -pulls-file "$stage/pull" >"$stage/github.log" 2>&1 &
echo $! >"$stage/fake.pid"
while [ ! -s "$stage/github.url" ]; do sleep 0.1; done
echo "export MISSION_GITHUB_API_URL=$(cat "$stage/github.url")" >>"$stage/env"
. "$stage/env"

git init -q --bare -b main "$stage/origin/acme/app.git"
git clone -q "$stage/origin/acme/app.git" "$stage/app" 2>/dev/null
cd "$stage/app"
git checkout -q -b main
echo 'limit = 10' >search.conf
git add . && git commit -qm seed && git push -q origin main
mission repo add app --checkout "$stage/app" --tracker none >/dev/null

brief() {
	printf -- '---\ntitle: %s\ngoal: %s\nkind: %s\nsteps:\n- title: %s\n  acceptance: It works.\n  checks: ["cmd:true"]\n---\nBrief.\n' "$2" "$3" "$4" "$5" >"$stage/$1.md"
	mission define "app/$1" --file "$stage/$1.md" --as general >/dev/null
}
pull() { echo "$1" >"$stage/pull"; sleep 0.4; mission tracker sync --once >/dev/null; }
finish() {
	printf '# Outcome\n\nDone.\n\n# Summary\n\n%s\n\n# Changes\n\n- search.conf\n\n# Evidence\n\n- `git log`\n' "$3" >"$stage/result.md"
	(cd "$1" && git commit -qam "$3" && mission --as "$4" complete "app/search" "$2" --brief "$stage/result.md" >/dev/null)
}
claim() { mission claim app/search "$1" --as "$2" --json | jq -r '.data.attempt.cwd'; }
