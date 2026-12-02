#!/usr/bin/env bash
# nvim-open.sh — open vim for a workspace in the terminal you are already in.
#
# Usage:
#   nvim-open.sh [cwd] [file1] [file2] ...
#   nvim-open.sh /path/to/cwd           # open vim at cwd
#   nvim-open.sh /path/to/cwd file.ts   # open file in vim
#
# Placement is automatic only where this script can drive the surface: a Rex
# block splits beside the caller, a tmux pane splits to the right, and any
# other terminal gets the command to run. The editor always starts with an
# `--listen` RPC socket, so focus-buffer and nvimr can drive it.
set -euo pipefail

CWD="${1:-$(pwd)}"
shift || true
FILES=("$@")

# Add common nvim installation paths that may not be on PATH
# (homebrew on Linux/macOS; the profile installs nvim itself).
if ! command -v nvim >/dev/null 2>&1; then
	for _p in \
		"/home/linuxbrew/.linuxbrew/bin" \
		"/opt/homebrew/bin"; do
		[[ -d "$_p" ]] && PATH="$_p:$PATH"
	done
	unset _p
fi

# ── Launch provenance log ──────────────────────────────────────
# Every launch appends one attributable line (space-separated
# key=value pairs) to ~/.cache/pi/nvim-open-launches.log —
# PI_NVIM_LAUNCH_LOG overrides the path. Mirrors buildLaunchLogLine
# in the nvim-open extension. Best-effort only: a write failure must
# never fail or delay the launch, so the whole body runs inside a
# swallowed group.

# Quote a value that would break key=value token scanning: empty, or
# containing whitespace, quotes, backslash, or '='.
log_quote() {
	local value="$1"
	case "$value" in
		"" | *[[:space:]\"\'\\=]*)
			local escaped="${value//\'/\'\\\'\'}"
			printf "'%s'" "$escaped"
			;;
		*)
			printf '%s' "$value"
			;;
	esac
}

# $1 outcome, $2 pane/block (split/failed only, default -), $3 socket (default -).
log_launch() {
	{
		local outcome="$1" pane="${2:--}" socket="${3:--}" line log_path
		log_path="${PI_NVIM_LAUNCH_LOG:-$HOME/.cache/pi/nvim-open-launches.log}"
		line="ts=$(date -u +%Y-%m-%dT%H:%M:%SZ) pid=$$ route=script"
		line="$line session=$(log_quote "${PI_SUBAGENT_SESSION:-${PI_SESSION_FILE:--}}")"
		line="$line subagent=$(log_quote "${PI_SUBAGENT_NAME:--}")"
		line="$line callerPane=$(log_quote "${REX_BLOCK:--}")"
		line="$line cwd=$(log_quote "$CWD")"
		line="$line outcome=$outcome"
		if [[ "$outcome" == "split" || "$outcome" == "failed" ]]; then
			line="$line pane=$(log_quote "$pane") socket=$(log_quote "$socket")"
		fi
		line="$line files=${#FILES[@]}"
		mkdir -p "$(dirname "$log_path")" 2>/dev/null || true
		printf '%s\n' "$line" >>"$log_path"
	} 2>/dev/null || true
}

# Check for vim or nvim before doing anything else.
# If neither is installed, fail fast with a useful fallback.
if ! command -v vim >/dev/null 2>&1 && ! command -v nvim >/dev/null 2>&1; then
	echo "Error: neither vim nor nvim is installed on this host." >&2
	echo "Fallback: use 'less <file>' for read-only viewing or 'vi -R <file>' for vi." >&2
	echo "Files requested: ${FILES[*]:-$CWD}" >&2
	log_launch failed
	exit 1
fi

# Pick whichever editor is available (prefer nvim, fall back to vim).
EDITOR_CMD="vim"
if command -v nvim >/dev/null 2>&1; then
	EDITOR_CMD="nvim"
fi

# ── Dotfiles worktree config detection ──────────────────────────────
# When the cwd is inside a dotfiles checkout (or a git worktree of it),
# detect the local nvim config and use it instead of ~/.config/nvim.
# The signal is a `nvim/.config/nvim/init.lua` file in a parent dir.
DOTFILES_XDG_CONFIG_HOME=""
detect_dotfiles_config() {
	local dir="$CWD"
	# Walk up the directory tree (max 20 levels to avoid infinite loops).
	for _ in $(seq 1 20); do
		if [[ -f "$dir/nvim/.config/nvim/init.lua" ]]; then
			DOTFILES_XDG_CONFIG_HOME="$dir/nvim/.config"
			return 0
		fi
		[[ "$dir" == "/" ]] && return 1
		dir=$(dirname "$dir")
	done
	return 1
}
if detect_dotfiles_config; then
	echo "Dotfiles config detected: $DOTFILES_XDG_CONFIG_HOME/nvim/init.lua"
fi

# Build the env prefix for launching nvim with the worktree config.
ENV_PREFIX=()
if [[ -n "$DOTFILES_XDG_CONFIG_HOME" ]]; then
	ENV_PREFIX=(env "XDG_CONFIG_HOME=$DOTFILES_XDG_CONFIG_HOME")
fi

# ── RPC socket ───────────────────────────────────────────────────────
# The socket matches nvimr's discovery glob: ${TMPDIR}nvim.<user>/<dir>/nvim.*.0
SOCK_DIR="${TMPDIR:-/tmp}/nvim.${USER:-$(id -un 2>/dev/null || echo user)}/pi-open"
mkdir -p "$SOCK_DIR"
SOCKET="$SOCK_DIR/nvim.$$.0"
rm -f "$SOCKET"

NVIM_LINE="$(
	{
		printf '%q ' "${ENV_PREFIX[@]}" "$EDITOR_CMD" --listen "$SOCKET"
		for f in "${FILES[@]}"; do printf '%q ' "$f"; done
	} | sed 's/ $//'
)"

# ── Placement ────────────────────────────────────────────────────────
# Rex: the block beside the caller is the split this session owns. REX_SESSION
# does not survive every way a Rex pane starts, so the block beside any other
# Rex marker identifies the surface.
REX_ANCHOR=""
if [[ -n "${REX_BLOCK:-}" ]]; then
	if [[ -n "${REX_SESSION:-}" || -n "${REX_SERVER:-}" || "${TERM_PROGRAM:-}" == "rex" ]]; then
		REX_ANCHOR="$REX_BLOCK"
	fi
fi

if [[ -n "$REX_ANCHOR" ]] && command -v rex >/dev/null 2>&1; then
	scope=()
	[[ -n "${REX_SESSION:-}" ]] && scope=(-s "$REX_SESSION")
	# Rex runs the `--` remainder as argv, not through a shell, so the line
	# needs an explicit `sh -c`. One call places the block and starts the
	# editor: nothing can race the new block's shell.
	created="$(
		timeout 5 rex split "${scope[@]}" -b "$REX_ANCHOR" \
			--split=right --focus=false --json \
			-- sh -c "cd $(printf '%q' "$CWD") && $NVIM_LINE" 2>/dev/null \
			| python3 -c 'import sys,json;d=json.load(sys.stdin);b=(d.get("block_ids") or [""])[0];print(b or "")' 2>/dev/null || true
	)"
	if [[ -n "$created" ]]; then
		log_launch split "$created" "$SOCKET"
		echo "Launched $EDITOR_CMD in a Rex split beside $REX_ANCHOR at $CWD."
		exit 0
	fi
fi

# tmux: a right split, started in the caller's cwd.
if [[ -n "${TMUX:-}" ]] && command -v tmux >/dev/null 2>&1; then
	if tmux split-window -h -c "$CWD" "$NVIM_LINE" >/dev/null 2>&1; then
		log_launch split - "$SOCKET"
		echo "Launched $EDITOR_CMD in a tmux split at $CWD."
		exit 0
	fi
fi

log_launch failed
echo "Could not place an editor automatically. Run: cd $(printf '%q' "$CWD") && $NVIM_LINE" >&2
exit 1
