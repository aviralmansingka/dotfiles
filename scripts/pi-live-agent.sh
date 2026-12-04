#!/usr/bin/env bash
# Paths: pi/.pi/agent/**
# Run a pi session whose settings, extensions, prompts, and themes are this
# worktree's own files, so /reload picks up every edit without a stow run.
#
#   scripts/pi-live-agent.sh                    # interactive pi on this worktree
#   MISSION_VAULT=~/.pi/live/x/vault scripts/pi-live-agent.sh
#
# The trick is --agent-dir: it moves <agent-dir>/settings.json, extensions/,
# prompts/, themes/, and auth.json to one directory. This script builds that
# directory as symlinks into the worktree, then links credentials and the shared
# npm/agents stores from ~/.pi/agent. Nothing is copied, so an edit in the
# worktree is live after /reload.
set -euo pipefail

repo_root=$(git rev-parse --show-toplevel)
agent_src=$repo_root/pi/.pi/agent
primary=$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")
global=${PI_CODING_AGENT_DIR:-$HOME/.pi/agent}
live_root=${PI_LIVE_ROOT:-$HOME/.pi/live}
live=$live_root/$(basename "$repo_root")

[ -d "$agent_src/extensions" ] || { echo "pi-live-agent: no extensions in $agent_src" >&2; exit 1; }

mkdir -p "$live/sessions"
link() {
  [ -e "$1" ] || return 0
  ln -sfn "$1" "$2"
}

# The worktree owns these: they are what /reload re-reads. settings.json is
# copied, not linked: pi writes its changelog and model bookkeeping back into
# settings.json, and that write must never land in the worktree.
for name in keybindings.json models.json APPEND_SYSTEM.md prompts themes; do
  link "$agent_src/$name" "$live/$name"
done
cp "$agent_src/settings.json" "$live/settings.json"
# Credentials and the shared caches stay global; a worktree never holds a key.
for name in auth.json mcp.json npm agents skills; do
  link "$global/$name" "$live/$name"
done

# Extensions link one at a time. An extension that carries its own node_modules
# comes from the primary checkout: node resolves deps beside the real file, and
# a linked worktree has no node_modules of its own.
if [ -L "$live/extensions" ]; then rm -f "$live/extensions"; elif [ -d "$live/extensions" ]; then rm -rf "$live/extensions"; fi
mkdir -p "$live/extensions"
for src in "$agent_src"/extensions/*; do
  name=$(basename "$src")
  target=$src
  if [ -f "$src/package.json" ] && [ ! -d "$src/node_modules" ] && [ -d "$primary/pi/.pi/agent/extensions/$name/node_modules" ]; then
    target=$primary/pi/.pi/agent/extensions/$name
    echo "pi-live-agent: $name uses the primary checkout copy for its deps"
  fi
  ln -sfn "$target" "$live/extensions/$name"
done

echo "pi-live-agent: agent dir $live"
echo "pi-live-agent: extensions from $agent_src/extensions"
echo "pi-live-agent: /reload re-reads them, then /mission opens the panel"
[ -n "${MISSION_VAULT:-}" ] && echo "pi-live-agent: vault $MISSION_VAULT"

exec pi --agent-dir "$live" --session-dir "$live/sessions" "$@"
