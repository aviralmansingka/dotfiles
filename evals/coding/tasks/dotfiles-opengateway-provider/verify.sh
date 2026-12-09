#!/usr/bin/env bash
set -uo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "$(git rev-parse --show-toplevel)" || exit 1

node "$here/check.mjs" || exit 1

echo "VERIFY PASS: dotfiles-opengateway-provider"
