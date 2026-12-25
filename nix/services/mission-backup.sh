usage() {
  echo "usage: mission-backup {db|files|evict|fetch|claim|check|restore TARGET [TIME]}" >&2
  exit 64
}

die() {
  echo "mission-backup: $*" >&2
  exit 1
}

bus="${MISSION_BACKUP_BUS:-$HOME/.local/state/mission/bus.db}"
for name in MISSION_R2_BUCKET MISSION_R2_ACCESS_KEY_ID MISSION_R2_SECRET_ACCESS_KEY; do
  [ -n "${!name:-}" ] || die "$name is not set; run this through bao-exec shared/mission-cloud"
done
bucket="$MISSION_R2_BUCKET"
endpoint="${MISSION_R2_ENDPOINT:-}"
if [ -z "$endpoint" ]; then
  [ -n "${MISSION_R2_ACCOUNT_ID:-}" ] || die "MISSION_R2_ACCOUNT_ID is not set"
  endpoint="https://$MISSION_R2_ACCOUNT_ID.r2.cloudflarestorage.com"
fi

export LITESTREAM_ACCESS_KEY_ID="$MISSION_R2_ACCESS_KEY_ID"
export LITESTREAM_SECRET_ACCESS_KEY="$MISSION_R2_SECRET_ACCESS_KEY"
export RCLONE_CONFIG_R2_TYPE=s3
export RCLONE_CONFIG_R2_PROVIDER=Cloudflare
export RCLONE_CONFIG_R2_REGION=auto
export RCLONE_CONFIG_R2_ENDPOINT="$endpoint"
export RCLONE_CONFIG_R2_ACCESS_KEY_ID="$MISSION_R2_ACCESS_KEY_ID"
export RCLONE_CONFIG_R2_SECRET_ACCESS_KEY="$MISSION_R2_SECRET_ACCESS_KEY"
export RCLONE_CONFIG_R2_NO_CHECK_BUCKET=true
export RCLONE_CONFIG=/dev/null
unset "${!AWS_@}" "${!MISSION_R2_@}" MISSION_BUS

write_config() {
  config="$(dirname "$bus")/backup.yml"
  cat >"$config" <<EOF
snapshot:
  interval: 24h
  retention: 168h
dbs:
  - path: $bus
    replica:
      type: s3
      bucket: $bucket
      path: bus-backup
      endpoint: $endpoint
      region: auto
      force-path-style: true
      sync-interval: 10s
EOF
}

copy_files() {
  rclone copy --max-depth 1 --filter "- .tmp-*" --size-only "$1" "$2"
}

restore() {
  local target="$1" at=()
  [ -z "${2:-}" ] || at=(-timestamp "$2")
  [ ! -e "$target" ] || die "$target exists; nothing was restored"
  write_config
  litestream restore -config "$config" -if-replica-exists -integrity-check full "${at[@]}" -o "$target" "$bus" >&2
}

restore_files() {
  mkdir -p "$1"
  chmod 700 "$1"
  copy_files "r2:$bucket" "$1"
}

messages() {
  [ -f "$1" ] || { echo 0; return; }
  sqlite3 -readonly "$1" 'SELECT COALESCE(MAX(id), 0) FROM messages'
}

command="${1:-}"
[ "$#" -eq 0 ] || shift
if [ "$command" != restore ]; then
  [ "$#" -eq 0 ] || usage
fi
case "$command" in
  db)
    [ -f "$bus" ] || die "no bus at $bus"
    write_config
    exec litestream replicate -config "$config"
    ;;
  files)
    [ -d "$bus.files" ] || exit 0
    copy_files "$bus.files" "r2:$bucket"
    ;;
  evict)
    [ -d "$bus.files" ] || exit 0
    copy_files "$bus.files" "r2:$bucket"
    rclone move --max-depth 1 --filter "- .tmp-*" --checksum --min-age 1h "$bus.files" "r2:$bucket"
    ;;
  fetch) restore_files "$bus.files" ;;
  claim | check)
    scratch="$(mktemp -d)"
    trap 'rm -rf "$scratch"' EXIT
    live="$(messages "$bus")"
    restore "$scratch/bus.db"
    saved="$(messages "$scratch/bus.db")"
    if [ "$command" = claim ]; then
      [ "$saved" -le "$live" ] || die "the backup in R2 is ahead of this bus (message $saved, here $live); restore it instead: just mission-lab-restore"
      exit 0
    fi
    [ -f "$scratch/bus.db" ] || die "R2 holds no backup of the bus"
    [ "$saved" -ge "$live" ] || die "the backup is behind: it ends at message $saved, the bus at $live"
    restore_files "$scratch/files"
    missing=0 total=0
    for file in "$bus.files"/*; do
      [ -f "$file" ] || continue
      total=$((total + 1))
      cmp -s "$file" "$scratch/files/${file##*/}" || missing=$((missing + 1))
    done
    [ "$missing" = 0 ] || die "$missing of $total files are not in R2 yet"
    echo "mission-backup: restored a copy from R2 up to message $saved, with all $total files"
    ;;
  restore)
    if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then usage; fi
    restore "$@"
    [ -f "$1" ] || die "R2 holds no backup of the bus"
    restore_files "$1.files"
    ;;
  *) usage ;;
esac
