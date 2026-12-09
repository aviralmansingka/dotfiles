#!/usr/bin/env bash
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout c56402636e445761089db599ddd6055190515fa9 -- pi/.pi/agent/extensions/practice.test.mjs pi/.pi/agent/extensions/md-log.test.mjs || exit 1

node --test pi/.pi/agent/extensions/practice.test.mjs pi/.pi/agent/extensions/md-log.test.mjs || exit 1
node scripts/test-extension-loader.mjs || exit 1

echo "VERIFY PASS: dotfiles-revise-practice"
