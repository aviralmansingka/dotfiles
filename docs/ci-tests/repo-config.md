# repo-config CI tests

## Purpose

`scripts/test-repo-config.py` guards the repository configuration
files. Each check reproduces a failure that already occurred. The suite
runs offline, never changes `$HOME`, and never uses the network.

## What the suite covers

- **X7 Skill frontmatter.** Every tracked `agents/.agents/skills/**/SKILL.md`
  parses as YAML. The fields `name` and `description` are not empty. An
  unquoted colon made the nvimr skill invisible to agents (#203).
- **X8 dotfile packages and dotLink.** Every `dotLink` call under
  `nix/modules` names a tracked file or directory (#197). Every
  dotfile-shaped top-level directory (a tracked root-level dot entry) is
  the source of a dotLink or an entry in the `DOTLINK_GAP_ALLOWLIST`
  constant (#197, #201). No `rm -f` line in `install.sh` removes binaries
  that nothing installs (#117). Optional steps keep their `command -v`
  guards and `|| true` (#199).
- **X8b gh-dash shape.** `gh-dash/.config/gh-dash/config.yml` parses as
  YAML. The keybindings live in the `prs` scope. A universal binding
  crashes gh-dash on `PrNumber` (#199). Keys stay unique and template
  fields exist. Every command word names a repository helper or a
  Brewfile pin, and the tuicr binding stays on key `C`.
- **X12 markdownlint.** Lint carries no line-length rule: `MD013` is off,
  `AV001` is gone, and the custom rule directory is deleted. The nvim wrap
  owns prose width, so a long line never draws a warning (#238).
- **X13 config invariants.** `pi/.pi/agent/settings.json` holds valid
  JSON, sets `markdown.codeBlockIndent` to `""` (#166), and lists only
  extensions that exist on disk. The herdr config parses as TOML and
  keeps only vendored keys (#156-#158). Every `dependencies.json` pin
  is in the Brewfile (#212). The former Claude-settings check was
  removed together with the claude stow package in the Claude Code
  uninstall.

## How to run

Run `./scripts/test-repo-config.py`. The suite prints one PASS, FAIL,
or SKIP line per finding; every FAIL names the file and the reason. It
exits non-zero when any check fails. It needs `git`, Python 3.11 or
newer (`tomllib`), and PyYAML or ruby for YAML. It never pip-installs.

## Runtime and SLA

Reruns give the same result. One run takes less than one second; the
budget is 30 seconds. The suite removes every temporary directory.

## Coverage result

Checked: the files listed above, plus the Brewfile and the dotLink calls
under `nix/modules`. Out of scope, with the reason:

- Workflow YAML. The workflow-lint lane owns it (X9).
- nvim Lua, lock files, and Lazy config: the nvim smoke lane (X11).
- pi keybindings, themes, and extension `package.json`: the extension
  loader smoke (A3). `mcp.json` (no secret value) is read by the
  interactive-subagents test.
- App-owned configs with no proven drift class: starship, tuicr, hunk,
  lazygit, stylua. The herdr config is the exception (#156-#158).
- `package-lock.json`. Its tool manages it. (`skills-lock.json` was
  removed with the B22 skills-store fix; the repo-parity suite owns
  the returning-lockfile contract.) Markdown bodies and `.lavish`
  artifacts are not configuration.

## Known gaps

The `DOTLINK_GAP_ALLOWLIST` holds one entry: `zsh`. Home Manager installs
`~/.zshenv`, `~/.zprofile`, and `~/.zshrc` from `zsh/.zshenv` and
`zsh/.zshrc` (mission zsh-to-nix S01), so the directory stays as the
editable source and no link places it. Every other dotfile-shaped
directory is a dotLink source (nix-common-core S05 replaced stow). The former `kube/`,
`tmuxinator/`, `neovide/`, and `claude/` gaps were removed with their
packages (claude in the Claude Code uninstall, which also removed the
stow-claude dry-run evidence check).

Two more gaps stay open. The gh-dash `C` binding overrides a gh-dash
default key on purpose, so the suite does not compare keys against the
full default set. The herdr allow-list is vendored; the binary checks
the full schema on the host only.
