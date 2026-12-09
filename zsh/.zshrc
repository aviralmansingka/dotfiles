if [[ -n $NVIM ]]; then
  unset zle_bracketed_paste
fi

vim() {
  if [ -n "$TMUX" ]; then
    local session=$(tmux display-message -p '#S')
    local window=$(tmux display-message -p '#W')
    local sock="/tmp/nvim-${session}-${window}.sock"
    [ -S "$sock" ] && rm -f "$sock"
    nvim --listen "$sock" "$@"
  else
    nvim "$@"
  fi
}

osc52-copy() {
  local text
  if (( $# > 0 )); then
    text="${*}"
  else
    text="$(cat)"
  fi

  text=${text//$'\r'/}
  text=${text//$'\n'/}
  if [[ -z "$text" ]]; then
    echo "Usage: osc52-copy '<text>' or pipe text into stdin"
    return 1
  fi

  local b64
  b64=$(printf '%s' "$text" | base64 | tr -d '\n')
  printf '\033]52;c;%s\007' "$b64"
}

[[ -z "$TMUX" && -z "$REX_SESSION" ]] && export TERM="xterm-256color"

if [ -s "$HOME/.bun/_bun" ]; then source "$HOME/.bun/_bun"; fi
