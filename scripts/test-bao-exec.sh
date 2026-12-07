#!/usr/bin/env bash
# Paths: nix/packages/bao-exec/bao-exec.sh nix/packages/bao-exec/default.nix nix/lib/bao-exec.nix nix/packages/pi/default.nix nix/modules/remote/pi.nix scripts/test-bao-exec.sh docs/ci-tests/bao-exec.md
#
# bao-exec suite: `bao-exec PATH -- COMMAND` (mission openbao-secret-delivery,
# S03) proved against a REAL OpenBao. It starts one throwaway `bao server -dev`
# on a random 127.0.0.1 port (in-memory, HOME pointed at a temp dir), creates an
# AppRole, a policy and a few KV entries, runs nix/packages/bao-exec/bao-exec.sh
# against it, and kills it. A closed port and a socket that never answers stand
# in for an unreachable OpenBao. No network beyond loopback, no real host.
#
#   default   no `bao` (or jq/curl) -> SKIP, exit 0
#   STRICT=1  no `bao` (or jq/curl) -> FAIL, exit 1
#
# Every bao-exec run goes through a `curl` shim that logs its argv, and every
# stdout/stderr of every run is collected, so the suite can prove that no
# role_id, secret_id, token or secret value is ever an argument or a printed line.
#
# The last section evaluates nix/lib/bao-exec.nix (`service`) with `nix` and a
# stub lib/package, offline, and checks the unit settings it renders.
#
# Usage: scripts/test-bao-exec.sh   (exit 0 pass/skip, 1 fail)
# shellcheck disable=SC2016  # the bash -c bodies expand their own "$0"/"$1"
# Shell tracing stays off on purpose: `set -x` would print tokens.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$REPO/nix/packages/bao-exec/bao-exec.sh"
# BAO_EXEC_BIN runs the suite against a built binary instead (for example
# `$(nix-build -E '...callPackage ./nix/packages/bao-exec {}')/bin/bao-exec`).
if [ -n "${BAO_EXEC_BIN:-}" ]; then UNDER_TEST=("$BAO_EXEC_BIN"); else UNDER_TEST=(bash "$SCRIPT"); fi
HELPER="$REPO/nix/lib/bao-exec.nix"
STRICT="${STRICT:-0}"

PASS=0
FAIL=0
started="$(date +%s)"

pass() { PASS=$((PASS + 1)); echo "PASS $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL $*"; }
check() { # name, then a command; PASS when it exits 0
  local name="$1"
  shift
  if "$@"; then pass "$name"; else fail "$name"; fi
}

PATH="$PATH:/nix/var/nix/profiles/default/bin"
BAO="${BAO_BIN:-}"
if [ -z "$BAO" ]; then
  BAO="$(command -v bao || true)"
  [ -n "$BAO" ] || { [ -x "$HOME/.nix-profile/bin/bao" ] && BAO="$HOME/.nix-profile/bin/bao"; } || true
fi
missing=""
[ -n "$BAO" ] && [ -x "$BAO" ] || missing="bao (nix profile install nixpkgs#openbao)"
command -v jq >/dev/null 2>&1 || missing="${missing:+$missing, }jq"
command -v curl >/dev/null 2>&1 || missing="${missing:+$missing, }curl"
command -v python3 >/dev/null 2>&1 || missing="${missing:+$missing, }python3"
if [ -n "$missing" ]; then
  if [ "$STRICT" = 1 ]; then
    echo "FAIL bao-exec: missing $missing (STRICT=1)"
    exit 1
  fi
  echo "SKIP bao-exec: missing $missing"
  exit 0
fi
REAL_CURL="$(command -v curl)"
NIX="$(command -v nix-instantiate || true)"

tmp="$(mktemp -d "${TMPDIR:-/tmp}/bao-exec-test.XXXXXXXX")"
server_pid=""
hang_pid=""
cleanup() {
  for p in "$server_pid" "$hang_pid"; do
    if [ -n "$p" ]; then
      kill "$p" 2>/dev/null || true
      wait "$p" 2>/dev/null || true
    fi
  done
  rm -rf -- "$tmp"
}
trap cleanup EXIT

mkdir -p "$tmp/home" "$tmp/shim" "$tmp/bet" "$tmp/out"
free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
port="$(free_port)"
root="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
export HOME="$tmp/home"
export BAO_ADDR="http://127.0.0.1:$port"
export NO_PROXY="127.0.0.1,localhost${NO_PROXY:+,$NO_PROXY}" no_proxy="127.0.0.1,localhost${no_proxy:+,$no_proxy}"
PATH="$(dirname "$BAO"):$PATH"
export PATH

# A file audit device (OpenBao takes audit devices from config only), so the
# suite can count what one start costs: live acceptance (5) asks the same of the
# lab's audit log.
printf 'audit "file" "test" {\n  options = {\n    file_path = "%s"\n  }\n}\n' "$tmp/audit.log" >"$tmp/server.hcl"
"$BAO" server -dev -dev-no-store-token -dev-listen-address="127.0.0.1:$port" \
  -dev-root-token-id="$root" -config="$tmp/server.hcl" >"$tmp/server.log" 2>&1 &
server_pid=$!

up=0
for _ in $(seq 1 100); do
  if BAO_TOKEN="$root" "$BAO" status >/dev/null 2>&1; then up=1; break; fi
  kill -0 "$server_pid" 2>/dev/null || break
  sleep 0.1
done
if [ "$up" != 1 ]; then
  echo "FAIL bao-exec: dev server did not come up on $BAO_ADDR"
  tail -5 "$tmp/server.log"
  exit 1
fi
echo "bao-exec: $("$BAO" version | head -1), dev server on $BAO_ADDR"

rootbao() { BAO_TOKEN="$root" "$BAO" "$@"; }
jqe() { jq -e "$@" >/dev/null; }

# ---------------------------------------------------------------------------
# Fixture: an AppRole whose policy reads four paths under test/ (one of them
# never written, for the 404), and a fifth path it may not read (the 403).
# ---------------------------------------------------------------------------

rootbao auth enable approle >/dev/null
cat >"$tmp/policy.hcl" <<'EOF'
path "secret/data/test/app" { capabilities = ["read"] }
path "secret/data/test/empty" { capabilities = ["read"] }
path "secret/data/test/badkey" { capabilities = ["read"] }
path "secret/data/test/reserved" { capabilities = ["read"] }
path "secret/data/test/missing" { capabilities = ["read"] }
path "secret/data/test/inner" { capabilities = ["read"] }
EOF
rootbao policy write bao-exec-test "$tmp/policy.hcl" >/dev/null
rootbao write auth/approle/role/bao-exec-test token_policies=bao-exec-test \
  token_no_default_policy=true token_ttl=15m token_max_ttl=15m bind_secret_id=true >/dev/null
rootbao read -format=json auth/approle/role/bao-exec-test/role-id >"$tmp/rid.json"
rootbao write -f -format=json auth/approle/role/bao-exec-test/secret-id >"$tmp/sid.json"
jq -s '{role_id: .[0].data.role_id, secret_id: .[1].data.secret_id}' "$tmp/rid.json" "$tmp/sid.json" >"$tmp/cred.json"
chmod 600 "$tmp/cred.json"
rm -f -- "$tmp/rid.json" "$tmp/sid.json"
ROLE_ID="$(jq -r .role_id "$tmp/cred.json")"
SECRET_ID="$(jq -r .secret_id "$tmp/cred.json")"

# The values the child must see. A multi-line value with spaces and quotes
# proves the export does not split or reinterpret.
VALUE="ogw-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
MULTI=$'first line\n  second "line" $HOME `x` \\ end'
jq -n --arg v "$VALUE" --arg m "$MULTI" '{OPENGATEWAY_API_KEY: $v, MULTI_LINE: $m, PORT: 8080}' >"$tmp/app.json"
rootbao kv put secret/test/app @"$tmp/app.json" >/dev/null
rm -f -- "$tmp/app.json"
curl -sS -o /dev/null -X POST -H "X-Vault-Token: $root" -H 'Content-Type: application/json' \
  --data-binary '{"data":{}}' "$BAO_ADDR/v1/secret/data/test/empty"
rootbao kv put secret/test/badkey good=1 'not-an-identifier=2' >/dev/null
rootbao kv put secret/test/reserved LD_PRELOAD=/tmp/evil.so >/dev/null
rootbao kv put secret/test/other v=1 >/dev/null
# The inner layer of the nesting check: its own key, and a key the outer entry
# also defines (the inner value must win).
INNER="inner-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
jq -n --arg v "$INNER" '{INNER_KEY: $v, PORT: "9090"}' >"$tmp/inner.json"
rootbao kv put secret/test/inner @"$tmp/inner.json" >/dev/null
rm -f -- "$tmp/inner.json"

# The curl shim: logs every argument bao-exec passes, then runs the real curl.
cat >"$tmp/shim/curl" <<EOF
#!/bin/sh
for a in "\$@"; do printf '%s\n' "\$a" >>"$tmp/curl-argv.log"; done
exec "$REAL_CURL" "\$@"
EOF
chmod +x "$tmp/shim/curl"

# run NAME [env assignments...] -- bao-exec args...; leaves $code, and the
# run's stdout/stderr in $tmp/out/NAME.{out,err}. The parent carries a BAO_TOKEN,
# a VAULT_TOKEN and a stray BAO_EXEC_* so the child can prove they are stripped.
code=0
run() {
  local name="${1//[^A-Za-z0-9_-]/_}"
  shift
  local -a pre=() envs=()
  while [ "$#" -gt 0 ] && [ "$1" != -- ]; do
    if [ "$1" = -u ]; then pre+=(-u "$2"); shift 2; else envs+=("$1"); shift; fi
  done
  shift
  code=0
  env "${pre[@]}" PATH="$tmp/shim:$PATH" TMPDIR="$tmp/bet" \
    BAO_TOKEN=parent-bao-token-canary VAULT_TOKEN=parent-vault-token-canary \
    BAO_EXEC_STRAY=stray-canary BAO_EXEC_CREDENTIAL_FILE="$tmp/cred.json" \
    "${envs[@]}" "${UNDER_TEST[@]}" "$@" >"$tmp/out/$name.out" 2>"$tmp/out/$name.err" || code=$?
}
err() { tr '\n' ' ' <"$tmp/out/${1//[^A-Za-z0-9_-]/_}.err"; }

# ---------------------------------------------------------------------------
# (1) OpenBao up: the child sees the value, the parent does not, nothing else
# leaks into the child, and nothing is left on disk.
# ---------------------------------------------------------------------------

cat >"$tmp/child.sh" <<'EOF'
# The child: records what it was given, never prints a value.
out="$1"
env -0 >"$out.env"
printf '%s\0' "$0" "$@" >"$out.argv"
ls -A "$TMPDIR" >"$out.tmpdir"
EOF

audited() { # path: request entries for it in the audit log so far
  jq -c --arg p "$1" 'select(.type == "request" and .request.path == $p)' "$tmp/audit.log" | wc -l | tr -d ' '
}
reads0="$(audited secret/data/test/app)"
logins0="$(audited auth/approle/login)"
run ok -- test/app -- bash "$tmp/child.sh" "$tmp/child"
reads=$(($(audited secret/data/test/app) - reads0))
logins=$(($(audited auth/approle/login) - logins0))
check "one start is exactly one audited read of secret/data/test/app ($reads)" [ "$reads" = 1 ]
check "one start is exactly one audited AppRole login ($logins)" [ "$logins" = 1 ]
check "OpenBao up: bao-exec exits 0 and runs the command (exit $code)" \
  bash -c '[ "$0" = 0 ] && [ -s "$1" ]' "$code" "$tmp/child.env"
envval() { # NAME: the child's value, or the literal <unset>
  python3 - "$tmp/child.env" "$1" <<'PY'
import sys
env = dict(e.split("=", 1) for e in open(sys.argv[1], "rb").read().decode().split("\0") if "=" in e)
print(env.get(sys.argv[2], "<unset>"), end="")
PY
}
check "the child sees OPENGATEWAY_API_KEY with the stored value" [ "$(envval OPENGATEWAY_API_KEY)" = "$VALUE" ]
check "a multi-line value with quotes, \$ and backticks arrives byte for byte" [ "$(envval MULTI_LINE)" = "$MULTI" ]
check "a number is exported as its text" [ "$(envval PORT)" = 8080 ]
check "BAO_TOKEN is stripped from the child" [ "$(envval BAO_TOKEN)" = "<unset>" ]
check "VAULT_TOKEN is stripped from the child" [ "$(envval VAULT_TOKEN)" = "<unset>" ]
check "every BAO_EXEC_* is stripped from the child" \
  bash -c '! tr "\0" "\n" <"$0" | grep -q "^BAO_EXEC_"' "$tmp/child.env"
check "BAO_ADDR passes through unchanged" [ "$(envval BAO_ADDR)" = "$BAO_ADDR" ]
check "PATH passes through unchanged (no runtime-input prefix)" [ "$(envval PATH)" = "$tmp/shim:$PATH" ]
check "neither role_id nor secret_id is anywhere in the child's environment" \
  bash -c '! grep -aqF -e "$1" -e "$2" "$0"' "$tmp/child.env" "$ROLE_ID" "$SECRET_ID"
check "no OpenBao token (s./hvs./hvb.) is in the child's environment" \
  bash -c '! tr "\0" "\n" <"$0" | grep -aqE "^[A-Za-z_][A-Za-z0-9_]*=(s|hvs|hvb)\.[A-Za-z0-9]{20,}"' "$tmp/child.env"
check "the child's argv is exactly the command given" \
  bash -c '[ "$(tr "\0" " " <"$0")" = "$1 $2 " ]' "$tmp/child.argv" "$tmp/child.sh" "$tmp/child"
check "the private temp dir was gone before exec (child saw an empty TMPDIR)" [ ! -s "$tmp/child.tmpdir" ]
check "no temp dir is left behind after the run" bash -c '[ -z "$(ls -A "$0")" ]' "$tmp/bet"
check "bao-exec printed nothing on success" \
  bash -c '[ ! -s "$0" ] && [ ! -s "$1" ]' "$tmp/out/ok.out" "$tmp/out/ok.err"

# The parent shell: a bash that runs bao-exec and then looks for the key itself.
parent="$(env PATH="$tmp/shim:$PATH" TMPDIR="$tmp/bet" BAO_EXEC_CREDENTIAL_FILE="$tmp/cred.json" \
  bash -c '"$@" test/app -- true; echo "rc=$? key=${OPENGATEWAY_API_KEY-<unset>}"' _ "${UNDER_TEST[@]}" 2>&1)"
check "the parent shell does not see the key ($parent)" [ "$parent" = "rc=0 key=<unset>" ]

# The child's exit code is the command's own: bao-exec execs, it does not wrap.
run childcode -- test/app -- sh -c 'exit 42'
check "the command's own exit code comes back (42, got $code)" [ "$code" = 42 ]

# ---------------------------------------------------------------------------
# (1b) Nesting (S04): `bao-exec A -- bao-exec B -- COMMAND`. The inner layer is
# reached through a file named bao-exec, which is how the outer one recognises
# it. Both entries' keys reach the command, the inner wins a shared name, and
# the final command still gets no BAO_EXEC_*, no token and no credential.
# ---------------------------------------------------------------------------

mkdir -p "$tmp/nest"
printf '#!/usr/bin/env bash\nexec %s "$@"\n' "$(printf '%q ' "${UNDER_TEST[@]}")" >"$tmp/nest/bao-exec"
chmod +x "$tmp/nest/bao-exec"
reads0="$(audited secret/data/test/app)"
ireads0="$(audited secret/data/test/inner)"
logins0="$(audited auth/approle/login)"
rm -f -- "$tmp/child.env" "$tmp/child.argv" "$tmp/child.tmpdir"
run nested -- test/app -- "$tmp/nest/bao-exec" test/inner -- bash "$tmp/child.sh" "$tmp/child"
check "nested: exit 0 and the command ran (exit $code: $(err nested))" \
  bash -c '[ "$0" = 0 ] && [ -s "$1" ]' "$code" "$tmp/child.env"
check "nested: one audited read of each path and two logins" \
  [ "$(($(audited secret/data/test/app) - reads0)) $(($(audited secret/data/test/inner) - ireads0)) $(($(audited auth/approle/login) - logins0))" = "1 1 2" ]
check "nested: the outer layer's key reaches the command" [ "$(envval OPENGATEWAY_API_KEY)" = "$VALUE" ]
check "nested: the inner layer's key reaches the command" [ "$(envval INNER_KEY)" = "$INNER" ]
check "nested: on a shared name the inner entry wins" [ "$(envval PORT)" = 9090 ]
check "nested: no BAO_EXEC_* reaches the final command" \
  bash -c '! tr "\0" "\n" <"$0" | grep -q "^BAO_EXEC_"' "$tmp/child.env"
check "nested: BAO_TOKEN and VAULT_TOKEN are stripped" \
  [ "$(envval BAO_TOKEN)$(envval VAULT_TOKEN)" = "<unset><unset>" ]
check "nested: no token, role_id or secret_id in the final environment" \
  bash -c '! grep -aqF -e "$1" -e "$2" "$0" && ! tr "\0" "\n" <"$0" | grep -aqE "^[A-Za-z_][A-Za-z0-9_]*=(s|hvs|hvb)\.[A-Za-z0-9]{20,}"' \
  "$tmp/child.env" "$ROLE_ID" "$SECRET_ID"
check "nested: the command's argv is exactly the command given" \
  bash -c '[ "$(tr "\0" " " <"$0")" = "$1 $2 " ]' "$tmp/child.argv" "$tmp/child.sh" "$tmp/child"
check "nested: printed nothing" bash -c '[ ! -s "$0" ] && [ ! -s "$1" ]' "$tmp/out/nested.out" "$tmp/out/nested.err"

# The address reaches the inner layer although BAO_EXEC_ADDR is otherwise
# stripped and the session has no BAO_ADDR at all (the systemd unit shape).
rm -f -- "$tmp/child.env" "$tmp/child.argv" "$tmp/child.tmpdir"
run nested-exec-addr -u BAO_ADDR BAO_EXEC_ADDR="$BAO_ADDR" -- \
  test/app -- "$tmp/nest/bao-exec" test/inner -- bash "$tmp/child.sh" "$tmp/child"
check "nested with only BAO_EXEC_ADDR: the inner layer still finds the address (exit $code: $(err nested-exec-addr))" \
  bash -c '[ "$0" = 0 ] && [ "$1" = "$2" ]' "$code" "$(envval INNER_KEY)" "$INNER"
check "nested with only BAO_EXEC_ADDR: neither layer leaks it to the command" \
  bash -c '! tr "\0" "\n" <"$0" | grep -q "^BAO_EXEC_\|^BAO_ADDR="' "$tmp/child.env"

# The inner layer fails closed like the outer one: exit 73, the command never runs.
rm -f -- "$tmp/marker"
run nested-missing -- test/app -- "$tmp/nest/bao-exec" test/missing -- touch "$tmp/marker"
check "nested: an inner 404 exits 73 and the command never runs (exit $code)" \
  bash -c '[ "$0" = 73 ] && [ ! -e "$1" ] && [[ "$2" == *"secret/data/test/missing not found"* ]]' \
  "$code" "$tmp/marker" "$(err nested-missing)"

# One budget for the chain: a deadline already spent by the outer layer stops
# the inner one before it sends anything (an inherited BAO_EXEC_DEADLINE_MS can
# only shorten the budget).
rm -f -- "$tmp/marker"
run deadline-spent BAO_EXEC_DEADLINE_MS=1 -- test/app -- touch "$tmp/marker"
check "an inherited, spent deadline fails closed with exit 69 (exit $code)" \
  bash -c '[ "$0" = 69 ] && [ ! -e "$1" ] && [[ "$2" == *"time budget spent"* ]]' \
  "$code" "$tmp/marker" "$(err deadline-spent)"
check "nesting left no temp dir behind" bash -c '[ -z "$(ls -A "$0")" ]' "$tmp/bet"

# ---------------------------------------------------------------------------
# (2) Fail closed: each cause exits with its own code, names the address and
# the cause on stderr, and the command (which would touch a marker) never runs.
# ---------------------------------------------------------------------------

refused() { # name, want code, want stderr fragment, want address, [env...] -- args
  local name="$1" want="$2" frag="$3" addr="$4"
  shift 4
  rm -f -- "$tmp/marker"
  run "$name" "$@"
  local e
  e="$(err "$name")"
  if [ "$code" = "$want" ] && [[ "$e" == *"$frag"* ]] && [[ "$e" == *"$addr"* ]] && [ ! -e "$tmp/marker" ]; then
    pass "$name: exit $code, names $addr and '$frag', command not run"
  else
    fail "$name: want exit $want with '$frag' and $addr, got exit $code, marker $([ -e "$tmp/marker" ] && echo RAN || echo absent): $e"
  fi
}
M=(touch "$tmp/marker")

closed="$(free_port)"
t0="$(date +%s%N)"
refused unreachable 69 "connection refused" "http://127.0.0.1:$closed" \
  BAO_ADDR="http://127.0.0.1:$closed" -- test/app -- "${M[@]}"
ms=$((($(date +%s%N) - t0) / 1000000))
check "unreachable (closed port) fails in under 10 s (${ms} ms)" [ "$ms" -lt 10000 ]

# A socket that accepts and never answers: the connect succeeds, so only the
# overall budget stops the run.
hang="$(free_port)"
python3 -c 'import socket, sys, time
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(sys.argv[1]))); s.listen(16); time.sleep(120)' "$hang" &
hang_pid=$!
for _ in $(seq 1 50); do python3 -c 'import socket,sys; socket.create_connection(("127.0.0.1", int(sys.argv[1])), 1).close()' "$hang" 2>/dev/null && break; sleep 0.1; done
t0="$(date +%s%N)"
refused hang 69 "timed out" "http://127.0.0.1:$hang" \
  BAO_ADDR="http://127.0.0.1:$hang" -- test/app -- "${M[@]}"
ms=$((($(date +%s%N) - t0) / 1000000))
check "a server that never answers fails in under 10 s (${ms} ms)" [ "$ms" -lt 10000 ]
kill "$hang_pid" 2>/dev/null || true
wait "$hang_pid" 2>/dev/null || true
hang_pid=""

# What `tailscale serve` answers while OpenBao behind it is stopped: a 502.
gw="$(free_port)"
python3 -c 'import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def reply(self):
        self.send_response(502); self.send_header("Content-Length", "0"); self.end_headers()
    do_GET = do_POST = reply
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()' "$gw" &
hang_pid=$!
for _ in $(seq 1 50); do python3 -c 'import socket,sys; socket.create_connection(("127.0.0.1", int(sys.argv[1])), 1).close()' "$gw" 2>/dev/null && break; sleep 0.1; done
refused bad-gateway 69 "unreachable (HTTP 502 from the proxy in front of OpenBao" "http://127.0.0.1:$gw" \
  BAO_ADDR="http://127.0.0.1:$gw" -- test/app -- "${M[@]}"
kill "$hang_pid" 2>/dev/null || true
wait "$hang_pid" 2>/dev/null || true
hang_pid=""

refused forbidden 72 "read of secret/data/test/other denied (HTTP 403" "$BAO_ADDR" -- test/other -- "${M[@]}"
refused missing 73 "secret/data/test/missing not found (HTTP 404)" "$BAO_ADDR" -- test/missing -- "${M[@]}"
refused empty 74 "holds no keys" "$BAO_ADDR" -- test/empty -- "${M[@]}"
refused badkey 75 '"not-an-identifier"' "$BAO_ADDR" -- test/badkey -- "${M[@]}"
refused reserved 75 '"LD_PRELOAD"' "$BAO_ADDR" -- test/reserved -- "${M[@]}"

jq --arg s "wrong-$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')" '.secret_id = $s' "$tmp/cred.json" >"$tmp/badsid.json"
refused bad-secret-id 71 "AppRole login denied (HTTP 400" "$BAO_ADDR" \
  BAO_EXEC_CREDENTIAL_FILE="$tmp/badsid.json" -- test/app -- "${M[@]}"
printf '{"role_id": "x", "secret_id": ' >"$tmp/trunc.json"
refused malformed-json 66 "malformed credential file" "$BAO_ADDR" \
  BAO_EXEC_CREDENTIAL_FILE="$tmp/trunc.json" -- test/app -- "${M[@]}"
jq '{role_id}' "$tmp/cred.json" >"$tmp/noid.json"
refused malformed-shape 66 "malformed credential file" "$BAO_ADDR" \
  BAO_EXEC_CREDENTIAL_FILE="$tmp/noid.json" -- test/app -- "${M[@]}"
refused no-credential 65 "cannot read the credential file" "$BAO_ADDR" \
  BAO_EXEC_CREDENTIAL_FILE="$tmp/absent.json" -- test/app -- "${M[@]}"

refused no-addr 64 "neither BAO_EXEC_ADDR nor BAO_ADDR is set" "BAO_ADDR" -u BAO_ADDR -- test/app -- "${M[@]}"
refused exec-addr-wins 69 "connection refused" "http://127.0.0.1:$closed" \
  BAO_EXEC_ADDR="http://127.0.0.1:$closed" -- test/app -- "${M[@]}"
for bad in ../etc/passwd /test/app 'test/app ' 'test/../app' 'test//app' 'test/app?x=1' ''; do
  refused "path '$bad'" 64 "refusing PATH" "" -- "$bad" -- "${M[@]}"
done
refused no-separator 64 "usage:" "" -- test/app "${M[@]}"
refused no-command 64 "usage:" "" -- test/app --

# Sealed last: the server stays sealed after this.
rootbao operator seal >/dev/null
refused sealed 70 "OpenBao is sealed" "$BAO_ADDR" -- test/app -- "${M[@]}"
check "no temp dir is left behind by any failure" bash -c '[ -z "$(ls -A "$0")" ]' "$tmp/bet"

# ---------------------------------------------------------------------------
# (3) No secret printed and none in argv, across every run above.
# ---------------------------------------------------------------------------

cat "$tmp"/out/* >"$tmp/all-output"
check "no run printed the secret value, the secret_id or the role_id" \
  bash -c '! grep -aqF -e "$1" -e "$2" -e "$3" "$0"' "$tmp/all-output" "$VALUE" "$SECRET_ID" "$ROLE_ID"
check "no run printed the multi-line value" bash -c '! grep -aqF "second \"line\"" "$0"' "$tmp/all-output"
if [ -n "${BAO_EXEC_BIN:-}" ]; then
  # A built binary puts its own curl first on PATH, so the shim never runs.
  echo "SKIP curl argv checks: BAO_EXEC_BIN uses its own curl"
else
check "curl was called (the argv log is not empty)" [ -s "$tmp/curl-argv.log" ]
check "no curl argument holds the role_id, the secret_id or the value" \
  bash -c '! grep -aqF -e "$1" -e "$2" -e "$3" "$0"' "$tmp/curl-argv.log" "$VALUE" "$SECRET_ID" "$ROLE_ID"
check "no curl argument holds a token or an X-Vault-Token header" \
  bash -c '! grep -aqE "X-Vault-Token|^(s|hvs|hvb)\.[A-Za-z0-9]{20,}" "$0"' "$tmp/curl-argv.log"
check "curl's timeouts are --connect-timeout 3 and at most --max-time 8" \
  awk 'prev == "--connect-timeout" { n++; if ($0 != "3") bad = 1 }
       prev == "--max-time" { m++; if ($0 + 0 > 8 || $0 + 0 <= 0) bad = 1 }
       { prev = $0 } END { exit (bad || n == 0 || n != m) }' "$tmp/curl-argv.log"
fi

# ---------------------------------------------------------------------------
# The unit helper (nix/lib/bao-exec.nix), evaluated offline with a stub lib and
# a stub package: Restart=on-failure, RestartSec, the start limits, the address.
# ---------------------------------------------------------------------------

if [ -z "$NIX" ]; then
  if [ "$STRICT" = 1 ]; then fail "unit helper: nix-instantiate missing (STRICT=1)"; else echo "SKIP unit helper: nix-instantiate missing"; fi
else
  stub='
    let
      lib = {
        assertMsg = pred: msg: pred || builtins.throw msg;
        optional = c: x: if c then [ x ] else [ ];
        hasInfix = infix: s:
          let n = builtins.stringLength infix; m = builtins.stringLength s;
              go = i: i + n <= m && (builtins.substring i n s == infix || go (i + 1));
          in go 0;
      };
      pkgs = { callPackage = _: _: "/nix/store/00000000000000000000000000000000-bao-exec"; };
      h = import '"$HELPER"' { inherit lib pkgs; };
    in'
  code=0
  "$NIX" --eval --strict --json -E "$stub h.service { path = \"host/homelab/pi-telegram\"; command = \"/bin/run --flag\"; }" \
    >"$tmp/unit.json" 2>"$tmp/unit.err" || code=$?
  check "the helper evaluates offline (exit $code)" [ "$code" = 0 ]
  echo "     unit: $(cat "$tmp/unit.json" 2>/dev/null)"
  check "ExecStart is bao-exec PATH -- COMMAND" \
    jqe '.Service.ExecStart == "/nix/store/00000000000000000000000000000000-bao-exec/bin/bao-exec host/homelab/pi-telegram -- /bin/run --flag"' "$tmp/unit.json"
  check "Restart=on-failure and RestartSec=10" \
    jqe '.Service.Restart == "on-failure" and .Service.RestartSec == 10' "$tmp/unit.json"
  check "the start limit never stops a 10 s retry loop (burst > interval/RestartSec)" \
    jqe '.Unit.StartLimitIntervalSec > 0 and .Unit.StartLimitBurst > (.Unit.StartLimitIntervalSec / .Service.RestartSec + 1)' "$tmp/unit.json"
  check "BAO_EXEC_ADDR is the Serve name, not loopback" \
    jqe '.Service.Environment == ["BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200"]' "$tmp/unit.json"
  code=0
  "$NIX" --eval --strict --json -E "$stub (h.service { path = \"host/homelab/pi-telegram\"; outerPaths = [ \"host/homelab/pi-stt-client\" ]; command = \"/bin/run\"; }).Service.ExecStart" \
    >"$tmp/unit-nested.json" 2>/dev/null || code=$?
  check "outerPaths: one bao-exec layer per path, the unit's own path innermost (exit $code)" \
    jqe '. == "/nix/store/00000000000000000000000000000000-bao-exec/bin/bao-exec host/homelab/pi-stt-client -- /nix/store/00000000000000000000000000000000-bao-exec/bin/bao-exec host/homelab/pi-telegram -- /bin/run"' "$tmp/unit-nested.json"
  code=0
  "$NIX" --eval --strict --json -E "$stub h.service { path = \"ok/path\"; outerPaths = [ \"../etc\" ]; command = \"x\"; }" >/dev/null 2>"$tmp/unit-bad.err" || code=$?
  check "the helper refuses a bad outer path at evaluation time" \
    bash -c '[ "$0" != 0 ] && grep -q "is not a KV path" "$1"' "$code" "$tmp/unit-bad.err"
  code=0
  "$NIX" --eval --strict --json -E "$stub h.service { path = \"../etc\"; command = \"x\"; }" >/dev/null 2>"$tmp/unit-bad.err" || code=$?
  check "the helper refuses a bad path at evaluation time" \
    bash -c '[ "$0" != 0 ] && grep -q "is not a KV path" "$1"' "$code" "$tmp/unit-bad.err"
fi

elapsed=$(($(date +%s) - started))
echo
if [ "$FAIL" -gt 0 ]; then
  echo "bao-exec: $FAIL failed, $PASS passed (${elapsed}s)"
  exit 1
fi
echo "bao-exec: $PASS passed, 0 failed (${elapsed}s)"
