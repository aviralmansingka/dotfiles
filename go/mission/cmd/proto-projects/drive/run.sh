#!/usr/bin/env bash
set -e
S=${S:-$(mktemp -d)}
cd /home/user/dotfiles/go/mission && go vet ./cmd/proto-projects && go build -o $S/bin/mission ./cmd/proto-projects
cd /home/user/dotfiles
gen(){ name=$1 size=$2 pref=$3; shift 3; { echo "size $size"; echo "start $name"; echo "sleep 1.5"; i=1; for c in "$@"; do [ $i -gt 1 ] && { echo "key n"; echo "sleep 0.6"; }; echo "capture $pref-$i-$c"; i=$((i+1)); done; echo "key q"; } > $S/drive/$name.drive; }
gen p1 160x45 p1 tree new-project archive-confirm archived landed
gen p1-phone 60x34 p1p phone-drawer phone-archive
gen p2 160x45 p2 list detail bulk-archive new routing
gen p3 160x45 p3 scoped switcher switcher-new import archive-confirm archive-list landed
gen p3-phone 60x34 p3p phone-scoped phone-switcher
gen p4 160x45 p4 list page archive archived-tab new routing
gen p4-phone 60x34 p4p phone-drawer phone-page
gen p5 160x45 p5 list page archive after shown-page shown-list
gen p5-phone 60x40 p5p phone-hidden phone-shown
mkdir -p $S/out
for d in ${@:-p1 p1-phone p2 p3 p3-phone}; do MISSION_BIN=$S/bin/mission scripts/holo-drive -o $S/out $S/drive/$d.drive 2>&1 | tail -1; done
cd $S && NODE_PATH=$(npm root -g) node shot2x.js holo-shot.js out/*.ansi | wc -l
