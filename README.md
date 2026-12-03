# Dotfiles

Development environment configuration for macOS and AWS devbox (Ubuntu), managed with [GNU Stow](https://www.gnu.org/software/stow/).

- **ghostty** - GPU-accelerated terminal emulator
- **zsh** - Shell configuration, installed by Home Manager (Oh My Zsh, autosuggestions, syntax highlighting)
- **rex** - Terminal multiplexer that hosts pi sessions, worktree tabs, and subagents
- **tmux** - Terminal multiplexer with Gruvbox Material theme and TPM
- **neovim** - LazyVim distribution
- **aerospace** - Tiling window manager for macOS
- **starship** - Cross-shell prompt
- **gh-dash** - GitHub dashboard with Rex pull-request worktree integration
- **tuicr** - Vim-first terminal code review with agent-aware sessions

## Setup

### Option A: macOS (local)

```sh
git clone https://github.com/aviralmansingka/dotfiles ${HOME}/dotfiles
cd ${HOME}/dotfiles/
./install.sh
```

The script installs dependencies via Homebrew, deploys configurations with `stow`, and sets up shell plugins.

For manual package and configuration deployment (excluding installer-managed integrations and plugins):

```sh
brew bundle
gh extension install dlvhdr/gh-dash
./scripts/pi-settings-sync
stow nvim tmux rex ghostty aerospace git starship gh-dash tuicr agents pi
```

On Linux (systemd) systems, the user services ship with the Nix profile (`nix/services`), not stow.

For a minimal stow deployment without agent configuration, omit `agents` and `pi`.

### Option B: AWS Devbox

A fully provisioned Ubuntu 24.04 EC2 instance with all tools pre-installed. AMIs are built with Packer and the instance is managed with Terraform.

**Prerequisites:** AWS credentials configured, Terraform installed, an SSH key pair.

```sh
cd ops/devbox
terraform init
terraform apply \
  -var="devbox_enabled=true" \
  -var="ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)"
```

Then SSH in:

```sh
ssh aviralmansingka@$(terraform -chdir=ops/devbox output -raw devbox_public_ip)
```

The devbox comes with: zsh + Oh My Zsh, tmux + TPM, Neovim, Rust toolchain, Go, Node.js, Python, kubectl, k9s, lazygit, and all dotfiles stowed.

To tear down:

```sh
terraform -chdir=ops/devbox destroy \
  -var="devbox_enabled=true" \
  -var="ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)"
```

## Build

`mission` and `rataflow-view` build from this checkout with nothing but the Go and Rust toolchains: no
`cargo install`, no `go install`, no network.

```sh
just build           # mission into ~/.local/bin, rataflow-view into rataflow/target/release
just build-mission   # one of them
BIN_DIR=/tmp/out just build
```

`just build` compiles each binary into its package's own gitignored build directory and moves `mission` into
`BIN_DIR` (default `~/.local/bin`). `rataflow-view` is not installed by the justfile: the profile owns the
installed copy (`nix/pkgs/rataflow-view.nix`), so a local `just build` only leaves the release binary in the
crate's own gitignored target dir. The Go and Rust toolchains are the only requirements; a fresh machine gets
both binaries from the Nix profile.

## Stow Packages

| Package      | Description                                                                 |
| ------------ | --------------------------------------------------------------------------- |
| `aerospace`  | AeroSpace tiling window manager                                             |
| `agents`     | Shared agent skills                                                         |
| `ghostty`    | Ghostty terminal emulator                                                   |
| `gh-dash`    | GitHub dashboard config and PR worktree launcher                            |
| `git`        | Git configuration                                                           |
| `nvim`       | Neovim with LazyVim                                                         |
| `profile`    | Login-shell PATH for sh/bash (`~/.profile`: pi and rex binaries)            |
| `rex`        | Rex terminal multiplexer keybindings (`~/.config/rex`)                       |
| `starship`   | Starship prompt                                                             |
| `pi`         | Pi agent config, packages, themes, and messaging daemons                    |
| `terminfo`   | Custom terminfo entries                                                     |
| `tmux`       | Tmux configuration                                                          |
| `tuicr`      | Terminal pull-request review configuration                                  |
| `zsh`        | Zsh shell source text; Home Manager installs `~/.zshenv` and `~/.zshrc`     |

## gh-dash PR worktrees

Run `ghd` to open gh-dash. In the pull-request view, press `C` to review the selected PR in tuicr.
The stowed config resolves `owner/repo` to `/Users/aviral/:repo`. Press `O` to check out
the selected PR as `pr/<number>` in a worktree under `~/.local/share/rex/worktrees/<repo>/`, then open a focused
`pr <number>` tab in the Rex session (`$REX_SESSION`) running tuicr there. Pressing `O` again reuses the existing
workflow-owned worktree; a conflicting local branch is left untouched.

## Git auto-sync services

The shared implementation is `scripts/auto-git-sync`. It fetches and merges the remote branch before committing local edits, then asks Pi to resolve Git conflict files if a merge or stash apply leaves conflicts.

Manage Linux user services:

```sh
systemctl --user daemon-reload
systemctl --user enable --now vault-auto-sync.service dotfiles-auto-sync.service
systemctl --user status vault-auto-sync.service dotfiles-auto-sync.service
```

Manage macOS user agents:

```sh
# The plists are rendered by nix-darwin into ~/Library/LaunchAgents by a switch.
launchctl print "gui/$UID/com.aviral.vault-auto-sync"
launchctl print "gui/$UID/com.aviral.dotfiles-auto-sync"
# Logs, because launchd has no journal.
tail -f ~/Library/Logs/com.aviral.vault-auto-sync.log
```

## Pi agent

Vault-backed missions add persistent attempts, structured progress, and one
`mission/<slug>` worktree per mission. See the
[Pi missions guide](docs/pi-missions.md) for setup, existing-session attachment,
and the preview launcher.

Install or upgrade the Pi CLI with npm (the global npm bin directory must be on `PATH`):

```sh
npm install -g @earendil-works/pi-coding-agent@latest
```

Pi config and shared skills are deployed with:

```sh
./scripts/pi-settings-sync
stow pi agents
./scripts/pi-extensions-drift-check
```

Pi 1.1.0 has no user-local settings overlay. The checked-in settings are a shared
base; the sync script preserves host preferences in un-stowed
`~/.pi/agent/settings.local.json` and generates the live `settings.json`.
See [Pi live-config ownership and migration](docs/pi-live-config.md) before
updating an older deployment (especially its MCP/npm symlinks).

The shared `vault` skill supports explicit project and knowledge-base lookup, note summaries, project overviews, and
Wayfinder overviews. It preserves the vault's Project → Theme → Feature → Task ontology without installing an
execution workflow. Neovim's `<leader>vf` picker remains a read-only navigation surface for active vault work.

For an interactive review, run
`/tuicr [open] [pr <N> | -r <revset> | -w] [repo]`; the tuicr-review subagent
answers your comments inside the tuicr TUI, applies fixes, and returns a terse
summary to the parent session, which then asks whether to merge or review
later.

Use `/cleanup` from a durable parent session in a linked worktree after its work
ships. The command confirms its worktree, local branch, and configured upstream
branch, when one exists. It warns about local files, including ignored files, and
commits absent from upstream. When a vault mission is bound to the worktree, it
names the mission handle, warns about steps that did not pass, and closes the
record with `mission close --force --note "worktree retired by /cleanup"`, so the
mission stops offering work and never revives the deleted checkout. It then
deletes those targets and closes Pi. It refuses sub-agent sessions, the main
checkout, detached HEAD, and protected local or upstream branches. The deletions
and the mission close are best-effort: a remote branch, worktree, or local branch
that is already gone counts as done, a real failure is reported and skipped over,
and Pi closes either way.

The checked-in Pi config intentionally excludes `auth.json`, sessions, caches, and runtime state. MCP credentials should be provided out of band.

The `opengateway` provider extension (`pi/.pi/agent/extensions/opengateway.ts`) registers the
OpenGateway token gateway (opengateway.ai, UltraFast models served by Sionic AI) with one chat
model: `deepseek/deepseek-v4.1-flash-ultrafast`. It authenticates with the
`OPENGATEWAY_API_KEY` environment variable — add it to `~/.env` (never committed) and select the
model with `/model`. Fireworks stays the default provider; cost metadata pins the gateway's list
prices, which scheduled KST discount windows bill below.

Install/update Pi packages and the local web-fetch dependencies:

```sh
mkdir -p ~/.pi/agent/npm
[ -e ~/.pi/agent/npm/package.json ] || cp pi/.pi/agent/npm/package.json.example ~/.pi/agent/npm/package.json
(cd ~/.pi/agent/npm && npm install)
(cd ~/.pi/agent/extensions/web-fetch && npm ci --ignore-scripts)
```

See the
[interactive-subagents status documentation](pi/.pi/agent/extensions/interactive-subagents/README.md#status-widget--configuration)
for subagent widget display and fallback behavior.

Under Rex, `pi/.pi/agent/extensions/program-status.ts` reports Pi's state over OSC 7501: working during a run,
blocked while a Pi UI prompt is open, and idle once the run settles.

For Pi over WhatsApp, copy `~/.config/pi-whatsapp.env.example` to `~/.config/pi-whatsapp.env`, fill in the allowed chat IDs, then enable the user services:

```sh
systemctl --user daemon-reload
systemctl --user enable --now whatsapp-bridge.service pi-whatsapp.service
```

For Pi over Telegram, create a bot with `@BotFather`, copy `~/.config/pi-telegram.env.example` to `~/.config/pi-telegram.env`, fill in the bot token and allowed chat IDs, and set `PI_TELEGRAM_PREFIX=` if you want normal prefixless chat. Telegram replies default to `openai-codex/gpt-5.6-luna:high` via `PI_TELEGRAM_MODEL`; `PI_TELEGRAM_TYPING_INTERVAL_SECONDS` controls the typing indicator refresh while Pi is generating. Photos/screenshots and image documents are downloaded and passed to Pi as image attachments; captions follow the existing prefix rules, while bare images are accepted. `PI_TELEGRAM_MAX_IMAGE_BYTES` (default 10 MiB) caps the accepted size. Then enable the user service:

```sh
systemctl --user daemon-reload
systemctl --user enable --now pi-telegram.service
```

Voice notes from the iPhone Action Button shortcut arrive through a Telethon
user session: a bot cannot write a voice note as you, and it cannot read Saved
Messages. The unit runs the daemon through `~/bin/pi-telegram-run` (stowed from
`pi/bin/pi-telegram-run`), which execs the venv python at
`~/.local/share/pi-telegram/.venv`; the venv carries Telethon and keeps it out of
Ubuntu's PEP 668-managed system python. The launcher fails early with a hint when
the venv is missing, so the unit stays verifiable on a clean machine.
Create an app at my.telegram.org, then provision the venv on the host:

```sh
uv venv --python 3.13 ~/.local/share/pi-telegram/.venv
uv pip install --python ~/.local/share/pi-telegram/.venv/bin/python "telethon==1.45.0"
```

Set `PI_TELEGRAM_TELETHON_API_ID`, `PI_TELEGRAM_TELETHON_API_HASH` and
`PI_TELEGRAM_TELETHON_SESSION` in `~/.config/pi-telegram.env`, then authorise
the session file once from a terminal:

```sh
~/.local/share/pi-telegram/.venv/bin/python ~/bin/pi-telegram-daemon.py --telethon-login
systemctl --user restart pi-telegram.service
```

`~/bin/pi-telegram-run --telethon-login` runs the same helper through the venv.

A tap-free variant posts `text` instead of `file`: Shortcuts' `Dictate Text`
action with `Stop Listening: After Pause` needs no screen tap, so the endpoint
takes dictated words directly and skips transcription. Both fields share the
same token and target chat. Setup recipe: `docs/iphone-walkie-shortcut.md`.

The shortcut keeps posting to the local endpoint (`/shortcut-audio`, port 8766 on
Tailscale), and that endpoint stays the phone intake. When the Telethon session is
connected, the daemon uploads the note into the bot DM through the user session, as a
real voice bubble, and the bot path answers it there — the same reply you would get
from a note you send by hand. Set:

```sh
PI_TELEGRAM_TELETHON_RELAY_CHAT=@avirus_xyz_bot   # empty: follow PI_TELEGRAM_TELETHON_CHAT
PI_TELEGRAM_TELETHON_RELAY_ANSWER=bot            # inline: this listener answers instead
```

`PI_TELEGRAM_TELETHON_CHAT` (default `me`) is the chat the listener reads phone
voice notes from. When the session is not authorised, or the relay cannot upload,
the endpoint answers directly through the bot, so the Action Button keeps working.
That fallback is deliberate: it is the only path left when the user session is
absent. The listener stays off until the api_id/api_hash pair is set. Check one
relay with `journalctl --user -u pi-telegram.service | grep relayed`: the line
prints the chat, the message id and whether a voice bubble was used.

Retired units, kept out of the tracked set on purpose (remove any live copies on the host):

- `pr-digest.service` / `pr-digest.timer` — daily merged-PR digest via Telegram; removed together with their digest script.
- `flight-checkin-reminders.service` / `flight-checkin-reminders.timer` — Gmail flight check-in reminders via Pi and Telegram; the script lived in the vault checkout.
- `honeymoon-message-drafts.timer` — built for the July 2026 honeymoon message plan; the trip is over, so the live unit was retired (see the disable/remove commands in the PR that tracked these notes).
- `aug18-trip-flight-reminder.timer` — its script self-disables after its 2026-08-18 cutoff; remove the live unit after that date.

## Infrastructure

AMIs and cloud infrastructure are managed in `ops/`:

- **Packer** (`ops/packer/`) - Builds Ubuntu 24.04 devbox AMIs with full development toolchain
- **Terraform** (`ops/terraform/`) - Manages shared AWS infrastructure (IAM, DNS, GitHub OIDC)
- **Devbox** (`ops/devbox/`) - Manages the devbox EC2 instance

CI runs the offline test gate on every PR and push to `main`; Terraform plans on PRs and applies
on push. Packer AMIs are built manually — the AMI CI pipeline was removed.

## LICENSE

Copyright (c) 2012-2022 Scott Chacon and others

Permission is hereby granted, free of charge, to any person obtaining
a copy of this software and associated documentation files (the
"Software"), to deal in the Software without restriction, including
without limitation the rights to use, copy, modify, merge, publish,
distribute, sublicense, and/or sell copies of the Software, and to
permit persons to whom the Software is furnished to do so, subject to
the following conditions:

The above copyright notice and this permission notice shall be
included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
