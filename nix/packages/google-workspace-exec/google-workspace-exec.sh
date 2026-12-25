umask 077

me="google-workspace-exec"
if [ "$#" -lt 2 ] || [ "$1" != "--" ]; then
  echo "usage: $me -- COMMAND [ARGS...]" >&2
  exit 64
fi
shift

export BAO_EXEC_ADDR="${BAO_EXEC_ADDR:-@ADDR@}"
export BAO_EXEC_CREDENTIAL_FILE="${GOOGLE_WORKSPACE_APPROLE:-$HOME/.config/openbao/google-workspace-approle.json}"
renew_every="${GOOGLE_WORKSPACE_RENEW_SECONDS:-2700}"

dir="$(mktemp -d "${XDG_RUNTIME_DIR:-${TMPDIR:-/tmp}}/google-workspace.XXXXXXXX")"
child=""
renewer=""
# shellcheck disable=SC2329
cleanup() {
  if [ -n "$renewer" ]; then kill "$renewer" 2>/dev/null || true; fi
  rm -rf -- "$dir"
}
trap cleanup EXIT
# shellcheck disable=SC2329
stop() {
  if [ -n "$child" ]; then kill -TERM "$child" 2>/dev/null || true; fi
  exit "$1"
}
trap 'stop 129' HUP
trap 'stop 130' INT
trap 'stop 143' TERM

mint() { bao-exec google-workspace -- google-workspace-mint "$dir"; }

if ! mint; then
  echo "$me: no short-lived Google token; not running $1" >&2
  exit 1
fi

renew() {
  local next=$((SECONDS + renew_every))
  while sleep 5 2>/dev/null; do
    if ! kill -0 "$$" 2>/dev/null; then
      rm -rf -- "$dir"
      return
    fi
    if [ "$SECONDS" -ge "$next" ]; then
      if mint; then next=$((SECONDS + renew_every)); else next=$((SECONDS + 60)); fi
    fi
  done
}
renew </dev/null >/dev/null &
renewer=$!

export WORKSPACE_MCP_CREDENTIALS_DIR="$dir"
USER_GOOGLE_EMAIL="$(<"$dir/default-account")"
export USER_GOOGLE_EMAIL
exec 3<&0
env -u BAO_EXEC_ADDR -u BAO_EXEC_CREDENTIAL_FILE -u GOOGLE_MCP_CREDENTIALS_DIR \
  -u GOOGLE_OAUTH_CLIENT_ID -u GOOGLE_OAUTH_CLIENT_SECRET PATH="${PATH#"@RUNTIME_PATH@:"}" "$@" <&3 3<&- &
child=$!
exec 3<&-
rc=0
wait "$child" || rc=$?
exit "$rc"
