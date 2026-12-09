umask 077

recipient=""
keep="${OPENBAO_SNAPSHOT_KEEP:-14}"
snapshot_dir="${OPENBAO_SNAPSHOT_DIR:-$HOME/.local/state/openbao/snapshots}"
token_file="${BAO_TOKEN_FILE:-}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --recipient)
      recipient="${2:-}"
      shift 2
      ;;
    --keep)
      keep="${2:-}"
      shift 2
      ;;
    -h | --help)
      echo "usage: openbao-snapshot --recipient <age1...> [--keep N]"
      exit 0
      ;;
    *)
      echo "openbao-snapshot: unknown argument '$1'" >&2
      exit 2
      ;;
  esac
done

if [ -z "$recipient" ]; then
  echo "openbao-snapshot: --recipient is required (the admin age key from .sops.yaml)" >&2
  exit 2
fi
case "$keep" in
  '' | *[!0-9]*)
    echo "openbao-snapshot: --keep needs a number, got '$keep'" >&2
    exit 2
    ;;
esac

sealed="$(bao status -field=sealed 2>/dev/null || true)"
case "$sealed" in
  false) ;;
  true)
    echo "openbao-snapshot: the server is sealed; no snapshot is possible until it unseals" >&2
    exit 0
    ;;
  *)
    echo "openbao-snapshot: no OpenBao answered at ${BAO_ADDR:-the default address}; skipped" >&2
    exit 0
    ;;
esac

if [ -z "$token_file" ] || [ ! -r "$token_file" ]; then
  echo "openbao-snapshot: BAO_TOKEN_FILE is unset or unreadable; the token openbao-snapshot-token is missing from sops" >&2
  exit 1
fi
BAO_TOKEN="$(<"$token_file")"
export BAO_TOKEN

bao token renew >/dev/null 2>&1 || true

mkdir -p -- "$snapshot_dir"
plain="$(mktemp -t openbao-snapshot.XXXXXXXX)"
trap 'rm -f -- "$plain"' EXIT

bao operator raft snapshot save "$plain"

stamp="$(date -u +%Y%m%dT%H%M%SZ)"
out="$snapshot_dir/openbao-$stamp.snapshot.age"
age --encrypt --recipient "$recipient" --output "$out" "$plain"

if [ ! -s "$out" ] || [ "$(head -c 21 "$out")" != "age-encryption.org/v1" ]; then
  echo "openbao-snapshot: $out is not an age file; left in place for inspection" >&2
  exit 1
fi

shopt -s nullglob
snapshots=("$snapshot_dir"/*.snapshot.age)
count="${#snapshots[@]}"
if [ "$count" -gt "$keep" ]; then
  for old in "${snapshots[@]:0:$((count - keep))}"; do
    rm -f -- "$old"
    echo "openbao-snapshot: pruned $old"
  done
fi

echo "openbao-snapshot: wrote $out ($(wc -c <"$out") bytes, recipient $recipient)"
