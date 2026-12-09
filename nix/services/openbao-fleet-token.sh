set -euo pipefail

umask 077

addr="${BAO_ADDR:-http://127.0.0.1:8200}"
policy_dir="${OPENBAO_POLICY_DIR:-$HOME/.config/openbao/policies}"
init_file="${OPENBAO_INIT_FILE:-$HOME/.config/sops-nix/secrets/openbao-init.json}"
token_file="${FLEET_OPENBAO_TOKEN_FILE:-$HOME/.config/fleet-provision/openbao-token}"
period="${OPENBAO_TOKEN_PERIOD:-87600h}"
policies="@POLICIES@"

export BAO_ADDR="$addr"

die() {
  echo "openbao-fleet-token: $*" >&2
  exit 1
}

note() {
  echo "openbao-fleet-token: $*" >&2
}

[ -n "$policies" ] || die "the declared policy set is empty; nothing would be granted"

[ -r "$init_file" ] || die "no init escrow at $init_file (docs/secrets.md, Runbook 5)"
BAO_TOKEN="$(jq -r '.root_token // empty' -- "$init_file")"
[ -n "$BAO_TOKEN" ] || die "$init_file holds no root_token"
export BAO_TOKEN

tmpdir=""
tmp_token=""
cleanup() {
  if [ -n "$tmpdir" ]; then rm -rf -- "$tmpdir"; fi
  if [ -n "$tmp_token" ]; then rm -f -- "$tmp_token"; fi
}
trap cleanup EXIT

tmpdir="$(mktemp -d "${XDG_RUNTIME_DIR:-/tmp}/openbao-fleet-token.XXXXXXXX")"
chmod 700 -- "$tmpdir"

args=()
# shellcheck disable=SC2086 # deliberate: the set is a space-separated list, not a filename
for p in $policies; do
  if [ -f "$policy_dir/$p.hcl" ]; then
    bao policy write "$p" "$policy_dir/$p.hcl" >/dev/null
    note "loaded policy $p from $policy_dir/$p.hcl"
  elif bao policy read "$p" >/dev/null 2>&1; then
    note "policy $p is already on the cluster (the flake renders no file for it)"
  else
    die "policy $p is neither rendered in $policy_dir nor loaded on the cluster"
  fi
  args+=("-policy=$p")
done

bao token create \
  -orphan \
  -period="$period" \
  -display-name=fleet-provision-service \
  "${args[@]}" \
  -format=json >"$tmpdir/create.json" ||
  die "token create failed; is the node unsealed? (docs/secrets.md, Runbook 5)"

install -d -m 0700 "$(dirname -- "$token_file")"
tmp_token="$(mktemp "$token_file.XXXXXXXX")"
jq -r '.auth.client_token // empty' "$tmpdir/create.json" >"$tmp_token"
[ -s "$tmp_token" ] || die "token create returned no token"
chmod 600 -- "$tmp_token"
mv -f -- "$tmp_token" "$token_file"
tmp_token=""

jq -c '.auth | {accessor, policies: .token_policies, period, ttl: .lease_duration}' \
  "$tmpdir/create.json" >&2 ||
  note "could not summarise the new token; the file is written either way"

note "wrote $token_file ($(wc -c <"$token_file" | tr -d ' ') B) for policies: $policies"
note "a previous accessor still listed by 'bao list auth/token/accessors' is retired with: bao token revoke -accessor <accessor>"
note "the API and worker read the file at start: systemctl --user restart fleet-provision fleet-provision-worker"
