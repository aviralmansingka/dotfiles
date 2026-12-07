# Dotfiles

Development environment configuration for macOS and Linux hosts, deployed by a Nix flake with Home Manager (`docs/nix-profiles.md`).

- **ghostty** - GPU-accelerated terminal emulator
- **zsh** - Shell configuration, installed by Home Manager (Oh My Zsh, autosuggestions, syntax highlighting)
- **tmux** - Terminal multiplexer with Gruvbox Material theme and TPM
- **neovim** - LazyVim distribution
- **aerospace** - Tiling window manager for macOS
- **starship** - Cross-shell prompt
- **herdr** - Agent-aware terminal multiplexer used by Neovim Sidekick
- **gh-dash** - GitHub dashboard with Herdr pull-request worktree integration
- **tuicr** - Vim-first terminal code review with agent-aware sessions

## Setup

### Option A: macOS (local)

```sh
git clone https://github.com/aviralmansingka/dotfiles ${HOME}/dotfiles
cd ${HOME}/dotfiles/
./install.sh
```

The script bootstraps Nix and switches the host's Home Manager profile, which installs the packages and
places every configuration file under `$HOME` (dotLink, `nix/lib/dot-link.nix`): on the Mac, the devbox and the
homelab each one is a live link into this checkout, so an edit takes effect without a switch. Homebrew applications,
casks and fonts are a separate `brew bundle`.

`Ctrl+a f` opens Herdr Flash: search visible pane text, jump by label, select with `v`/`V` and Vim motions,
then yank with `y`. This supplements built-in copy mode (`Ctrl+a [` or `Ctrl+a i`); it does not provide
Neovim text objects or full-scrollback search.

Later changes to packages, services or the set of linked files apply with:

```sh
just switch
```

The Linux systemd user units, the launchd agents and every dotfile come from the flake; nothing is linked by hand.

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

The devbox comes with: zsh + Oh My Zsh, tmux + TPM, Neovim, Rust toolchain, Go, Node.js, Python, kubectl, k9s, lazygit, and all dotfiles linked.

To tear down:

```sh
terraform -chdir=ops/devbox destroy \
  -var="devbox_enabled=true" \
  -var="ssh_public_key=$(cat ~/.ssh/id_ed25519.pub)"
```

### Applying changes to a host

Every host switches itself from its own checkout; nothing pushes a profile to
another machine.

```sh
cd ~/dotfiles && git pull --ff-only && just switch   # on the host you want to change
scripts/bootstrap.sh <profile>                       # a fresh host: Nix, profile file, first switch
```

`<profile>` is one of `macbook`, `devbox`, `homelab`, `fleet`; `install.sh` calls
`bootstrap.sh` for you. Provisioned fleet hosts stay on the revision they were
created at; a new revision means a new host. See `docs/nix-profiles.md`.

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

## Packages

| Package      | Description                                                                 |
| ------------ | --------------------------------------------------------------------------- |
| `aerospace`  | AeroSpace tiling window manager                                             |
| `agent-mcp`  | Not linked: Claude Code and Codex MCP servers, merged in at activation      |
| `agents`     | Shared agent skills                                                         |
| `artifacts`  | Not linked: per-step mission evidence notes (`artifacts/<n>/step-<k>.md`)   |
| `ghostty`    | Ghostty terminal emulator                                                   |
| `gh-dash`    | GitHub dashboard config and PR worktree launcher                            |
| `git`        | Git configuration                                                           |
| `nix`        | Not linked: Nix modules, packages, and services the flake builds per host   |
| `nvim`       | Neovim with LazyVim                                                         |
| `profile`    | Login-shell PATH for sh/bash (`~/.profile`: pi and rex binaries)            |
| `rex`        | Rex terminal multiplexer keybindings (`~/.config/rex`)                       |
| `research`   | Not linked: research notes, prompts, and pane captures                      |
| `starship`   | Starship prompt                                                             |
| `pi`         | Pi agent config, packages, themes, and messaging daemons                    |
| `secrets`    | Not linked: sops-encrypted per-host service env files (homelab)             |
| `tasktrace`  | Not linked: attention-span tracker; built by `nix/pkgs/tasktrace.nix`       |
| `terminfo`   | Custom terminfo entries                                                     |
| `tests`      | Not linked: Nix profile baselines (`tests/nix-baseline`) and flake stubs    |
| `tmux`       | Tmux configuration                                                          |
| `tuicr`      | Terminal pull-request review configuration                                  |
| `zsh`        | Zsh shell source text; Home Manager installs `~/.zshenv` and `~/.zshrc`     |

## gh-dash PR worktrees

Run `ghd` to open gh-dash. In the pull-request view, press `C` to review the selected PR in tuicr.
The linked config resolves `owner/repo` to `/Users/aviral/:repo`. Press `O` to check out
the selected PR as `pr/<number>` in a Herdr worktree, focus it, and start tuicr in the new worktree. Pressing `O`
again focuses the existing workflow-owned worktree; a conflicting local branch is left untouched.

## Sidekick / Herdr view sizing

Sidekick releases its local writable Herdr attachment on Neovim `FocusLost` and reattaches the same running
agent on `FocusGained`. Herdr can then size the agent for its own pane, including its sidebar and splits;
returning to Neovim sizes it for the Sidekick window. Hidden Sidekick windows also release their attachments.
Views in other Neovim tabs reopen when you return while the tab still exists. A tab whose Sidekick view was its
only window closes during handoff and is not restored. No durable agent is stopped or restarted.

If your terminal does not forward focus events, run `:SidekickRelease` before switching to Herdr, then use
`<C-.>` or the session picker to reopen the view in Neovim. Manual release cancels automatic reopening.
Handoff recreates the local terminal buffer, so local scrollback/selection is not retained; the server-owned
agent and its conversation remain running. This is a direct-client detach/reattach workaround, not the planned
Herdr attachment-lease controller. Float size remains unchanged at 80%; the active surface owns the actual grid.

Regression check (installed Sidekick required; no live Herdr calls):
`nvim --headless -u NONE -l scripts/test-sidekick-view-focus.lua`.

## Herdr scrollback in Neovim

`Ctrl+a e` opens the focused pane's scrollback through `$EDITOR` (`nvim`, from the Nix profile; that
version must be installed). `helpers/herdr_scrollback.lua` recognizes Herdr's temporary files and
re-captures the original pane via `HERDR_ACTIVE_PANE_ID` using ANSI, unwrapped output.

Tree-shaped rows are grouped into `ansi` fences; prompts and output remain ordinary text outside
them. The capture is stored in `~/.local/share/herdr/captures/conversation-<hash>.md` (respecting
`XDG_DATA_HOME`). The hash uses Herdr's reported conversation identity, not the pane, timestamp,
or worktree: each capture updates the same file for that conversation. Missing or changing
conversation identity aborts the capture rather than mixing unrelated sessions.

Neovim decodes ANSI to highlights so hidden bytes do not break wrapping or contaminate yanks.
`:write` serializes tree colors back into the Markdown file; reopening a saved capture works
without a running Herdr session. Files are private (0600), written atomically, and survive `:q`.
Saving stale edits refuses to overwrite a newer capture unless explicitly forced with `:write!`.
A fresh capture replaces the previous snapshot, including manual edits; save annotations separately.

Soft wrapping follows each window's width. Terminal padding is removed, but indentation and hard
line breaks remain. This is a terminal snapshot, not a reconstructed transcript: it cannot undo
application-inserted line breaks or recover discarded history. Only capture buffers get wrapping
overrides and disabled diagnostics/modelines. Failed reads leave the previous capture intact.

Checks: `scripts/verify-nvim herdr-scrollback` and `scripts/verify-nvim markdown-ansi`.

## Herdr Annotate pilot

`./install.sh` installs upstream Annotate Lite for terminal comments and a separate local `annotate-review`
plugin for Markdown/reply reviews. The local reviewer adds syntax highlighting and mouse-hover `y` to copy a
whole code block; upstream plugin updates cannot replace it. Rebuild with `./scripts/install-herdr-annotate`.

| Key              | Action                                |
| ---------------- | ------------------------------------- |
| `prefix+a`       | Annotate terminal text                |
| `prefix+Shift+a` | Copy annotations as agent context     |
| `prefix+m`       | Manage annotations                    |
| `prefix+o`       | Review Markdown changed from local `main` |
| `prefix+Shift+o` | Review the last agent reply           |

## Herdr server handoff

When replacing a Herdr server from a Codex tool subprocess, run:

```sh
herdr-clean-handoff
```

This performs a live handoff, preserving the repository workspace, exact worktree pane, and resumed Codex session.
It removes Codex's inherited `NO_COLOR` only from the replacement Herdr server; the invoking process and its other
subprocesses keep their existing environment.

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
# The plists are rendered by Home Manager (nix/services/launchd.nix) into ~/Library/LaunchAgents by a switch.
launchctl print "gui/$UID/com.aviral.vault-auto-sync"
launchctl print "gui/$UID/com.aviral.dotfiles-auto-sync"
# Logs, because launchd has no journal.
tail -f ~/Library/Logs/com.aviral.vault-auto-sync.log
```

## Pi agent

Vault-backed missions add persistent attempts, structured progress, and one
`mission/<slug>` Herdr worktree per mission, linked under the repository's
workspace. See the
[Pi missions guide](docs/pi-missions.md) for setup, existing-session attachment,
and the preview launcher.

The Pi CLI comes from the flake on every host (`nix/packages/pi`, the version its lock file pins); move it with
`just pi-bump VERSION`. The switch links Pi's config and the shared skills (extensions, prompts, themes, skills,
`keybindings.json`, `APPEND_SYSTEM.md`, `mcp.json`) and materializes `settings.json` and `models.json` as real
files that Pi may rewrite: a switch replaces them only when the tracked base changed. Check the deployed tree with:

```sh
./scripts/pi-extensions-drift-check
```

See [Pi live-config ownership and migration](docs/pi-live-config.md) before
updating an older deployment.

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

Install/update Pi packages, and on a live host the web-fetch dependencies in the checkout (Pi imports an
extension from its real path; a fleet host links a Nix-built `node_modules` instead):

```sh
mkdir -p ~/.pi/agent/npm
[ -e ~/.pi/agent/npm/package.json ] || cp pi/.pi/agent/npm/package.json.example ~/.pi/agent/npm/package.json
(cd ~/.pi/agent/npm && npm install)
(cd ~/.pi/agent/extensions/web-fetch && npm ci --ignore-scripts)
```

See the
[interactive-subagents status documentation](pi/.pi/agent/extensions/interactive-subagents/README.md#status-widget--configuration)
for subagent widget display and fallback behavior.

In Herdr-backed TUI sessions, an active Pi UI prompt reports the agent as blocked until the prompt closes, so
Sidekick shows that Pi is waiting for user input.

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
Messages. The unit runs the daemon through `~/bin/pi-telegram-run` (linked from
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
