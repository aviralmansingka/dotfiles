#!/usr/bin/env bash
set -uo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout ce398d1dd9be6caffbd7a66ee7a8248267aa83d1 -- pi/.pi/agent/extensions/thinking-title.test.mjs || exit 1

node --test pi/.pi/agent/extensions/thinking-title.test.mjs || exit 1

echo "VERIFY PASS: dotfiles-thinking-hidden-row"
