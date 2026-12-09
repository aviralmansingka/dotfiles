#!/usr/bin/env bash
set -uo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
cd "$(git rev-parse --show-toplevel)" || exit 1

git checkout dc8f0bf7ce588d6a22a895f790aa10e5d2773373 -- scripts/test-gh-dash-open-pr.sh || exit 1

bash scripts/test-gh-dash-open-pr.sh || exit 1

if ! grep -Eq '(alias +ghd=|^ghd *\(\)|function +ghd)' zsh/.zshrc; then
  echo 'FAIL: no ghd alias or function in zsh/.zshrc'; exit 1
fi
grep -Eq 'alias +ghd=.*gh +dash|^ghd *\(\)|function +ghd' zsh/.zshrc || { echo 'FAIL: ghd does not launch gh dash'; exit 1; }

echo "VERIFY PASS: dotfiles-ghdash-hunk-shortcut"
