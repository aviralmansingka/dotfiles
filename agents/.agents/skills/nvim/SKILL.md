---
name: nvim
description: "Open a vim editor session in the folder the agent is working with. Inside Rex it splits the block beside the agent and starts vim there with an RPC socket; inside tmux it splits a pane. When the cwd is inside a dotfiles checkout, the launched editor uses the local nvim config instead of ~/.config/nvim. Use when the user wants to open an editor for the current workspace or specific files, says 'open in vim'/'nvim', 'edit', or types /nvim."
---

# Open Editor

Open a vim session for the current workspace or specific files. Vim
launches as a **vertical split to the right of the agent**: beside the
current block in Rex, or in a tmux pane. Outside both, the script prints
the command to run. The editor always starts with an `--listen` RPC
socket, so `focus-buffer` and the `nvimr` skill can drive it.

## Usage

Run the bundled shell script from this skill directory:

```bash
# Open vim at the agent's cwd
./nvim-open.sh "$(pwd)"

# Open specific files (relative paths resolved against cwd)
./nvim-open.sh "$(pwd)" src/main.ts src/util.ts
```

The script handles:
- **Placing the editor**: `rex split -b <current block> --split=right
  --json -- "cd <cwd> && nvim --listen <socket> <files>"` inside Rex, or
  `tmux split-window -h` inside tmux. Rex runs the command through the
  login shell, so one call places the block and starts the editor.
- **Falling back**: with neither surface, it prints the exact command and
  exits non-zero instead of guessing at a layout.
- **PATH augmentation** for common nvim installations (homebrew) that may
  not be on the agent's PATH.

## Dotfiles worktree config detection

When the cwd is inside a dotfiles checkout — including a git worktree or
any folder holding a branch of dotfiles code — the script detects the
local nvim config and launches nvim with `XDG_CONFIG_HOME` pointing at
it, so the editor uses the worktree's config instead of the global
`~/.config/nvim`.

Detection walks up the directory tree from cwd looking for
`nvim/.config/nvim/init.lua`. If found, `XDG_CONFIG_HOME` is set to
`<that-dir>/nvim/.config` for the launched nvim process.

A new editor always picks up the worktree config, because the script sets
`XDG_CONFIG_HOME` for the process it launches.

If the user references a file by name rather than by path (e.g. "the
readme"), resolve it yourself before calling the script — the script
does not do natural-language resolution.

## Launch provenance log

The script appends one line to `~/.cache/pi/nvim-open-launches.log` for
every launch it attempts (split or failure), recording the timestamp,
pid, session, caller block, and
outcome so an orphan editor pane can always be attributed. The log is
debug state, safe to delete at any time. Set `PI_NVIM_LAUNCH_LOG` to
override the path.
