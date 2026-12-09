#!/usr/bin/env bash
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout 664ed6fcb744e91f6f95383fd83ab60521fa36a4 -- pi/.pi/agent/extensions/fast-mode.test.mjs || exit 1

node --test pi/.pi/agent/extensions/fast-mode.test.mjs || exit 1

echo "VERIFY PASS: dotfiles-fast-mode-openai"
