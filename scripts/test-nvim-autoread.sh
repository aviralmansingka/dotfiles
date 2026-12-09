#!/usr/bin/env bash
# Paths: nvim/.config/nvim/lua/config/autocmds.lua nvim/.config/nvim/tests/ci/autoread_spec.lua
set -euo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo_root="$(cd "$script_dir/.." && pwd)"
config_root="$repo_root/nvim/.config/nvim"
spec="$config_root/tests/ci/autoread_spec.lua"

find_nvim() {
  if command -v nvim >/dev/null 2>&1; then
    command -v nvim
    return 0
  fi
  return 1
}

nvim_bin="$(find_nvim || true)"
if [[ -z "$nvim_bin" ]]; then
  if [[ "${STRICT:-0}" == "1" ]]; then
    echo "test-nvim-autoread: nvim not found on PATH (STRICT=1)" >&2
    exit 127
  fi
  echo "SKIP test-nvim-autoread: nvim not found on PATH"
  exit 0
fi

xdg_root="$(mktemp -d)"
trap 'rm -rf "$xdg_root"' EXIT
mkdir -p "$xdg_root/config" "$xdg_root/data" "$xdg_root/state" "$xdg_root/cache"
export XDG_CONFIG_HOME="$xdg_root/config"
export XDG_DATA_HOME="$xdg_root/data"
export XDG_STATE_HOME="$xdg_root/state"
export XDG_CACHE_HOME="$xdg_root/cache"

export NVIM_TEST_CONFIG_ROOT="$config_root"
export LC_ALL=C

now_ms() {
  local t
  t="$(date +%s%N 2>/dev/null || true)"
  if [[ -n "$t" && "$t" != *N ]]; then
    echo $((t / 1000000))
    return 0
  fi
  t="$(perl -MTime::HiRes=time -e 'printf "%.0f\n", time()*1000' 2>/dev/null || true)"
  if [[ -n "$t" ]]; then
    echo "$t"
    return 0
  fi
  echo $((SECONDS * 1000))
}

case_timeout=30
run_prefix=()
if command -v timeout >/dev/null 2>&1; then
  run_prefix=("timeout" "$case_timeout")
fi

start="$(now_ms)"
out=""
rc=0
out="$(TZ=UTC env "${run_prefix[@]}" "$nvim_bin" --headless -u NONE \
  "+luafile $spec" '+qa!' 2>&1)" || rc=$?
end="$(now_ms)"
ms=$((end - start))

failed=0
if [[ $rc -ne 0 ]]; then
  echo "--- autoread_spec FAILED (exit $rc, ${ms} ms) ---"
  printf '%s\n' "$out" | tail -n 30
  failed=1
elif [[ "$out" != *"PASS "* ]]; then
  echo "--- autoread_spec FAILED (no PASS marker; case did not complete, ${ms} ms) ---"
  printf '%s\n' "$out" | tail -n 30
  failed=1
else
  printf '%s\n' "$out" | grep '^PASS '
  echo
  echo "nvim-autoread: all cases passed, total ${ms} ms (nvim: $nvim_bin)"
fi

if [[ $failed -ne 0 ]]; then
  echo "nvim-autoread: FAILED" >&2
  exit 1
fi
if [[ $ms -gt 60000 ]]; then
  echo "nvim-autoread: SLA breach — entry must stay under 60 s (took ${ms} ms)" >&2
  exit 1
fi
exit 0
