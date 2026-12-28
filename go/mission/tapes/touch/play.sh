#!/usr/bin/env bash
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
export TOUCH_TMUX=$sandbox/touch.sock
install -m 755 "$here/rex" "$sandbox/bin/rex"
export LC_ALL=C.UTF-8
t() { tmux -u -S "$TOUCH_TMUX" -f /dev/null "$@"; }
t new-session -d -s holo -x 50 -y 31 -- env REX_BLOCK=block:1 REX_SESSION=session:1 ${HOLO_ENV:-} mission holotable ${HOLO_DEMO:+--demo}
t set -g mouse off \; set -g status-style 'bg=colour237,fg=colour223' \; set -g window-status-format '' \; set -g window-status-current-format '' \
	\; set -g status-left-length 34 \; set -g status-right-length 20 \; set -g @finger '' \; set -g @keyboard ' keyboard away ' \
	\; set -g status-left ' #{@finger}' \; set -g status-right '#{E:@keyboard}' \; set -g status-interval 1 \; set -g default-terminal tmux-256color \; set -ga terminal-overrides ',*:Tc'
(python3 "$here/finger.py" "$here/$1.json" >"$sandbox/finger.log" 2>&1; echo "exit $?" >>"$sandbox/finger.log"; sleep 1.5; t kill-server) &
t attach -t holo || true
wait || true
clear
tail -30 "$sandbox/finger.log"
