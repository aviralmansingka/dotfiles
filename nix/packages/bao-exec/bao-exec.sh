# Body of `bao-exec`, rendered by pkgs.writeShellApplication from
# nix/packages/bao-exec/default.nix, which supplies the shebang, `set -euo
# pipefail`, and a PATH built from the runtimeInputs (curl, jq, coreutils).
# scripts/test-bao-exec.sh runs this same file with `bash`.
#
#   bao-exec PATH -- COMMAND [ARGS...]
#
# Logs in to OpenBao with this host's AppRole access file, reads ONE KV v2 entry,
# `secret/data/PATH`, puts its keys into COMMAND's environment, and execs
# COMMAND. Mission openbao-secret-delivery, S03.
#
# Properties, each checked by scripts/test-bao-exec.sh:
#
#   - Fail closed. When OpenBao is unreachable, sealed, refuses the login or the
#     read, or the entry is missing or empty, bao-exec exits non-zero with a
#     message naming the address and the cause, and COMMAND never runs. There is
#     no cache and no fallback to an empty value.
#   - No secret in argv, on stdout/stderr, or in the child. The role_id and
#     secret_id reach curl as a body file, the token as a header file, both in a
#     private 0700 temp dir that is removed before exec. BAO_TOKEN, VAULT_TOKEN
#     and every BAO_EXEC_* variable are removed from the child's environment.
#   - Only the KV keys are added, and only valid shell identifiers that are not
#     reserved (PATH, LD_*, BAO_*, ...). An invalid one is refused, not skipped.
#   - Bounded: each request has `--connect-timeout 3 --max-time 8`, and the whole
#     run shares one 9 s budget, so a failure takes well under 10 s.
#
# Configuration (environment; the Nix wrappers set it):
#
#   BAO_EXEC_ADDR             the address to use. Wins over BAO_ADDR, and is
#                             stripped from the child, so a wrapper can point
#                             bao-exec at the tailnet name without changing the
#                             BAO_ADDR the child (and its shells) inherit.
#   BAO_ADDR                  used when BAO_EXEC_ADDR is unset. With neither set,
#                             bao-exec refuses to run: it never guesses an address.
#   BAO_EXEC_CREDENTIAL_FILE  JSON {"role_id": "...", "secret_id": "..."}. Default:
#                             ~/.config/sops-nix/secrets/openbao-approle.json, the
#                             host access file of S02 (`just bao-rotate HOST`).
#   BAO_EXEC_DEADLINE_MS      set only by an outer bao-exec (see "Nesting"): the
#                             epoch-millisecond end of the shared time budget.
#
# Nesting (S04). One bao-exec reads one path. A consumer that needs two paths
# chains them: `bao-exec A -- bao-exec B -- COMMAND`. When COMMAND's basename is
# `bao-exec`, the outer layer hands the inner one exactly three variables:
# BAO_EXEC_ADDR (the address the outer used), BAO_EXEC_CREDENTIAL_FILE (a path,
# never the contents) and BAO_EXEC_DEADLINE_MS (the outer's deadline, so the
# whole chain shares one 9 s budget). Every other BAO_EXEC_* is still stripped,
# and the final, non-bao-exec command gets none of them. Keys from both entries
# reach COMMAND; on a name both define, the inner (later) entry wins.
#
# Exit codes (COMMAND's own code once it runs):
#
#   64  usage: no PATH or `--` or COMMAND, PATH fails the pattern, no address,
#       or a malformed address
#   65  the credential file is missing or unreadable
#   66  the credential file is malformed (not JSON, or no role_id/secret_id string)
#   69  unreachable: cannot resolve, connection refused, timed out, TLS failure,
#       or a 502/504 from the proxy in front of OpenBao (`tailscale serve`
#       answers 502 when the server behind it is stopped)
#   70  sealed (a 503 confirmed by sys/seal-status)
#   71  login denied (400/403 on auth/approle/login: a bad SecretID or a CIDR
#       binding)
#   72  read denied (403 on secret/data/PATH)
#   73  not found (404 on secret/data/PATH, or a deleted version)
#   74  the entry holds no keys
#   75  the entry holds a key that is not a valid, unreserved identifier, or a
#       value that cannot be an environment string
#   76  any other answer (an unexpected HTTP status or an unparseable body)
#   77  the private temp dir could not be created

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

# A KV path, nothing else: segments of letters, digits, `_`, `.` and `-`, joined
# by single `/`, never starting with `/` or `.`. So no `..`, no leading or
# trailing slash, no whitespace, no `?`/`#`/`%` that would change the URL.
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

# The private scratch directory. The trap removes it on every exit path; the
# success path removes it explicitly before exec, because exec skips EXIT traps.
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

fail() { # code, cause
  echo "$me: $addr: $2; not running $cmd_name" >&2
  exit "$1"
}
cmd_name="$1"

# The login body, straight from the credential file into a 0600 file: jq's
# stderr is dropped so even a parse error cannot quote the file.
if ! jq -ce '
    if (type == "object")
       and (.role_id | type == "string" and length > 0)
       and (.secret_id | type == "string" and length > 0)
    then {role_id, secret_id} else error("shape") end' \
  -- "$cred" >"$tmpdir/login-body.json" 2>/dev/null; then
  fail 66 "malformed credential file $cred (want JSON with string role_id and secret_id)"
fi

# One budget for the whole run, in milliseconds, so two slow requests cannot add
# up past the 10 s a unit start is allowed to take to fail.
now_ms() { echo $(($(date +%s%N) / 1000000)); }
deadline=$(($(now_ms) + 9000))
# An outer bao-exec's deadline, when this run is nested inside one, can only
# shorten the budget: a chain fails as fast as one bao-exec does.
if [[ "${BAO_EXEC_DEADLINE_MS:-}" =~ ^[0-9]{1,15}$ ]] && [ "$BAO_EXEC_DEADLINE_MS" -lt "$deadline" ]; then
  deadline="$BAO_EXEC_DEADLINE_MS"
fi

# request METHOD API-PATH OUT [header-file] [body-file]; sets $status to the HTTP
# code, or fails 69 naming the transport cause.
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

# The server's own error text, one line and bounded. AppRole and KV errors name
# the cause ("invalid role or secret ID", "permission denied"); they never echo
# a credential.
server_says() {
  jq -r '(.errors // []) | map(tostring) | join("; ")' -- "$1" 2>/dev/null |
    tr -d '\000-\037' | cut -c1-200
}

# A 503 is sealed only when sys/seal-status (unauthenticated, no token sent)
# says so; a standby or an overloaded node is a different cause. Only a 503
# costs this second request, so a healthy start is one login and one read.
on_503() { # what was being done
  local s=""
  request GET sys/seal-status "$tmpdir/seal.json"
  if [ "$status" = 200 ]; then s="$(jq -r '.sealed // empty' -- "$tmpdir/seal.json" 2>/dev/null || true)"; fi
  if [ "$s" = true ]; then fail 70 "OpenBao is sealed ($1 answered 503)"; fi
  fail 76 "$1 answered 503 and OpenBao reports sealed=${s:-unknown}"
}

# ---- login ----------------------------------------------------------------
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

# ---- read -----------------------------------------------------------------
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

# The entry's fields, checked before anything is exported: every key a valid,
# unreserved shell identifier, every value a string (numbers and booleans are
# rendered as text) without NUL. Reserved names are the ones that would change
# how this script or the child resolves and loads programs, or would put an
# OpenBao credential back into the child.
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

# ---- the child's environment ----------------------------------------------
# The fields are read into an array first and the temp dir is removed before
# anything is exported: once a KV key is in the environment, no variable of this
# script is trusted again, and only "$@" is used after the loop. The loop's own
# names are reserved above, so no KV key can overwrite them.
mapfile -d '' __bao_exec_kv < <(jq -j '.data.data | to_entries[] | .key, "\u0000", (.value | tostring), "\u0000"' -- "$tmpdir/read.json")
rm -rf -- "$tmpdir"
tmpdir=""
trap - EXIT HUP INT TERM

if [ "${#__bao_exec_kv[@]}" -ne $((2 * nkeys)) ]; then
  echo "$me: $addr: read ${#__bao_exec_kv[@]} fields for $nkeys key(s) of secret/data/$kv_path; not running $cmd_name" >&2
  exit 76
fi

# `${!BAO_EXEC_@}` is a parameter expansion, so this needs no `compgen`: the
# non-interactive bash writeShellApplication uses has no completion builtins,
# and a failing `compgen` in a process substitution strips nothing, silently.
unset BAO_TOKEN VAULT_TOKEN
for __bao_exec_name in "${!BAO_EXEC_@}"; do
  unset "$__bao_exec_name"
done

# Nesting: an inner bao-exec gets the address, the access file's path and the
# deadline back, and nothing else. These are set before any KV key is exported,
# while $addr, $cred and $deadline are still this script's own, and BAO_* is a
# reserved key, so no KV entry can overwrite them.
if [ "${1##*/}" = bao-exec ]; then
  export BAO_EXEC_ADDR="$addr" BAO_EXEC_CREDENTIAL_FILE="$cred" BAO_EXEC_DEADLINE_MS="$deadline"
fi

for ((__bao_exec_i = 0; __bao_exec_i < ${#__bao_exec_kv[@]}; __bao_exec_i += 2)); do
  export "${__bao_exec_kv[__bao_exec_i]}=${__bao_exec_kv[__bao_exec_i + 1]}"
done
unset __bao_exec_kv __bao_exec_i __bao_exec_name

# Under Nix, writeShellApplication put the runtime inputs in front of PATH; the
# child gets the caller's PATH back. Run as a plain file (the test), the
# placeholder is unreplaced and nothing is stripped.
__bao_exec_prefix="@RUNTIME_PATH@"
case "$PATH" in
  "$__bao_exec_prefix:"*) PATH="${PATH#"$__bao_exec_prefix:"}" ;;
esac
unset __bao_exec_prefix

exec "$@"
