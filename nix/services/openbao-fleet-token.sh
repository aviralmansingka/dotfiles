# Body of `openbao-fleet-token`, rendered by pkgs.writeShellApplication from
# nix/services/openbao.nix — which supplies the shebang, `set -euo pipefail`, a
# PATH built from the runtimeInputs (`bao`, `jq`, `coreutils`), and substitutes
# `@POLICIES@` with the `fleetProvisionTokenPolicies` list declared there.
#
# One job: mint the fleet provisioning service's management token with exactly
# the policy set the flake declares, and write it to the 0600 file the API and
# the worker read at start.
#
# Why this exists at all: an issued token's policies cannot be edited. When the
# service needed `sudo` on `auth/token/accessors` (its own teardown enumerates
# and revokes issued tokens) the cluster had to be changed by hand, and the
# repo kept no record of what the token carried — so the next reader could not
# tell a policy defect from a code defect (artifacts/006/step-04.md §10.2). The
# policy documents are rendered by the flake, and this script is the only thing
# that turns them into the token the service holds.
#
# Two properties, the same ones openbao-agents.sh carries:
#
#   - No token value is ever printed, passed as an argument, or put in an
#     environment value. The root token is read out of the sops-deployed escrow
#     by jq straight into BAO_TOKEN, and the new token travels from `bao` through
#     jq into a 0600 file inside the target directory, which is then renamed into
#     place. Only the accessor (an identifier, not a credential) is printed.
#   - It is idempotent in the sense that it converges: every run leaves the file
#     holding a token with the declared set. It does not revoke the previous
#     token, because the previous value is not readable as an accessor without
#     self-management the token deliberately does not have; the note it prints
#     names the command that retires it.
#
# Usage: openbao-fleet-token          (no arguments; the set comes from the flake)
#
# Environment overrides, for a runbook rehearsal on another host:
#   BAO_ADDR                  default http://127.0.0.1:8200
#   OPENBAO_INIT_FILE         default ~/.config/sops-nix/secrets/openbao-init.json
#   OPENBAO_POLICY_DIR        default ~/.config/openbao/policies
#   FLEET_OPENBAO_TOKEN_FILE  default ~/.config/fleet-provision/openbao-token
#   OPENBAO_TOKEN_PERIOD      default 87600h (see the note at `period` below)
#
# Exit codes: 0 on success, 1 on a real failure.
set -euo pipefail

umask 077

addr="${BAO_ADDR:-http://127.0.0.1:8200}"
policy_dir="${OPENBAO_POLICY_DIR:-$HOME/.config/openbao/policies}"
init_file="${OPENBAO_INIT_FILE:-$HOME/.config/sops-nix/secrets/openbao-init.json}"
token_file="${FLEET_OPENBAO_TOKEN_FILE:-$HOME/.config/fleet-provision/openbao-token}"
# The token store's default lease TTL is 768h and nothing renews a management
# token the service reads once at start, so a token minted at the default is a
# scheduled 403. A period makes the token renewable without an explicit max TTL;
# the default period is long because the only renewal path is an operator, and
# what this replaced was a management token that had already silently lapsed.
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

# The root token, from the escrow the unseal unit already reads. It never leaves
# this variable: no argument, no child environment, no line on a terminal.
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

# Load what the flake renders; take a policy the flake renders no file for as
# already loaded (the agent policies come from `openbao-agents`). Either way the
# policy is on the cluster before a token names it, because a token that names a
# missing policy is silently weaker, not obviously broken.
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
# Same directory as the target, so the rename below is atomic: the service never
# reads a half-written token.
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
