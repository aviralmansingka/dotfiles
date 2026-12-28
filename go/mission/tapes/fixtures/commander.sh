sandbox=$(mktemp -d); mkdir -p $sandbox/bin $sandbox/state $sandbox/repo $sandbox/infra; ln -s "$bin" $sandbox/bin/mission
printf '#!/bin/sh\ncase "$*" in *--help*|*--version*) exit 0;; esac\nsleep 30\n' > $sandbox/bin/pi; chmod +x $sandbox/bin/pi
export PATH=$sandbox/bin:$PATH MISSION_BUS=$sandbox/bus.db MISSION_STATE=$sandbox/state XDG_STATE_HOME=$sandbox/state XDG_CONFIG_HOME=$sandbox/config HOME=$sandbox
for d in repo infra; do git -C $sandbox/$d init -q -b main; git -C $sandbox/$d -c user.name=a -c user.email=a@b commit -q --allow-empty -m init; done
cd $sandbox/repo
mission repo add dotfiles --checkout $sandbox/repo --tracker none >/dev/null; mission repo add infra --checkout $sandbox/infra --tracker none >/dev/null
for h in dotfiles/typing-spinner dotfiles/reboot-check infra/reboot-check; do printf -- '---\ntitle: %s\ngoal: Show it.\nkind: research\nsteps:\n- title: Inspect\n---\nBrief\n' "${h#*/}" > $sandbox/b.md; mission define $h --file $sandbox/b.md >/dev/null; done
chat() { mission read "$1" | jq -r '.data.messages[] | "#\(.id) \(.author): \(.text | sub(", session .*jsonl"; ""))"'; }
