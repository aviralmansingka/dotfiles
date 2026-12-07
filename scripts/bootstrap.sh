#!/bin/sh
# First-time bring-up of a fleet host: Nix, the profile name, the first switch.
#
#   scripts/bootstrap.sh PROFILE [FLAKE_REF]
#   scripts/bootstrap.sh devbox
#   scripts/bootstrap.sh fleet 'github:aviralmansingka/dotfiles?rev=<sha>'
#
# PROFILE is macbook, devbox, homelab or fleet (the list scripts/switch reads).
# FLAKE_REF defaults to the checkout that holds this script; the provisioner
# passes a pinned github revision. Steps, each skipped when already done:
#
#   1. install Nix when absent: the upstream multi-user installer on Linux (the
#      one ops/provision uses), Determinate Nix on macOS (what install.sh used);
#   2. restore `experimental-features` in /etc/nix/nix.conf when Nix cannot run
#      flake commands, guarded by grep so it is never appended twice;
#   3. write PROFILE to ~/.config/fleet/profile (FLEET_PROFILE_FILE overrides),
#      only when the content differs;
#   4. run the flake's own pinned home-manager:
#      nix run FLAKE_REF#home-manager -- switch --flake FLAKE_REF#PROFILE.
#      An unchanged configuration reuses the current generation.
#
# BOOTSTRAP_SKIP_SWITCH=1 stops after step 3 (install.sh --stow-only uses it).
# This script reads no secret file and prints no environment; it never runs
# with `set -x`. POSIX sh: the provisioner runs it from cloud-init's dash.
set -eu

VALID_PROFILES="macbook devbox homelab fleet"
NIX_FEATURES="nix-command flakes"
NIX_LINUX_INSTALLER="https://nixos.org/nix/install"
NIX_DARWIN_INSTALLER="https://install.determinate.systems/nix"
# Overridable for the offline test only: where the multi-user profile lives and
# which nix.conf the restore guards.
NIX_DEFAULT_PROFILE="${FLEET_NIX_DEFAULT_PROFILE:-/nix/var/nix/profiles/default}"
NIX_CONF="${FLEET_NIX_CONF:-/etc/nix/nix.conf}"

say() { printf 'bootstrap: %s\n' "$*"; }
die() { printf 'bootstrap: %s\n' "$*" >&2; exit 1; }
usage() {
  printf 'usage: scripts/bootstrap.sh PROFILE [FLAKE_REF]\n  PROFILE   one of: %s\n' "$VALID_PROFILES" >&2
  exit 2
}

case "${1:-}" in
-h | --help) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
esac
[ $# -ge 1 ] && [ $# -le 2 ] || usage

PROFILE="$1"
known=0
for p in $VALID_PROFILES; do
  [ "$PROFILE" = "$p" ] && known=1
done
[ "$known" -eq 1 ] || die "unknown profile '$PROFILE'; valid profiles: $VALID_PROFILES"

if [ $# -eq 2 ]; then
  FLAKE_REF="$2"
  [ -n "$FLAKE_REF" ] || usage
else
  FLAKE_REF="$(cd "$(dirname "$0")/.." && pwd)"
fi

: "${HOME:?HOME must be set}"
USER="${USER:-$(id -un)}"
export HOME USER

# Root runs privileged steps directly; anyone else goes through sudo.
as_root() {
  if [ "$(id -u)" -eq 0 ]; then "$@"; else sudo "$@"; fi
}

# A non-login shell (cloud-init, SSM, ssh -c) does not have Nix on PATH yet, so
# put the profile directories first before deciding whether Nix is present.
use_nix_path() {
  PATH="$HOME/.nix-profile/bin:$NIX_DEFAULT_PROFILE/bin:$PATH"
  export PATH
}

# ------------------------------------------------------------- 1. Nix -------
use_nix_path
if command -v nix >/dev/null 2>&1; then
  say "nix present: $(nix --version 2>/dev/null || echo unknown version)"
else
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  case "$(uname -s)" in
  Darwin)
    say "installing Nix (Determinate, macOS)"
    curl -fsSL "$NIX_DARWIN_INSTALLER" -o "$tmp/nix-install.sh"
    test -s "$tmp/nix-install.sh"
    sh "$tmp/nix-install.sh" install macos --no-confirm
    ;;
  *)
    say "installing Nix (upstream multi-user installer)"
    curl -fsSL "$NIX_LINUX_INSTALLER" -o "$tmp/nix-install.sh"
    test -s "$tmp/nix-install.sh"
    # HOME and USER spelled out on the installer line: cloud-init gives none.
    env HOME="$HOME" USER="$USER" sh "$tmp/nix-install.sh" --daemon --yes
    ;;
  esac
  rm -rf "$tmp"
  trap - EXIT
  use_nix_path
  command -v nix >/dev/null 2>&1 || die "nix is still missing after the installer"
  say "nix installed: $(nix --version)"
fi

# --------------------------------------------- 2. nix.conf feature restore ---
# The upstream installer rewrites /etc/nix/nix.conf with only
# `build-users-group`, dropping any feature line written before it ran (the
# provisioner's 2026-11-26 defect). Restore it once, only when Nix cannot run a
# flake-era command on its own; the grep guard keeps a preserved file from
# gaining a duplicate scalar setting, which Nix refuses.
if ! nix eval --expr 1 --json >/dev/null 2>&1; then
  if ! grep -q '^experimental-features' "$NIX_CONF" 2>/dev/null; then
    say "restoring experimental-features in $NIX_CONF"
    as_root mkdir -p "$(dirname "$NIX_CONF")"
    printf '%s\n' "experimental-features = $NIX_FEATURES" | as_root tee -a "$NIX_CONF" >/dev/null
  fi
  # Proof with no network, no flake and no store path.
  test "$(nix eval --expr 1 --json)" = "1" || die "nix still cannot run 'nix eval' after the restore"
fi

# ------------------------------------------------------- 3. profile file ----
profile_file="${FLEET_PROFILE_FILE:-$HOME/.config/fleet/profile}"
current=""
[ -f "$profile_file" ] && current="$(cat "$profile_file")"
if [ "$current" = "$PROFILE" ]; then
  say "profile: $PROFILE (unchanged, $profile_file)"
else
  mkdir -p "$(dirname "$profile_file")"
  printf '%s\n' "$PROFILE" >"$profile_file"
  say "profile: $PROFILE (written to $profile_file)"
fi

# ------------------------------------------------------- 4. first switch ----
if [ "${BOOTSTRAP_SKIP_SWITCH:-0}" = 1 ]; then
  say "switch skipped (BOOTSTRAP_SKIP_SWITCH=1)"
  exit 0
fi

# The flake pins home-manager (packages.<system>.home-manager follows the
# flake.lock input), so the first switch needs no home-manager on PATH and
# runs the same revision every later `just switch` will.
say "switch: home-manager switch --flake $FLAKE_REF#$PROFILE"
nix --extra-experimental-features "$NIX_FEATURES" run "$FLAKE_REF#home-manager" -- \
  switch --flake "$FLAKE_REF#$PROFILE"
say "done"
