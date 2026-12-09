#!/usr/bin/env bash
# Paths: rex/** scripts/test-rex-config.sh
set -uo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
STRICT="${STRICT:-0}"

if ! command -v rex >/dev/null 2>&1; then
  if [ "$STRICT" = 1 ]; then
    echo "FAIL rex-config: rex not on PATH (STRICT=1)"
    exit 1
  fi
  echo "SKIP rex-config: rex not on PATH"
  exit 0
fi

home=$(mktemp -d "${TMPDIR:-/tmp}/rex-config-test.XXXXXXXX")
trap 'rm -rf -- "$home"' EXIT
mkdir -p "$home/.config"
ln -s "$repo_root/rex/.config/rex" "$home/.config/rex"

out=$(env -u REX_CONFIG -u XDG_CONFIG_HOME HOME="$home" rex config check --autostart=false 2>&1)
status=$?

failures=0
pass() { echo "PASS $1"; }
fail() { echo "FAIL $1"; failures=$((failures + 1)); }

if [ "$status" -eq 0 ] && ! grep -q 'failed before it finished' <<<"$out"; then
  pass "init.lua loads to the end, so Rex trusts its resume rules"
else
  fail "init.lua does not load cleanly: $(grep -E '^(error|Error)' <<<"$out" | head -3 | paste -sd' ')"
fi

for rule in pi claude codex-bare codex-resumed agy-bare; do
  if grep -qE "^  $rule( |$)" <<<"$out"; then
    pass "resume rule $rule is in force"
  else
    fail "resume rule $rule is missing"
  fi
done

for pair in "codex-bare:codex resume --last" "agy-bare:agy --continue"; do
  rule=${pair%%:*}
  run=${pair#*:}
  if awk -v r="  $rule " -v want="    run: $run" '
      index($0, r) == 1 { inrule = 1; next }
      inrule && /^  [^ ]/ { inrule = 0 }
      inrule && $0 == want { found = 1 }
      END { exit !found }' <<<"$out"; then
    pass "$rule restarts as: $run"
  else
    fail "$rule does not restart as: $run"
  fi
done

warnings=$(grep -E '^warning' <<<"$out")
if [ -z "$warnings" ]; then
  pass "init.lua loads with no warnings, so the Rex app shows no problems"
else
  fail "init.lua has warnings the Rex app shows as problems: $(head -2 <<<"$warnings" | paste -sd' ')"
fi

[ "$failures" -eq 0 ]
