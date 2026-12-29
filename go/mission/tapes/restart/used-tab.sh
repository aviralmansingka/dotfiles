#!/usr/bin/env bash
# Paths: a project whose commander tab came back as a shell with somebody's notes open in it, for used-tab.tape.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
box=${1:?a sandbox folder}
bin=${2:?the mission binary}
mkdir -p "$box"/{bin,state,config}
ln -s "$bin" "$box/bin/mission"
cp "$here/rex" "$box/bin/rex"
cat >"$box/bin/pi" <<'PI'
#!/usr/bin/env bash
case "$*" in *--help* | *--version*) exit 0 ;; esac
clear
echo "Cody is here"
while sleep 0.2; do
	for letter in "$MISSION_SPOOL"/*.json; do
		[ -e "$letter" ] || continue
		id=$(jq .message.id "$letter")
		echo "picked up: $(jq -r .message.text "$letter")"
		rm "$letter"
		mission reply "$id" "Two are going: sign in by code, and the getting started guide." >/dev/null
	done
done
PI
chmod +x "$box"/bin/*
export HOME=$box USER=aviral SHELL=/bin/bash REX_TMUX=$box/tmux PATH=$box/bin:$PATH PS1='$ '
export MISSION_BUS=$box/bus.db MISSION_STATE=$box/state XDG_STATE_HOME=$box/state XDG_CONFIG_HOME=$box/config MISSION_ACTOR=
printf 'export PATH=%q PS1="$ "\n' "$PATH" >"$box/.bashrc"
cp "$box/.bashrc" "$box/.bash_profile"
printf 'My own notes\n\nI opened these in the tab\nCody had before the reboot.\n' >"$box/notes.txt"
git init -q "$box/repo"
git -C "$box/repo" -c user.name=a -c user.email=a@b -c commit.gpgsign=false commit -q --allow-empty -m init
mission repo add shop --checkout "$box/repo" --tracker none >/dev/null
mission project add shop --repo shop >/dev/null
MISSION_ACTOR=commander mission actors register >/dev/null
mission dispatch --once >/dev/null 2>&1 || true
cd "$box/repo"
t() { tmux -S "$REX_TMUX" -f /dev/null "$@"; }
t new-session -d -s shop -n me -x 100 -y 24
t set -g status-style 'bg=#3c3836,fg=#ebdbb2'
t set -g window-status-current-style 'bg=#fabd2f,fg=#282828'
t set -g status-left ' tabs: '
t set -g status-right ''
t set -g window-status-format ' #W '
t set -g window-status-current-format ' #W '
t set -g allow-rename off
t set -g automatic-rename off
t new-window -d -t shop -n commander
t send-keys -t shop:commander "less $box/notes.txt" Enter
sleep 1
