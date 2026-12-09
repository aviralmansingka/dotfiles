#!/usr/bin/env bash
set -uo pipefail
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout 75579fbf46b990edfe9b587677e4075d9dd023b7 -- pi/.pi/agent/extensions/mermaid.test.mjs || exit 1

node --test pi/.pi/agent/extensions/mermaid.test.mjs || exit 1

echo "VERIFY PASS: dotfiles-mermaid-minimal-trim"
