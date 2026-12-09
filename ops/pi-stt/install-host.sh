#!/usr/bin/env bash
set -euo pipefail

if [[ $(uname -s) != Linux ]]; then
  printf 'pi-stt native install targets the Linux homelab host.\n' >&2
  exit 1
fi

DOTFILES_DIR=${DOTFILES_DIR:-$HOME/dotfiles}
repo_root=$(cd "$(dirname "$0")" && pwd)
uv_bin=$(command -v uv) || {
  printf 'uv is required on the homelab host.\n' >&2
  exit 1
}

install -d -m 0755 "$HOME/bin" "$HOME/.config/systemd/user" "$HOME/.local/share/pi-stt"

ln -sfn "$repo_root/pi/bin/pi-stt-worker.py" "$HOME/bin/pi-stt-worker.py"
ln -sfn "$repo_root/pi/bin/pi-stt-worker-run" "$HOME/bin/pi-stt-worker-run"
ln -sfn "$repo_root/systemd/.config/systemd/user/pi-stt-worker.service" \
  "$HOME/.config/systemd/user/pi-stt-worker.service"
cp "$repo_root/ops/pi-stt/requirements.txt" "$HOME/.local/share/pi-stt/requirements.txt"

[[ $repo_root == "$DOTFILES_DIR"* ]] || printf \
  'note: symlinks point at %s, not %s; keep this checkout in place.\n' \
  "$repo_root" "$DOTFILES_DIR" >&2

"$uv_bin" venv --python 3.13 "$HOME/.local/share/pi-stt/.venv"
"$uv_bin" pip install \
  --python "$HOME/.local/share/pi-stt/.venv/bin/python" \
  --requirement "$HOME/.local/share/pi-stt/requirements.txt"

sudo loginctl enable-linger "$USER" 2>/dev/null || loginctl enable-linger "$USER" 2>/dev/null || true
systemctl --user daemon-reload

printf 'Worker installed. Next steps:\n'
printf '  1. Ensure the KV entries host/homelab/pi-stt-worker and host/homelab/pi-stt-tokens exist (docs/secrets.md).\n'
printf '  2. Ensure the GPU is on the host NVIDIA driver (nvidia-smi).\n'
printf '  3. systemctl --user enable --now pi-stt-worker.service\n'
