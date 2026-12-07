#!/usr/bin/env bash
# Fleet bootstrap. Two roles only:
#
#   1. run scripts/bootstrap.sh (Nix when absent, the profile file, the first
#      home-manager switch), and
#   2. run stow for this repository's file packages, with the stow binary the
#      deployed profile provides.
#
# Every package and service install lives in the flake: see flake.nix and
# docs/nix-profiles.md. Homebrew keeps applications, casks and fonts, and its
# command (`brew bundle --file Brewfile`) is a documented separate step that
# this script does not run.
#
# Usage:
#   ./install.sh                 # bootstrap Nix, switch the host's profile, stow
#   ./install.sh --stow-only     # skip the profile switch (stow already present)
#   SKIP_DEPLOY=1 ./install.sh   # bootstrap Nix and stow without switching
#   FLEET_PROFILE=devbox ./install.sh   # name the profile (macbook devbox homelab fleet)
set -euo pipefail

DOTFILES_DIR="$(cd "$(dirname "$0")" && pwd)"
STOW_ONLY=0
for arg in "$@"; do
    case "$arg" in
        --stow-only) STOW_ONLY=1 ;;
        -h | --help)
            sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'
            exit 0
            ;;
        *)
            echo "install.sh: unknown argument $arg" >&2
            exit 2
            ;;
    esac
done

####################
#  1. Nix + profile #
####################
# scripts/bootstrap.sh owns the bring-up: it installs Nix when absent (with the
# nix.conf feature restore), writes ~/.config/fleet/profile, and runs the first
# home-manager switch from this checkout. Every step is skipped when done, so a
# rerun is safe. The profile name comes from FLEET_PROFILE, else the host's
# existing profile file, else the platform and hostname.

PROFILE_FILE="${FLEET_PROFILE_FILE:-$HOME/.config/fleet/profile}"
if [[ -n "${FLEET_PROFILE:-}" ]]; then
    PROFILE="$FLEET_PROFILE"
elif [[ -s "$PROFILE_FILE" ]]; then
    PROFILE="$(tr -d '[:space:]' <"$PROFILE_FILE")"
else
    case "$(uname -s)" in
        Darwin) PROFILE=macbook ;;
        *)
            case "$(hostname -s 2>/dev/null || echo unknown)" in
                homelab) PROFILE=homelab ;;
                devbox | srv717581) PROFILE=devbox ;;
                *) PROFILE=fleet ;;
            esac
            ;;
    esac
fi

if [[ "$STOW_ONLY" = 0 && "${SKIP_DEPLOY:-0}" != 1 ]]; then
    echo "==> Bootstrapping the $PROFILE profile"
    "$DOTFILES_DIR/scripts/bootstrap.sh" "$PROFILE"
else
    # Nix and the profile name still land; only the switch is skipped.
    echo "==> Bootstrapping Nix for $PROFILE without the profile switch"
    BOOTSTRAP_SKIP_SWITCH=1 "$DOTFILES_DIR/scripts/bootstrap.sh" "$PROFILE"
fi
# bootstrap.sh ran in a child shell; give this one the same Nix PATH.
export PATH="$HOME/.nix-profile/bin:/nix/var/nix/profiles/default/bin:$PATH"
export NIX_CONFIG="${NIX_CONFIG:-experimental-features = nix-command flakes}"

####################
#  2. Stow         #
####################
# Files are not a package: stow links them. The binary comes from the profile
# (home-manager installs it); install it into the profile only when the first
# switch has not happened yet.

if ! command -v stow >/dev/null 2>&1 && [[ ! -x "$HOME/.nix-profile/bin/stow" ]]; then
    echo "==> Installing stow into the Nix profile"
    nix profile install nixpkgs#stow
fi
export PATH="$HOME/.nix-profile/bin:$PATH"

echo "==> Removing conflicting files"
# ~/.zshenv and ~/.zshrc are absent on purpose: Home Manager writes both from
# the profile, and deleting them here would leave the login shell without the
# environment the switch just installed.
rm -f "$HOME/.bashrc" "$HOME/.bash_logout" "$HOME/.profile"

echo "==> Deploying dotfiles via stow"
# The list lives in scripts/stow-packages so the deploy script links the same
# set. `agents` must precede `pi` (settings materialize between them) and `git`
# must come last.
stow_list() {
    local f
    for f in $@; do
        grep -vE '^\s*(#|$)' "$f" | while read -r pkg; do
            printf '%s\n' "$pkg"
        done
    done
}

for pkg in $(stow_list "$DOTFILES_DIR/scripts/stow-packages"); do
    case "$pkg" in
    pi)
        # Pi has no user-local overlay, so its settings are materialized from
        # the repo base plus the live local preferences.
        if [[ -x "$DOTFILES_DIR/scripts/pi-settings-sync" ]]; then
            "$DOTFILES_DIR/scripts/pi-settings-sync"
        fi
        # A vendored upstream fix: pi-mcp-adapter's OAuth URL must reach the TUI.
        if [[ -x "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" ]]; then
            "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" || true
        fi
        stow -d "$DOTFILES_DIR" -t "$HOME" "$pkg"
        ;;
    git)
        # Deferred to the end: git's url.insteadOf rewrites HTTPS to SSH, and an
        # early rewrite breaks the installer-style fetches a fresh host may
        # still need.
        echo "==> Deploying git config"
        stow -d "$DOTFILES_DIR" -t "$HOME" "$pkg"
        ;;
    *) stow -d "$DOTFILES_DIR" -t "$HOME" "$pkg" ;;
    esac
done

if [[ "$(uname -s)" == "Darwin" ]]; then
    for pkg in $(stow_list "$DOTFILES_DIR/scripts/stow-packages-darwin"); do
        stow -d "$DOTFILES_DIR" -t "$HOME" "$pkg"
    done
fi

####################
#  3. gh dash      #
####################
# The gh binary comes from the profile or the Brewfile; the extension does
# not, and the stowed gh-dash config is useless without `gh dash`.

if command -v gh >/dev/null 2>&1; then
    echo "==> Installing the GitHub CLI extension"
    gh extension list 2>/dev/null | grep -q 'dlvhdr/gh-dash' || gh extension install dlvhdr/gh-dash || true
fi

echo "==> Bootstrap complete"
echo "    Applications, casks and fonts: brew bundle --file \"$DOTFILES_DIR/Brewfile\""
echo "    Later changes:                  just switch (from this checkout)"
