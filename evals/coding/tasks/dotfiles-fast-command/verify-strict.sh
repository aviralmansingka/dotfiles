#!/usr/bin/env bash
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout 0b7051406cb953bdc7d9fff208d99ac6cb35e93b -- pi/.pi/agent/extensions/fast-mode.test.mjs || exit 1

node --test pi/.pi/agent/extensions/fast-mode.test.mjs || exit 1
node scripts/test-extension-loader.mjs || exit 1

echo "VERIFY PASS: dotfiles-fast-command"
