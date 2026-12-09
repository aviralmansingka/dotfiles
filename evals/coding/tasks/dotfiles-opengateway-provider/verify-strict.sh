#!/usr/bin/env bash
set -uo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout e974e6610459736a5d8463243e5cbeaa566f0303 -- pi/.pi/agent/extensions/opengateway.test.mjs || exit 1

node --test pi/.pi/agent/extensions/opengateway.test.mjs || exit 1
grep -q '"+extensions/opengateway.ts"' pi/.pi/agent/settings.json || exit 1

echo "VERIFY PASS: dotfiles-opengateway-provider"
