#!/bin/bash
set -euo pipefail

DOTFILES_DIR="$HOME/dotfiles"

echo "==> Cloning dotfiles"
git clone https://github.com/aviralmansingka/dotfiles.git "$DOTFILES_DIR"

echo "==> Removing conflicting files"
rm -f "$HOME/.zshenv" "$HOME/.zshrc" "$HOME/.bashrc" "$HOME/.bash_logout" "$HOME/.profile"

LINUX_STOW_PACKAGES="zsh tmux nvim starship gh-dash tuicr agents pi systemd"

echo "==> Materializing pi settings (base + local merge)"
"$DOTFILES_DIR/scripts/pi-settings-sync"

echo "==> Deploying dotfiles via stow"
for pkg in $LINUX_STOW_PACKAGES; do
    stow -d "$DOTFILES_DIR" -t "$HOME" "$pkg"
done

echo "==> Installing pi extension dependencies (web-fetch)"
npm ci --ignore-scripts --no-fund --no-audit \
    --prefix "$DOTFILES_DIR/pi/.pi/agent/extensions/web-fetch"

echo "==> Installing rataflow-view (live node-graph viewer)"
cargo install --path "$DOTFILES_DIR/rataflow" --locked

echo "==> Installing gh-dash extension"
if command -v gh >/dev/null 2>&1; then
    gh extension install dlvhdr/gh-dash 2>/dev/null || true
fi

echo "==> Installing custom terminfo entries"
mkdir -p "$HOME/.terminfo"
tic -x -w "$DOTFILES_DIR/terminfo/xterm-ghostty.terminfo"

echo "==> Installing Neovim plugins via lazy.nvim"
if command -v nvim >/dev/null 2>&1; then
  echo "    Using nvim at: $(command -v nvim)"
  nvim --headless "+Lazy! sync" +qa
else
  echo "    nvim not on PATH: skipping the lazy.nvim sync"
fi
