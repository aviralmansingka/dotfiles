#!/usr/bin/env bash
# Paths: nix/services/openbao-hosts.sh nix/services/openbao-host-policy.hcl nix/services/openbao-host-shared.json nix/services/openbao.nix scripts/bao-rotate.py scripts/sops-import-env.py scripts/test-bao-hosts.sh docs/ci-tests/bao-hosts.md
#
# bao-hosts suite: the per-host AppRoles of mission openbao-secret-delivery S02,
# proved against a REAL OpenBao. It starts one throwaway `bao server -dev` on a
# random 127.0.0.1 port (in-memory, HOME pointed at a temp dir so no token
# helper file lands in the real one), runs nix/services/openbao-hosts.sh and the
# policy template nix/services/openbao-host-policy.hcl against it, and kills it.
# No network beyond loopback, no live session, no real host. The last section
# runs scripts/bao-rotate.py end to end against a scratch repo and a throwaway
# age key (it SKIPs without sops/age-keygen), never against secrets/.
#
#   default   no `bao` (or jq/curl) -> SKIP, exit 0
#   STRICT=1  no `bao` (or jq/curl) -> FAIL, exit 1
#
# Dev mode logs in from 127.0.0.1, so the happy-path role (devbox) is bound to
# 127.0.0.1/32 through OPENBAO_HOSTS_TEST_LOOPBACK=1, the only non-tailnet /32
# the script admits, and only under that flag. The refusal role (homelab) is
# bound to a tailnet /32 the test never connects from.
#
# Usage: scripts/test-bao-hosts.sh   (exit 0 pass/skip, 1 fail)
# shellcheck disable=SC2016  # the bash -c bodies expand their own "$0"/"$1"
# Shell tracing stays off on purpose: `set -x` would print tokens.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$REPO/nix/services/openbao-hosts.sh"
TEMPLATE="$REPO/nix/services/openbao-host-policy.hcl"
SHARED="$REPO/nix/services/openbao-host-shared.json"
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

BAO="${BAO_BIN:-}"
if [ -z "$BAO" ]; then
  BAO="$(command -v bao || true)"
  [ -n "$BAO" ] || { [ -x "$HOME/.nix-profile/bin/bao" ] && BAO="$HOME/.nix-profile/bin/bao"; } || true
fi
missing=""
[ -n "$BAO" ] && [ -x "$BAO" ] || missing="bao (nix profile install nixpkgs#openbao)"
command -v jq >/dev/null 2>&1 || missing="${missing:+$missing, }jq"
command -v curl >/dev/null 2>&1 || missing="${missing:+$missing, }curl"
if [ -n "$missing" ]; then
  if [ "$STRICT" = 1 ]; then
    echo "FAIL bao-hosts: missing $missing (STRICT=1)"
    exit 1
  fi
  echo "SKIP bao-hosts: missing $missing"
  exit 0
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/bao-hosts-test.XXXXXXXX")"
server_pid=""
cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT

mkdir -p "$tmp/home" "$tmp/policies" "$tmp/bin" "$tmp/run"
port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
root="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
REAL_HOME="$HOME"
export HOME="$tmp/home"
export BAO_ADDR="http://127.0.0.1:$port"
PATH="$(dirname "$BAO"):$PATH"
export PATH

"$BAO" server -dev -dev-no-store-token -dev-listen-address="127.0.0.1:$port" \
  -dev-root-token-id="$root" >"$tmp/server.log" 2>&1 &
server_pid=$!

up=0
for _ in $(seq 1 100); do
  if BAO_TOKEN="$root" "$BAO" status >/dev/null 2>&1; then up=1; break; fi
  kill -0 "$server_pid" 2>/dev/null || break
  sleep 0.1
done
if [ "$up" != 1 ]; then
  echo "FAIL bao-hosts: dev server did not come up on $BAO_ADDR"
  tail -5 "$tmp/server.log"
  exit 1
fi
echo "bao-hosts: $("$BAO" version | head -1), dev server on $BAO_ADDR"

# The policy as nix/services/openbao.nix renders it: the template, then one
# read-only data+metadata pair per shared path openbao-host-shared.json grants.
render_policy() {
  local p
  sed "s/@HOST@/$1/g" "$TEMPLATE"
  while IFS= read -r p; do
    printf '\n# Shared path, granted to this host in nix/services/openbao-host-shared.json.\n'
    printf 'path "secret/data/%s" {\n  capabilities = ["read"]\n}\n' "$p"
    printf 'path "secret/metadata/%s" {\n  capabilities = ["read"]\n}\n' "$p"
  done < <(jq -r --arg h "$1" '.[$h] // [] | .[]' "$SHARED")
}
for h in devbox homelab macbook; do
  render_policy "$h" >"$tmp/policies/host-$h.hcl"
done

# A stand-in `tailscale` for the resolution path: `ip -4 macbook` answers one
# tailnet address, `ip -4 two` answers two, anything else fails.
cat >"$tmp/bin/tailscale" <<'EOF'
#!/bin/sh
[ "$1" = ip ] && [ "$2" = -4 ] || exit 2
case "$3" in
  macbook) echo 100.101.102.103 ;;
  two) printf '100.101.102.103\n100.101.102.104\n' ;;
  *) echo "no such peer" >&2; exit 1 ;;
esac
EOF
chmod +x "$tmp/bin/tailscale"

# The script under test, with the root token in its environment (never argv).
hosts() {
  env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
    OPENBAO_TAILSCALE_BIN="$tmp/bin/tailscale" \
    bash "$SCRIPT" "$@"
}

rootbao() { BAO_TOKEN="$root" "$BAO" "$@"; }
jqe() { jq -e "$@" >/dev/null; }

# POST auth/approle/login with the credential file as the body; prints the code
# and leaves the response in $tmp/login.json.
login() {
  jq -c '{role_id, secret_id}' "$1" >"$tmp/body.json"
  curl -sS -o "$tmp/login.json" -w '%{http_code}' -X POST \
    -H 'Content-Type: application/json' --data-binary @"$tmp/body.json" \
    "$BAO_ADDR/v1/auth/approle/login"
  rm -f -- "$tmp/body.json"
}

# GET with the token from $tmp/token.hdr; prints the code.
get() {
  curl -sS -o /dev/null -w '%{http_code}' -H @"$tmp/token.hdr" "$BAO_ADDR/v1/$1"
}

role_json() { rootbao read -format=json "auth/approle/role/host-$1" | jq -c .data; }

# ---------------------------------------------------------------------------
# Refusals before anything exists: bad CIDRs, unknown hosts, unresolved names.
# ---------------------------------------------------------------------------

refuses() { # name, wanted message fragment, then env assignments for converge
  local name="$1" want="$2" code=0
  shift 2
  out="$(env "$@" BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
    OPENBAO_TAILSCALE_BIN="$tmp/bin/tailscale" bash "$SCRIPT" converge devbox 2>&1)" || code=$?
  if [ "$code" = 1 ] && [[ "$out" == *"$want"* ]]; then
    pass "$name"
  else
    fail "$name (exit $code: $out)"
  fi
}

refuses "a private 10/8 address is refused" "refusing to bind" OPENBAO_HOST_CIDR_DEVBOX=10.0.0.5
refuses "the whole tailnet range is refused" "refusing to bind" OPENBAO_HOST_CIDR_DEVBOX=100.64.0.0/10
refuses "0.0.0.0/0 is refused" "refusing to bind" OPENBAO_HOST_CIDR_DEVBOX=0.0.0.0/0
refuses "a tailnet /24 is refused" "refusing to bind" OPENBAO_HOST_CIDR_DEVBOX=100.101.102.0/24
refuses "loopback without the test flag is refused" "refusing to bind" OPENBAO_HOST_CIDR_DEVBOX=127.0.0.1
refuses "an unresolvable name is refused" "tailscale ip -4 devbox" OPENBAO_HOSTS_TEST_LOOPBACK=0
refuses "an ambiguous lookup is refused" "more than one address" OPENBAO_TAILNET_NAME_DEVBOX=two

code=0
out="$(hosts converge mumbai 2>&1)" || code=$?
if [ "$code" = 1 ] && [[ "$out" == *"not a workstation host"* ]]; then
  pass "a fleet host name is refused"
else
  fail "a fleet host name is refused (exit $code: $out)"
fi
check "the refusals left no role behind" \
  bash -c '! BAO_TOKEN="$0" "$1" read auth/approle/role/host-devbox >/dev/null 2>&1' "$root" "$BAO"

# ---------------------------------------------------------------------------
# Converge: devbox on loopback, homelab on a /32 the test never uses, macbook
# through the (stand-in) tailscale lookup.
# ---------------------------------------------------------------------------

export OPENBAO_HOSTS_TEST_LOOPBACK=1
export OPENBAO_HOST_CIDR_DEVBOX=127.0.0.1
export OPENBAO_HOST_CIDR_HOMELAB=100.100.10.1/32

code=0
hosts converge >"$tmp/converge.out" 2>&1 || code=$?
check "converge exits 0" [ "$code" = 0 ]

want_role() { # host, cidr
  role_json "$1" | jq -e --arg h "host-$1" --arg c "$2" '
    .token_ttl == 900 and .token_max_ttl == 900 and .secret_id_ttl == 0
    and .secret_id_num_uses == 0 and .token_num_uses == 0 and .bind_secret_id == true
    and .token_policies == [$h] and .token_no_default_policy == true
    and (.token_bound_cidrs | map(if test("/") then . else . + "/32" end)) == [$c]
    and .secret_id_bound_cidrs == [$c]' >/dev/null
}
check "devbox role: ttl 900/900, secret_id_ttl 0, own policy only, CIDRs 127.0.0.1/32" \
  want_role devbox 127.0.0.1/32
check "homelab role: CIDRs 100.100.10.1/32" want_role homelab 100.100.10.1/32
check "macbook role: CIDRs resolved by tailscale ip -4 to 100.101.102.103/32" \
  want_role macbook 100.101.102.103/32

policy_paths() { rootbao policy read "host-$1" | sed -n 's/^path "\([^"]*\)".*/\1/p' | tr '\n' ' '; }
check "policy host-devbox names devbox's tree plus the shared opengateway pair" \
  [ "$(policy_paths devbox)" = "secret/data/host/devbox/* secret/metadata/host/devbox/* auth/token/lookup-self secret/data/shared/opengateway secret/metadata/shared/opengateway " ]

# ---------------------------------------------------------------------------
# Mint and log in.
# ---------------------------------------------------------------------------

code=0
hosts mint devbox --out "$tmp/devbox-1.json" 2>"$tmp/mint.err" || code=$?
check "mint writes the credential file" bash -c '[ "$0" = 0 ] && [ -s "$1" ]' "$code" "$tmp/devbox-1.json"
check "the credential holds exactly role_id and secret_id" \
  jqe 'keys == ["role_id","secret_id"]' "$tmp/devbox-1.json"
check "the credential file is 0600" [ "$(stat -c %a "$tmp/devbox-1.json")" = 600 ]
check "mint reports the accessor on stderr" grep -q '^secret_id_accessor ' "$tmp/mint.err"
acc1="$(sed -n 's/^secret_id_accessor //p' "$tmp/mint.err")"
check "the minted SecretID repeats the role's /32" \
  bash -c 'BAO_TOKEN="$0" "$1" write -format=json auth/approle/role/host-devbox/secret-id-accessor/lookup secret_id_accessor="$2" |
    jq -e ".data.cidr_list == [\"127.0.0.1/32\"] and .data.token_bound_cidrs == [\"127.0.0.1/32\"] and .data.expiration_time == \"0001-01-01T00:00:00Z\"" >/dev/null' \
  "$root" "$BAO" "$acc1"

status="$(login "$tmp/devbox-1.json")"
check "devbox logs in from its /32 (200)" [ "$status" = 200 ]
{ printf 'X-Vault-Token: '; jq -j '.auth.client_token' "$tmp/login.json"; printf '\n'; } >"$tmp/token.hdr"
jq -j '.auth.client_token' "$tmp/login.json" >"$tmp/token"

BAO_TOKEN="$(cat "$tmp/token")" "$BAO" token lookup -format=json >"$tmp/lookup.json" 2>"$tmp/lookup.err" ||
  echo '{}' >"$tmp/lookup.json"
echo "     bao token lookup: $(jq -c '.data | {policies, ttl, creation_ttl, explicit_max_ttl, bound_cidrs}' "$tmp/lookup.json")"
check "bao token lookup: policies == [host-devbox], no default" \
  jqe '.data.policies == ["host-devbox"]' "$tmp/lookup.json"
check "bao token lookup: ttl <= 900 and creation_ttl == 900" \
  jqe '.data.ttl <= 900 and .data.creation_ttl == 900' "$tmp/lookup.json"
check "bao token lookup: the token is bound to 127.0.0.1/32" \
  jqe '.data.bound_cidrs | map(if test("/") then . else . + "/32" end) == ["127.0.0.1/32"]' "$tmp/lookup.json"

rootbao kv put secret/host/devbox/probe v=devbox >/dev/null
rootbao kv put secret/host/homelab/probe v=homelab >/dev/null
rootbao kv put secret/hosts/devbox/canary v=fleet >/dev/null
check "devbox reads its own path (200)" [ "$(get secret/data/host/devbox/probe)" = 200 ]
check "devbox reads its own metadata (200)" [ "$(get secret/metadata/host/devbox/probe)" = 200 ]
check "devbox reading homelab's path gets 403" [ "$(get secret/data/host/homelab/probe)" = 403 ]
check "devbox reading the fleet's hosts/devbox tree gets 403" \
  [ "$(get secret/data/hosts/devbox/canary)" = 403 ]
# The Open Gateway key is a shared path: homelab since S03, devbox and the Mac
# since S05. Devbox is proved through its own login; homelab's and macbook's
# policies with tokens carrying exactly their policy, since their roles are
# bound to /32s this test never connects from.
rootbao kv put secret/shared/opengateway OPENGATEWAY_API_KEY=probe >/dev/null
check "devbox reads shared/opengateway (200)" [ "$(get secret/data/shared/opengateway)" = 200 ]
check "devbox reads shared/opengateway's metadata (200)" [ "$(get secret/metadata/shared/opengateway)" = 200 ]
check "devbox still gets 403 on homelab's tree after the S05 grant" [ "$(get secret/data/host/homelab/probe)" = 403 ]
rootbao token create -policy=host-macbook -no-default-policy -ttl=5m -field=token >"$tmp/mb.token"
{ printf 'X-Vault-Token: '; cat "$tmp/mb.token"; printf '\n'; } >"$tmp/mb.hdr"
rm -f -- "$tmp/mb.token"
mb_get() { curl -sS -o /dev/null -w '%{http_code}' -H @"$tmp/mb.hdr" "$BAO_ADDR/v1/$1"; }
check "host-macbook reads shared/opengateway (200)" [ "$(mb_get secret/data/shared/opengateway)" = 200 ]
check "host-macbook gets 403 on homelab's tree" [ "$(mb_get secret/data/host/homelab/probe)" = 403 ]
rootbao token create -policy=host-homelab -no-default-policy -ttl=5m -field=token >"$tmp/hl.token"
{ printf 'X-Vault-Token: '; cat "$tmp/hl.token"; printf '\n'; } >"$tmp/hl.hdr"
rm -f -- "$tmp/hl.token"
hl_get() { curl -sS -o /dev/null -w '%{http_code}' -H @"$tmp/hl.hdr" "$BAO_ADDR/v1/$1"; }
check "host-homelab reads shared/opengateway (200)" [ "$(hl_get secret/data/shared/opengateway)" = 200 ]
check "host-homelab reads shared/opengateway's metadata (200)" [ "$(hl_get secret/metadata/shared/opengateway)" = 200 ]
rootbao kv put secret/shared/other v=1 >/dev/null
check "host-homelab gets 403 on any other shared path" [ "$(hl_get secret/data/shared/other)" = 403 ]
check "host-homelab cannot list shared/ (403)" [ "$(hl_get 'secret/metadata/shared?list=true')" = 403 ]
check "host-macbook gets 403 on any other shared path" [ "$(mb_get secret/data/shared/other)" = 403 ]
check "devbox gets 403 on any other shared path" [ "$(get secret/data/shared/other)" = 403 ]
rm -f -- "$tmp/hl.hdr" "$tmp/mb.hdr"
check "policy host-homelab adds exactly the shared opengateway pair" \
  [ "$(policy_paths homelab)" = "secret/data/host/homelab/* secret/metadata/host/homelab/* auth/token/lookup-self secret/data/shared/opengateway secret/metadata/shared/opengateway " ]
check "policy host-macbook adds exactly the shared opengateway pair" \
  [ "$(policy_paths macbook)" = "secret/data/host/macbook/* secret/metadata/host/macbook/* auth/token/lookup-self secret/data/shared/opengateway secret/metadata/shared/opengateway " ]
check "every shared grant is an exact path (no glob)" \
  jqe '[.[][]] | all(test("^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$") and (contains("..") | not))' "$SHARED"

check "devbox cannot list its own tree (403)" \
  [ "$(get 'secret/metadata/host/devbox?list=true')" = 403 ]
check "devbox cannot mint itself a SecretID (403)" \
  [ "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H @"$tmp/token.hdr" "$BAO_ADDR/v1/auth/approle/role/host-devbox/secret-id")" = 403 ]

# The CIDR binding: homelab's role and SecretID are bound to 100.100.10.1/32,
# and this login comes from 127.0.0.1.
hosts mint homelab --out "$tmp/homelab.json" 2>/dev/null || true
status="$(login "$tmp/homelab.json")"
check "homelab's credential used from another address is refused ($status)" \
  bash -c '[ "$0" = 400 ] || [ "$0" = 403 ]' "$status"
check "the refusal names the CIDR binding" \
  grep -qi 'address.*not.*permitted\|cidr\|source address' "$tmp/login.json"

code=0
hosts mint devbox </dev/null >/dev/null 2>&1 || code=$?
check "mint to a pipe works (exit 0)" [ "$code" = 0 ]
if command -v script >/dev/null 2>&1; then
  code=0
  (
    export BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run"
    script -qec "bash '$SCRIPT' mint devbox" /dev/null >"$tmp/tty.out" 2>&1
  ) || code=$?
  check "mint refuses a terminal stdout" grep -q 'refusing to print a SecretID on a terminal' "$tmp/tty.out"
  check "nothing that looks like a SecretID reached the terminal" \
    bash -c '! grep -q secret_id\" "$0"' "$tmp/tty.out"
fi

# ---------------------------------------------------------------------------
# Converge is idempotent, rotate replaces, prune refuses to empty the role.
# ---------------------------------------------------------------------------

rid="$(rootbao read -field=role_id auth/approle/role/host-devbox/role-id)"
hosts converge devbox >/dev/null 2>&1 || true
check "a second converge keeps the role_id" \
  [ "$(rootbao read -field=role_id auth/approle/role/host-devbox/role-id)" = "$rid" ]
check "a second converge keeps existing SecretIDs working" [ "$(login "$tmp/devbox-1.json")" = 200 ]

code=0
hosts prune devbox --keep not-an-accessor >/dev/null 2>&1 || code=$?
check "prune refuses an unknown --keep" [ "$code" = 1 ]
check "the refused prune destroyed nothing" [ "$(login "$tmp/devbox-1.json")" = 200 ]

code=0
hosts rotate devbox --out "$tmp/devbox-2.json" >/dev/null 2>"$tmp/rotate.err" || code=$?
check "rotate exits 0" [ "$code" = 0 ]
check "after rotate the old SecretID fails" [ "$(login "$tmp/devbox-1.json")" != 200 ]
check "after rotate the new SecretID works (200)" [ "$(login "$tmp/devbox-2.json")" = 200 ]
check "after rotate devbox has exactly one SecretID" \
  [ "$(rootbao list -format=json auth/approle/role/host-devbox/secret-id | jq length)" = 1 ]
check "rotate printed no secret" bash -c '! grep -q "$0" "$1"' \
  "$(jq -r .secret_id "$tmp/devbox-2.json")" "$tmp/rotate.err"

status_line="$(hosts status devbox 2>&1)"
echo "     status: $status_line"
check "status shows one SecretID and the binding" \
  bash -c '[[ "$0" == *"secret_id_bound_cidrs=127.0.0.1/32 secret_ids=1"* ]]' "$status_line"

# ---------------------------------------------------------------------------
# The fleet provisioning service's management token stays on its own
# `fleet-host-*` roles. The policy is the one nix/services/openbao.nix renders
# (`fleetProvisionServicePolicy`), lifted out of the Nix indented string the way
# Nix strips it, so the server judges the shipped text, not a copy.
# ---------------------------------------------------------------------------

python3 - "$REPO/nix/services/openbao.nix" >"$tmp/policies/fleet-provision-service.hcl" <<'PY'
import sys, textwrap
src = open(sys.argv[1]).read()
marker = "fleetProvisionServicePolicy = ''"
start = src.index(marker) + len(marker)
end = src.index("'';", start)
sys.stdout.write(textwrap.dedent(src[start:end]).lstrip("\n"))
PY
check "the rendered fleet-provision-service policy has no auth/approle/role/* rule" \
  bash -c '! grep -q "^path \"auth/approle/role/\*\"" "$0"' "$tmp/policies/fleet-provision-service.hcl"
check "the rendered fleet-provision-service policy grants auth/approle/role/fleet-host-*" \
  grep -q '^path "auth/approle/role/fleet-host-\*"' "$tmp/policies/fleet-provision-service.hcl"
rootbao policy write fleet-provision-service "$tmp/policies/fleet-provision-service.hcl" >/dev/null
rootbao token create -policy=fleet-provision-service -no-default-policy -ttl=10m \
  -field=token >"$tmp/fleet.token"
{ printf 'X-Vault-Token: '; cat "$tmp/fleet.token"; printf '\n'; } >"$tmp/fleet.hdr"

fleet_req() { # method, path, [json body]; prints the status code
  curl -sS -o "$tmp/fleet.json" -w '%{http_code}' -X "$1" -H @"$tmp/fleet.hdr" \
    -H 'Content-Type: application/json' --data-binary "${3:-{\}}" "$BAO_ADDR/v1/$2"
}
check "fleet token minting a SecretID for host-homelab gets 403" \
  [ "$(fleet_req POST auth/approle/role/host-homelab/secret-id)" = 403 ]
check "fleet token rebinding the host-homelab role gets 403" \
  [ "$(fleet_req POST auth/approle/role/host-homelab '{"secret_id_bound_cidrs":["0.0.0.0/0"],"token_bound_cidrs":["0.0.0.0/0"]}')" = 403 ]
check "the refused rebind left host-homelab's CIDRs alone" want_role homelab 100.100.10.1/32
check "fleet token reading the host-homelab role-id gets 403" \
  [ "$(fleet_req GET auth/approle/role/host-homelab/role-id)" = 403 ]
check "fleet token creates fleet-host-test01 (204)" \
  [ "$(fleet_req POST auth/approle/role/fleet-host-test01 '{"token_policies":"fleet-host","token_ttl":600,"token_max_ttl":900,"bind_secret_id":true}')" = 204 ]
check "fleet token reads fleet-host-test01 (200)" \
  [ "$(fleet_req GET auth/approle/role/fleet-host-test01)" = 200 ]
check "fleet token mints a SecretID for fleet-host-test01 (200)" \
  [ "$(fleet_req POST auth/approle/role/fleet-host-test01/secret-id)" = 200 ]
rm -f -- "$tmp/fleet.json"
check "fleet token deletes fleet-host-test01 (204)" \
  [ "$(fleet_req DELETE auth/approle/role/fleet-host-test01)" = 204 ]
check "fleet-host-test01 is gone" \
  bash -c '! BAO_TOKEN="$0" "$1" read auth/approle/role/fleet-host-test01 >/dev/null 2>&1' "$root" "$BAO"
rm -f -- "$tmp/fleet.token" "$tmp/fleet.hdr" "$tmp/fleet.json"

# ---------------------------------------------------------------------------
# `just bao-rotate` end to end, in a scratch repo with a throwaway age key:
# mint (run locally instead of over ssh), sops create/set, read back, prune.
# ---------------------------------------------------------------------------

SOPS="${SOPS_BIN:-$(command -v sops || true)}"
[ -n "$SOPS" ] || { [ -x "$HOME/.nix-profile/bin/sops" ] && SOPS="$HOME/.nix-profile/bin/sops"; } || true
[ -n "$SOPS" ] || { [ -x "$REAL_HOME/.nix-profile/bin/sops" ] && SOPS="$REAL_HOME/.nix-profile/bin/sops"; } || true
if [ -z "$SOPS" ] || ! command -v age-keygen >/dev/null 2>&1; then
  if [ "$STRICT" = 1 ]; then
    fail "bao-rotate end to end: sops or age-keygen missing (STRICT=1)"
  else
    echo "SKIP bao-rotate end to end: sops or age-keygen missing"
  fi
else
  repo="$tmp/repo"
  mkdir -p "$repo/nix/services" "$repo/secrets" "$repo/scripts"
  cp "$REPO/nix/services/openbao.nix" "$repo/nix/services/"
  age-keygen -o "$tmp/age.key" 2>/dev/null
  recipient="$(age-keygen -y "$tmp/age.key")"
  printf 'creation_rules:\n  - path_regex: (^|/)secrets/devbox\\.yaml$\n    age: >-\n      %s\n' \
    "$recipient" >"$repo/.sops.yaml"

  rotate() {
    env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
      BAO_ROTATE_ROOT="$repo" BAO_ROTATE_SSH="" BAO_ROTATE_CMD="bash $SCRIPT" \
      SOPS_BIN="$SOPS" SOPS_AGE_KEY_FILE="$tmp/age.key" \
      python3 "$REPO/scripts/bao-rotate.py" "$@"
  }
  extract() {
    (cd "$repo" && SOPS_AGE_KEY_FILE="$tmp/age.key" "$SOPS" decrypt --extract '["openbao-approle.json"]' secrets/devbox.yaml) >"$1" 2>/dev/null ||
      echo '{}' >"$1"
  }

  code=0
  rotate devbox >"$tmp/r1.out" 2>&1 || code=$?
  check "bao-rotate devbox creates secrets/devbox.yaml (exit $code)" \
    bash -c '[ "$0" = 0 ] && [ -s "$1" ]' "$code" "$repo/secrets/devbox.yaml"
  check "bao-rotate prints path, bytes and sha256" \
    grep -q '^ok secrets/devbox.yaml openbao-approle.json: [0-9]* bytes, sha256:[0-9a-f]\{16\}, verified' "$tmp/r1.out"
  extract "$tmp/r1.json"
  check "the sops file holds only openbao-approle.json" \
    bash -c '[ "$(grep -E "^[^ #][^:]*:" "$0" | cut -d: -f1 | tr "\n" " ")" = "openbao-approle.json sops " ]' \
    "$repo/secrets/devbox.yaml"
  check "the stored credential is {role_id, secret_id}" jqe 'keys == ["role_id","secret_id"]' "$tmp/r1.json"
  check "bao-rotate printed no secret" bash -c '! grep -qF "$0" "$1"' \
    "$(jq -r .secret_id "$tmp/r1.json")" "$tmp/r1.out"
  check "the stored credential logs in (200)" [ "$(login "$tmp/r1.json")" = 200 ]
  check "the rotate pruned every other SecretID" \
    [ "$(rootbao list -format=json auth/approle/role/host-devbox/secret-id | jq length)" = 1 ]

  code=0
  rotate devbox >"$tmp/r2.out" 2>&1 || code=$?
  extract "$tmp/r2.json"
  check "a second bao-rotate re-encrypts with sops set (exit $code)" [ "$code" = 0 ]
  check "after bao-rotate the old SecretID fails" [ "$(login "$tmp/r1.json")" != 200 ]
  check "after bao-rotate the new SecretID works (200)" [ "$(login "$tmp/r2.json")" = 200 ]

  code=0
  out="$(rotate mumbai 2>&1)" || code=$?
  check "bao-rotate refuses a fleet host" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"not a workstation host"* ]]' "$code" "$out"
  code=0
  out="$(rotate macbook 2>&1)" || code=$?
  check "bao-rotate refuses a host whose .sops.yaml rule is not there yet" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"no .sops.yaml rule matches secrets/macbook.yaml"* ]]' "$code" "$out"
  n="$(rootbao list -format=json auth/approle/role/host-macbook/secret-id 2>/dev/null | jq length 2>/dev/null || true)"
  check "the refusals minted nothing for macbook" [ "${n:-0}" = 0 ]
fi

# ---------------------------------------------------------------------------
# `openbao-hosts seed homelab` (S04): a scratch sops file with throwaway values
# and a throwaway age key, pushed into the dev server's KV through sops
# exec-file. Never secrets/homelab.yaml.
# ---------------------------------------------------------------------------

if [ -z "$SOPS" ] || ! command -v age-keygen >/dev/null 2>&1; then
  if [ "$STRICT" = 1 ]; then
    fail "seed end to end: sops or age-keygen missing (STRICT=1)"
  else
    echo "SKIP seed end to end: sops or age-keygen missing"
  fi
else
  sk="$tmp/seed"
  mkdir -p "$sk"
  age-keygen -o "$sk/age.key" 2>/dev/null
  canary="seedcanary$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
  # Seven env keys in the EnvironmentFile shape: comments, `export`, quotes.
  python3 - "$sk/plain.yaml" "$canary" <<'PY'
import json, sys
path, c = sys.argv[1], sys.argv[2]
env = {
    "pi-stt-worker.env": "# settings\nPI_STT_PORT=8767\nPI_STT_MODEL=large-v3-turbo\n",
    "pi-telegram.env": f"PI_TELEGRAM_BOT_TOKEN=\"{c}-tg\"\nexport PI_TELEGRAM_PREFIX='!pi'\n",
    "pi-whatsapp.env": f"PI_WHATSAPP_PREFIX=!pi\nPI_WHATSAPP_API_BASE=http://127.0.0.1:8080/{c}\n",
    "pi-mcp-oauth.env": f"MCP_OAUTH_KEY={c}-mcp\n",
    "pi-opengateway.env": f"OPENGATEWAY_API_KEY={c}-ogw\n",
    "fleet-provision-postgres.env": f"FLEET_POSTGRES_PASSWORD={c}-pg\n",
    "fleet-provision-temporal.env": f"FLEET_TEMPORAL_DB_PASSWORD={c}-tmp\n",
    "openbao-snapshot-token": "not-an-env-key",
}
with open(path, "w") as f:
    for k, v in env.items():
        f.write(f"{k}: {json.dumps(v)}\n")
PY
  # From inside the scratch dir: the repo's .sops.yaml has no rule for it.
  (cd "$sk" && "$SOPS" encrypt --age "$(age-keygen -y age.key)" --input-type yaml --output-type yaml \
    plain.yaml >homelab.yaml)
  rm -f -- "$sk/plain.yaml"
  seed() {
    env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
      OPENBAO_SOPS_FILE="$sk/homelab.yaml" SOPS_AGE_KEY_FILE="$sk/age.key" PATH="$(dirname "$SOPS"):$PATH" \
      bash "$SCRIPT" seed "$@"
  }
  kvfield() { rootbao kv get -format=json "secret/$1" | jq -r --arg f "$2" '.data.data[$f]'; }

  code=0
  seed homelab >"$sk/s1.out" 2>&1 || code=$?
  check "seed homelab exits 0 (exit $code)" [ "$code" = 0 ]
  check "seed wrote seven entries" [ "$(grep -c '^openbao-hosts: wrote secret/' "$sk/s1.out")" = 7 ]
  check "pi-telegram.env becomes host/homelab/pi-telegram, quotes stripped" \
    [ "$(kvfield host/homelab/pi-telegram PI_TELEGRAM_BOT_TOKEN)" = "$canary-tg" ]
  check "an \`export\` line and single quotes are parsed" \
    [ "$(kvfield host/homelab/pi-telegram PI_TELEGRAM_PREFIX)" = '!pi' ]
  check "comments are skipped: pi-stt-worker has exactly its two fields" \
    [ "$(rootbao kv get -format=json secret/host/homelab/pi-stt-worker | jq -c '.data.data | keys')" = '["PI_STT_MODEL","PI_STT_PORT"]' ]
  check "pi-opengateway.env goes to shared/opengateway" \
    [ "$(kvfield shared/opengateway OPENGATEWAY_API_KEY)" = "$canary-ogw" ]
  check "pi-mcp-oauth.env goes to host/homelab/pi-mcp-oauth" \
    [ "$(kvfield host/homelab/pi-mcp-oauth MCP_OAUTH_KEY)" = "$canary-mcp" ]
  check "the fleet passwords go to their own host paths" \
    [ "$(kvfield host/homelab/fleet-provision-postgres FLEET_POSTGRES_PASSWORD) $(kvfield host/homelab/fleet-provision-temporal FLEET_TEMPORAL_DB_PASSWORD)" = "$canary-pg $canary-tmp" ]
  check "a key outside the map (openbao-snapshot-token) is never written" \
    bash -c '! BAO_TOKEN="$0" "$1" kv get secret/host/homelab/openbao-snapshot-token >/dev/null 2>&1' "$root" "$BAO"
  check "seed printed no value" bash -c '! grep -qF "$0" "$1"' "$canary" "$sk/s1.out"
  check "seed names field names, not values" grep -q 'field(s): PI_TELEGRAM_BOT_TOKEN,PI_TELEGRAM_PREFIX' "$sk/s1.out"
  check "seed left no scratch dir behind" bash -c '[ -z "$(ls -A "$0")" ]' "$tmp/run"
  hl2="$(rootbao token create -policy=host-homelab -no-default-policy -ttl=5m -field=token)"
  for p in host/homelab/pi-telegram shared/opengateway host/homelab/fleet-provision-temporal; do
    check "host-homelab reads seeded secret/data/$p (200)" \
      [ "$(curl -sS -o /dev/null -w '%{http_code}' -H "X-Vault-Token: $hl2" "$BAO_ADDR/v1/secret/data/$p")" = 200 ]
  done
  unset hl2

  # One key at a time: the runbook seeds a path just before its consumer switches.
  v0="$(rootbao kv metadata get -format=json secret/host/homelab/pi-whatsapp | jq .data.current_version)"
  t0="$(rootbao kv metadata get -format=json secret/host/homelab/pi-telegram | jq .data.current_version)"
  code=0
  seed homelab pi-whatsapp.env >"$sk/s2.out" 2>&1 || code=$?
  check "seed homelab pi-whatsapp.env writes only that path (exit $code)" \
    [ "$code $(grep -c 'wrote secret/' "$sk/s2.out") $(rootbao kv metadata get -format=json secret/host/homelab/pi-whatsapp | jq .data.current_version) $(rootbao kv metadata get -format=json secret/host/homelab/pi-telegram | jq .data.current_version)" = "0 1 $((v0 + 1)) $t0" ]
  code=0
  out="$(seed homelab pi-slack-mcp.env 2>&1)" || code=$?
  check "seed refuses a key outside the map" bash -c '[ "$0" = 1 ] && [[ "$1" == *"is not a sops env key of homelab"* ]]' "$code" "$out"
  code=0
  out="$(seed devbox 2>&1)" || code=$?
  check "seed refuses a host with no env keys" bash -c '[ "$0" = 1 ] && [[ "$1" == *"no sops env keys to seed"* ]]' "$code" "$out"

  # A key bao-exec would refuse stops the whole run before any write.
  printf 'pi-whatsapp.env: "LD_PRELOAD=/tmp/x.so\\n"\n' >"$sk/bad.plain.yaml"
  (cd "$sk" && "$SOPS" encrypt --age "$(age-keygen -y age.key)" --input-type yaml --output-type yaml \
    bad.plain.yaml >bad.yaml)
  rm -f -- "$sk/bad.plain.yaml"
  v1="$(rootbao kv metadata get -format=json secret/host/homelab/pi-whatsapp | jq .data.current_version)"
  code=0
  out="$(env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
    OPENBAO_SOPS_FILE="$sk/bad.yaml" SOPS_AGE_KEY_FILE="$sk/age.key" PATH="$(dirname "$SOPS"):$PATH" \
    bash "$SCRIPT" seed homelab pi-whatsapp.env 2>&1)" || code=$?
  check "a reserved field name refuses the seed and writes nothing" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"field name(s) bao-exec refuses: LD_PRELOAD"* ]] && [ "$2" = "$3" ]' \
    "$code" "$out" "$v1" "$(rootbao kv metadata get -format=json secret/host/homelab/pi-whatsapp | jq .data.current_version)"
  rm -f -- "$sk/age.key"

  # put-env / put-value: the plaintext files and the path-read credentials,
  # which are not in sops, go in on stdin.
  ophosts() {
    env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" bash "$SCRIPT" "$@"
  }
  printf '# browserbase\nBROWSERBASE_API_KEY="%s-bb"\nBROWSERBASE_PROJECT_ID=proj\n' "$canary" >"$sk/pi-browserbase.env"
  code=0
  ophosts put-env host/homelab/pi-browserbase <"$sk/pi-browserbase.env" >"$sk/p1.out" 2>&1 || code=$?
  check "put-env writes an env file from stdin (exit $code)" \
    [ "$(kvfield host/homelab/pi-browserbase BROWSERBASE_API_KEY) $(kvfield host/homelab/pi-browserbase BROWSERBASE_PROJECT_ID)" = "$canary-bb proj" ]
  tokens="$(printf 'aviral:%s\nphone:%s\n' "$canary$canary" "$(printf 'c%.0s' $(seq 32))")"
  code=0
  printf '%s\n' "$tokens" | ophosts put-value host/homelab/pi-stt-tokens PI_STT_TOKENS >"$sk/p2.out" 2>&1 || code=$?
  check "put-value stores a multi-line value byte for byte (exit $code)" \
    [ "$(kvfield host/homelab/pi-stt-tokens PI_STT_TOKENS)" = "$tokens" ]
  check "put-env and put-value printed no value" bash -c '! grep -qF "$0" "$1" "$2"' "$canary" "$sk/p1.out" "$sk/p2.out"
  code=0
  out="$(printf 'x' | ophosts put-value host/homelab/pi-stt-tokens LD_PRELOAD 2>&1)" || code=$?
  check "put-value refuses a reserved field name" bash -c '[ "$0" = 1 ] && [[ "$1" == *"refusing field name"* ]]' "$code" "$out"
  code=0
  out="$(ophosts put-value host/homelab/pi-semianalysis-cookie PI_SEMIANALYSIS_COOKIE </dev/null 2>&1)" || code=$?
  check "put-value refuses an empty stdin and writes nothing" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"stdin was empty"* ]] && ! BAO_TOKEN="$2" "$3" kv get secret/host/homelab/pi-semianalysis-cookie >/dev/null 2>&1' \
    "$code" "$out" "$root" "$BAO"
  code=0
  out="$(printf 'a=1\n' | ophosts put-env ../etc 2>&1)" || code=$?
  check "put-env refuses a bad KV path" bash -c '[ "$0" = 1 ] && [[ "$1" == *"refusing KV path"* ]]' "$code" "$out"
  rm -f -- "$sk/pi-browserbase.env"
fi

elapsed=$(($(date +%s) - started))
echo
if [ "$FAIL" -gt 0 ]; then
  echo "bao-hosts: $FAIL failed, $PASS passed (${elapsed}s)"
  exit 1
fi
echo "bao-hosts: $PASS passed, 0 failed (${elapsed}s)"
