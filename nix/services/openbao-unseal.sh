set +x
umask 077

init_file="${OPENBAO_INIT_FILE:-}"
addr="${BAO_ADDR:-http://127.0.0.1:8200}"
wait_seconds="${OPENBAO_UNSEAL_WAIT:-30}"

export BAO_ADDR="$addr"
export BAO_CLIENT_TIMEOUT=5

if [ -z "$init_file" ] || [ ! -r "$init_file" ]; then
  echo "openbao-unseal: OPENBAO_INIT_FILE is unset or unreadable; the key openbao-init.json is missing from sops" >&2
  exit 1
fi

deadline=$(($(date +%s) + wait_seconds))
until curl -sS --max-time 2 "$addr/v1/sys/health" 2>/dev/null | jq -e '.initialized == true' >/dev/null 2>&1; do
  if [ "$(date +%s)" -ge "$deadline" ]; then
    echo "openbao-unseal: no initialised listener at $addr after ${wait_seconds}s" >&2
    exit 1
  fi
  sleep 1
done

case "$(bao status -field=sealed 2>/dev/null || true)" in
  false)
    echo "openbao-unseal: already unsealed; nothing to do"
    exit 0
    ;;
  true) ;;
  *)
    echo "openbao-unseal: $addr answered, but with no usable seal state" >&2
    exit 1
    ;;
esac

keys="$(mktemp "${XDG_RUNTIME_DIR:-/tmp}/openbao-unseal.XXXXXXXX")"
trap 'rm -f -- "$keys"' EXIT
chmod 600 -- "$keys"

if ! jq -c '.unseal_keys_b64[0:(.unseal_threshold // 3)][] as $k | {key: $k}' "$init_file" >"$keys" 2>/dev/null; then
  : >"$keys"
fi

if [ ! -s "$keys" ]; then
  echo "openbao-unseal: $init_file holds no unseal_keys_b64; the escrow is not an init output" >&2
  exit 1
fi

while IFS= read -r body; do
  response="$(printf '%s' "$body" | curl -sS --max-time 5 --data-binary @- \
    -H 'Content-Type: application/json' "$addr/v1/sys/unseal")"
  if [ -z "$response" ]; then
    echo "openbao-unseal: empty response from $addr/v1/sys/unseal" >&2
    continue
  fi
  printf '%s' "$response" |
    jq -r 'if .errors then "openbao-unseal: " + (.errors | join("; "))
           else "openbao-unseal: progress \(.progress // 0)/\(.t // 0) sealed \(.sealed)" end'
done <"$keys"

case "$(bao status -field=sealed 2>/dev/null || true)" in
  false) echo "openbao-unseal: unsealed $addr" ;;
  *)
    echo "openbao-unseal: still sealed after the shares were submitted" >&2
    exit 1
    ;;
esac
