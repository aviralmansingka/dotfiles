umask 077

me="bao-exec"

usage() {
  echo "usage: $me PATH -- COMMAND [ARGS...]   (reads secret/data/PATH)" >&2
  exit 64
}

if [ "$#" -lt 3 ] || [ "$2" != "--" ]; then
  usage
fi
kv_path="$1"
shift 2

if ! [[ "$kv_path" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$ ]] ||
  [[ "$kv_path" == *..* ]]; then
  echo "$me: refusing PATH '$kv_path': want a KV path like host/homelab/pi-telegram (no leading /, no .., no whitespace)" >&2
  exit 64
fi

addr="${BAO_EXEC_ADDR:-${BAO_ADDR:-}}"
if [ -z "$addr" ]; then
  echo "$me: neither BAO_EXEC_ADDR nor BAO_ADDR is set; refusing to guess an OpenBao address" >&2
  exit 64
fi
addr="${addr%/}"
if ! [[ "$addr" =~ ^https?://[A-Za-z0-9.-]+(:[0-9]+)?$ ]]; then
  echo "$me: refusing address '$addr': want http(s)://host[:port]" >&2
  exit 64
fi

cred="${BAO_EXEC_CREDENTIAL_FILE:-$HOME/.config/sops-nix/secrets/openbao-approle.json}"
if [ ! -r "$cred" ]; then
  echo "$me: $addr: cannot read the credential file $cred (missing or unreadable); not running $1" >&2
  exit 65
fi

tmpdir=""
cleanup() {
  if [ -n "$tmpdir" ]; then rm -rf -- "$tmpdir"; fi
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
if ! tmpdir="$(mktemp -d "${TMPDIR:-/tmp}/bao-exec.XXXXXXXX")" || ! chmod 700 -- "$tmpdir"; then
  echo "$me: $addr: cannot create a private temp dir under ${TMPDIR:-/tmp}; not running $1" >&2
  exit 77
fi

fail() {
  echo "$me: $addr: $2; not running $cmd_name" >&2
  exit "$1"
}
cmd_name="$1"

if ! jq -ce '
    if (type == "object")
       and (.role_id | type == "string" and length > 0)
       and (.secret_id | type == "string" and length > 0)
    then {role_id, secret_id} else error("shape") end' \
  -- "$cred" >"$tmpdir/login-body.json" 2>/dev/null; then
  fail 66 "malformed credential file $cred (want JSON with string role_id and secret_id)"
fi

now_ms() { echo $(($(date +%s%N) / 1000000)); }
deadline=$(($(now_ms) + 9000))
if [[ "${BAO_EXEC_DEADLINE_MS:-}" =~ ^[0-9]{1,15}$ ]] && [ "$BAO_EXEC_DEADLINE_MS" -lt "$deadline" ]; then
  deadline="$BAO_EXEC_DEADLINE_MS"
fi

status=""
request() {
  local method="$1" api="$2" out="$3" hdr="${4:-}" body="${5:-}" left max rc=0
  left=$((deadline - $(now_ms)))
  if [ "$left" -lt 500 ]; then
    fail 69 "unreachable (time budget spent before $api)"
  fi
  max=8
  if [ "$left" -lt 8000 ]; then max="$((left / 1000)).$(printf '%03d' $((left % 1000)))"; fi
  local -a args=(-s --connect-timeout 3 --max-time "$max" -X "$method" -o "$out" -w '%{http_code}')
  if [ -n "$hdr" ]; then args+=(-H "@$hdr"); fi
  if [ -n "$body" ]; then args+=(-H 'Content-Type: application/json' --data-binary "@$body"); fi
  status="$(curl "${args[@]}" "$addr/v1/$api" 2>/dev/null)" || rc=$?
  case "$rc" in
    0) ;;
    6) fail 69 "unreachable (cannot resolve the host, curl 6)" ;;
    7) fail 69 "unreachable (connection refused, curl 7)" ;;
    28) fail 69 "unreachable (timed out, curl 28)" ;;
    35 | 51 | 53 | 54 | 58 | 59 | 60 | 77 | 80 | 83 | 90 | 91) fail 69 "unreachable (TLS failure, curl $rc)" ;;
    *) fail 69 "unreachable (transport error, curl $rc)" ;;
  esac
}

server_says() {
  jq -r '(.errors // []) | map(tostring) | join("; ")' -- "$1" 2>/dev/null |
    tr -d '\000-\037' | cut -c1-200
}

on_503() {
  local s=""
  request GET sys/seal-status "$tmpdir/seal.json"
  if [ "$status" = 200 ]; then s="$(jq -r '.sealed // empty' -- "$tmpdir/seal.json" 2>/dev/null || true)"; fi
  if [ "$s" = true ]; then fail 70 "OpenBao is sealed ($1 answered 503)"; fi
  fail 76 "$1 answered 503 and OpenBao reports sealed=${s:-unknown}"
}

request POST auth/approle/login "$tmpdir/login.json" "" "$tmpdir/login-body.json"
rm -f -- "$tmpdir/login-body.json"
case "$status" in
  200) ;;
  503) on_503 "the AppRole login" ;;
  502 | 504) fail 69 "unreachable (HTTP $status from the proxy in front of OpenBao: the server behind it is down)" ;;
  400 | 401 | 403) fail 71 "AppRole login denied (HTTP $status: $(server_says "$tmpdir/login.json"))" ;;
  *) fail 76 "unexpected answer to the AppRole login (HTTP $status)" ;;
esac
{
  printf 'X-Vault-Token: '
  jq -j '.auth.client_token // empty' -- "$tmpdir/login.json" 2>/dev/null || true
  printf '\n'
} >"$tmpdir/token.hdr"
rm -f -- "$tmpdir/login.json"
if [ "$(wc -c <"$tmpdir/token.hdr")" -le 16 ]; then
  fail 76 "the AppRole login answered 200 with no client token"
fi

request GET "secret/data/$kv_path" "$tmpdir/read.json" "$tmpdir/token.hdr"
rm -f -- "$tmpdir/token.hdr"
case "$status" in
  200) ;;
  503) on_503 "the read of secret/data/$kv_path" ;;
  502 | 504) fail 69 "unreachable (HTTP $status from the proxy in front of OpenBao: the server behind it is down)" ;;
  403) fail 72 "read of secret/data/$kv_path denied (HTTP 403: $(server_says "$tmpdir/read.json"))" ;;
  404) fail 73 "secret/data/$kv_path not found (HTTP 404)" ;;
  *) fail 76 "unexpected answer to the read of secret/data/$kv_path (HTTP $status)" ;;
esac

check="$(jq -r '
  (.data.data // null) as $d
  | if $d == null then "deleted"
    elif ($d | type) != "object" then "shape"
    elif ($d | length) == 0 then "empty"
    else
      ([$d | to_entries[]
        | select(
            (.key | test("^[A-Za-z_][A-Za-z0-9_]*$") | not)
            or (.key | test("^(PATH|HOME|IFS|ENV|BASH_ENV|SHELLOPTS|BASHOPTS|PS4|LD_.*|DYLD_.*|BAO_.*|VAULT_.*|__bao_exec_.*)$"))
            or ((.value | type) as $t | ($t == "object" or $t == "array" or $t == "null"))
            or ((.value | tostring) | contains("\u0000")))
        | .key] | if length == 0 then "ok \($d | length)" else "bad " + (map(@json) | join(", ")) end)
    end' -- "$tmpdir/read.json" 2>/dev/null || echo unparseable)"
case "$check" in
  ok\ [0-9]*) nkeys="${check#ok }" ;;
  deleted) fail 73 "secret/data/$kv_path has no current data (deleted or destroyed version)" ;;
  empty) fail 74 "secret/data/$kv_path holds no keys" ;;
  bad\ *) fail 75 "secret/data/$kv_path holds key(s) that cannot be exported: ${check#bad } (want [A-Za-z_][A-Za-z0-9_]*, not reserved, with a scalar value)" ;;
  *) fail 76 "unparseable answer to the read of secret/data/$kv_path" ;;
esac

mapfile -d '' __bao_exec_kv < <(jq -j '.data.data | to_entries[] | .key, "\u0000", (.value | tostring), "\u0000"' -- "$tmpdir/read.json")
rm -rf -- "$tmpdir"
tmpdir=""
trap - EXIT HUP INT TERM

if [ "${#__bao_exec_kv[@]}" -ne $((2 * nkeys)) ]; then
  echo "$me: $addr: read ${#__bao_exec_kv[@]} fields for $nkeys key(s) of secret/data/$kv_path; not running $cmd_name" >&2
  exit 76
fi

unset BAO_TOKEN VAULT_TOKEN
for __bao_exec_name in "${!BAO_EXEC_@}"; do
  unset "$__bao_exec_name"
done

if [ "${1##*/}" = bao-exec ]; then
  export BAO_EXEC_ADDR="$addr" BAO_EXEC_CREDENTIAL_FILE="$cred" BAO_EXEC_DEADLINE_MS="$deadline"
fi

for ((__bao_exec_i = 0; __bao_exec_i < ${#__bao_exec_kv[@]}; __bao_exec_i += 2)); do
  export "${__bao_exec_kv[__bao_exec_i]}=${__bao_exec_kv[__bao_exec_i + 1]}"
done
unset __bao_exec_kv __bao_exec_i __bao_exec_name

__bao_exec_prefix="@RUNTIME_PATH@"
case "$PATH" in
  "$__bao_exec_prefix:"*) PATH="${PATH#"$__bao_exec_prefix:"}" ;;
esac
unset __bao_exec_prefix

exec "$@"
