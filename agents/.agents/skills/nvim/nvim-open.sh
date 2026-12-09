#!/usr/bin/env bash
set -euo pipefail

CWD="${1:-$(pwd)}"
shift || true
FILES=("$@")

if ! command -v nvim >/dev/null 2>&1; then
	for _p in \
		"/home/linuxbrew/.linuxbrew/bin" \
		"/opt/homebrew/bin"; do
		[[ -d "$_p" ]] && PATH="$_p:$PATH"
	done
	unset _p
fi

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

if ! command -v vim >/dev/null 2>&1 && ! command -v nvim >/dev/null 2>&1; then
	echo "Error: neither vim nor nvim is installed on this host." >&2
	echo "Fallback: use 'less <file>' for read-only viewing or 'vi -R <file>' for vi." >&2
	echo "Files requested: ${FILES[*]:-$CWD}" >&2
	log_launch failed
	exit 1
fi

EDITOR_CMD="vim"
if command -v nvim >/dev/null 2>&1; then
	EDITOR_CMD="nvim"
fi

DOTFILES_XDG_CONFIG_HOME=""
detect_dotfiles_config() {
	local dir="$CWD"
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

ENV_PREFIX=()
if [[ -n "$DOTFILES_XDG_CONFIG_HOME" ]]; then
	ENV_PREFIX=(env "XDG_CONFIG_HOME=$DOTFILES_XDG_CONFIG_HOME")
fi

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

REX_ANCHOR=""
if [[ -n "${REX_BLOCK:-}" ]]; then
	if [[ -n "${REX_SESSION:-}" || -n "${REX_SERVER:-}" || "${TERM_PROGRAM:-}" == "rex" ]]; then
		REX_ANCHOR="$REX_BLOCK"
	fi
fi

if [[ -n "$REX_ANCHOR" ]] && command -v rex >/dev/null 2>&1; then
	scope=()
	[[ -n "${REX_SESSION:-}" ]] && scope=(-s "$REX_SESSION")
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
