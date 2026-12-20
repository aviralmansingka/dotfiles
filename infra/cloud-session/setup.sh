#!/usr/bin/env bash
set -euo pipefail

repo_url=https://github.com/aviralmansingka/dotfiles
src_cache="${MISSION_SETUP_SRC:-/opt/mission-src/dotfiles}"
bin_dir="${MISSION_SETUP_BIN_DIR:-/usr/local/bin}"
export PATH="$PATH:/usr/local/go/bin:/usr/lib/go/bin"
export GOTOOLCHAIN=auto

if [ -d dotfiles/go/mission ]; then
  src="$(cd dotfiles && pwd)"
elif [ -d go/mission ] && [ -d agents/.agents/skills/missions ]; then
  src="$(pwd)"
else
  src="$src_cache"
  if [ -d "$src/.git" ]; then
    git -C "$src" fetch --depth 1 origin HEAD
    git -C "$src" reset --hard FETCH_HEAD
  else
    mkdir -p "$(dirname "$src")"
    git clone --depth 1 "$repo_url" "$src"
  fi
fi

if ! command -v go >/dev/null 2>&1; then
  apt-get update -qq
  apt-get install -y -qq golang-go
fi

build="$(mktemp -d)"
trap 'rm -rf "$build"' EXIT
(cd "$src/go/mission" && go build -trimpath -o "$build/mission" ./cmd/mission)
install -m 0755 "$build/mission" "$bin_dir/mission"

skills="${HOME:-/root}/.claude/skills"
mkdir -p "$skills"
rm -rf "$skills/missions.new"
cp -RL "$src/agents/.agents/skills/missions" "$skills/missions.new"
rm -rf "$skills/missions"
mv "$skills/missions.new" "$skills/missions"

echo "mission-cloud-session: $bin_dir/mission from $src; skill at $skills/missions"
