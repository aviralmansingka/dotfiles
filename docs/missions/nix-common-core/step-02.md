# nix-common-core S02: Build the core module

Mission: `6_missions/dotfiles/nix-common-core` (vault). Branch: `mission/nix-common-core`.
Output names are unchanged in this step (S03/S04 rename them).

## Changes

- **Re-baseline of `remote` (first change, approved by the commander).** These deltas come from
  merged openbao-secret-delivery S01/S02 (#629, #634), which landed after the S01 baselines
  were taken:
  - package `openbao-hosts`
  - homeFiles `.config/openbao/policies/host-{devbox,homelab,macbook}.hcl`,
    `.config/systemd/user/openbao-serve.service` and its `default.target.wants` link
  - unit `openbao-serve.service` WantedBy `default.target`

  `scripts/nix-profile-dump --write tests/nix-baseline remote` changed only `remote.json`
  (+9 lines). Afterwards `--check` was OK for all five outputs.
- **`nix/modules/shared` → `nix/modules/core`.** Every reference outside historical mission
  artifacts was updated: `git grep -n "modules/shared\|\.\./shared\b" -- . ':!docs/missions'
  ':!docs/evidence'` finds nothing.
- **Core package list (`nix/modules/core/default.nix`):**
  - Added kubectl, kubernetes-helm, k9s and google-cloud-sdk (removed from homelab.nix and
    devbox.nix), plus Pi.
  - Pi enters core as `config.fleet.pi.package`, an option that defaults to `nix/packages/pi`.
    The Linux `remote/pi.nix` overrides it with its keyed build, so each output has exactly one
    `pi` derivation.
  - Removed the duplicate `awscli2` and `terraform` entries.
  - Kept the terraform 1.17.1, awscli2 2.36.31 and openbao 2.7.2 version assertions.
- **Host-specific content moved out of core into the platform modules.**
  - `"/usr/local/bin"` in sessionPath moved to macbook/home.nix and remote/default.nix.
  - `targets.genericLinux.enable` moved to remote/default.nix (it injects `/usr/local/share`).
  - SessionPath order and every output's drvPath are unchanged by the move.
- **`flake.nix` / `nix/lib/fleet.nix`:** new evaluation-only attribute
  `fleet.layers.{base,core}.<system>`. It holds core alone (plus sops-nix options and a
  placeholder identity) and bare Home Manager, for the core-alone assertions. Nothing deploys
  it.
- **terminal-browser symlink.** The tracked symlink `agents/.agents/skills/terminal-browser` points
  into `/opt/homebrew/Caskroom` and is left untouched (see the pending owner action).
  - Before this step, no Linux activation package evaluated:
    `access to absolute path '/opt/homebrew/Caskroom/…' is forbidden in pure evaluation mode`.
  - New `nix/lib/source-files.nix` replaces `lib.filesystem.listFilesRecursive` in `pi.nix`'s
    linkTree, the only place under nix/ that walks a repo tree. It skips any symlink whose
    target is outside the checkout (or dangling); the test is `builtins.pathExists "<link>/."`,
    which pure evaluation can't satisfy outside the flake source.
  - Limitation: an in-tree link to a single file would also be skipped. No such link is tracked.
  - No other tracked symlink points outside the repo.
- **`scripts/nix-profile-dump`:** new `--rex-args` entry point, so test-nix-layers.sh applies
  the same rex-stub rule and prints the same notice.
- **`scripts/test-nix-layers.sh` (new, `core` mode) and `docs/ci-tests/nix-layers.md`:**
  - (a) the activation-package drvPath of all five outputs, each on its own system, including
    `macbook` on aarch64-darwin;
  - (b) core alone, on both systems, declares no systemd unit or launchd agent beyond bare Home
    Manager (which always declares `tray.target`), no sops secret, and no `/home`, `/Users` or
    `/usr/local` string in session variables, PATH, files, activation or shell text;
  - (c) the core package set is a subset of every output's packages.
- **CI (`.github/workflows/ci.yml`, `scripts/test-ci-self.mjs`):**
  - New `nix-tests` job, gated on a `nix` change output: `nix/*`, `flake.nix`, `flake.lock`,
    `tests/nix-baseline/*`, `tests/stubs/*`, `scripts/nix-profile-dump`, the workflow, plus the
    suite's `# Paths:` header.
  - It installs Nix (`cachix/install-nix-action@v31`, flakes) and uv.
  - It runs `scripts/nix-profile-dump --check tests/nix-baseline`, then every
    `scripts/test-nix-layers*` with `STRICT=1`.
  - The `result` job needs it. There is no trigger `paths:` filter. This PR touches nix/, so CI
    runs the core check on it.
  - Consequence for every mission: a PR that changes what an output deploys, including new
    files under `pi/.pi/agent` or `agents/.agents/skills` (they're homeFiles), must re-run
    `scripts/nix-profile-dump --write` or approve the delta in the same PR.

## Packages added per output (approved-deltas.json)

| Output | Added packages |
|---|---|
| macbook | google-cloud-sdk, k9s, kubectl, kubernetes-helm, pi-coding-agent |
| remote (homelab) | google-cloud-sdk |
| remote-devbox | kubectl, kubernetes-helm |
| remote-mumbai | google-cloud-sdk, k9s, kubectl, kubernetes-helm |
| remote-probe | google-cloud-sdk, k9s, kubectl, kubernetes-helm |

No package, unit, secret, session variable or PATH entry was removed from any output. There is
one approved non-package removal on the four Linux outputs:
`remove.homeFiles: [".agents/skills/terminal-browser"]`. That entry was the out-of-repo symlink,
which no Linux activation package could evaluate, so it was never deployable from this tree. If
the owner restores a real directory, `--check` flags the stale removal, and that delta is then
deleted.

**Mac Pi.** macbook now gets the Nix-built `pi-coding-agent` (1.7.0). `~/.nix-profile/bin`
precedes `~/.pi/agent/bin` in PATH, so after the owner's next Mac switch this `pi` shadows the
npm global. The S05 Mac migration removes the npm global.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (macbook, remote, remote-devbox, remote-mumbai, remote-probe)`, 2.9 s |
| `scripts/test-nix-layers.sh core` | 0 | `nix-layers core: 18 passed, 0 failed in 9 s` (8.6 s real) |
| `node scripts/test-ci-self.mjs` | 0 | `runs scripts/test-nix-layers.sh (nix)` among the discovered suites |

Both scripts print `nix-profile-dump: rex = stub ./tests/stubs/rex (locked input not in store: …)`
here. The 18 core checks are:
- core/{aarch64-darwin, x86_64-linux}: no unit, no agent, no secret, no host path (59 strings scanned);
- drvPath of all 5 outputs (macbook: `…-home-manager-generation.drv` on aarch64-darwin);
- subset: all core packages present on every output.

The trooper also ran, all passing: test-nix-deploy (55/0), test-zsh (25/0),
test-openbao-listeners (18/0), test-rataflow (9/9), test-sops-secrets and test-install-smoke.
Two suites failed with output identical to HEAD before this step, so the failures pre-date it:
test-repo-parity P4 and test-repo-config X13 (Brewfile awscli/terraform).

### Break proofs (acceptance 3; each applied to `nix/modules/core/default.nix`, then reverted)

1. A `/home` path, `home.sessionVariables.BREAK_PROOF = "/home/aviral/break-proof";`, gives exit 1:
   ```
   FAIL core/aarch64-darwin: names a host path (1 line(s)):
   FAIL core/x86_64-linux: names a host path (1 line(s)):
   nix-layers core: 16 passed, 2 failed in 12 s
   ```
2. A systemd unit, `systemd.user.services.break-proof = { … };`, gives exit 1:
   ```
   FAIL core/aarch64-darwin: declares systemd user unit(s): break-proof.service
   FAIL core/x86_64-linux: declares systemd user unit(s): break-proof.service
   nix-layers core: 16 passed, 2 failed in 11 s
   ```
3. A Linux-only package, `pkgs.inotify-tools`, makes the macbook drvPath evaluation fail; exit 1:
   ```
   FAIL core/aarch64-darwin: the core layer does not evaluate: Refusing to evaluate package 'inotify-tools-4.26.270' … not available on the requested hostPlatform
   FAIL drvPath macbook: Refusing to evaluate package 'inotify-tools-4.26.270' … not available on the requested hostPlatform
   FAIL subset macbook: no package list (its evaluation failed above)
   nix-layers core: 12 passed, 3 failed in 11 s
   ```

After each revert (the file matches the saved copy): `nix-layers core: 18 passed, 0 failed`, exit 0.


## CI fix: worker.md MCP tools (first run of "Pi & agents tests" on this PR)

This PR's pi.nix/ci.yml change put `pi/.pi/agent/extensions/interactive-subagents.test.mjs` into its CI
run. That test fails on main too: an auto-commit (3c143c5e, Dec 4) added `mcp, mcp__browserbase, …
mcp__www` to the `tools:` line of `interactive-subagents/agents/worker.md`, and the suite had not run since.

**Root cause, a live bug.**
- The spawn gate (`findUnknownProfileTools` in `subagents/index.ts`) accepted a tool only if it was
  registered in the live pi registry at that instant.
- pi-mcp-adapter 7.0.1 registers `mcp`, plus one `mcp__<namespace>` per proxy-only server, and only
  once that server's metadata cache is valid and it is not backing off.
- So a worker spawn was refused ("unknown tool in profile") whenever any named server was still
  connecting, waiting on OAuth, or backing off, and on every host without the adapter.
- The suite's own worker-launch test hit the same refusal once the profile check stopped
  short-circuiting it.

**Fix.**
- New `subagents/mcp-tool-names.mjs` ports the adapter's `formatServerNamespace`. It was checked
  against the adapter's own source on 10 names.
- It derives `mcp` + `mcp__<ns>` from the host's adapter config: `settings.json` must load
  pi-mcp-adapter, and servers come from `mcpServers` in the adapter's config files, minus
  `disabled: true`.
- The runtime gate uses it for the spawning host's live config.
- The test uses the same function on the committed `mcp.json.example`. It adds a regression test:
  with no adapter, `mcp`/`mcp__*` are refused; with the adapter, configured servers resolve; disabled
  and unconfigured ones are still refused.
- worker.md is unchanged.

| Command (CI's jiti@2 + typebox@1.3.27 bootstrap) | Exit | Tail |
|---|---|---|
| before: `node pi/.pi/agent/extensions/interactive-subagents.test.mjs` | 1 | `AssertionError [ERR_ASSERTION]: worker.md references unknown tool "mcp"` |
| after: same | 0 | `interactive-subagents surface smoke passed` |
| after: `node scripts/test-extension-loader.mjs` | 0 | `Passed: 23 top-level factories export default, 17 nested modules load, settings.json entries exist.` |

Rest of the job after the fix:
- glob-discovered `*.test.mjs`: 38/38 pass. `python.test.mjs` passes only with this sandbox's
  `UV_NATIVE_TLS` unset; it otherwise trips on uv's deprecation warning.
- `python3 -m unittest discover -s pi/bin`: 239 OK.

**Baselines.** The new extension file is a homeFile on the four Linux outputs (pi.nix links the
extension tree). It is added to `remote`, `remote-devbox`, `remote-mumbai` and `remote-probe` in
tests/nix-baseline as a non-mission change, the same way as the openbao re-baseline: the entry
`.pi/agent/extensions/interactive-subagents/pi-extension/subagents/mcp-tool-names.mjs` is
inserted, and nothing else changes. A plain `--write` would also fold the approved S02 deltas into
the baselines and leave those deltas stale. After the change, `scripts/nix-profile-dump --check
tests/nix-baseline` is OK for all five outputs, `test-nix-layers.sh core` passes 18/0, and
`python3 scripts/test-tasktrace.py` passes 6/6. The CI Nix tests job caught the missing entry
(job 146520214741).

**For the owner.**
- These worker.md servers are not in `mcp.json.example`, so only a host's own config backs them:
  `mcp__browserbase`, `mcp__oreilly`, `mcp__vanta`, `mcp__radius`, `mcp__icloud`, `mcp__slack`, `mcp__www`.
  The test checks only that each is a name the adapter can produce, and prints them as host-local.
  The spawn gate checks them against the real config.
- `mcp__www` needs a server keyed literally `www`. Nothing in the repo or its history names one, so it
  is probably stale. It was left in place for you to decide.
- `mcp__mcp` is legitimate: the template has a server named `mcp`.
- Pre-existing, unchanged: when `mcp` is live-registered, the child gets `-e <adapter>` and also loads
  the adapter through settings packages, so it may load twice.

## Live verification — pending owner

1. **Restore the repo-owned terminal-browser skill** (AGENTS.md, "terminal-browser"). An
   auto-commit on the Mac (d758287) replaced it with a symlink into Homebrew's Caskroom:
   ```
   git rm agents/.agents/skills/terminal-browser && mkdir -p agents/.agents/skills/terminal-browser && git show d758287^:agents/.agents/skills/terminal-browser/SKILL.md > agents/.agents/skills/terminal-browser/SKILL.md && git add agents/.agents/skills/terminal-browser
   ```
   Then drop the four `remove.homeFiles` entries from `tests/nix-baseline/approved-deltas.json`
   and re-run `scripts/nix-profile-dump --write tests/nix-baseline`. Expected: `--check` and
   `test-nix-layers.sh core` pass. Also find what on the Mac re-creates the link: the
   terminal-browser installer, despite `~/.local/state/terminal-browser/skills-choice`.
2. Rerun both checks with the real rex input (`FLEET_REX_STUB=0`) where `dl.superlogical.com`
   is reachable. Expected: no difference beyond remote-mumbai's rex-owned files (see step-01).
3. CI: the `Nix tests` job on this PR is green.
