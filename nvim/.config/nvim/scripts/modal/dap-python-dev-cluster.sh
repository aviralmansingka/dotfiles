#!/usr/bin/env bash
set -euo pipefail

INV=/home/ec2-user/modal/.venv/bin/inv
PYTHON=/home/ec2-user/modal/.venv/bin/python

exec "$INV" cloud dev-cluster --no-log -- \
  bash -c 'cd "$1" && shift && exec "$0" "$@"' \
  "$PYTHON" "$(pwd)" "$@"
