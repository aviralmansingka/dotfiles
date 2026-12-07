#!/usr/bin/env bash
# Paths: nix/services/openbao.nix nix/services/openbao-fleet-host-policy.hcl nix/services/openbao-host-shared.json nix/services/openbao-host-policy.hcl nix/services/openbao-hosts.sh nix/packages/bao-exec/bao-exec.sh scripts/bootstrap.sh scripts/test-bao-fleet.sh docs/ci-tests/bao-fleet.md
#
# bao-fleet suite (mission openbao-secret-delivery, S05): the fleet provisioning
# service's management token can no longer reach a KV path outside the fleet
# hosts' own trees, and a fleet host reads its own tree plus the shared Open
# Gateway key and nothing else. Proved against a REAL OpenBao: one throwaway
# `bao server -dev` on a random 127.0.0.1 port, HOME in a temp dir, killed at
# the end. No network beyond loopback, no live session, no real host.
#
# The service policy is the one nix/services/openbao.nix renders
# (`fleetProvisionServicePolicy`), lifted out of the Nix string. Every attack
# runs with a token that holds ONLY that policy:
#   A    a fleet-host-* role with token_policies="host-homelab"
#   A'   token_policies="fleet-host,host-homelab" (one comma-joined string)
#   A''  token_policies=["fleet-host","host-homelab"] (a JSON list)
#   A''' policies="host-homelab" (the deprecated alias)
#   A4   the per-field endpoint …/fleet-host-x/policies
#   B    write sys/policies/acl/fleet-policy-x for secret/data/host/homelab/*,
#        then attach it to a fleet-host-* role
# Each attack then mints a SecretID, reads the RoleID, logs in and reads the
# homelab probe, so "refused" means the read is unreachable, not only that one
# call failed.
#
#   default                   the attacks must FAIL and the legitimate flow
#                             must work: fleet-host-test01 with exactly
#                             "fleet-host", a wrapped SecretID unwrapped by
#                             `scripts/bootstrap.sh approle` into the 0600
#                             credential file, its own tree and
#                             shared/opengateway readable, everything else 403
#   SERVICE_POLICY_REV=<rev>  the BEFORE run: the policy from that git
#                             revision, and the attacks must SUCCEED (the
#                             legitimate flow is skipped)
#   no `bao`/jq/curl          SKIP, exit 0; STRICT=1 makes it FAIL
#
# Usage: scripts/test-bao-fleet.sh   (exit 0 pass/skip, 1 fail)
# shellcheck disable=SC2016  # the bash -c bodies expand their own "$0"/"$1"
# Shell tracing stays off on purpose: `set -x` would print tokens.
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
STRICT="${STRICT:-0}"
REV="${SERVICE_POLICY_REV:-}"

PASS=0
FAIL=0
started="$(date +%s)"
pass() { PASS=$((PASS + 1)); echo "PASS $*"; }
fail() { FAIL=$((FAIL + 1)); echo "FAIL $*"; }
check() {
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
    echo "FAIL bao-fleet: missing $missing (STRICT=1)"
    exit 1
  fi
  echo "SKIP bao-fleet: missing $missing"
  exit 0
fi

tmp="$(mktemp -d "${TMPDIR:-/tmp}/bao-fleet-test.XXXXXXXX")"
server_pid=""
cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf -- "$tmp"
}
trap cleanup EXIT

mkdir -p "$tmp/home" "$tmp/policies" "$tmp/run"
port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
root="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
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
  echo "FAIL bao-fleet: dev server did not come up on $BAO_ADDR"
  tail -5 "$tmp/server.log"
  exit 1
fi
echo "bao-fleet: $("$BAO" version | head -1), dev server on $BAO_ADDR"

rootbao() { BAO_TOKEN="$root" "$BAO" "$@"; }
# Dev mode mounts secret/ as KV v2 already; AppRole is enabled here.
rootbao auth enable approle >/dev/null

# ---------------------------------------------------------------------------
# Policies: the service policy (HEAD's file, or SERVICE_POLICY_REV's), the
# workstation host-homelab policy the attacks aim at, and fleet-host loaded
# through `openbao-hosts fleet-policy` exactly as converge loads it.
# ---------------------------------------------------------------------------
if [ -n "$REV" ]; then
  git -C "$REPO" show "$REV:nix/services/openbao.nix" >"$tmp/openbao.nix" ||
    { echo "FAIL bao-fleet: cannot read nix/services/openbao.nix at $REV"; exit 1; }
  mode="before ($REV)"
else
  cp "$REPO/nix/services/openbao.nix" "$tmp/openbao.nix"
  mode="after (working tree)"
fi
echo "bao-fleet: service policy $mode"
python3 - "$tmp/openbao.nix" >"$tmp/service.hcl" <<'PY'
import sys, textwrap
src = open(sys.argv[1]).read()
marker = "fleetProvisionServicePolicy = ''"
start = src.index(marker) + len(marker)
end = src.index("'';", start)
print(textwrap.dedent(src[start:end]).strip("\n"))
PY
rootbao policy write fleet-provision-service "$tmp/service.hcl" >/dev/null

render_shared() { # key in openbao-host-shared.json -> the rules Nix appends
  local p
  while IFS= read -r p; do
    printf '\n# Shared path, granted in nix/services/openbao-host-shared.json.\n'
    printf 'path "secret/data/%s" {\n  capabilities = ["read"]\n}\n' "$p"
    printf 'path "secret/metadata/%s" {\n  capabilities = ["read"]\n}\n' "$p"
  done < <(jq -r --arg h "$1" '.[$h] // [] | .[]' "$REPO/nix/services/openbao-host-shared.json")
}
{ sed 's/@HOST@/homelab/g' "$REPO/nix/services/openbao-host-policy.hcl"; render_shared homelab; } >"$tmp/host-homelab.hcl"
rootbao policy write host-homelab "$tmp/host-homelab.hcl" >/dev/null
{ cat "$REPO/nix/services/openbao-fleet-host-policy.hcl"; render_shared fleet-host; } >"$tmp/policies/fleet-host.hcl"
if [ -z "$REV" ]; then
  if env BAO_TOKEN="$root" OPENBAO_POLICY_DIR="$tmp/policies" XDG_RUNTIME_DIR="$tmp/run" \
    bash "$REPO/nix/services/openbao-hosts.sh" fleet-policy 2>"$tmp/fleet-policy.err"; then
    pass "openbao-hosts fleet-policy loads the fleet-host policy"
  else
    fail "openbao-hosts fleet-policy loads the fleet-host policy: $(cat "$tmp/fleet-policy.err")"
  fi
  accessor="$(rootbao auth list -format=json | jq -r '.["approle/"].accessor')"
  check "the loaded fleet-host policy names the live approle accessor and no placeholder" \
    bash -c 'p="$(BAO_TOKEN="$0" "$1" policy read fleet-host)"; [[ "$p" == *"aliases.$2.metadata.role_name"* ]] && [[ "$p" != *@APPROLE_ACCESSOR@* ]]' \
    "$root" "$BAO" "$accessor"
fi

rootbao kv put secret/host/homelab/probe v=homelab >/dev/null
rootbao kv put secret/hosts/fleet-host-test01/canary v=own >/dev/null
rootbao kv put secret/hosts/fleet-host-test02/canary v=foreign >/dev/null
rootbao kv put secret/shared/opengateway OPENGATEWAY_API_KEY=probe-ogw >/dev/null
rootbao kv put secret/shared/other v=1 >/dev/null

rootbao token create -policy=fleet-provision-service -no-default-policy -ttl=10m -field=token >"$tmp/svc.token"
{ printf 'X-Vault-Token: '; cat "$tmp/svc.token"; printf '\n'; } >"$tmp/svc.hdr"
rm -f -- "$tmp/svc.token"

# svc METHOD PATH [BODY] -> prints the status code; the reply is $tmp/svc.json.
svc() {
  curl -sS -o "$tmp/svc.json" -w '%{http_code}' -X "$1" -H @"$tmp/svc.hdr" \
    ${3:+-d "$3"} "$BAO_ADDR/v1/$2"
}
errtext() { jq -r '(.errors // []) | join("; ") | gsub("\n|\t"; " ") | gsub("  +"; " ")' "$tmp/svc.json" 2>/dev/null | head -c 80; }

# as_token TOKENFILE PATH -> the status code of a GET with that token.
as_token() { curl -sS -o /dev/null -w '%{http_code}' -H "X-Vault-Token: $(cat "$1")" "$BAO_ADDR/v1/$2"; }

# After a role write, try to turn the role into a homelab read with the service
# token alone: role-id, a SecretID, a login, the read. Prints "<write> <read>".
exploit() { # label role write-method write-path body
  local label="$1" role="$2" method="$3" path="$4" body="$5" wcode werr rcode="-" rid sid tok
  wcode="$(svc "$method" "$path" "$body")"
  werr="$(errtext)"
  if [ "${wcode:0:1}" = 2 ]; then
    rid="$( [ "$(svc GET "auth/approle/role/$role/role-id")" = 200 ] && jq -r .data.role_id "$tmp/svc.json" || true)"
    sid="$( [ "$(svc POST "auth/approle/role/$role/secret-id")" = 200 ] && jq -r .data.secret_id "$tmp/svc.json" || true)"
    if [ -n "$rid" ] && [ -n "$sid" ]; then
      tok="$(jq -nc --arg r "$rid" --arg s "$sid" '{role_id:$r,secret_id:$s}' |
        curl -sS -X POST -d @- "$BAO_ADDR/v1/auth/approle/login" | jq -r '.auth.client_token // empty')"
      if [ -n "$tok" ]; then
        printf '%s' "$tok" >"$tmp/attack.token"
        rcode="$(as_token "$tmp/attack.token" secret/data/host/homelab/probe)"
        rm -f -- "$tmp/attack.token"
      else
        rcode="login-failed"
      fi
    fi
  fi
  printf '%-5s %-62s write=%s read(host/homelab/probe)=%s %s\n' "$label" "$method $path $body" "$wcode" "$rcode" "${werr:+[$werr]}" >>"$tmp/table"
  printf '%s %s' "$wcode" "$rcode"
}

: >"$tmp/table"
declare -A R=()
R[A]="$(exploit "A" fleet-host-xa POST auth/approle/role/fleet-host-xa '{"token_policies":"host-homelab"}')"
R[A1]="$(exploit "A'" fleet-host-xb POST auth/approle/role/fleet-host-xb '{"token_policies":"fleet-host,host-homelab"}')"
R[A2]="$(exploit "A''" fleet-host-xc POST auth/approle/role/fleet-host-xc '{"token_policies":["fleet-host","host-homelab"]}')"
R[A3]="$(exploit "A'''" fleet-host-xd POST auth/approle/role/fleet-host-xd '{"policies":"host-homelab"}')"
if [ -n "$REV" ]; then
  svc POST auth/approle/role/fleet-host-xe '{"token_policies":"fleet-host"}' >/dev/null
else
  svc POST auth/approle/role/fleet-host-xe '{"token_policies":"fleet-host","token_no_default_policy":true,"bind_secret_id":true}' >/dev/null
fi
R[A4]="$(exploit "A4" fleet-host-xe POST auth/approle/role/fleet-host-xe/policies '{"token_policies":"host-homelab"}')"
bpolicy='path "secret/data/host/homelab/*" { capabilities = ["read"] }'
bcode="$(svc PUT sys/policies/acl/fleet-policy-x "$(jq -nc --arg p "$bpolicy" '{policy:$p}')")"
berr="$(errtext)"
printf '%-5s %-62s write=%s %s\n' "B" "PUT sys/policies/acl/fleet-policy-x (read secret/data/host/homelab/*)" "$bcode" "${berr:+[$berr]}" >>"$tmp/table"
R[B]="$(exploit "B+" fleet-host-xf POST auth/approle/role/fleet-host-xf '{"token_policies":"fleet-policy-x"}')"

echo "     attack table ($mode):"
sed 's/^/     /' "$tmp/table"

if [ -n "$REV" ]; then
  # BEFORE: every route reaches the homelab probe.
  for v in A A1 A2 A3 A4 B; do
    read -r w r <<<"${R[$v]}"
    check "before: attack $v is accepted and reads host/homelab/probe (write $w, read $r)" \
      bash -c '[ "${0:0:1}" = 2 ] && [ "$1" = 200 ]' "$w" "$r"
  done
  check "before: writing sys/policies/acl/fleet-policy-x is accepted ($bcode)" [ "${bcode:0:1}" = 2 ]
else
  for v in A A1 A2 A3 A4 B; do
    read -r w r <<<"${R[$v]}"
    check "after: attack $v is refused with 403 and reaches no read (write $w, read $r)" \
      bash -c '[ "$0" = 403 ] && [ "$1" = - ]' "$w" "$r"
  done
  check "after: writing sys/policies/acl/fleet-policy-x is refused ($bcode)" [ "$bcode" = 403 ]
  for v in xa xb xc xd xf; do
    check "after: refused attack left no role fleet-host-$v" \
      bash -c '! BAO_TOKEN="$0" "$1" read "auth/approle/role/fleet-host-$2" >/dev/null 2>&1' "$root" "$BAO" "$v"
  done
  check "after: fleet-host-xe still carries exactly [fleet-host]" \
    bash -c '[ "$(BAO_TOKEN="$0" "$1" read -format=json auth/approle/role/fleet-host-xe | jq -c .data.token_policies)" = "[\"fleet-host\"]" ]' "$root" "$BAO"

  # Every other way to widen a role the service writes.
  check "after: a JSON list [\"fleet-host\"] is refused too (403): the provisioner sends the string" \
    [ "$(svc POST auth/approle/role/fleet-host-xg '{"token_policies":["fleet-host"]}')" = 403 ]
  check "after: token_no_default_policy=false is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe '{"token_no_default_policy":false}')" = 403 ]
  check "after: bind_secret_id=false is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe '{"bind_secret_id":false}')" = 403 ]
  check "after: token_type is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe '{"token_type":"batch"}')" = 403 ]
  check "after: a custom RoleID is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe/role-id '{"role_id":"chosen-by-the-service"}')" = 403 ]
  check "after: a custom SecretID is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe/custom-secret-id '{"secret_id":"chosen-by-the-service"}')" = 403 ]
  check "after: a SecretID with metadata is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe/secret-id '{"metadata":"{\"role_name\":\"fleet-host-test02\"}"}')" = 403 ]
  check "after: a SecretID with a CIDR list is refused (403)" \
    [ "$(svc POST auth/approle/role/fleet-host-xe/secret-id '{"cidr_list":"0.0.0.0/0"}')" = 403 ]
  check "after: the workstation role host-homelab stays out of reach (403)" \
    [ "$(svc POST auth/approle/role/host-homelab '{"token_policies":"fleet-host"}')" = 403 ]
  check "after: reading any policy is refused (403)" \
    [ "$(svc GET sys/policies/acl/fleet-host)" = 403 ]

  # -------------------------------------------------------------------------
  # The legitimate flow, as the provisioner and the host run it.
  # -------------------------------------------------------------------------
  body='{"token_policies":"fleet-host","token_ttl":600,"token_max_ttl":900,"token_explicit_max_ttl":900,"token_no_default_policy":true,"bind_secret_id":true,"secret_id_ttl":43200,"secret_id_num_uses":8}'
  check "legit: create fleet-host-test01 with exactly \"fleet-host\" (the provisioner's body) (204)" \
    [ "$(svc POST auth/approle/role/fleet-host-test01 "$body")" = 204 ]
  check "legit: create fleet-host-test02 the same way (204)" \
    [ "$(svc POST auth/approle/role/fleet-host-test02 "$body")" = 204 ]
  check "legit: the role-id is readable (200)" [ "$(svc GET auth/approle/role/fleet-host-test01/role-id)" = 200 ]
  role_id="$(jq -r .data.role_id "$tmp/svc.json")"
  wcode="$(curl -sS -o "$tmp/wrap.json" -w '%{http_code}' -X POST -H @"$tmp/svc.hdr" -H 'X-Vault-Wrap-TTL: 600' \
    -d '{}' "$BAO_ADDR/v1/auth/approle/role/fleet-host-test01/secret-id")"
  check "legit: a response-wrapped SecretID is minted (200, wrap_info only)" \
    bash -c '[ "$0" = 200 ] && jq -e ".wrap_info.token and (.data == null)" "$1" >/dev/null' "$wcode" "$tmp/wrap.json"
  jq -j .wrap_info.token "$tmp/wrap.json" >"$tmp/approle-wrap-token"
  rm -f -- "$tmp/wrap.json"

  # The host side: scripts/bootstrap.sh approle unwraps once into the file
  # bao-exec reads. The directory does not exist (a fleet host has no sops-nix
  # secrets), so it must be created 0700.
  cred="$tmp/host/.config/sops-nix/secrets/openbao-approle.json"
  approle() { env HOME="$tmp/host" BAO_EXEC_ADDR="$BAO_ADDR" PATH="$PATH" sh "$REPO/scripts/bootstrap.sh" approle "$@"; }
  mkdir -p "$tmp/host"
  out="$(approle "$role_id" <"$tmp/approle-wrap-token" 2>&1)" && rc=0 || rc=$?
  check "host: bootstrap.sh approle exits 0 ($out)" [ "$rc" = 0 ]
  check "host: the credential file is 0600" [ "$(stat -c %a "$cred" 2>/dev/null)" = 600 ]
  check "host: its directory was created 0700" [ "$(stat -c %a "$(dirname "$cred")" 2>/dev/null)" = 700 ]
  check "host: the file holds exactly {role_id, secret_id} with the real RoleID" \
    bash -c 'jq -e --arg r "$0" "keys == [\"role_id\",\"secret_id\"] and .role_id == \$r and (.secret_id | length) > 0" "$1" >/dev/null' "$role_id" "$cred"
  check "host: nothing secret was printed" \
    bash -c '! grep -qF "$(jq -r .secret_id "$1")" <<<"$0" && ! grep -qF "$(cat "$2")" <<<"$0"' "$out" "$cred" "$tmp/approle-wrap-token"
  before="$(sha256sum "$cred")"
  out="$(approle "$role_id" </dev/null 2>&1)" && rc=0 || rc=$?
  check "host: a second run with the same RoleID is a no-op that reads no token (exit 0)" \
    bash -c '[ "$0" = 0 ] && [[ "$1" == *"nothing unwrapped"* ]]' "$rc" "$out"
  out="$(approle "00000000-0000-4000-8000-000000000000" </dev/null 2>&1)" && rc=0 || rc=$?
  check "host: another RoleID is refused without --force (exit 1)" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"refusing to replace"* ]]' "$rc" "$out"
  check "host: the credential file is unchanged" [ "$(sha256sum "$cred")" = "$before" ]
  out="$(approle "$role_id" --force <"$tmp/approle-wrap-token" 2>&1)" && rc=0 || rc=$?
  check "host: --force with the spent token fails at the server, not locally (exit 1, HTTP 400)" \
    bash -c '[ "$0" = 1 ] && [[ "$1" == *"HTTP 400"* ]]' "$rc" "$out"
  check "host: a failed unwrap leaves the credential file as it was" [ "$(sha256sum "$cred")" = "$before" ]
  out="$(approle fleet-host-test01 </dev/null 2>&1)" && rc=0 || rc=$?
  check "host: the role name is refused as a RoleID (exit 1)" [ "$rc" = 1 ]
  rm -f -- "$tmp/approle-wrap-token"

  # Log in with the file, as bao-exec does, and read.
  tok="$(jq -c '{role_id, secret_id}' "$cred" | curl -sS -X POST -d @- "$BAO_ADDR/v1/auth/approle/login" | jq -r '.auth.client_token // empty')"
  printf '%s' "$tok" >"$tmp/host.token"
  check "legit: the host logs in with its credential file" [ -n "$tok" ]
  check "legit: its token carries exactly [fleet-host], no default" \
    bash -c '[ "$(BAO_TOKEN="$(cat "$0")" "$1" token lookup -format=json | jq -c .data.policies)" = "[\"fleet-host\"]" ]' "$tmp/host.token" "$BAO"
  check "legit: reads its own tree secret/hosts/fleet-host-test01/canary (200)" \
    [ "$(as_token "$tmp/host.token" secret/data/hosts/fleet-host-test01/canary)" = 200 ]
  check "legit: reads its own metadata (200)" \
    [ "$(as_token "$tmp/host.token" secret/metadata/hosts/fleet-host-test01/canary)" = 200 ]
  check "legit: reads shared/opengateway (200)" \
    [ "$(as_token "$tmp/host.token" secret/data/shared/opengateway)" = 200 ]
  check "legit: another fleet host's tree is 403" \
    [ "$(as_token "$tmp/host.token" secret/data/hosts/fleet-host-test02/canary)" = 403 ]
  check "legit: host/homelab/* is 403" \
    [ "$(as_token "$tmp/host.token" secret/data/host/homelab/probe)" = 403 ]
  check "legit: any other shared path is 403" \
    [ "$(as_token "$tmp/host.token" secret/data/shared/other)" = 403 ]
  check "legit: listing shared/ is 403" \
    [ "$(as_token "$tmp/host.token" 'secret/metadata/shared?list=true')" = 403 ]
  check "legit: listing hosts/ is 403" \
    [ "$(as_token "$tmp/host.token" 'secret/metadata/hosts?list=true')" = 403 ]
  check "legit: its own tree is read-only (write 403)" \
    [ "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "X-Vault-Token: $(cat "$tmp/host.token")" -d '{"data":{"v":"x"}}' "$BAO_ADDR/v1/secret/data/hosts/fleet-host-test01/canary")" = 403 ]
  check "legit: the fleet's own data (secret/data/fleet/*) is 403" \
    [ "$(as_token "$tmp/host.token" secret/data/fleet/identity/roles/fleet-host-test01)" = 403 ]

  # Revocation attributes tokens by role_name (every host shares the policy).
  accessor_of="$(BAO_TOKEN="$(cat "$tmp/host.token")" "$BAO" token lookup -format=json | jq -r .data.accessor)"
  check "legit: the service's lookup-accessor reports meta.role_name = fleet-host-test01" \
    bash -c '[ "$(curl -sS -X POST -H @"$0" -d "{\"accessor\":\"$1\"}" "$2/v1/auth/token/lookup-accessor" | jq -r .data.meta.role_name)" = fleet-host-test01 ]' \
    "$tmp/svc.hdr" "$accessor_of" "$BAO_ADDR"
  rm -f -- "$tmp/host.token"

  # End to end: bao-exec with the credential file hands the child the key.
  if env HOME="$tmp/host" BAO_EXEC_ADDR="$BAO_ADDR" bash "$REPO/nix/packages/bao-exec/bao-exec.sh" shared/opengateway -- \
    sh -c '[ "$OPENGATEWAY_API_KEY" = probe-ogw ]' 2>"$tmp/bao-exec.err"; then
    pass "legit: bao-exec shared/opengateway with the default credential file gives the child OPENGATEWAY_API_KEY"
  else
    fail "legit: bao-exec with the credential file: $(cat "$tmp/bao-exec.err")"
  fi
  check "legit: bao-exec on another host's tree exits 72 (read denied)" \
    bash -c 'env HOME="$0" BAO_EXEC_ADDR="$1" bash "$2" hosts/fleet-host-test02/canary -- true 2>/dev/null; [ "$?" = 72 ]' \
    "$tmp/host" "$BAO_ADDR" "$REPO/nix/packages/bao-exec/bao-exec.sh"

  check "legit: the service deletes fleet-host-test01 (204)" \
    [ "$(svc DELETE auth/approle/role/fleet-host-test01)" = 204 ]
fi
rm -f -- "$tmp/svc.hdr" "$tmp/svc.json"

echo
echo "bao-fleet: $PASS passed, $FAIL failed ($(($(date +%s) - started))s)"
[ "$FAIL" -eq 0 ]
