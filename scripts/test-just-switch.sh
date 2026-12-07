#!/usr/bin/env bash
# Offline test for `just switch` / `just switch-build` (scripts/switch).
# Paths: justfile scripts/switch scripts/test-just-switch.sh
#
# A stub home-manager on PATH records its argv; HOME is a temporary directory,
# so nothing real is read, built or activated. Every case runs scripts/switch
# directly (the hard gate) and, when `just` is on PATH, through the justfile
# too. Without `just` the recipe layer SKIPs, or FAILs under STRICT=1.
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SWITCH="$REPO/scripts/switch"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

PASS=0
FAIL=0
SKIP=0
pass() { echo "PASS $1"; PASS=$((PASS + 1)); }
fail() { echo "FAIL $1: ${2:-}"; FAIL=$((FAIL + 1)); }
skip() { echo "SKIP $1: ${2:-}"; SKIP=$((SKIP + 1)); }

BIN="$TMP/bin"
mkdir -p "$BIN"
ARGV="$TMP/argv"
export ARGV

# The stub records one line per call: its arguments joined by single spaces.
cat >"$BIN/home-manager" <<'STUB'
#!/usr/bin/env bash
printf '%s\n' "$*" >>"$ARGV"
case "${1:-}" in
switch | build) exit 0 ;;
generations) printf '2026-12-07 10:00 : id 42 -> /nix/store/stub-home-manager-generation\n2026-12-01 09:00 : id 41 -> /nix/store/older\n' ;;
*) echo "stub home-manager: unexpected $*" >&2; exit 2 ;;
esac
STUB
chmod +x "$BIN/home-manager"

# Runners take a label and the recipe (switch | switch-build) and leave the
# exit code in RC, stdout in OUT, stderr in ERR. HOME and PATH are per call.
run_script() {
  local home="$1" recipe="$2" args=()
  [ "$recipe" = switch-build ] && args=(--build)
  : >"$ARGV"
  env -u FLEET_PROFILE_FILE HOME="$home" PATH="$BIN:$PATH" \
    "$SWITCH" ${args[@]+"${args[@]}"} >"$TMP/out" 2>"$TMP/err"
  RC=$?
}
run_just() {
  local home="$1" recipe="$2"
  : >"$ARGV"
  (cd "$TMP" && env -u FLEET_PROFILE_FILE HOME="$home" PATH="$BIN:$PATH" \
    "$JUST" --justfile "$REPO/justfile" "$recipe") >"$TMP/out" 2>"$TMP/err"
  RC=$?
}

new_home() { # new_home <name> [profile-file-content]
  local h="$TMP/home-$1"
  mkdir -p "$h"
  if [ $# -ge 2 ]; then
    mkdir -p "$h/.config/fleet"
    printf '%s' "$2" >"$h/.config/fleet/profile"
  fi
  printf '%s' "$h"
}

H_MISSING="$(new_home missing)"
H_UNKNOWN="$(new_home unknown 'remote')"
H_DEVBOX="$(new_home devbox $'  devbox\n\n')"

check_all() { # check_all <layer> <runner>
  local layer="$1" run="$2" recipe want

  # (1) Missing profile file: non-zero, names the file, never calls home-manager.
  for recipe in switch switch-build; do
    "$run" "$H_MISSING" "$recipe"
    local t="$layer $recipe: missing profile file"
    if [ "$RC" -eq 0 ]; then
      fail "$t" "exit 0, want non-zero"
    elif ! grep -qF "no profile file at $H_MISSING/.config/fleet/profile" "$TMP/err"; then
      fail "$t" "stderr does not say 'no profile file at $H_MISSING/.config/fleet/profile': $(cat "$TMP/err")"
    elif [ -s "$ARGV" ]; then
      fail "$t" "home-manager was called: $(cat "$ARGV")"
    else
      pass "$t (exit $RC)"
    fi
  done

  # (2) Unknown profile: non-zero, lists the four valid names, no home-manager.
  for recipe in switch switch-build; do
    "$run" "$H_UNKNOWN" "$recipe"
    local t="$layer $recipe: unknown profile" missing_names=""
    for want in macbook devbox homelab fleet; do
      grep -qw "$want" "$TMP/err" || missing_names+=" $want"
    done
    if [ "$RC" -eq 0 ]; then
      fail "$t" "exit 0, want non-zero"
    elif [ -n "$missing_names" ]; then
      fail "$t" "stderr does not list:$missing_names: $(cat "$TMP/err")"
    elif ! grep -qF "'remote'" "$TMP/err"; then
      fail "$t" "stderr does not name the bad profile: $(cat "$TMP/err")"
    elif [ -s "$ARGV" ]; then
      fail "$t" "home-manager was called: $(cat "$ARGV")"
    else
      pass "$t (exit $RC)"
    fi
  done

  # (3a) Valid profile, switch: exact argv, then the generation is printed.
  "$run" "$H_DEVBOX" switch
  local t="$layer switch: valid profile"
  want="$(printf 'switch --flake %s#devbox\ngenerations' "$REPO")"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$TMP/err")"
  elif [ "$(cat "$ARGV")" != "$want" ]; then
    fail "$t" "home-manager argv was [$(cat "$ARGV")], want [$want]"
  elif ! grep -qx 'profile: devbox .*' "$TMP/out"; then
    fail "$t" "stdout does not print the profile: $(cat "$TMP/out")"
  elif ! grep -q '^generation: .*id 42' "$TMP/out"; then
    fail "$t" "stdout does not print the new generation: $(cat "$TMP/out")"
  else
    pass "$t ($(tr '\n' '|' <"$ARGV"))"
  fi

  # (3b) Valid profile, switch-build: build with the same flake, nothing else.
  "$run" "$H_DEVBOX" switch-build
  t="$layer switch-build: valid profile"
  want="build --flake $REPO#devbox"
  if [ "$RC" -ne 0 ]; then
    fail "$t" "exit $RC: $(cat "$TMP/err")"
  elif [ "$(cat "$ARGV")" != "$want" ]; then
    fail "$t" "home-manager argv was [$(cat "$ARGV")], want [$want]"
  else
    pass "$t ($(cat "$ARGV"))"
  fi
}

check_all script run_script

# FLEET_PROFILE_FILE overrides the default path.
: >"$ARGV"
printf 'homelab\n' >"$TMP/override-profile"
HOME="$H_MISSING" FLEET_PROFILE_FILE="$TMP/override-profile" PATH="$BIN:$PATH" \
  "$SWITCH" --build >"$TMP/out" 2>"$TMP/err"
RC=$?
if [ "$RC" -eq 0 ] && [ "$(cat "$ARGV")" = "build --flake $REPO#homelab" ]; then
  pass "script: FLEET_PROFILE_FILE override"
else
  fail "script: FLEET_PROFILE_FILE override" "exit $RC, argv [$(cat "$ARGV")], stderr $(cat "$TMP/err")"
fi

JUST="$(command -v just || true)"
if [ -n "$JUST" ]; then
  check_all just run_just
elif [ "${STRICT:-0}" = 1 ]; then
  fail "just layer" "just is not on PATH (STRICT=1)"
else
  skip "just layer" "just is not on PATH; the script layer above covers the same contract"
fi

echo "---"
echo "$PASS passed, $FAIL failed, $SKIP skipped"
[ "$FAIL" -eq 0 ]
