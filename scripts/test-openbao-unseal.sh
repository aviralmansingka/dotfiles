#!/usr/bin/env bash
# Paths: nix/services/openbao-unseal.sh nix/services/openbao.nix scripts/test-openbao-unseal.sh
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
STRICT="${STRICT:-0}"

PASS=0
FAIL=0
started="$(date +%s)"
pass() { PASS=$((PASS + 1)); echo "PASS $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL $*"; }

BAO="${BAO_BIN:-}"
if [ -z "$BAO" ]; then
  BAO="$(command -v bao || true)"
  [ -n "$BAO" ] || { [ -x "$HOME/.nix-profile/bin/bao" ] && BAO="$HOME/.nix-profile/bin/bao"; } || true
fi
missing=""
[ -n "$BAO" ] && [ -x "$BAO" ] || missing="bao (nix profile install nixpkgs#openbao)"
for tool in jq curl python3; do
  command -v "$tool" >/dev/null 2>&1 || missing="${missing:+$missing, }$tool"
done
if [ -n "$missing" ]; then
  if [ "$STRICT" = 1 ]; then
    echo "FAIL openbao-unseal: missing $missing (STRICT=1)"
    exit 1
  fi
  echo "SKIP openbao-unseal: missing $missing"
  exit 0
fi

module="$REPO/nix/services/openbao.nix"
wait_s="$(sed -n 's/^ *unsealWait = \([0-9][0-9]*\);.*/\1/p' "$module" | head -1)"
env_names="$(python3 - "$module" <<'PY'
import re, sys
src = open(sys.argv[1]).read()
m = re.search(r"unsealEnv = \[(.*?)\];", src, re.S)
print(" ".join(re.findall(r'"([A-Z_][A-Z0-9_]*)=', m.group(1))) if m else "")
PY
)"
if [ -z "$wait_s" ] || [ "$env_names" != "BAO_ADDR OPENBAO_INIT_FILE OPENBAO_UNSEAL_WAIT" ]; then
  echo "FAIL openbao-unseal: cannot read unsealWait ('$wait_s') / unsealEnv ('$env_names') from $module"
  exit 1
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/openbao-unseal-test.XXXXXXXX")"
server_pid=""
stop_server() {
  if [ -n "$server_pid" ]; then
    kill -KILL "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
    server_pid=""
  fi
}
cleanup() {
  stop_server
  rm -rf -- "$tmp"
}
trap cleanup EXIT

mkdir -p "$tmp/data/raft" "$tmp/run" "$tmp/logs"
chmod 700 "$tmp"
read -r port cport < <(python3 -c '
import socket
a, b = socket.socket(), socket.socket()
a.bind(("127.0.0.1", 0)); b.bind(("127.0.0.1", 0))
print(a.getsockname()[1], b.getsockname()[1])')
addr="http://127.0.0.1:$port"
export XDG_RUNTIME_DIR="$tmp/run"
PATH="$(dirname "$BAO"):$PATH"
export PATH
unset BAO_TOKEN VAULT_TOKEN || true

cat >"$tmp/openbao.hcl" <<EOF
ui            = false
disable_mlock = true
api_addr      = "$addr"
cluster_addr  = "http://127.0.0.1:$cport"
listener "tcp" {
  address         = "127.0.0.1:$port"
  cluster_address = "127.0.0.1:$cport"
  tls_disable     = true
}
storage "raft" {
  path    = "$tmp/data/raft"
  node_id = "unseal-test"
}
EOF

if [ -n "${OPENBAO_UNSEAL_BIN:-}" ]; then
  script="$OPENBAO_UNSEAL_BIN"
  echo "openbao-unseal: script $script (OPENBAO_UNSEAL_BIN)"
else
  script="$tmp/openbao-unseal"
  {
    echo '#!/usr/bin/env bash'
    echo 'set -o errexit'
    echo 'set -o nounset'
    echo 'set -o pipefail'
    cat "$REPO/nix/services/openbao-unseal.sh"
  } >"$script"
  chmod 700 "$script"
  echo "openbao-unseal: script nix/services/openbao-unseal.sh (writeShellApplication shape)"
fi

server_n=0
start_server() {
  server_n=$((server_n + 1))
  "$BAO" server -config="$tmp/openbao.hcl" >>"$tmp/logs/server.log" 2>&1 &
  server_pid=$!
}
wait_listener() {
  local _
  for _ in $(seq 1 100); do
    if curl -s --max-time 1 "$addr/v1/sys/health" 2>/dev/null | jq -e 'has("initialized")' >/dev/null 2>&1; then return 0; fi
    kill -0 "$server_pid" 2>/dev/null || return 1
    sleep 0.1
  done
  return 1
}
sealed() { BAO_CLIENT_TIMEOUT=5 "$BAO" status -address="$addr" -field=sealed 2>/dev/null || true; }

run_unseal() {
  local rc=0
  env BAO_ADDR="$3" OPENBAO_INIT_FILE="$2" OPENBAO_UNSEAL_WAIT="$wait_s" \
    /bin/bash "$script" >"$tmp/logs/$1.out" 2>"$tmp/logs/$1.err" || rc=$?
  return "$rc"
}
needles="$tmp/needles"
show() {
  local n
  cat "$tmp/logs/$1.out" "$tmp/logs/$1.err" | grep -v -F -f "$needles" | sed 's/^/    | /' || true
  n="$(cat "$tmp/logs/$1.out" "$tmp/logs/$1.err" | grep -c -F -f "$needles" || true)"
  [ "$n" = 0 ] || echo "    | ($n line(s) withheld: they hold a share or the root token)"
}

echo "openbao-unseal: $("$BAO" version | head -1), server on $addr (raft), unsealWait=${wait_s}s"
echo "openbao-unseal: ExecStartPost shape: env $env_names /bin/bash <openbao-unseal>; driven directly (no systemd user manager is used)"

start_server
if ! wait_listener; then
  echo "FAIL openbao-unseal: server did not come up on $addr"
  tail -5 "$tmp/logs/server.log"
  exit 1
fi

init="$tmp/init.json"
(umask 077 && "$BAO" operator init -address="$addr" -key-shares=5 -key-threshold=3 -format=json >"$init" 2>"$tmp/logs/init.err")
mode="$(stat -c %a "$init")"
if [ "$mode" = 600 ] && jq -e '(.unseal_keys_b64 | length) == 5 and .unseal_threshold == 3 and (.root_token | length) > 0' "$init" >/dev/null; then
  pass "init: 5 shares, threshold 3, root token, in a $mode file"
  (umask 077 && jq -r '.unseal_keys_b64[], .unseal_keys_hex[], .root_token' "$init" >"$needles")
else
  fail "init: mode $mode or shape wrong"
  exit 1
fi

rc=0; run_unseal first "$init" "$addr" || rc=$?
s="$(sealed)"
if [ "$rc" = 0 ] && [ "$s" = false ]; then pass "1 first unseal: exit 0, sealed=$s"; else fail "1 first unseal: exit $rc, sealed=$s"; fi
show first

rc=0; run_unseal again "$init" "$addr" || rc=$?
if [ "$rc" = 0 ] && grep -q 'already unsealed' "$tmp/logs/again.out"; then
  pass "2 idempotent: exit 0, already unsealed"
else
  fail "2 idempotent: exit $rc"
fi
show again

jq -j '.root_token' "$init" | BAO_TOKEN="$(cat)" "$BAO" operator seal -address="$addr" >"$tmp/logs/seal.out" 2>&1 || true
s="$(sealed)"
if [ "$s" = true ]; then pass "3 sealed by bao operator seal"; else fail "3 bao operator seal left sealed=$s"; fi
stop_server
start_server
t0="$(date +%s%N)"
rc=0; run_unseal post-start "$init" "$addr" || rc=$?
t1="$(date +%s%N)"
s="$(sealed)"
ms=$(((t1 - t0) / 1000000))
if [ "$rc" = 0 ] && [ "$s" = false ]; then
  pass "3 restart: ExecStartPost alone unsealed the restarted server, exit 0, sealed=$s, ${ms} ms after the start"
else
  fail "3 restart: exit $rc, sealed=$s"
fi
show post-start

stop_server
start_server
pids=()
for n in a b; do
  ( rc=0; run_unseal "concurrent-$n" "$init" "$addr" || rc=$?; echo "$rc" >"$tmp/logs/concurrent-$n.rc" ) &
  pids+=("$!")
done
wait "${pids[@]}"
ra="$(cat "$tmp/logs/concurrent-a.rc")"
rb="$(cat "$tmp/logs/concurrent-b.rc")"
s="$(sealed)"
if [ "$ra" = 0 ] && [ "$rb" = 0 ] && [ "$s" = false ]; then
  pass "4 concurrent: both runs exit 0 (a=$ra b=$rb), sealed=$s"
else
  fail "4 concurrent: a=$ra b=$rb sealed=$s"
fi
show concurrent-a
show concurrent-b

stop_server
start_server
rc=0
env BAO_ADDR="$addr" OPENBAO_INIT_FILE="$init" OPENBAO_UNSEAL_WAIT="$wait_s" \
  /bin/bash -x "$script" >"$tmp/logs/traced.out" 2>"$tmp/logs/traced.err" || rc=$?
s="$(sealed)"
if [ "$rc" = 0 ] && [ "$s" = false ] && grep -q 'set +x' "$tmp/logs/traced.err"; then
  pass "4b traced: under bash -x, exit 0, sealed=$s, tracing stopped at 'set +x' ($(wc -l <"$tmp/logs/traced.err") trace lines)"
else
  fail "4b traced: exit $rc, sealed=$s"
fi

t0="$(date +%s%N)"
rc=0; run_unseal missing "$tmp/does-not-exist.json" "$addr" || rc=$?
ms=$((($(date +%s%N) - t0) / 1000000))
if [ "$rc" != 0 ] && [ "$ms" -lt 2000 ] && grep -q 'unset or unreadable' "$tmp/logs/missing.err" && [ ! -s "$tmp/logs/missing.out" ]; then
  pass "5 missing escrow: exit $rc in ${ms} ms, nothing posted"
else
  fail "5 missing escrow: exit $rc in ${ms} ms"
fi
show missing

dead="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
t0="$(date +%s)"
rc=0; run_unseal no-listener "$init" "http://127.0.0.1:$dead" || rc=$?
el=$(($(date +%s) - t0))
if [ "$rc" != 0 ] && [ "$el" -le $((wait_s + 10)) ] && grep -q "after ${wait_s}s" "$tmp/logs/no-listener.err"; then
  pass "6 no listener: exit $rc after ${el} s (bound ${wait_s} s + 10 s slack)"
else
  fail "6 no listener: exit $rc after ${el} s"
fi
show no-listener

n="$(wc -l <"$needles")"
hits="$(cat "$tmp"/logs/* | grep -c -F -f "$needles" || true)"
if [ "$n" = 11 ] && [ "$hits" = 0 ]; then
  pass "7 no leak: none of 5 b64 shares, 5 hex shares or the root token in $(find "$tmp/logs" -type f | wc -l) captured files"
else
  fail "7 no leak: $hits line(s) hold a share or the token ($n needles)"
fi
rm -f -- "$needles"

stop_server
echo
echo "passed $PASS, failed $FAIL ($(($(date +%s) - started)) s)"
[ "$FAIL" = 0 ]
