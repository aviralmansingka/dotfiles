# Pi live configuration

`~/.pi/agent` is the runtime, not a second dotfiles checkout. The Home Manager
profile places the agent tree there (`nix/modules/core/pi.nix`, through dotLink):
on the macbook, the devbox and the homelab each file is a live link into the
host's checkout (normally `~/dotfiles`), on a fleet host a store copy at the
switched revision. Do not switch from a review worktree. Node 20+ and Git are
enough for the scripts below.

## Settings: shared base, local preferences

Pi **1.1.0 has no user-local settings overlay**. Its installed `docs/settings.md`,
`docs/cli.md`, and `docs/configuration.md` describe agent-directory
`settings.json` plus trusted project `.pi/settings.json`. `--local` means
*project*, and `PI_CODING_AGENT_DIR` relocates the whole agent directory, not an
overlay. A project override would not apply to every invocation.

- `pi/.pi/agent/settings.json`: versioned shared packages, extensions, and skill
  exclusions only (`!skills/tuicr` keeps the shared tuicr skill hidden in Pi —
  the `tuicr` extension owns that surface — while other backends keep the skill).
- `~/.pi/agent/settings.local.json`: host preferences/overrides for the manual
  sync below; no switch reads it.
- `~/.pi/agent/settings.json` and `models.json`: materialized, real runtime files;
  Pi may update them.

Every switch materializes `settings.json` and `models.json` from the tracked base
(`home.activation.piAgentSettings`, every output, the Mac included). A stamp
next to each (`.settings.json.base`, `.models.json.base`) holds the hash of the
base it last copied, so a switch replaces the live file only when the tracked
base changed; a host's own edits survive an unchanged base. Neither file is a
link (`scripts/test-nix-layers.sh pi`).

`scripts/pi-settings-sync` stays as a manual tool: it merges the base with
`settings.local.json` into the live file. Run it after a switch that replaced
the live file, when this host keeps local preferences:

```sh
./scripts/pi-settings-sync
./scripts/pi-extensions-drift-check
```

On first run, sync captures live settings that differ from the base. This keeps
`lastChangelogVersion`, provider/model/thinking defaults, `enabledModels`,
`defaultTools`, theme, TUI, transport, and `hideThinkingBlock` local. On this host,
`-builtin:mcp` also stays local: it disables Pi's built-in MCP in favor of the
installed adapter. The base retains all explicitly enabled shared extensions.

Later runs use the saved local file. To use the shared model scope and startup
model, run `./scripts/pi-settings-sync --shared-models` from the deployed checkout.
This removes only local scope, startup model, and related thinking overrides.
It keeps per-model thinking overrides for models outside the shared scope.
It preserves other preferences, so the next sync cannot restore the old scope.
Plain sync keeps local model preferences and warns when they override shared defaults.

Edit other local preferences directly, then sync. After changing settings inside
Pi or running `pi install/remove/config`, **capture before the next sync** so those
changes are not reset:

```sh
./scripts/pi-settings-sync --capture
```

Stop Pi writers while syncing; restart or `/reload` afterward. Existing files
are backed up as `settings*.json.backup-<time>-<pid>` (mode 0600). Replacement is
atomic and replaces a settings symlink itself, never its repository target.
An already folded `.pi` or `agent` directory is rejected: first preserve its
contents in a real directory instead of writing through it. Backups are local;
remove old ones yourself after checking them.

Thinking rows render as spinner-then-title through one extension:
`extensions/thinking-title.ts` registers a markdown transformer for the
`assistant-thinking` zone, so it owns the row with no bundle patching and
survives every `pi update`. Keep `hideThinkingBlock` off (the default): the
hidden path renders one label shared by every row and cannot show
per-block titles. While a run streams, the row is a spinner; once it
closes, a short block (15 words or fewer) renders verbatim (codex-style
blocks are already titles) and a longer block renders its first sentence,
limited to 15 words. Titles use no model calls. `/titles` toggles title rows
and full thinking text.

Hiding thinking rows (Ctrl+T, or a click on a title row) leaves no stray
row. The extension requires pi 1.5.0: it sets an empty hidden label, and pi
renders such a run as no row and no spacer. A visible label is the bug this
fixes — it shows a bare `✺ thinking` bullet row for every hidden run, with
no thinking text after it. On pi 1.4.0 an empty label leaves the structural
spacers behind (#thinking-space, five blank rows), so that release is no
longer supported. A whitespace-only thinking run — the "thinking off" shape
— renders no row on either release.

Two tests guard the contract. `scripts/test-pi-hidden-thinking.mjs` (CI)
checks repo wiring and live deployment state read-only, including that the
retired bundle patch stays retired. `pi/.pi/agent/extensions/
thinking-title.test.mjs` (CI) pins the render rules and
checks that titles make no model calls. `scripts/test-pi-hidden-thinking-render.py` (local,
no model call) renders a fixture session with thinking between two bash
calls in a real TUI. It asserts each visible thinking row is one title line
with a blank, title, blank gap between the tool rows, and that a hidden
thinking run shows the row its release allows with no doubled blank lines:

```sh
uv run --with pyte scripts/test-pi-hidden-thinking-render.py
```

Resource arrays (`extensions`, `packages`, `skills`, `prompts`, `themes`) combine
base first, local last, with duplicate values removed. Capture stores only local
resource additions, not a frozen copy of the shared list. Use Pi's `-path`
exclusions to disable a shared extension locally; removing a shared package
requires changing the base. Other keys replace the base at the **top level**;
there is deliberately no custom recursive merge. `--capture` treats the current
live file as authoritative for local preferences, including deletions. It is not
a three-way merge: after changing the shared base, do an ordinary sync first,
not a capture of an old runtime resource list.

Both scripts accept `--agent-dir PATH` (default `$PI_CODING_AGENT_DIR` or
`~/.pi/agent`). Settings sync's `--repo PATH` defaults to its own checkout;
the drift check defaults to **`~/dotfiles`**, because that is the deployed target.
To review a worktree without deploying it, use an isolated temporary agent dir.

## Extension drift check

```sh
./scripts/pi-extensions-drift-check --repo "$HOME/dotfiles"
```

Quiet exit 0 means clean; exit 1 prints drift or an operational error. The checker
uses `git ls-files`, not generated `node_modules`, and checks every tracked
extension path (except `.gitignore`). A correct folded directory symlink covers
its descendants; the profile links file by file. Relative and absolute links to the same target
are equivalent; usual links look like
`../../../dotfiles/pi/.pi/agent/extensions/web-fetch`.

It reports missing paths, broken/wrong symlinks, real files shadowing repository
paths, and unrecognized local entries. A real directory is a container: the
profile links file by file, so every tracked file under it is checked on its own,
and a new tracked file shows up as `MISSING` until the next switch (as happened
when a nested module under an extension directory was absent).

Example from a host before nix-common-core S05 (a stow deployment whose two
extension directories were real; today only their missing files are reported):

```text
Pi extension/config drift (/home/avirus/dotfiles -> /home/avirus/.pi/agent):
  MISSING: extensions/lesson.test.mjs
  MISSING: extensions/md-log.test.mjs
  REAL directory: extensions/web-fetch
  MISSING: extensions/nvim-open.test.mjs
  MISSING: extensions/quiz-result.test.mjs
  REAL directory: extensions/user-input
```

The script does not repair anything. Inspect differences and preserve local
contents **outside `extensions/`** before replacing a shadowing entry with the
correct symlink; otherwise Pi may load the backup as another extension. Never
copy mutable runtime files back into the repository.

### Deliberate local ownership

The checker only validates deployment targets **inside extensions**. Its
agent-root inventory allows tracked root entries plus the following runtime
entries; allowlisting never hides a broken root symlink:

| Entries | Why local / outside extension checks |
| --- | --- |
| `auth.json`, `models.json`, `models-store.json`, `trust.json` | Credentials, host model catalog, project trust |
| `settings*` | Generated settings, override, backups and transient writes |
| `mcp-*.json` | Adapter config (`mcp-adapter.json`, where a server that needs a credential lives), auth/cache/onboarding state |
| `npm/`, `node_modules/`, `git/` | Pi package-manager state and installed dependencies |
| `install/`, `bin/` | Managed Pi releases and downloaded helper executables |
| `sessions/`, `logs/`, `pi-crash.log` | Session history and diagnostics |
| `themes/`, `skills/` | Theme/skill resources, not extensions (the tracked ones are linked) |
| `scheduled-whatsapp/`, `pi-whatsapp-state.json`, `pi-telegram-state.json` | Local messaging jobs and cursors; scheduled directory reserved, not currently present |
| `tirupati-*-watch.json` | Existing personal reminder state |
| `.gitignore` | Pi-generated runtime ignore files |

Inventory found **no local-only extensions**. Unknown extension basenames fail
closed. If you deliberately install one outside the repository, record why in
this table/runbook and pass `--allow-local NAME` (repeatable). That option cannot
exempt a repository-owned extension or a broken symlink. No blanket `.ts` or
directory exemption exists.

## Runtime files: templates, not commits

Pi's npm manifest/lockfile and the adapter's own config are **local-owned**; the
shared MCP servers are tracked:

- `mcp.json` holds the shared server definitions and no secret value: each server
  reads its key at start (`google_workspace` through `bao-exec
  host/homelab/pi-google-workspace`, so it starts only where that KV path is
  readable), or keeps OAuth state in the adapter's local auth store. The profile links it to `~/.pi/agent/mcp.json` on every host.
  A server that needs a literal credential goes in the host's `mcp-adapter.json`.
- `npm/package.json.example` seeds the adapter dependency. `npm install` generates
  the local lockfile; a 3,400-line runtime lockfile is not a useful template.
- The adapter reads servers from both `mcp-adapter.json` and `mcp.json` (its
  discovery list is in `interactive-subagents/.../mcp-tool-names.mjs`); Pi's
  built-in MCP would read `mcp.json` too. The shared settings disable
  `builtin:mcp`; do not enable both against the same servers unintentionally.
- A host that kept its own real `~/.pi/agent/mcp.json` must move those servers
  into `mcp-adapter.json` and delete the file before switching: the profile's
  link would otherwise stop the switch (Home Manager refuses to overwrite it).

There is no runtime-to-Git sync script. Ignoring and untracking these mutable,
host-specific files avoids accidental endpoint/credential commits and npm churn.
Git ignores them, and no link places them, even when old copies remain in a checkout.
The web-fetch extension's own package/lockfile stays tracked: it is source-owned,
not Pi's runtime package-manager state.

### Local model providers (nace)

This host runs a local nace server at `http://127.0.0.1:8000/v1`, an
OpenAI-compatible local server (MLX quants, `owned_by: nace`). The provider is
wired in the **live, host-local** `~/.pi/agent/models.json` — never committed,
per the ownership table above:

- Provider `nace`: `api: "openai-completions"`, dummy literal `apiKey`
  (the server ignores it; it only makes the model selectable),
  `contextWindow` from the server's `/v1/models` `context_length`.
- Only add models the server reports as `downloaded`; the catalog lists
  not-yet-downloaded entries too. Re-check `/v1/models` after nace updates.
- Add `nace/<model>` to `enabledModels` in `settings.local.json` (then sync)
  so `Ctrl+P` cycling reaches it; `/model` lists it either way.
- Verified against pi 1.4.0 defaults for localhost URLs: `developer` role,
  `max_completion_tokens`, `reasoning_effort`, `store`, streaming tools, and
  `reasoning_content` thinking deltas all pass through unchanged — no `compat`
  overrides needed. Zero-cost `cost` disables cache warming by design.

### One-time migration of old live links

**Before updating a deployed checkout that still owns these files**, preserve
live symlink contents as real files. Do this with Pi/package-manager writers
stopped. These commands change only the live entries, never their old targets:

```sh
for file in "$HOME/.pi/agent/mcp.json" "$HOME/.pi/agent/mcp-adapter.json" \
            "$HOME/.pi/agent/npm/package.json" "$HOME/.pi/agent/npm/package-lock.json"; do
  if [ -L "$file" ]; then
    tmp=$(mktemp "${file}.local.XXXXXX") || exit 1
    if cp -L "$file" "$tmp"; then
      chmod 600 "$tmp"
      mv -f "$tmp" "$file"
    else
      rm -f "$tmp"
      echo "Cannot preserve $file; recover its target before updating" >&2
      exit 1
    fi
  fi
done
```

Then update your deployed checkout normally, resolve any old tracked runtime
copies using your preserved live files, and switch (`just switch`). Ignoring
files does not itself detach old symlinks or remove existing tracked changes.
Do not stash/adopt runtime drift as the normal sync workflow.

Fresh setup (never overwrite existing live config):

```sh
mkdir -p ~/.pi/agent/npm
[ -e ~/.pi/agent/npm/package.json ] || cp pi/.pi/agent/npm/package.json.example ~/.pi/agent/npm/package.json
(cd ~/.pi/agent/npm && npm install)
```

The old root `professor_feedback.md` scratch file is ignored. Migration does not modify or
delete another checkout's notes.

## Test a worktree

A live Pi session loads the deployed checkout, so an unmerged worktree change to
`pi/.pi/agent/**` does nothing there. `scripts/pi-dev <worktree>` starts Pi on
that worktree's own `pi/.pi/agent` directory instead: its extensions, settings,
and theme load. Add `-p "<prompt>"` for a one-shot probe, or `--print` to see
the exact command. The script sets `PI_CODING_AGENT_DIR`, links
`~/.pi/agent/auth.json` in, and keeps that link out of `git status`. The main
checkout and every other session stay unchanged.

## Checks

```sh
./scripts/pi-settings-sync --help
./scripts/pi-extensions-drift-check --help
node scripts/test-pi-live-config.mjs  # isolated settings/drift fixtures
./scripts/pi-extensions-drift-check
timeout 120 pi -p "Reply with just OK"
```
