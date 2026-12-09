#!/usr/bin/env bash
set -uo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "$(git rev-parse --show-toplevel)" || exit 1

uv run --offline --python 3.14 --no-project python "$here/check.py" || exit 1

echo "VERIFY PASS: rack-bench-keepalive-pooling"
