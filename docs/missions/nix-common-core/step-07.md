# nix-common-core S07: Roll out and rewrite the profile doc

Mission: `6_missions/dotfiles/nix-common-core` (vault). Branch: `mission/nix-common-core`.

**Scope in this container: the doc rewrite and its check only.** Nothing was deployed. Every rollout step
below is an owner runbook, run on the host itself (commander rulings: C02 approves merging the homelab code
only, and nothing is ever deployed or switched from the cloud).

## Changes

- **`docs/nix-profiles.md`**, rewritten for the four-output model:
  - outputs table (macbook, devbox, homelab, fleet) and the layer diagram (below);
  - a table per layer (core, linux, workstation, control-plane, fleet, macbook) of what each carries and
    never carries, plus `nix/hosts/*`;
  - "The Mac: no system layer": the Mac is a standalone Home Manager profile;
  - dotLink, live vs pinned, with the checkout paths;
  - Pi: the package, `just pi-bump`, bao-exec exit codes 65/73/69/70, materialized settings;
  - Agent browser;
  - **What a switch changes**;
  - Checks: `nix-profile-dump`, baselines and `approved-deltas.json`, the six `test-nix-layers.sh` modes, and
    the rex stub rule.

  Stale material removed: the remote/probe/mumbai names, stow, `nix/modules/remote`, `enableUnits`,
  `FLEET_PROFILE`, and every mention of the retired macOS system layer.
  - **The switch section is unchanged.** `## Hosts and profiles`, `### The API's rex profile` and
    `### Switching the host you are on` are kept byte-for-byte (old lines 245–305, now 294–354); `diff`
    shows no difference.
- **`docs/secrets.md`** and **`docs/provisioning.md`**: each points at nix-profiles.md and names the outputs
  and layers. provisioning.md says a provisioned host runs `fleet` (core + linux + fleet, user `ubuntu`,
  pinned links).
- **Fresh-host Pi check (fleet).** `docs/provisioning.md` §2 and `docs/ec2-bringup.md` Step 4 now check that:
  - `pi` resolves under `/nix/store`;
  - its wrapper contains `bao-exec`;
  - `pi --version` **exits 65** with
    `bao-exec: https://homelab.tail1b3b66.ts.net:8200: cannot read the credential file /home/ubuntu/.config/sops-nix/secrets/openbao-approle.json (missing or unreadable); not running …`
    until `bootstrap.sh approle` has run.
- **`docs/nixos-migration.md`**, `README.md:219` and `docs/ci-tests/ops.md`: output names, constructors
  (`mkLinux`/`mkHome`), chromium. Launchd agents come from Home Manager. The eval path is now
  `.#homeConfigurations.macbook.config.launchd.agents`; it was evaluated and returns the two `com.aviral.*`
  agents.
- **Stale references the commander listed (a):**
  - `docs/missions/openbao-secret-delivery/step-03.md:202`: `nix/modules/remote/homelab.nix` →
    `nix/modules/control-plane/default.nix`.
  - `docs/missions/nix-common-core/step-01.md:~135`: a parenthetical saying S04 replaced `remote-mumbai`
    with `fleet` (`tests/nix-baseline/fleet.json`).
  - `install.sh --stow-only`: no live doc or comment mentions it. The three remaining hits are merged step
    artifacts, kept as records.

The diagram as written:

```text
                core  (every user-space tool, macOS + Linux; Pi and its agent tree)
               /    \
          macbook    linux  (chromium, tailscale client, sops key path, Rex lua configs)
                     /    \
            workstation    fleet  (managed Rex: rex + rex-serve behind tailscale serve)
             /       \
         devbox    homelab = workstation + control-plane
                           (OpenBao, fleet-provision, the Pi daemons switched on)
```

## Checks

| Command | Exit | Tail |
|---|---|---|
| `! grep -qi nix-darwin docs/nix-profiles.md && grep -q control-plane docs/nix-profiles.md` | 0 | — |
| same, after appending `Nix-Darwin` | 1 | (reverted, then exit 0) |
| same, with `control-plane` renamed | 1 | (reverted, then exit 0) |
| `python3 scripts/test-repo-parity.py` | 0 | `3/3 checks passed` |
| `python3 scripts/test-repo-config.py` | 0 | `6/6 checks passed` |
| `node scripts/test-ci-self.mjs` | 0 | — |
| `scripts/test-nix-layers.sh` (all modes) | 0 | `119 passed, 0 failed` (no change from S06) |
| `scripts/nix-profile-dump --check tests/nix-baseline` | 0 | `OK (devbox, fleet, homelab, macbook)` |
| markdownlint-cli2 0.24.2 on `nix-profiles.md`, `secrets.md` | 0 issues | the other edited docs have the same counts as before |

## Answers to the commander's rollout questions

- **(b3) Can `openbao-hosts` run from `./result` before activation? Yes.**
  - It is a `writeShellApplication` (`nix/services/openbao.nix:541-555`) whose wrapper exports its own PATH:
    openbao 2.7.2, jq, coreutils, gnugrep, gnused, sops and python3. Built here:
    `/nix/store/554bhyxvplnj56wk8w2m64s1spd2dpbg-openbao-hosts`.
  - Its inputs either exist before the switch or can be overridden (`openbao-hosts.sh:64-67`):
    - `BAO_ADDR` defaults to the local `127.0.0.1:8200`, which the old generation serves;
    - `OPENBAO_POLICY_DIR` can point into `result/home-files`;
    - the escrow and `secrets/homelab.yaml` are already on disk.
  - `seed` re-execs `$0` (`:496`), which still works from `result`.
  - `bao-rotate.py:29-31,107-111` honours `BAO_ROTATE_CMD`, so the Mac can mint through the `result` binary.
  - **So KV is seeded from `./result` first, which breaks the circular dependency.** A short fail-closed window
    remains: the switch restarts `openbao.service`, units that start first exit 69/70, and they retry every
    10 s (`nix/lib/bao-exec.nix:82-83`).
- **(b4) Does OpenBao see the homelab's own AppRole login as 127.0.0.1?** Still unverified (openbao
  step-02:207-211). The runbook tests it immediately after the switch and rolls back if it fails.
- **(c) nix-darwin is retired.** #528 (5ab23b4d, 2026-11-06) removed the input, `darwinConfigurations.macbook`
  and `mkMacbook`. The flake has only `homeConfigurations`, and nothing in the repo runs darwin-rebuild.
  - Leftovers: `scripts/capture-macos-defaults.py` still emits an unimported `system.defaults` module, and
    there is one comment at `scripts/test-zsh.sh:254`.
  - **`-b` works through `just switch`**: `justfile:23-24` passes `*flags`, and `scripts/switch:53` runs
    `home-manager switch --flake … "$@"`.
  - **The `scripts/bootstrap.sh` fallback cannot back up.** Its first switch (`:260-261`) passes no `-b`, so a
    colliding file stops it. Use the `nix run … -b` form below instead.
- **(d) Fleet:** `pi --version` exits 65 on a clean VM, and the live docs now expect that. The
  `ops/provision/config/profiles.yaml:51` pin needs an owner PR before any EC2 run (O-F1 below).
- **(e) Restoring terminal-browser conflicts with L5.** This is an owner decision, recorded in step-06 owner
  note 5.

## What a switch changes (owner summary; also in docs/nix-profiles.md)

- **Links.** Every repository file is now a per-file link: into the checkout on macbook, devbox and homelab;
  into `/nix/store` on fleet. Unstow first. `-b <suffix>` backs up any colliding file. A new file in a linked
  directory needs a switch.
- **`~/.profile`** is forced.
- **Pi settings.** `~/.pi/agent/settings.json` and `models.json` are re-materialized from the tracked base,
  with the base-hash stamp. Back them up first, then restore with `scripts/pi-settings-sync`.
- **Pi fails closed (exit 65)** on any host without its OpenBao access file.
- **The `agentMcpServers` activation** merges only the `playwright` entry into `~/.claude.json` and
  `~/.codex/config.toml`.
- **The first Playwright MCP run** fetches `@playwright/mcp@0.0.86` with npx, so npm must be reachable once
  per host. It is cached in `~/.npm` after that.
- **chromium** is a large closure, downloaded on every Linux host's first switch and most visible on fleet.
- **The Mac loses `~/.config/rex`.**

## Live verification — pending owner (run order)

The S07 acceptance asks for (1) a new `home-manager generations` entry on devbox and homelab, (2) the homelab
sealed false with its daemons active, (3) nothing active on the devbox, and (4) the S05 and S06 live checks
again on both hosts. The runbooks below produce and check all four.

### Homelab (one combined order: all three missions land in its first switch)

Prerequisites:
- the openbao S01 C01 Tailscale grant is applied;
- `cat ~/.config/fleet/profile` prints `homelab`;
- `bao status` shows `Sealed false`;
- `test -r ~/.config/sops-nix/secrets/openbao-init.json`;
- no Pi session is running.

**H1. Pre-switch checkout, before any `git pull`: back up and unstow.**

```sh
mkdir -p ~/pi-pre-s07 && cp -p ~/.pi/agent/{settings,models}.json ~/pi-pre-s07/
cd ~/dotfiles
stow -D -d ~/dotfiles -t ~ profile tmux nvim starship ghostty aerospace rex gh-dash tuicr agents pi git
[ -d ~/dotfiles/bao ] && stow -D -d ~/dotfiles -t ~ bao
rm -f ~/.local/bin/bao-exec
find ~ -maxdepth 4 -type l -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*"   # expect: nothing
```

The package list is the pre-S05 `scripts/stow-packages`, which was one list for every OS. `stow -D` on a
package that isn't stowed is harmless. `bao` was a homelab-only package that was never tracked (openbao
step-03:9). If `find` still lists links, remove them before continuing.

**H2. Build.** `git pull --ff-only && just switch-build; echo rc=$?` → `rc=0`, and `~/dotfiles/result` exists.
A failure means an evaluation or build error: stop and report it.

**H3. Seed KV and the access file from `./result`, before activating.**

```sh
cd ~/dotfiles; R=$PWD/result; H=$R/home-path/bin/openbao-hosts
export OPENBAO_POLICY_DIR=$R/home-files/.config/openbao/policies
ls "$OPENBAO_POLICY_DIR"           # fleet-host.hcl host-devbox.hcl host-homelab.hcl host-macbook.hcl …
$H converge && $H status           # roles host-{devbox,homelab,macbook} with /32 CIDRs; fleet-host loaded
$H seed homelab                    # the sops env keys, incl. shared/opengateway
for n in pi-browserbase pi-google-workspace pi-slack-mcp pi-stt-client; do $H put-env "host/homelab/$n" < "$HOME/.config/$n.env"; done
$H put-value host/homelab/pi-stt-tokens PI_STT_TOKENS < ~/.config/pi-stt-tokens
IFS= read -rs c && printf 'passport_session_id=%s' "$c" | $H put-value host/homelab/pi-semianalysis-cookie PI_SEMIANALYSIS_COOKIE; unset c
```

Then mint the homelab credential **on the Mac**, which holds the admin key:

```sh
cd ~/dotfiles && git pull --ff-only
BAO_ROTATE_CMD='env OPENBAO_POLICY_DIR=/home/avirus/dotfiles/result/home-files/.config/openbao/policies /home/avirus/dotfiles/result/home-path/bin/openbao-hosts' just bao-rotate homelab
```

**H4. Owner PR (code; not done in this mission).** Add `"openbao-approle.json".mode = "0400";` to the
`sops.secrets` block of `nix/modules/control-plane/default.nix`, and commit it together with the updated
`secrets/homelab.yaml` that the rotate produced. Merge it.
- Today nothing declares the homelab access file, and `secrets/homelab.yaml` has no `openbao-approle.json`
  key, so every homelab bao-exec consumer would exit 65 after the switch.
- See openbao step-03:202, which the S07 stale-reference fix now points at control-plane.

**H5. Switch, then immediately test the AppRole login over the tailnet (b4).**

```sh
git pull --ff-only && just switch-build && just switch -b pre-s07
A=https://homelab.tail1b3b66.ts.net:8200; F=~/.config/sops-nix/secrets/openbao-approle.json
T=$(jq -c '{role_id,secret_id}' "$F" | BAO_ADDR=$A bao write -field=token auth/approle/login -); echo exit=$?
BAO_ADDR=$A BAO_TOKEN=$T bao token lookup -format=json | jq -c '.data|{policies,ttl,bound_cidrs}'; unset T
jq -r 'select(.type=="request" and .request.path=="auth/approle/login") | .request.remote_address' ~/.local/state/openbao/audit.log | tail -1
tailscale ip -4
BAO_EXEC_ADDR=$A bao-exec shared/opengateway -- sh -c 'test -n "$OPENGATEWAY_API_KEY"'; echo exit=$?
```

Expected:
- the login prints `exit=0`;
- `policies` is `["host-homelab"]`, ttl ≤ 900, and `bound_cidrs` is the lab's tailnet /32;
- the audit `remote_address` equals `tailscale ip -4` (a 100.x address, **not** `127.0.0.1`);
- the bao-exec check prints `exit=0`.

If it fails:
- **Symptom:** the login answers 400 `source address "127.0.0.1" unauthorized through CIDR restrictions`
  and bao-exec exits 71. Every daemon and Pi on the lab stays down.
- **Roll back at once:** run `home-manager generations`, then `<previous-generation-path>/activate`. The old
  units read the sops env files, which are still declared.
- **Report** the audit address to the commander. The fix is a code decision, because `openbao-hosts`
  refuses non-tailnet CIDRs outside test mode.

If H3 was skipped, the consumers stay fail-closed (65/73) until KV and the access file exist. Run H3 on the
switched lab, then H4, then a second `just switch`.

**H6. Verify, covering acceptance (1), (2) and (4) on the homelab.**

| Command | Expected | Failure means |
|---|---|---|
| `home-manager generations \| head -2` | a new generation dated today | the switch didn't activate |
| `bao status \| grep Sealed` | `Sealed false` | the S06 unseal didn't run: see openbao step-06 |
| `systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync openbao openbao-serve` | `active` ×7 | a consumer is fail-closed: `journalctl --user -u <unit> -n 20` shows the bao-exec exit code (65 no access file, 71 login refused, 73 KV path missing) |
| S05 checks on homelab: `readlink -f ~/.tmux.conf ~/.config/rex/init.lua ~/bin/pi-telegram-run` | all under `/home/avirus/dotfiles` | a link is a store copy, or a stow leftover |
| S05: `readlink -f "$(command -v pi)"`; `pi --version` | `/nix/store/…`; `1.7.0` | Pi isn't the Nix build, or it is fail-closed (exit 65/71) |
| S05: `find ~ -maxdepth 3 -lname '*dotfiles*'` | only profile-owned links | stow leftovers: unstow them |
| S06 (4): `echo $CHROME_PATH; test -x "$CHROME_PATH"`, then in Pi `chrome_launch`, `chrome_open https://example.com` | a `/nix/store/…-chromium-156…/bin/chromium` path, executable; title `Example Domain` | CHROME_PATH unset (log in again) or chromium failed to start |
| S06 (5): `jq .mcpServers.playwright ~/.claude.json`; `claude mcp list`; ask Claude Code to open example.com with Playwright | the entry exists, playwright is connected, title `Example Domain` | the merge was skipped (warning in the switch log) or npm was unreachable |
| S06 (6): `pgrep -fa chromium` | nothing | a browser was left running |

Then:
- the openbao step-04 §3 checks (2)–(5);
- the S05(c) legacy fleet cleanup;
- switch the host MCP config to bao-exec;
- shred the plaintext env files (openbao S04 §4);
- `rex terminfo setup`, if `~/.config/rex/ssh_config` was a stow link;
- `scripts/pi-settings-sync`, to restore local Pi settings from `~/pi-pre-s07`.

### Devbox

| Step | Command | Expected | Failure means |
|---|---|---|---|
| D1 | `ls -d /home/aviral/dotfiles; cat ~/.config/fleet/profile` | the directory exists; `devbox` | the S05 checkout assumption is wrong: fix `nix/hosts/devbox.nix` before switching |
| D2 | back up the Pi files, then the same `stow -D` and `find` as H1 | no leftover links | — |
| D3 | `git pull --ff-only && just switch-build && just switch -b pre-s07` | rc 0; a new generation (acceptance 1) | — |
| D4 | `systemctl --user list-units --state=active 'pi-*' 'whatsapp-*' 'openbao*' 'fleet-provision*'` | `0 loaded units listed` (acceptance 3) | a control-plane unit leaked into workstation; `test-nix-layers.sh layers` should have caught it |
| D5 | `pi --version` | exit 65, the bao-exec "cannot read the credential file" line | expected until D6 |
| D6 | owner PR: a `.sops.yaml` rule for `secrets/devbox.yaml`; `just bao-rotate devbox` on the Mac; in `nix/hosts/devbox.nix` set `sops.defaultSopsFile = ../../secrets/devbox.yaml; sops.secrets."openbao-approle.json".mode = "0400";`. Then `just switch` | `pi --version` prints `1.7.0` | see openbao step-05 check (2) |
| D7 | the S05 (8)–(10) and S06 (4)–(6) checks from step-05 and step-06, with paths under `/home/aviral/dotfiles` | as listed there (acceptance 4) | as listed there |

### Mac (the owner's switch)

Run the step-05 Mac migration steps 1–4: back up the Pi files, uninstall the npm global, and unstow every
package on the pre-S05 tree. Then:

```sh
mkdir -p ~/.config/fleet && echo macbook > ~/.config/fleet/profile
cd ~/dotfiles && git pull --ff-only
if command -v home-manager >/dev/null; then just switch-build && just switch -b pre-s05
else nix run ~/dotfiles#home-manager -- switch --flake ~/dotfiles#macbook -b pre-s05; fi
find ~/.config/rex -maxdepth 1 -type l -lname '*dotfiles*' -delete
```

- Expected: a new generation, links under `/Users/aviral/dotfiles`, and no `~/.config/rex/init.lua`.
- Pi exits 65 until `secrets/macbook.yaml`, its rule and the declaration exist (openbao step-05 (d)).
- If the Mac still has a pre-#528 system generation (`ls -l /run/current-system; command -v darwin-rebuild`),
  `just switch` leaves it alone. Removing it is the owner's decision.
- Then run the step-05 and step-06 Mac checks.

### Fleet

- **O-F1. Owner PR before any EC2 run.** `ops/provision/config/profiles.yaml:51` pins
  `rev=704777b201e001fa6883426bd1205f1f18494f75`, which has no `scripts/bootstrap.sh` and no `fleet` output.
  - Bump it to the full SHA of a pushed main commit that carries nix-common-core S07 and openbao S05.
  - In the same PR, update `pinnedRevision` in `ops/provision/internal/config/profiles_flake_test.go:59`
    (line 95 asserts it), and optionally the fixture at `internal/domain/profile_test.go:172`.
  - `cd ops/provision && go test ./...` must pass.
- **O-F2. On a freshly provisioned fleet host:**
  - `readlink -f "$(command -v pi)"` is under `/nix/store`, and the wrapper contains `bao-exec`;
  - `pi --version` exits 65 with the credential-file line until `scripts/bootstrap.sh approle`, then prints
    `1.7.0`;
  - `systemctl --user is-enabled rex rex-serve` → enabled;
  - `tailscale serve status` → `https:443 → http://127.0.0.1:7297`;
  - `git ls-remote --get-url https://github.com/x/y` stays HTTPS;
  - the web-fetch `node -e` resolve check from step-05 (11) passes.
- **O-F3. Mumbai.** Its profile becomes `fleet` (step-04). Before the next apply, check terraform state for
  `dotfiles-sops-probe` resources.

### Everywhere

- **O-R1.** Rerun `FLEET_REX_STUB=0 scripts/nix-profile-dump --check tests/nix-baseline` and
  `FLEET_REX_STUB=0 scripts/test-nix-layers.sh` once `dl.superlogical.com` is reachable. Any difference
  should be limited to Rex-owned files or packages on fleet.

## Open owner decisions (not blocking)

1. Restoring terminal-browser vs L5 (step-06 note 5).
2. `ops/packer/*` still runs stow: delete it or port it (step-05).
3. Moving `google_workspace` out of the shared `mcp.json` into a host-local config (step-05 addendum 4).
4. `PI_WHATSAPP_PI_BIN=%h/.local/bin/pi` on the homelab points at the npm tree (step-05).
5. With one rule left, sops-check's admin-recipient guard can't tell the keys apart (step-04).
6. Stale text the trooper left alone, for the mission that owns each:
   - the switch section's "Rules for a switch" item 2 still mentions `stow` links (local-switch owns it);
   - AGENTS.md says `install.sh` pins terminal-browser `render.fps=30`, but nothing does;
   - the `ops/provision` readback lists 3 Rex links, but fleet now has 7.
