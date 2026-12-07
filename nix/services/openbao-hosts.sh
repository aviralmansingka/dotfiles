# Body of `openbao-hosts`, rendered by pkgs.writeShellApplication from
# nix/services/openbao.nix (shebang, `set -euo pipefail`, and a PATH that puts
# `bao`, `jq` and coreutils ahead of the login PATH).
#
# One AppRole per workstation: homelab, devbox, the Mac. The host set is the
# policy files the flake renders, `~/.config/openbao/policies/host-<name>.hcl`
# (the `hosts` list in openbao.nix), and each host gets:
#
#   policy host-<name>   read on secret/{data,metadata}/host/<name>/* only
#   role   host-<name>   token_ttl = token_max_ttl = 15m, no default policy,
#                        secret_id_ttl = 0 (no expiry), unlimited uses,
#                        token_bound_cidrs = secret_id_bound_cidrs = <tailnet ip>/32
#
#   openbao-hosts converge [HOST...]          policies + roles; no credential;
#                                             also loads the fleet-host policy
#   openbao-hosts fleet-policy                load only the fleet-host policy
#   openbao-hosts mint HOST [--out FILE]      a new SecretID; {"role_id","secret_id"}
#   openbao-hosts prune HOST --keep ACCESSOR  destroy every other SecretID of HOST
#   openbao-hosts rotate HOST --out FILE      mint, then prune (on-lab use)
#   openbao-hosts status [HOST...]            roles, CIDRs, SecretID count
#   openbao-hosts seed HOST [SOPS_KEY...]     push HOST's sops env keys into KV
#   openbao-hosts put-env PATH < FILE         an env file on stdin -> one KV entry
#   openbao-hosts put-value PATH KEY < FILE   stdin, verbatim, as field KEY of PATH
#
# `seed` (S04) reads the sops file through `sops exec-file`, so the plaintext is a
# fifo, never an argument or a terminal line. Each sops key is one env file
# (KEY=value lines, the EnvironmentFile shape); its fields become the fields of
# one KV v2 entry, at the path `seed_map` names. It prints each path, its new
# version and its field names, never a value. With SOPS_KEY arguments, only
# those keys are written, which is how the per-consumer runbook seeds one path
# before it switches that consumer. `put-env` and `put-value` are the same write
# for a secret that is not in sops: a plaintext file on the lab, or a value the
# owner pastes, always on stdin.
#
# The fleet-host policy (S05) is the one policy every fleet host role carries;
# the fleet provisioner attaches it and cannot write any policy. Its file,
# fleet-host.hcl beside the host policies, names the AppRole mount accessor as
# @APPROLE_ACCESSOR@ (ACL templating keys each host's tree on the role name in
# the login's alias metadata, and the accessor exists only on the cluster), so
# it is substituted here, at load time, from `bao auth list`.
#
# `just bao-rotate HOST` drives mint and prune over ssh and stores the
# credential in secrets/<HOST>.yaml; it prunes only after sops holds the new one.
#
# The tailnet /32 is resolved here, at run time, because it is not in the repo:
# OPENBAO_HOST_CIDR_<HOST> (e.g. OPENBAO_HOST_CIDR_DEVBOX=100.101.102.103) wins,
# else `tailscale ip -4 <name>` with <name> = OPENBAO_TAILNET_NAME_<HOST> or the
# host name. The result must be one IPv4 in 100.64.0.0/10, written as /32; any
# other shape is refused, and there is no default. `mint` takes the CIDR from
# the role, so a credential is always bound to what `converge` wrote.
# OPENBAO_HOSTS_TEST_LOOPBACK=1 additionally admits exactly 127.0.0.1/32: the
# dev-mode test logs in from loopback. Never set it on the lab.
#
# No secret value is an argument or a terminal line. The root token comes from
# BAO_TOKEN when the caller set it, else from the init escrow straight into the
# environment (openbao-agents does the same). A SecretID is written to --out
# (0600) or to a stdout that is not a terminal.
#
# Exit codes: 0 success, 1 failure, 2 usage.
set -euo pipefail

umask 077

addr="${BAO_ADDR:-http://127.0.0.1:8200}"
policy_dir="${OPENBAO_POLICY_DIR:-$HOME/.config/openbao/policies}"
init_file="${OPENBAO_INIT_FILE:-$HOME/.config/sops-nix/secrets/openbao-init.json}"
sops_file="${OPENBAO_SOPS_FILE:-$HOME/dotfiles/secrets/homelab.yaml}"
self="$0"

# The mission's numbers, not knobs: a 15 minute token with no renewal past it,
# and a SecretID that lives until `bao-rotate` replaces it.
token_ttl="15m"
token_max_ttl="15m"
secret_id_ttl="0"

export BAO_ADDR="$addr"

die() {
  echo "openbao-hosts: $*" >&2
  exit 1
}

usage() {
  echo "usage: openbao-hosts {converge [HOST...]|fleet-policy|mint HOST [--out FILE]|prune HOST --keep ACCESSOR|rotate HOST --out FILE|status [HOST...]|seed HOST [SOPS_KEY...]|put-env PATH|put-value PATH KEY}" >&2
  exit 2
}

note() {
  echo "openbao-hosts: $*" >&2
}

hosts() {
  local f b
  for f in "$policy_dir"/host-*.hcl; do
    [ -e "$f" ] || continue
    b="${f##*/}"
    b="${b#host-}"
    printf '%s\n' "${b%.hcl}"
  done
}

require_host() {
  local list
  list="$(hosts)"
  case $'\n'"$list"$'\n' in
    *$'\n'"$1"$'\n'*) return 0 ;;
  esac
  die "$1 is not a workstation host in $policy_dir (known: $(printf '%s' "$list" | tr '\n' ' ')); fleet hosts keep the AppRole the provisioner creates"
}

role_of() { printf 'host-%s' "$1"; }

root_token() {
  if [ -n "${BAO_TOKEN:-}" ]; then
    export BAO_TOKEN
    return 0
  fi
  [ -r "$init_file" ] || die "no BAO_TOKEN and no init escrow at $init_file"
  BAO_TOKEN="$(jq -r '.root_token // empty' -- "$init_file")"
  [ -n "$BAO_TOKEN" ] || die "$init_file holds no root_token"
  export BAO_TOKEN
}

tmpdir=""
cleanup() {
  if [ -n "$tmpdir" ]; then rm -rf -- "$tmpdir"; fi
}
trap cleanup EXIT

scratch() {
  if [ -z "$tmpdir" ]; then
    tmpdir="$(mktemp -d "${XDG_RUNTIME_DIR:-/tmp}/openbao-hosts.XXXXXXXX")"
    chmod 700 -- "$tmpdir"
  fi
}

# One IPv4 /32 inside the tailnet's CGNAT range 100.64.0.0/10, or (test only)
# 127.0.0.1/32. Prints the normalized "a.b.c.d/32"; refuses everything else.
valid_cidr() {
  local raw="$1" ip a b c d
  ip="${raw%/32}"
  case "$ip" in
    */*) return 1 ;;
  esac
  local oct='(0|[1-9][0-9]{0,2})' o
  [[ "$ip" =~ ^$oct\.$oct\.$oct\.$oct$ ]] || return 1
  a="${BASH_REMATCH[1]}" b="${BASH_REMATCH[2]}" c="${BASH_REMATCH[3]}" d="${BASH_REMATCH[4]}"
  for o in "$a" "$b" "$c" "$d"; do
    [ "$o" -le 255 ] || return 1
  done
  if [ "$a" -eq 100 ] && [ "$b" -ge 64 ] && [ "$b" -le 127 ]; then
    printf '%s/32' "$ip"
    return 0
  fi
  if [ "${OPENBAO_HOSTS_TEST_LOOPBACK:-}" = 1 ] && [ "$ip" = "127.0.0.1" ]; then
    printf '%s/32' "$ip"
    return 0
  fi
  return 1
}

tailscale_cli() {
  if [ -n "${OPENBAO_TAILSCALE_BIN:-}" ]; then
    printf '%s' "$OPENBAO_TAILSCALE_BIN"
  elif [ -x /usr/bin/tailscale ]; then
    printf '/usr/bin/tailscale'
  elif command -v tailscale >/dev/null 2>&1; then
    command -v tailscale
  else
    return 1
  fi
}

resolve_cidr() {
  local host="$1" upper var name raw cli cidr
  upper="$(printf '%s' "$host" | tr '[:lower:]-' '[:upper:]_')"
  var="OPENBAO_HOST_CIDR_$upper"
  raw="${!var:-}"
  if [ -z "$raw" ]; then
    var="OPENBAO_TAILNET_NAME_$upper"
    name="${!var:-$host}"
    cli="$(tailscale_cli)" ||
      die "$host: no tailscale CLI to resolve its tailnet address; set OPENBAO_HOST_CIDR_$upper=100.x.y.z"
    raw="$("$cli" ip -4 "$name" 2>/dev/null)" ||
      die "$host: \`tailscale ip -4 $name\` failed; set OPENBAO_TAILNET_NAME_$upper or OPENBAO_HOST_CIDR_$upper"
    # More than one line is an ambiguity, not a choice to make here.
    [ "$(printf '%s\n' "$raw" | grep -c .)" -eq 1 ] ||
      die "$host: \`tailscale ip -4 $name\` returned more than one address"
  fi
  cidr="$(valid_cidr "$raw")" ||
    die "$host: '$raw' is not one tailnet IPv4 (100.64.0.0/10) as /32; refusing to bind a wider or foreign CIDR"
  printf '%s' "$cidr"
}

# The role's own binding, re-validated: the SecretID repeats it, and a role whose
# CIDR list is anything but one tailnet /32 is not minted for.
role_cidr() {
  local host="$1" role sid tok
  role="$(role_of "$host")"
  bao read -format=json "auth/approle/role/$role" >"$tmpdir/role.json" 2>/dev/null ||
    die "$host: no role $role; run \`openbao-hosts converge $host\` first"
  # OpenBao stores a token CIDR of a single address without its /32, so both
  # lists are normalized before they are compared.
  sid="$(jq -r '(.data.secret_id_bound_cidrs // []) | join(",")' "$tmpdir/role.json")"
  tok="$(jq -r '(.data.token_bound_cidrs // []) | join(",")' "$tmpdir/role.json")"
  sid="$(valid_cidr "$sid")" ||
    die "$host: role $role binds SecretIDs to '$sid', not one tailnet /32; re-run converge"
  tok="$(valid_cidr "$tok")" ||
    die "$host: role $role binds tokens to '$tok', not one tailnet /32; re-run converge"
  [ "$sid" = "$tok" ] ||
    die "$host: role $role has different token ($tok) and SecretID ($sid) CIDRs; re-run converge"
  printf '%s' "$sid"
}

ensure_mounts() {
  bao secrets list -format=json >"$tmpdir/mounts.json" ||
    die "cannot list mounts; is the node unsealed?"
  if jq -e 'has("secret/")' "$tmpdir/mounts.json" >/dev/null; then
    jq -e '.["secret/"].type == "kv" and (.["secret/"].options.version // "1") == "2"' \
      "$tmpdir/mounts.json" >/dev/null ||
      die "secret/ is mounted but is not kv v2; refusing to replace a live mount"
  else
    bao secrets enable -path=secret kv-v2 >/dev/null
    note "enabled kv-v2 at secret/"
  fi
  bao auth list -format=json >"$tmpdir/auth.json" || die "cannot list auth methods"
  if ! jq -e 'has("approle/")' "$tmpdir/auth.json" >/dev/null; then
    bao auth enable approle >/dev/null
    note "enabled approle"
  fi
}

# Loads fleet-host.hcl as policy `fleet-host`, with the approle mount's
# accessor in place of @APPROLE_ACCESSOR@. Needs $tmpdir and a root token.
load_fleet_policy() {
  local src="$policy_dir/fleet-host.hcl" accessor
  if [ ! -r "$src" ]; then
    note "no $src; the fleet-host policy was not loaded"
    return 0
  fi
  bao auth list -format=json >"$tmpdir/auth.json" || die "cannot list auth methods"
  accessor="$(jq -r '.["approle/"].accessor // empty' "$tmpdir/auth.json")"
  [[ "$accessor" =~ ^auth_approle_[0-9a-f]+$ ]] ||
    die "the approle/ mount has no accessor of the form auth_approle_<hex> ('$accessor'); refusing to load a policy whose template would match nothing"
  grep -q '@APPROLE_ACCESSOR@' "$src" ||
    die "$src has no @APPROLE_ACCESSOR@ placeholder; refusing to load a fleet-host policy that is not scoped per role"
  sed "s/@APPROLE_ACCESSOR@/$accessor/g" "$src" >"$tmpdir/fleet-host.hcl"
  if grep -q '@[A-Z_]*@' "$tmpdir/fleet-host.hcl"; then
    die "$src still holds a placeholder after substitution"
  fi
  bao policy write fleet-host "$tmpdir/fleet-host.hcl" >/dev/null
  rm -f -- "$tmpdir/fleet-host.hcl"
  note "policy fleet-host: each fleet host reads secret/data/hosts/<its role name>/* (accessor $accessor) plus its shared paths"
}

cmd_fleet_policy() {
  scratch
  root_token
  ensure_mounts
  load_fleet_policy
}

cmd_converge() {
  local host role cidr
  local -a targets=("$@")
  scratch
  root_token
  if [ "${#targets[@]}" -eq 0 ]; then
    mapfile -t targets < <(hosts)
  fi
  [ "${#targets[@]}" -gt 0 ] || die "no host-*.hcl in $policy_dir"
  # Resolve every CIDR before changing anything, so one unresolved host stops
  # the run with the cluster untouched.
  declare -A want=()
  for host in "${targets[@]}"; do
    require_host "$host"
    want[$host]="$(resolve_cidr "$host")"
  done
  ensure_mounts
  for host in "${targets[@]}"; do
    role="$(role_of "$host")"
    cidr="${want[$host]}"
    bao policy write "$role" "$policy_dir/$role.hcl" >/dev/null
    # One policy and no `default`: the token reaches exactly what host-<name>
    # names. Writing the role again converges every field; SecretIDs survive.
    bao write "auth/approle/role/$role" \
      token_policies="$role" \
      token_no_default_policy=true \
      token_type=service \
      token_ttl="$token_ttl" \
      token_max_ttl="$token_max_ttl" \
      token_num_uses=0 \
      token_bound_cidrs="$cidr" \
      secret_id_ttl="$secret_id_ttl" \
      secret_id_num_uses=0 \
      secret_id_bound_cidrs="$cidr" \
      bind_secret_id=true >/dev/null
    note "role $role: policy $role, token_ttl=$token_ttl token_max_ttl=$token_max_ttl secret_id_ttl=$secret_id_ttl, bound to $cidr"
  done
  load_fleet_policy
}

# Writes {"role_id","secret_id"} to $out (or a non-terminal stdout) and the new
# accessor to stderr as `secret_id_accessor <accessor>` (also kept in
# $minted_accessor for rotate). An accessor cannot log in, so it may be seen.
minted_accessor=""
cmd_mint() {
  local host="$1" out="${2:-}" role cidr accessor
  require_host "$host"
  if [ -z "$out" ] && [ -t 1 ]; then
    die "refusing to print a SecretID on a terminal; pass --out FILE or pipe stdout"
  fi
  scratch
  root_token
  role="$(role_of "$host")"
  cidr="$(role_cidr "$host")"
  bao read -format=json "auth/approle/role/$role/role-id" >"$tmpdir/role-id.json"
  bao write -format=json "auth/approle/role/$role/secret-id" \
    cidr_list="$cidr" token_bound_cidrs="$cidr" >"$tmpdir/secret-id.json"
  accessor="$(jq -r '.data.secret_id_accessor' "$tmpdir/secret-id.json")"
  if [ -n "$out" ]; then
    jq -cs '{role_id: .[0].data.role_id, secret_id: .[1].data.secret_id}' \
      "$tmpdir/role-id.json" "$tmpdir/secret-id.json" >"$out.tmp.$$"
    chmod 600 -- "$out.tmp.$$"
    mv -- "$out.tmp.$$" "$out"
  else
    jq -cs '{role_id: .[0].data.role_id, secret_id: .[1].data.secret_id}' \
      "$tmpdir/role-id.json" "$tmpdir/secret-id.json"
  fi
  rm -f -- "$tmpdir/role-id.json" "$tmpdir/secret-id.json"
  minted_accessor="$accessor"
  note "minted a SecretID for $role bound to $cidr"
  echo "secret_id_accessor $accessor" >&2
}

list_accessors() {
  local role="$1" listing
  listing="$(bao list -format=json "auth/approle/role/$role/secret-id" 2>/dev/null || true)"
  [ -n "$listing" ] || return 0
  printf '%s' "$listing" | jq -r 'if type == "array" then .[] else (.keys // [])[] end'
}

cmd_prune() {
  local host="$1" keep="$2" role a n=0
  require_host "$host"
  [ -n "$keep" ] || die "prune needs --keep ACCESSOR"
  scratch
  root_token
  role="$(role_of "$host")"
  mapfile -t current < <(list_accessors "$role")
  case $'\n'"$(printf '%s\n' "${current[@]}")"$'\n' in
    *$'\n'"$keep"$'\n'*) ;;
    *) die "$keep is not a SecretID accessor of $role; refusing to destroy every SecretID" ;;
  esac
  for a in "${current[@]}"; do
    [ "$a" = "$keep" ] && continue
    bao write "auth/approle/role/$role/secret-id-accessor/destroy" \
      secret_id_accessor="$a" >/dev/null
    n=$((n + 1))
  done
  note "$role: destroyed $n old SecretID(s), kept $keep; issued tokens expire within $token_ttl"
}

cmd_rotate() {
  local host="$1" out="$2"
  [ -n "$out" ] || die "rotate needs --out FILE (it prunes, so the new SecretID must land somewhere first)"
  cmd_mint "$host" "$out"
  [ -n "$minted_accessor" ] || die "mint reported no accessor; nothing pruned"
  cmd_prune "$host" "$minted_accessor"
}

cmd_status() {
  local host role
  local -a targets=("$@")
  scratch
  root_token
  if [ "${#targets[@]}" -eq 0 ]; then
    mapfile -t targets < <(hosts)
  fi
  for host in "${targets[@]}"; do
    require_host "$host"
    role="$(role_of "$host")"
    if ! bao read -format=json "auth/approle/role/$role" >"$tmpdir/role.json" 2>/dev/null; then
      printf '%s\tno role\n' "$role"
      continue
    fi
    jq -r --arg r "$role" --arg n "$(list_accessors "$role" | grep -c . || true)" \
      '"\($r)\ttoken_ttl=\(.data.token_ttl)s token_max_ttl=\(.data.token_max_ttl)s secret_id_ttl=\(.data.secret_id_ttl)s policies=\(.data.token_policies | join(",")) token_bound_cidrs=\((.data.token_bound_cidrs // []) | join(",")) secret_id_bound_cidrs=\((.data.secret_id_bound_cidrs // []) | join(",")) secret_ids=\($n)"' \
      "$tmpdir/role.json"
  done
}

# The sops env keys of a host's file and the KV path (under secret/) each one
# becomes: "<sops key> <kv path>" lines. One path per secret, all in the host's
# own tree, except the Open Gateway key, which already lives at the shared path
# S03 created. The table is the KV layout in docs/secrets.md.
seed_map() {
  case "$1" in
    homelab)
      cat <<'MAP'
pi-stt-worker.env host/homelab/pi-stt-worker
pi-telegram.env host/homelab/pi-telegram
pi-whatsapp.env host/homelab/pi-whatsapp
pi-mcp-oauth.env host/homelab/pi-mcp-oauth
pi-opengateway.env shared/opengateway
fleet-provision-postgres.env host/homelab/fleet-provision-postgres
fleet-provision-temporal.env host/homelab/fleet-provision-temporal
MAP
      ;;
    *) die "$1: no sops env keys to seed (seed_map knows homelab)" ;;
  esac
}

# Runs under `sops exec-file`, which hands it the decrypted file as a fifo (or
# with `-`, for put-env: stdin is the one env file, named `stdin` in the map).
# Reads the map from OPENBAO_SEED_MAP and prints {"<kv path>": {fields}} on stdout,
# which the caller keeps in its 0700 scratch dir. Refuses, naming only keys, any
# field name bao-exec would refuse (not an identifier, or reserved).
cmd_emit_seed() {
  [ "$#" -eq 1 ] || die "__emit-seed takes the decrypted file path"
  # The program is the heredoc on stdin, so the caller's stdin (put-env's env
  # file) is handed over as fd 3.
  python3 - "$1" 3<&0 <<'PY'
import json
import os
import re
import sys

RESERVED = re.compile(r"^(PATH|HOME|IFS|ENV|BASH_ENV|SHELLOPTS|BASHOPTS|PS4|LD_.*|DYLD_.*|BAO_.*|VAULT_.*|__bao_exec_.*)$")
IDENT = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")


def fields(text):
    """KEY=value lines: comments, blanks, `export `, one layer of quotes."""
    out = {}
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[len("export "):]
        if "=" not in line:
            continue
        name, value = line.split("=", 1)
        name, value = name.strip(), value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
            value = value[1:-1]
        out[name] = value
    return out


if sys.argv[1] == "-":
    with os.fdopen(3) as stdin:
        secrets = {"stdin": stdin.read()}
else:
    secrets = json.load(open(sys.argv[1]))
payload, failed = {}, False
for line in os.environ["OPENBAO_SEED_MAP"].splitlines():
    key, path = line.split()
    raw = secrets.get(key)
    if raw is None:
        print(f"openbao-hosts: {key} is not in the secrets file; nothing to seed for {path}", file=sys.stderr)
        failed = True
        continue
    values = fields(raw)
    bad = sorted(n for n in values if not IDENT.match(n) or RESERVED.match(n))
    if not values or bad:
        why = "parsed to no fields" if not values else "has field name(s) bao-exec refuses: " + ", ".join(bad)
        print(f"openbao-hosts: {key} {why}; refusing to seed {path}", file=sys.stderr)
        failed = True
        continue
    payload[path] = values
json.dump(payload, sys.stdout, sort_keys=True)
sys.exit(1 if failed else 0)
PY
}

cmd_seed() {
  local host="$1" map line key
  shift
  map="$(seed_map "$host")"
  if [ "$#" -gt 0 ]; then
    for key in "$@"; do
      line="$(printf '%s\n' "$map" | grep -E "^${key//./\\.} " || true)"
      [ -n "$line" ] || die "$key is not a sops env key of $host (known: $(printf '%s\n' "$map" | cut -d' ' -f1 | tr '\n' ' '))"
    done
    map="$(printf '%s\n' "$map" | grep -E "^($(printf '%s\n' "$@" | sed 's/\./\\./g' | paste -sd'|' -)) ")"
  fi
  scratch
  root_token
  [ -r "$sops_file" ] || die "no secrets file at $sops_file"
  note "reading $(printf '%s\n' "$map" | grep -c .) key(s) of $sops_file through sops exec-file (a fifo); no value is an argument"
  # Nothing is written unless every requested key parses: a partial seed would
  # leave the runbook unsure which consumers may switch.
  OPENBAO_SEED_MAP="$map" sops exec-file --output-type json "$sops_file" \
    "bash '$self' __emit-seed {}" >"$tmpdir/seed.json" ||
    die "the secrets file did not yield every requested key; nothing was written"
  write_payload "$map"
}

# One `bao kv put` per map line, from $tmpdir/seed.json ({"<path>": {fields}}).
write_payload() {
  local map="$1" line key path body
  while IFS= read -r line; do
    key="${line%% *}"
    path="${line#* }"
    body="$tmpdir/seed.body.json"
    # A flat field map: `bao kv put PATH @file` stores its fields as the entry.
    jq --arg p "$path" '.[$p]' "$tmpdir/seed.json" >"$body"
    bao kv put "secret/$path" "@$body" >/dev/null || die "kv put failed for secret/$path"
    rm -f -- "$body"
    note "wrote secret/$path version $(bao kv metadata get -format=json "secret/$path" | jq -r '.data.current_version') from $key, field(s): $(jq -r --arg p "$path" '.[$p] | keys | join(",")' "$tmpdir/seed.json")"
  done < <(printf '%s\n' "$map")
  rm -f -- "$tmpdir/seed.json"
}

valid_kv_path() {
  if ! [[ "$1" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*$ ]] || [[ "$1" == *..* ]]; then
    die "refusing KV path '$1': want a path like host/homelab/pi-browserbase"
  fi
}

# An env file on stdin, parsed like a sops env key, written to PATH.
cmd_put_env() {
  [ "$#" -eq 1 ] || usage
  valid_kv_path "$1"
  [ ! -t 0 ] || die "put-env reads the env file on stdin; redirect it (< FILE), never type it"
  scratch
  root_token
  OPENBAO_SEED_MAP="stdin $1" cmd_emit_seed - >"$tmpdir/seed.json" ||
    die "stdin did not parse into fields bao-exec accepts; nothing was written"
  write_payload "stdin $1"
}

# Stdin, byte for byte, as the one field KEY of PATH (a token list, a cookie).
cmd_put_value() {
  [ "$#" -eq 2 ] || usage
  valid_kv_path "$1"
  if ! [[ "$2" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] ||
    [[ "$2" =~ ^(PATH|HOME|IFS|ENV|BASH_ENV|SHELLOPTS|BASHOPTS|PS4|LD_.*|DYLD_.*|BAO_.*|VAULT_.*|__bao_exec_.*)$ ]]; then
    die "refusing field name '$2': bao-exec exports only unreserved identifiers"
  fi
  [ ! -t 0 ] || die "put-value reads the value on stdin; redirect or pipe it, never type it"
  scratch
  root_token
  jq -Rs --arg p "$1" --arg k "$2" '{($p): {($k): .}}' >"$tmpdir/seed.json"
  jq -e --arg p "$1" --arg k "$2" '.[$p][$k] | length > 0' "$tmpdir/seed.json" >/dev/null ||
    die "stdin was empty; nothing was written"
  write_payload "stdin $1"
}

[ "$#" -gt 0 ] || usage
command="$1"
shift

host="" out="" keep=""
parse_one() {
  [ "$#" -ge 1 ] || usage
  host="$1"
  shift
  while [ "$#" -gt 0 ]; do
    case "$1" in
      --out) [ "$#" -ge 2 ] || usage; out="$2"; shift 2 ;;
      --keep) [ "$#" -ge 2 ] || usage; keep="$2"; shift 2 ;;
      *) usage ;;
    esac
  done
}

case "$command" in
  converge) cmd_converge "$@" ;;
  fleet-policy) [ "$#" -eq 0 ] || usage; cmd_fleet_policy ;;
  mint) parse_one "$@"; cmd_mint "$host" "$out" ;;
  prune) parse_one "$@"; cmd_prune "$host" "$keep" ;;
  rotate) parse_one "$@"; cmd_rotate "$host" "$out" ;;
  status) cmd_status "$@" ;;
  seed) [ "$#" -ge 1 ] || usage; cmd_seed "$@" ;;
  # Internal: `sops exec-file` re-executes this script as __emit-seed.
  put-env) cmd_put_env "$@" ;;
  put-value) cmd_put_value "$@" ;;
  __emit-seed) cmd_emit_seed "$@" ;;
  *) usage ;;
esac
