#!/usr/bin/env bash
# Fleet bootstrap. One role: run scripts/bootstrap.sh (Nix when absent, the
# profile file, the first home-manager switch), then the two small host steps
# the profile cannot own (the pi-mcp-adapter patch and the gh dash extension).
#
# Every package, service and dotfile lives in the flake: see flake.nix and
# docs/nix-profiles.md. The switch places every repository file under $HOME
# (dotLink, nix/lib/dot-link.nix): live links into this checkout on the macbook,
# the devbox and the homelab, store copies on a fleet host. Homebrew keeps
# applications, casks and fonts, and its command (`brew bundle --file
# Brewfile`) is a documented separate step that this script does not run.
#
# Usage:
#   ./install.sh                 # bootstrap Nix and switch the host's profile
#   SKIP_DEPLOY=1 ./install.sh   # bootstrap Nix and the profile name, no switch
#   FLEET_PROFILE=devbox ./install.sh   # name the profile (macbook devbox homelab fleet)
set -euo pipefail

DOTFILES_DIR="$(cd "$(dirname "$0")" && pwd)"
for arg in "$@"; do
    case "$arg" in
        -h | --help)
            sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'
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

if [[ "${SKIP_DEPLOY:-0}" != 1 ]]; then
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
#  2. Pi            #
####################
# A vendored upstream fix: pi-mcp-adapter's OAuth URL must reach the TUI
# (AGENTS.md, "pi-mcp-adapter OAuth URL patch"). Pi installs the adapter at
# runtime under ~/.pi/agent/npm, outside the profile, so the patch is a host
# step; it reports and skips when the adapter is not installed yet.
if [[ -x "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" ]]; then
    "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" || true
fi

####################
#  3. gh dash      #
####################
# The gh binary comes from the profile or the Brewfile; the extension does
# not, and the linked gh-dash config is useless without `gh dash`.

if command -v gh >/dev/null 2>&1; then
    echo "==> Installing the GitHub CLI extension"
    gh extension list 2>/dev/null | grep -q 'dlvhdr/gh-dash' || gh extension install dlvhdr/gh-dash || true
fi

echo "==> Bootstrap complete"
echo "    Applications, casks and fonts: brew bundle --file \"$DOTFILES_DIR/Brewfile\""
echo "    Later changes:                  just switch (from this checkout)"
