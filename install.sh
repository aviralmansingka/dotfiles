#!/usr/bin/env bash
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
    echo "==> Bootstrapping Nix for $PROFILE without the profile switch"
    BOOTSTRAP_SKIP_SWITCH=1 "$DOTFILES_DIR/scripts/bootstrap.sh" "$PROFILE"
fi
export PATH="$HOME/.nix-profile/bin:/nix/var/nix/profiles/default/bin:$PATH"
export NIX_CONFIG="${NIX_CONFIG:-experimental-features = nix-command flakes}"

if [[ -x "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" ]]; then
    "$DOTFILES_DIR/scripts/pi-mcp-adapter-patch" || true
fi

if command -v gh >/dev/null 2>&1; then
    echo "==> Installing the GitHub CLI extension"
    gh extension list 2>/dev/null | grep -q 'dlvhdr/gh-dash' || gh extension install dlvhdr/gh-dash || true
fi

echo "==> Bootstrap complete"
echo "    Applications, casks and fonts: brew bundle --file \"$DOTFILES_DIR/Brewfile\""
echo "    Later changes:                  just switch (from this checkout)"
