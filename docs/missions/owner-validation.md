# Owner validation runbook: local-switch, nix-common-core, openbao-secret-delivery

This is the one document you run, by hand, to take the three merged missions from "merged on main"
to "live and verified on every host". Every command is written out, followed by what it does, what
its flags mean, what you should see, and what a failure tells you. Nothing here was run for you:
the cloud sessions never touched a real host.

Sources, if you want the long form: `docs/missions/<mission>/step-0N.md` (each has a
"Live verification — pending owner" section) and `docs/missions/nix-common-core/step-07.md`, which
holds the combined rollout order this runbook follows.

## 0. Read this first

### What is on main now

| Mission | PRs | What it changed |
|---|---|---|
| local-switch | #626 #628 #630 #633 #637 | `just switch` / `just switch-build` on the host itself, driven by `~/.config/fleet/profile`; `scripts/bootstrap.sh` for fresh machines; no deploy-from-elsewhere |
| nix-common-core | #631 #636 #639 #641 #644 #645 #646 | four outputs (`macbook devbox homelab fleet`) built from layers (core, linux, workstation, control-plane, fleet); every dotfile linked by Nix (`dotLink`), **stow deleted**; Pi from Nix everywhere; Chromium + Playwright MCP |
| openbao-secret-delivery | #629 #634 #635 #640 #642 #643 | OpenBao published on the tailnet (`tailscale serve`, port 8200); one AppRole access file per host; `bao-exec` starts every secret consumer and **fails closed**; homelab secrets moved from sops into OpenBao KV; OpenBao unseals itself on every start |

### The one thing that makes ordering matter

All three missions land in a host's **first** switch at once. On the homelab that single switch
turns on the tailnet listener, wraps every daemon in `bao-exec`, removes stow and replaces every
dotfile link. So the order below is not the order the steps were written in: it is the order that
keeps the homelab working through the change.

### bao-exec exit codes (you will see these in journals)

`bao-exec PATH -- CMD` logs in to OpenBao with the host's AppRole file, reads one KV path, exports
its fields as environment variables, and `exec`s CMD. It never falls back to a file. When it cannot
do that, it refuses to start CMD and exits with a code that tells you why:

| Exit | Meaning | Usual fix |
|---|---|---|
| 64 | no OpenBao address set | a profile bug; report it |
| 65 | no access file (`~/.config/sops-nix/secrets/openbao-approle.json`) | the host's sops file / declaration is missing (Phase 2 H4, Phase 3 D6, Phase 4) |
| 66 | access file malformed | re-run `just bao-rotate <host>` |
| 69 | OpenBao unreachable (502/504 from Serve, timeout) | OpenBao stopped or Serve down |
| 70 | OpenBao sealed | `systemctl --user restart openbao-unseal` on the homelab |
| 71 | login denied | wrong/rotated SecretID, or CIDR mismatch (see H5) |
| 72 | read denied (403) | the host's policy is stale: `openbao-hosts converge` |
| 73 | KV path missing (404) | the value was never seeded (H3) |
| 74-77 | empty value, bad key name, unexpected reply, no temp dir | report with the journal line |

Systemd units built with bao-exec use `Restart=on-failure` and `RestartSec=10`, so a unit that
failed closed retries every 10 s and comes back on its own once the cause is fixed.

### Risk labels used on every step

- **READ-ONLY**: looks, changes nothing.
- **CHANGES HOST**: changes files, units or generations on that host; reversible (usually by
  activating the previous generation).
- **DISRUPTIVE**: takes something down for a while (OpenBao, daemons, a reboot).
- **IRREVERSIBLE**: deletes data you cannot get back from the repo (shredding plaintext, `sops unset`).
- **SECRETS**: handles secret material. Every command here keeps values off your terminal: they go
  through stdin, temp files or `sops`. Never `cat` a secret file, and never paste a value into a chat.

### Conventions

- `H=homelab.tail1b3b66.ts.net`: OpenBao's tailnet name. `https://$H:8200` is OpenBao through
  `tailscale serve`.
- "audit log" = `~/.local/state/openbao/audit.log` on the homelab. OpenBao writes one JSON line per
  request; we count lines to prove exactly one read happened.
- Run each command on the host named in the step heading. Commands prefixed `ssh homelab '…'` can be
  run from the Mac.
- Record the exit code (`echo rc=$?`) and the key output of each check as you go; if something does
  not match, stop at that step and bring the output back.

### Two checkouts on the Mac (avoids the one real ordering trap)

Every host must **unstow before its first `git pull`**: the pull deletes `.stowrc` and the stow
package lists, and `stow -D` needs them. Your Mac's `~/dotfiles` is also your live config, so leave
it alone until Phase 5, and do all reading and repo edits (Phase 1 checks, the PRs in H4, D2, M4, S2)
in a second worktree:

```sh
git -C ~/dotfiles fetch origin && git -C ~/dotfiles worktree add ~/dotfiles-work origin/main
```
- `git worktree add PATH REF`: a second working directory sharing the same repository, checked out at
  `origin/main` (detached). Your `~/dotfiles` stays on its current commit.
- For each PR: `cd ~/dotfiles-work && git fetch origin && git checkout -B <branch> origin/main`, edit,
  commit, `git push -u origin <branch>`, open the PR, add the `queue` label.
- `git worktree remove ~/dotfiles-work` when you are done.

If you already pulled `~/dotfiles` on a host before unstowing: `git checkout 06582a02` (the last
commit before stow was removed), unstow, then `git checkout main`.

### Phase overview

| Phase | Where | Disruption | Depends on |
|---|---|---|---|
| 1. Read-only checks | Mac | none | nothing |
| 2. Tailscale grant | admin console, homelab | can lock out ssh if done wrong | nothing |
| 3. Homelab H1–H6 | homelab + Mac | short daemon blip at the switch | 2 |
| 4. Devbox | devbox + Mac | devbox only | 3 |
| 5. Mac | Mac | your own shell config for a few minutes | 3 |
| 6. Retire the sops copies | Mac + homelab | none if 3 verified | 3 |
| 7. Outage and reboot drill | homelab + devbox | deliberate outage | 3–6 |
| 8. Fresh machines and the fleet | throwaway VM, provisioner | none to existing hosts | 3 |
| 9. Decisions only you can make | — | — | — |

---

## Phase 1 — Read-only checks from the Mac (no host changes)

Purpose: confirm main is what the PRs claim before you touch a host.

All of Phase 1 runs in `~/dotfiles-work` (see §0), so nothing touches your live config.

```sh
cd ~/dotfiles-work && git status --short && git log --oneline -1
```
- `git status --short` must print nothing; `git log` shows the commit you are validating (the
  nix-common-core S07 merge or later).

```sh
scripts/test-nix-layers.sh; echo rc=$?
```
- What: evaluates (does not build) all four outputs and asserts the layer rules: core has no host
  specifics, homelab = workstation + control-plane, fleet carries Rex, every link is live on your
  hosts and pinned on fleet, Pi is the Nix package everywhere, chromium only on Linux. No argument
  runs all six modes (`core layers fleet pi links browser`).
- Expect: `… passed, 0 failed`, rc=0 (119 assertions at merge time).
- Failure: an evaluation error or a layer leak; do not switch any host, report the failing line.
- READ-ONLY.

```sh
scripts/nix-profile-dump --check tests/nix-baseline; echo rc=$?
```
- What: evaluates each output's full Home Manager profile (packages, files, units, env vars,
  secrets) and compares it with the committed baselines plus `approved-deltas.json`. This is the
  proof that nothing changed on any host that a PR did not declare.
- `--check DIR`: compare against DIR, write nothing.
- Expect: `OK (devbox, fleet, homelab, macbook)`, rc=0.
- Failure: an unapproved difference; the output names the output and the item.
- READ-ONLY.

```sh
FLEET_REX_STUB=0 scripts/test-nix-layers.sh fleet; echo rc=$?
FLEET_REX_STUB=0 scripts/nix-profile-dump --check tests/nix-baseline; echo rc=$?
```
- What: the same checks with the **real** `rex` flake input instead of the stub CI uses
  (`FLEET_REX_STUB=0` turns the stub off). Needs `pkgs.superlogical.com` and its redirect target
  `dl.superlogical.com` reachable from where you run it.
- Expect: rc=0 for both, or a difference limited to Rex-owned files/packages on `fleet` only.
- Failure: anything outside Rex means the stub hid a real change; report it.
- READ-ONLY.

```sh
python3 scripts/test-sops-secrets.py && just secrets-check; echo rc=$?
```
- What: offline checks of the encrypted files' structure. `test-sops-secrets.py` enforces the
  migration rule: a homelab sops key still waiting for you to delete it (the
  `HOMELAB_PENDING_OWNER_DELETION` list) is allowed only while some Nix code still consumes it.
  `just secrets-check` (`scripts/sops-check.py`) checks that every `.sops.yaml` rule has a file and
  vice versa, that the admin key is a recipient everywhere, and that nothing is plaintext.
- Expect: rc=0. Needs no key: sops YAML keeps key names in plaintext.
- READ-ONLY.

```sh
nix flake show --json 2>/dev/null | jq -r 'keys[]'
```
- What: lists the flake's top-level outputs.
- Expect: no top-level `fleet` (deploy) attribute; `homeConfigurations` is there and contains
  `macbook devbox homelab fleet` (`… | jq -r '.homeConfigurations|keys[]'`). Proves local-switch S04
  removed the deploy-from-elsewhere path.
- READ-ONLY.

---

## Phase 2 — Tailscale grant (before any homelab switch)

Why first: the homelab switch starts `openbao-serve`, which publishes OpenBao on port 8200 of the
tailnet. Until the grant below is in place, port 8200 is reachable from **every** device on your
tailnet.

### T1. Apply the grant — admin console — CHANGES the tailnet policy

Source: `docs/missions/openbao-secret-delivery/step-01.md`, "Drafted Tailscale ACL grant".

1. Fill the two placeholders: run `tailscale ip -4` on the homelab and on your Mac.
2. Paste into the policy file:

```hujson
"tagOwners": {
  "tag:workstation": ["autogroup:admin"],
},
"hosts": {
  "homelab":   "100.HOMELAB.IP.X",
  "owner-mac": "100.OWNER.MAC.X",
},
"grants": [
  {"src": ["tag:workstation", "tag:aws-host", "owner-mac"], "dst": ["homelab"], "ip": ["tcp:8200"]},
  {"src": ["tag:workstation", "owner-mac"], "dst": ["homelab"], "ip": ["tcp:22"]},
],
```

- Line 1 of `grants`: who may reach OpenBao (8200): your workstations, fleet hosts (`tag:aws-host`,
  the tag the provisioner enrolls them with) and your Mac by IP (an IP, not your login, so your
  other untagged devices stay out).
- Line 2: keeps `ssh homelab` working from workstations and the Mac. Fleet hosts are deliberately
  absent: they may reach nothing on the homelab but 8200. Every later step uses `ssh homelab`;
  keep this line.
3. Tag the devbox `tag:workstation` (machine page → Edit ACL tags).
4. Remove the default allow-all grant (or legacy `acls` accept-all) and any `* → homelab`,
   `autogroup:member → *`, `tag:aws-host → *` rule.

- Expect: the policy saves without errors.
- Failure: if `ssh homelab` breaks, re-check line 2; keep the admin console open until you have
  confirmed `ssh homelab true` works.

### T2. Serve prerequisites — admin console + homelab console — CHANGES HOST

```sh
# Admin console → DNS: enable MagicDNS and HTTPS Certificates.
sudo tailscale set --operator=avirus; echo rc=$?     # on the homelab itself (needs sudo)
tailscale wait --help >/dev/null; echo rc=$?          # on the homelab
```
- `tailscale set --operator=avirus`: lets your non-root user drive `tailscale serve` (the
  `openbao-serve` user unit runs as you). Without it the unit fails with "access denied".
- `tailscale wait --help`: just checks the subcommand exists; the serve unit uses `tailscale wait`
  to block until tailscale is up. If missing (rc≠0), upgrade tailscale first or the unit
  restart-loops.
- HTTPS certificates: Serve terminates TLS with a tailnet cert; without it clients get TLS errors.
- Expect: rc=0, rc=0.

---

## Phase 3 — Homelab (one combined order)

Source: `docs/missions/nix-common-core/step-07.md` "Homelab", plus openbao step-01/03/04/05 checks.

Prerequisites (all READ-ONLY):

```sh
cat ~/.config/fleet/profile                              # expect: homelab
bao status | grep Sealed                                 # expect: Sealed  false
test -r ~/.config/sops-nix/secrets/openbao-init.json && echo escrow-ok   # expect: escrow-ok
pgrep -af 'pi-coding-agent|/bin/pi( |$)' || echo no-pi   # expect: no-pi (quit interactive Pi sessions; the pi-* daemons are fine)
```
- The profile file is what `just switch` reads to pick the output. If missing:
  `mkdir -p ~/.config/fleet && echo homelab > ~/.config/fleet/profile`.
- `openbao-init.json` is the root/unseal escrow sops-nix publishes; the tooling below uses it to
  write policies and KV. We only test that it is readable; never print it.

### H1. Back up Pi and unstow — on the PRE-pull checkout — CHANGES HOST

```sh
mkdir -p ~/pi-pre-s07 && cp -p ~/.pi/agent/{settings,models}.json ~/pi-pre-s07/
cd ~/dotfiles
stow -D -d ~/dotfiles -t ~ profile tmux nvim starship ghostty aerospace rex gh-dash tuicr agents pi git
[ -d ~/dotfiles/bao ] && stow -D -d ~/dotfiles -t ~ bao
rm -f ~/.local/bin/bao-exec
find ~ -maxdepth 4 -type l -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*"
```
- `cp -p`: copies preserving timestamps/modes. The switch re-creates `settings.json` and
  `models.json` from the tracked base, so this is your copy of local edits.
- `stow -D -d ~/dotfiles -t ~ PKG…`: **D**elete (unstow) the symlinks stow made; `-d` is the stow
  directory (the checkout), `-t` the target (your home). Unstowing a package that was never stowed is
  a harmless no-op, so the full list is safe on every host.
- `bao`: an untracked, homelab-only stow package that held the old `bao-exec` script. The Nix
  `bao-exec` replaces it; `~/.local/bin/bao-exec` would otherwise shadow nothing but confuse you.
- `find … -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*"`: lists every symlink in your home that
  still points into the checkout. Expect **no output**. Anything listed is a stow leftover: remove it.
- Old Home Manager generations may have linked a whole **directory** into their read-only
  `home-manager-files` store path (seen on the homelab: `~/.pi/agent/{extensions,prompts,themes}`,
  `~/.agents/skills/…`). The new profile links files *inside* such a directory (or `-b` tries to back
  one up there) and fails with `Permission denied`. List every such directory link, check the list,
  then remove the links (only the links: plain `rm`, the store is untouched; the switch recreates
  real directories):
  ```sh
  find ~ -maxdepth 5 -xdev -type l -lname '/nix/store/*-home-manager-files/*' -xtype d -printf '%p -> %l\n'
  find ~ -maxdepth 5 -xdev -type l -lname '/nix/store/*-home-manager-files/*' -xtype d -print0 | xargs -0 -r rm
  ```
  `-xtype d` keeps only links whose target is a directory; file links are fine and Home Manager
  replaces them itself.
- Between this step and H5 the homelab has no dotfile links (nvim/tmux/git config gone). Daemons are
  unaffected: units come from the Nix profile, not stow. Keep going without a long pause.

### H1b. Hard stop before any switch — READ-ONLY

```sh
find ~ -maxdepth 4 -xdev -type l -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*" -printf '%p -> %l\n' 2>/dev/null
find ~ -maxdepth 5 -xdev -type l -lname '/nix/store/*-home-manager-files/*' -xtype d -printf '%p -> %l\n' 2>/dev/null
```
Both must print **nothing**. Do not switch while either lists a path:
- A link into the checkout, especially a **directory** link like `~/.config/rex -> ~/dotfiles/rex/.config/rex`
  (stow "folds" whole directories), makes the switch write *through* it into the checkout. It turns
  tracked files there into self-referencing links and drops `*.pre-s07` backups beside them (seen on
  the homelab). Remove each listed link with `rm <path>` (the link only).
- A directory link into an old `home-manager-files` store path blocks the switch (`Permission
  denied`). Remove it the same way.

If it already happened: `git -C ~/dotfiles diff --name-only -z --diff-filter=T | xargs -0 -r git -C ~/dotfiles restore --`
puts the real files back; then delete each `*.pre-s07` in the checkout that `cmp -s` shows identical
to its restored file, and keep any that differ (your uncommitted local edits).

### H2. Pull and build without activating — READ-ONLY for the host

```sh
git pull --ff-only && just switch-build; echo rc=$?
ls -d ~/dotfiles/result
```
- `just switch-build` = `scripts/switch --build` = `home-manager build --flake ~/dotfiles#homelab`:
  builds the new generation into `./result` and activates **nothing**. This is the "build before
  switch" condition from local-switch checkpoint C01.
- Expect: rc=0, `result` exists, `home-manager generations | wc -l` unchanged.
- Failure: an evaluation or build error; stop and report the output.

### H3. Seed OpenBao from the build, before activating — SECRETS

Why: after the switch, every homelab consumer reads its secret from OpenBao KV. If a KV path is
missing when its unit starts, it exits 73 and retries. Running the new tooling from `./result`
(the generation you just built, not yet active) lets you fill KV first. It talks to the OpenBao the
**current** generation is already running, on `127.0.0.1:8200`.

```sh
cd ~/dotfiles; R=$PWD/result; HB=$R/home-path/bin/openbao-hosts
export OPENBAO_POLICY_DIR=$R/home-files/.config/openbao/policies
ls "$OPENBAO_POLICY_DIR"
```
- `HB` is the `openbao-hosts` admin tool from the new build. `OPENBAO_POLICY_DIR` points it at the
  new build's policy files instead of `~/.config/openbao/policies` (which the old generation owns).
- Expect `ls` to list `fleet-host.hcl host-devbox.hcl host-homelab.hcl host-macbook.hcl` (and others).

```sh
$HB converge && $HB status
```
- `converge`: idempotently makes OpenBao match the repo. It resolves each workstation's tailnet IP
  (`tailscale ip -4 <name>`), then for each of `devbox homelab macbook` writes policy `host-<name>`
  (what that host may read) and an AppRole `host-<name>` whose tokens live 15 minutes and are
  **CIDR-bound** to that one /32, and loads the templated `fleet-host` policy. It refuses anything that
  is not exactly one tailnet address.
- If your Mac's tailnet name is not `macbook`, prefix: `OPENBAO_TAILNET_NAME_MACBOOK=<name> $HB converge`.
  Same pattern for others; or pin an IP with `OPENBAO_HOST_CIDR_<HOST>=100.x.y.z`.
- `status`: read-only listing. Expect three roles at `900s/900s/0s`, each with its own /32, and the
  `fleet-host` policy present.
- Failure "not one tailnet /32": name resolution failed for that host; use the override above.

```sh
$HB seed homelab
```
- What: decrypts the homelab's sops file (`~/dotfiles/secrets/homelab.yaml`) with the lab's own
  age key, **inside** `sops exec-file` (the plaintext only lives in a FIFO), and writes the 7 env keys
  into KV: `pi-stt-worker`, `pi-telegram`, `pi-whatsapp`, `pi-mcp-oauth`,
  `fleet-provision-postgres`, `fleet-provision-temporal` → `secret/host/homelab/<name>`, and
  `pi-opengateway.env` → `secret/shared/opengateway` (the Open Gateway key every host's Pi reads).
- Expect one line per path: `wrote secret/… version N … field(s): NAME…` — names, never values.
- All-or-nothing: if any key is missing or has a field name bao-exec would reject, it refuses the
  whole batch before writing anything.

```sh
for n in pi-browserbase pi-google-workspace pi-slack-mcp pi-stt-client; do
  $HB put-env "host/homelab/$n" < "$HOME/.config/$n.env"
done
$HB put-value host/homelab/pi-stt-tokens PI_STT_TOKENS < ~/.config/pi-stt-tokens
```
- These four secrets were never in sops; they lived as plaintext files in `~/.config`.
- `put-env PATH < FILE`: parses a `KEY=value` file from **stdin** and writes those fields to
  `secret/PATH`. It refuses a terminal on stdin, so a value can never be typed into your shell
  history by accident.
- `put-value PATH KEY < FILE`: writes the whole file content as one field `KEY`.
- Expect a `wrote …` line per path.

```sh
IFS= read -rs c && printf 'passport_session_id=%s' "$c" | \
  $HB put-value host/homelab/pi-semianalysis-cookie PI_SEMIANALYSIS_COOKIE; unset c
```
- `read -rs c`: reads one line **s**ilently (no echo) and **r**aw (no backslash escapes) into `c`;
  `IFS=` keeps leading/trailing spaces. Paste a **fresh** SemiAnalysis cookie and press Enter.
  `unset c` clears it from the shell afterwards.
- This also fixes the existing 403 in `semianalysis-sync`, which was using an expired cookie.

Now mint the homelab's own access file — **on the Mac** (it holds the admin age key):

```sh
cd ~/dotfiles-work && git fetch origin && git checkout -B homelab-approle origin/main
BAO_ROTATE_CMD='env OPENBAO_POLICY_DIR=/home/avirus/dotfiles/result/home-files/.config/openbao/policies /home/avirus/dotfiles/result/home-path/bin/openbao-hosts' \
  just bao-rotate homelab; echo rc=$?
```
- `just bao-rotate HOST` (`scripts/bao-rotate.py`):
  1. `ssh -o BatchMode=yes homelab <BAO_ROTATE_CMD> mint homelab`: mints a new SecretID for role
     `host-homelab`; the credential travels over ssh stdout into memory, never to a terminal or disk;
  2. `sops set --value-stdin secrets/homelab.yaml '["openbao-approle.json"]'`: stores it encrypted;
  3. decrypts it back and compares (prints only size and a sha256 prefix);
  4. `openbao-hosts prune homelab --keep <accessor>`: destroys every **other** SecretID for that role,
     so only the new one works.
- `BAO_ROTATE_CMD` makes step 1 run the not-yet-activated tool from the lab's `./result`.
- Expect: `ok … secrets/homelab.yaml: openbao-approle.json: N bytes, sha256:…, verified`, rc=0.

### H4. Declare the access file — a PR you open — SECRETS (encrypted only)

Today nothing on main declares the homelab's access file, so without this PR every homelab
consumer would exit 65 after the switch. On the Mac, in `~/dotfiles-work` (branch `homelab-approle`
from H3), in the same commit as the `secrets/homelab.yaml` change H3 produced:

```nix
# nix/modules/control-plane/default.nix, inside the existing  sops.secrets = { … };  block
"openbao-approle.json".mode = "0400";
```
```sh
just secrets-check && python3 scripts/test-sops-secrets.py; echo rc=$?
git add secrets/homelab.yaml nix/modules/control-plane/default.nix
git commit -m "homelab: declare the OpenBao access file" && git push -u origin homelab-approle
```
- `mode = "0400"`: sops-nix publishes the decrypted file at
  `~/.config/sops-nix/secrets/openbao-approle.json`, readable only by you; bao-exec's default path.
- Commit both together: sops-nix fails activation if a declared key does not exist in the file.
- Expect checks rc=0; merge the PR (CI + `queue` label as usual).

### H5. Switch, then immediately prove the homelab can log in over the tailnet — CHANGES HOST, short DISRUPTION

```sh
cd ~/dotfiles && git pull --ff-only && just switch-build && just switch -b pre-s07; echo rc=$?
```
- `just switch -b pre-s07` = `home-manager switch --flake ~/dotfiles#homelab -b pre-s07`.
  `-b SUFFIX` backs up any existing real file the new generation wants to own (for example a leftover
  config file) to `<file>.pre-s07` instead of aborting.
- The switch restarts `openbao.service`; its `ExecStartPost` unseals it automatically (openbao S06).
  For 10–20 s consumers may exit 69/70 and retry. Expected.
- Expect: rc=0, prints `profile: homelab` and `generation: …`.

```sh
systemctl --user start openbao-serve; tailscale serve status
```
- Expect: `https://homelab.tail1b3b66.ts.net:8200 (tailnet only)` with `|-- / proxy http://127.0.0.1:8210`.
  8210 is a second OpenBao listener that trusts Serve's `X-Forwarded-For`, so OpenBao sees the
  caller's real tailnet IP (that is what CIDR binding checks).

The unverified assumption (openbao step-02): when the homelab calls its **own** Serve name, does
OpenBao see its tailnet IP or `127.0.0.1`? If the latter, the CIDR binding refuses it and every
homelab daemon stays down. Test it now:

```sh
A=https://homelab.tail1b3b66.ts.net:8200; F=~/.config/sops-nix/secrets/openbao-approle.json
T=$(jq -c '{role_id,secret_id}' "$F" | BAO_ADDR=$A bao write -field=token auth/approle/login -); echo exit=$?
BAO_ADDR=$A BAO_TOKEN=$T bao token lookup -format=json | jq -c '.data|{policies,ttl,bound_cidrs}'; unset T
jq -r 'select(.type=="request" and .request.path=="auth/approle/login") | .request.remote_address' ~/.local/state/openbao/audit.log | tail -1
tailscale ip -4
BAO_EXEC_ADDR=$A bao-exec shared/opengateway -- sh -c 'test -n "$OPENGATEWAY_API_KEY"'; echo exit=$?
```
- Line 2: logs in with the access file. `jq -c '{role_id,secret_id}'` builds the login body;
  `bao write … -` reads it from stdin; `-field=token` prints only the token, captured in `T`
  (never shown).
- Line 3: shows what that token is: expect `policies ["host-homelab"]`, `ttl ≤ 900`,
  `bound_cidrs` = the lab's tailnet /32. `unset T` drops the token.
- Line 4 vs 5: the address OpenBao recorded for the login must equal `tailscale ip -4` (a `100.x`
  address), **not** `127.0.0.1`.
- Line 6: the real thing end to end; `sh -c 'test -n …'` only tests the variable is non-empty,
  so the value is never printed. Expect `exit=0`.
- **If the login answers 400 `source address "127.0.0.1" unauthorized through CIDR restrictions`**
  (bao-exec exit 71): roll back immediately —
  ```sh
  home-manager generations          # the second line is the previous generation; copy its path
  <previous-generation-path>/activate
  ```
  The old units read the sops env files, which are still there. Bring the audit address back: the fix
  is a code change.

### H6. Verify the homelab — READ-ONLY unless noted

```sh
home-manager generations | head -2
bao status | grep Sealed
systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync openbao openbao-serve
systemctl --user is-enabled pi-stt-worker pi-telegram pi-whatsapp whatsapp-bridge vault-auto-sync openbao openbao-unseal
```
- Expect: a new generation dated today; `Sealed false`; `active` ×7; `enabled` ×7.
- A unit not active: `journalctl --user -u <unit> -n 20 --no-pager` shows the bao-exec line and
  exit code; use the table in §0.

Links and Pi (nix-common-core S05):

```sh
readlink -f ~/.tmux.conf ~/.config/rex/init.lua ~/bin/pi-telegram-run   # all under /home/avirus/dotfiles
readlink -f "$(command -v pi)"; pi --version; echo rc=$?                # /nix/store/…; 1.7.0; rc=0
find ~ -maxdepth 3 -lname '*dotfiles*'                                   # only profile-owned links
```
- On your hosts every dotfile is a **live** link straight into the checkout: edit the repo, the
  change applies with no switch (only a **new** file needs a switch).
- `find`: anything listed that is not via `~/.local/state/home-manager` or a
  `home-manager-files` store path is a stow leftover.

Browser (nix-common-core S06):

```sh
echo "$CHROME_PATH"; test -x "$CHROME_PATH" && echo exec-ok
jq .mcpServers.playwright ~/.claude.json
pgrep -fa chromium || echo none
```
- In Pi, `/extensions` should list the extensions, web-fetch included.
- Expect a `/nix/store/…-chromium-…/bin/chromium` path and `exec-ok`; a JSON object for the
  playwright server; `none` after any test. In Pi try `chrome_launch` then
  `chrome_open https://example.com` (title `Example Domain`); in Claude Code ask it to open
  example.com with Playwright. The first Playwright run downloads `@playwright/mcp` via npx once.

Tailnet listener (openbao S01):

```sh
ss -ltnp | grep '"bao"' | grep -v ' 127\.0\.0\.1:'; echo exit=$?
```
- `ss -ltnp`: listening TCP sockets with process names. We keep only `bao` rows **not** bound to
  127.0.0.1. Expect no output and `exit=1` (grep found nothing). Any row means OpenBao listens on a
  public interface.

One secret, one process (openbao S03):

```sh
systemd-run --user --unit=bao-exec-probe -p Restart=on-failure -p RestartSec=10 \
  -E BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200 ~/.nix-profile/bin/bao-exec shared/opengateway -- sleep 3600
PID=$(systemctl --user show -p MainPID --value bao-exec-probe)
tr '\0' '\n' </proc/$PID/environ | grep -c '^OPENGATEWAY_API_KEY='
for p in /proc/[0-9]*; do grep -qaz '^OPENGATEWAY_API_KEY=' $p/environ 2>/dev/null && echo ${p#/proc/}; done
```
- `systemd-run --user --unit=…`: starts a transient user unit, the same way the real daemons run.
- `/proc/PID/environ` is the process's environment, NUL-separated; `grep -c` counts, never prints.
- Expect `1`, and the loop lists only `$PID` (plus any Pi process you started yourself — Pi also
  holds this key now; stop Pi sessions first for a clean result).

```sh
c(){ jq -c --arg p "$1" 'select(.type=="request" and .request.path==$p)' ~/.local/state/openbao/audit.log | wc -l; }
r0=$(c secret/data/shared/opengateway); l0=$(c auth/approle/login)
systemctl --user restart bao-exec-probe; sleep 3
echo $(( $(c secret/data/shared/opengateway)-r0 )) $(( $(c auth/approle/login)-l0 ))
systemctl --user stop bao-exec-probe
```
- `c PATH` counts audit lines for requests to PATH. One restart must cost exactly one login and one
  read: expect `1 1`. More means something re-reads; 0 means it did not go through OpenBao.

Each daemon reads its own path once (openbao S04):

```sh
for u in pi-stt-worker pi-telegram pi-whatsapp; do p=secret/data/host/homelab/$u
  r0=$(c $p); systemctl --user restart $u; sleep 5
  echo "$u $(systemctl --user is-active $u) reads=$(( $(c $p)-r0 ))"; done
r0=$(c secret/data/host/homelab/pi-semianalysis-cookie); systemctl --user start semianalysis-sync
echo $(( $(c secret/data/host/homelab/pi-semianalysis-cookie)-r0 )); systemctl --user show semianalysis-sync -p Result
journalctl --user -u semianalysis-sync --since -5min --no-pager | grep -c 'auth 403'
```
- Expect `active reads=1` ×3, then `1`, `Result=success`, and `0` (no 403 with the fresh cookie).
- DISRUPTIVE (brief): restarts each daemon once.

Finish the homelab:

1. **MCP config**: in your untracked `~/.pi/agent/mcp-adapter.json` (host-local servers), change the
   browserbase and Slack servers to run
   `BAO_EXEC_ADDR=https://homelab.tail1b3b66.ts.net:8200 exec bao-exec host/homelab/<name> -- <cmd>`.
   (`google_workspace` already does this in the tracked `mcp.json`.)
2. **Pi settings**: `./scripts/pi-settings-sync` merges the tracked base with your
   `settings.local.json`; re-add any local `models.json` providers from `~/pi-pre-s07` by hand.
3. **Rex**: if `~/.config/rex/ssh_config` was a stow link, run `rex terminfo setup`.
4. **Do not** uninstall the npm Pi global on the homelab yet: `PI_WHATSAPP_PI_BIN` still points at
   `~/.local/bin/pi` (decision 9.4).

---

## Phase 4 — Devbox

### D1. Checkout path and profile — READ-ONLY

```sh
ls -d /home/aviral/dotfiles; cat ~/.config/fleet/profile
```
- The devbox's live links assume the checkout is at `/home/aviral/dotfiles` (an assumption: it is
  not in your vault's `repository.md`). If the path differs, fix `nix/hosts/devbox.nix` (the
  `fleet.dotfiles.checkout` line) in a PR **before** switching, or every link dangles.
- Expect the directory, and `devbox` (else `mkdir -p ~/.config/fleet && echo devbox > ~/.config/fleet/profile`).

### D2. Access file for the devbox — devbox + Mac + PR — SECRETS

On the devbox, if it has no age key yet:

```sh
install -d -m 700 ~/.config/sops/age
nix shell nixpkgs#age -c age-keygen -o ~/.config/sops/age/keys.txt
chmod 400 ~/.config/sops/age/keys.txt
nix shell nixpkgs#age -c age-keygen -y ~/.config/sops/age/keys.txt
```
- Creates the devbox's private age key (mode 0400) and prints its **public** recipient (`age1…`),
  which is safe to copy. Back the private key up somewhere safe.

On the Mac, in `~/dotfiles-work` on a new branch (`git checkout -B devbox-approle origin/main`), add to `.sops.yaml`:

```yaml
  - path_regex: (^|/)secrets/devbox\.yaml$
    age: >-
      age1pnuqwh5esr7cfz6q7re5xf8rjch47twtrmfpgxtgsgclf9h50edshlf3hg,
      <the devbox recipient printed above>
```
(The first recipient is your admin key, required on every rule. Put only the recipient on that line,
no comment: a comment inside a folded scalar becomes part of the value.)

```sh
just bao-rotate devbox && just secrets-check; echo rc=$?
```
- Same as H3's rotate, for role `host-devbox`, using the now-active tool on the homelab. Creates
  `secrets/devbox.yaml` under the new rule.

In `nix/hosts/devbox.nix` (the comment at line ~24 marks the spot):

```nix
sops.defaultSopsFile = ../../secrets/devbox.yaml;
sops.secrets."openbao-approle.json".mode = "0400";
```
Commit `.sops.yaml`, `secrets/devbox.yaml` and `nix/hosts/devbox.nix` together; PR; merge.

### D3. Unstow, then switch — CHANGES HOST

```sh
mkdir -p ~/pi-pre-s07 && cp -p ~/.pi/agent/{settings,models}.json ~/pi-pre-s07/
cd ~/dotfiles     # still the PRE-pull checkout
stow -D -d ~/dotfiles -t ~ profile tmux nvim starship ghostty aerospace rex gh-dash tuicr agents pi git
find ~ -maxdepth 4 -type l -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*"
before=$(home-manager generations | wc -l)
git pull --ff-only && just switch-build; echo rc=$?
test "$(home-manager generations | wc -l)" = "$before" && echo "build added no generation"
just switch -b pre-s07; echo rc=$?
home-manager generations | wc -l     # before+1
```
- **Before `just switch`, run the H1b hard stop; both finds must print nothing.**
- Same meaning as H1/H2/H5. The `test` line proves `switch-build` activates nothing (local-switch S01
  acceptance 5).

### D4. Verify the devbox — READ-ONLY

```sh
systemctl --user list-units --type=service --state=active 'pi-*' 'whatsapp-*' 'openbao*' 'fleet-provision*' --no-pager
command -v virsh
readlink -f "$(command -v pi)"; pi --version; echo rc=$?
grep -c bao-exec "$(readlink -f "$(command -v pi)")"
ls ~/.config/sops-nix/secrets/ | grep -ci opengateway
```
- Line 1: expect `0 loaded units listed`. The devbox is a workstation: no daemons. A unit here means
  a control-plane unit leaked into the workstation layer.
- `virsh`: a `/nix/store/…` path (libvirt client, workstation layer).
- Pi: `/nix/store/…`, `1.7.0`, rc=0. Exit 65 means D2 did not land.
- `grep -c bao-exec`: ≥1 — the `pi` on PATH is the Nix wrapper that goes through bao-exec.
- `grep -ci opengateway`: `0` — the devbox has **no** Open Gateway file; it reads it from OpenBao.

On the homelab, confirm who read the key:

```sh
ssh homelab 'jq -r "select(.request.path==\"secret/data/shared/opengateway\") | .auth.policies" ~/.local/state/openbao/audit.log | tail -1'
```
- Expect `["host-devbox"]`.

Live links take effect without a switch (nix-common-core S05):

```sh
echo '-- s05' >> ~/dotfiles/nvim/.config/nvim/init.lua && tail -1 ~/.config/nvim/init.lua
git -C ~/dotfiles checkout nvim/
touch ~/dotfiles/pi/.pi/agent/extensions/zz-probe.ts && just switch && ls -l ~/.pi/agent/extensions/zz-probe.ts
rm ~/dotfiles/pi/.pi/agent/extensions/zz-probe.ts && just switch
```
- Edit → visible immediately (`-- s05`), then reverted. A **new** file needs a switch to get a link;
  removing it and switching again cleans up.

Local-switch acceptance (uncommitted edits apply):

```sh
# add  home.sessionVariables.LOCAL_SWITCH_TEST = "1";  to nix/hosts/devbox.nix, do not commit
just switch; zsh -l -c 'echo $LOCAL_SWITCH_TEST'        # 1
git -C ~/dotfiles checkout -- nix/hosts/devbox.nix; just switch
zsh -l -c 'echo ${LOCAL_SWITCH_TEST:-unset}'             # unset
```
- Proves `just switch` builds from the checkout as it is on disk (a path flake), so you can try a
  change before committing it. A brand-new file must be `git add`-ed first: path flakes only see
  tracked files.

OpenBao access checks from the devbox (openbao S01/S02):

```sh
H=homelab.tail1b3b66.ts.net
BAO_ADDR=https://$H:8200 bao status | grep Sealed                       # Sealed false
BAO_ADDR=https://$H:8200 BAO_TOKEN=not-a-token bao token lookup; echo exit=$?   # permission denied, exit=2
ssh homelab "jq -c 'select(.request.path==\"auth/token/lookup-self\")|.request.remote_address' ~/.local/state/openbao/audit.log | tail -1"
tailscale ip -4
```
- Proves the devbox reaches OpenBao through Serve, and OpenBao records the devbox's real tailnet IP
  (the address must match `tailscale ip -4`), not 127.0.0.1. `bao status` is not audited, which is
  why the bogus-token lookup is used.

Isolation: a devbox token cannot read homelab secrets (do on the devbox, in the checkout):

```sh
export BAO_ADDR=https://homelab.tail1b3b66.ts.net:8200; F=$(mktemp)
sops decrypt --extract '["openbao-approle.json"]' secrets/devbox.yaml > "$F"
T=$(jq -c '{role_id,secret_id}' "$F" | bao write -field=token auth/approle/login -)
BAO_TOKEN=$T bao token lookup -format=json | jq -c '.data|{policies,ttl,bound_cidrs}'
BAO_TOKEN=$T bao read secret/data/host/homelab/pi-telegram >/dev/null; echo exit=$?
rm -f "$F"; unset T
```
- `sops decrypt --extract` decrypts one key with the devbox's age key into a private temp file
  (`mktemp` creates it mode 0600).
- Expect `policies ["host-devbox"]`, ttl ≤ 900, the devbox /32; then `exit=2` with
  `permission denied` (403). **A successful read here is a policy leak: stop.**
- The `>/dev/null` keeps any value off the screen even in the failure case.

---

## Phase 5 — Mac

### M1. Back up and remove the npm Pi — CHANGES HOST

```sh
# first quit every Pi session yourself (closing the terminals/tabs running pi)
mkdir -p ~/pi-pre-s05 && cp -p ~/.pi/agent/{settings,models}.json ~/pi-pre-s05/
[ -f ~/.pi/agent/mcp.json ] && [ ! -L ~/.pi/agent/mcp.json ] && echo "move extra servers to mcp-adapter.json"
npm uninstall -g @earendil-works/pi-coding-agent; which -a pi
```
- Pi now comes from Nix; the npm global would shadow it. `which -a pi` lists every `pi` on PATH;
  remove any leftover `~/.local/bin/pi` link into the npm tree.
- `mcp.json` is now tracked and linked: if yours is a real file with extra servers, move those into
  `~/.pi/agent/mcp-adapter.json` and delete `mcp.json`.

### M2. Unstow on the pre-pull checkout — CHANGES HOST

```sh
cd ~/dotfiles     # BEFORE git pull (or: git checkout 06582a02)
stow -D -d ~/dotfiles -t ~ git pi agents tuicr gh-dash rex aerospace ghostty starship nvim tmux profile
find ~ -maxdepth 4 -type l -lname '*dotfiles/*' -not -path "$HOME/dotfiles/*"   # nothing
```
- Then run the H1b hard stop (both finds must print nothing) before M3.
- From here until M3 your shell has no nvim/tmux/git/ghostty config. Do M3 straight away.

### M3. Pull and switch — CHANGES HOST

```sh
mkdir -p ~/.config/fleet && echo macbook > ~/.config/fleet/profile
cd ~/dotfiles && git checkout main && git pull --ff-only
if command -v home-manager >/dev/null; then just switch-build && just switch -b pre-s05
else nix run ~/dotfiles#home-manager -- switch --flake ~/dotfiles#macbook -b pre-s05; fi
find ~/.config/rex -maxdepth 1 -type l -lname '*dotfiles*' -delete
```
- nix-darwin was retired (#528); the Mac is a plain Home Manager profile. If `home-manager` is not on
  PATH yet, `nix run ~/dotfiles#home-manager -- switch …` runs it straight from the flake for this
  first switch. (`scripts/bootstrap.sh macbook` would also work but cannot pass `-b`.)
- The last line removes old Rex config links: the Mac no longer gets `~/.config/rex` (Rex configs
  are Linux-only now).
- If `ls -l /run/current-system` or `command -v darwin-rebuild` still shows an old nix-darwin system
  generation, `just switch` leaves it alone; removing it is your call.

### M4. Access file for the Mac — Mac + PR — SECRETS

The Mac's sops identity is your admin key (no second key). In `~/dotfiles-work` on a new branch (`git checkout -B macbook-approle origin/main`), add to `.sops.yaml`:

```yaml
  - path_regex: (^|/)secrets/macbook\.yaml$
    age: >-
      age1pnuqwh5esr7cfz6q7re5xf8rjch47twtrmfpgxtgsgclf9h50edshlf3hg
```
```sh
just bao-rotate macbook && just secrets-check; echo rc=$?
```
In `nix/modules/macbook/home.nix` (the age `keyFile` is already set there):

```nix
sops.defaultSopsFile = ../../../secrets/macbook.yaml;   # nix/modules/macbook/ → repo root
sops.secrets."openbao-approle.json".mode = "0400";
```
Commit the three files together; PR; merge; `git pull --ff-only && just switch`.

### M5. Verify the Mac — READ-ONLY

```sh
command -v pi; readlink -f "$(command -v pi)"; pi --version       # ~/.nix-profile/bin/pi; /nix/store/…; 1.7.0
npm ls -g --depth 0 | grep -c pi-coding-agent                      # 0
test -f ~/.pi/agent/settings.json -a ! -L ~/.pi/agent/settings.json && echo settings-is-a-copy
readlink -f ~/.tmux.conf ~/.config/nvim/init.lua                   # under /Users/aviral/dotfiles
test ! -e ~/.config/rex/init.lua && echo no-rex
echo "$CHROME_PATH"                                                # /Applications/Google Chrome.app/…
git ls-remote --get-url https://github.com/x/y                     # git@github.com:x/y (live hosts rewrite to SSH)
echo '# s05' >> ~/dotfiles/tmux/.tmux.conf && tail -1 ~/.tmux.conf && git -C ~/dotfiles checkout tmux/   # live edit, then revert
pi -p "Reply with the single word: pong"; echo rc=$?               # a reply, rc=0
ssh homelab 'jq -r "select(.request.path==\"secret/data/shared/opengateway\") | .auth.policies" ~/.local/state/openbao/audit.log | tail -1'   # ["host-macbook"]
```
- `settings.json` and `models.json` are **copies** (Pi rewrites them), not links. Restore your
  local settings with `./scripts/pi-settings-sync` and re-add local providers from `~/pi-pre-s05`.
- Optional: `(cd ~/dotfiles/pi/.pi/agent/extensions/web-fetch && npm ci --ignore-scripts)` for
  web-fetch's node_modules on a live host.

---

## Phase 6 — Retire the homelab's sops copies (after Phase 3 is verified)

Until now each migrated secret exists twice: in OpenBao KV and in `secrets/homelab.yaml`. This phase
removes the sops copies so OpenBao is the only source. Do it **one key at a time, only after that
key's consumer passed in H6**.

### S1. Shred the plaintext files on the homelab — IRREVERSIBLE, SECRETS

```sh
cd ~/.config && shred -u pi-browserbase.env pi-google-workspace.env pi-slack-mcp.env pi-stt-client.env pi-stt-tokens pi-semianalysis-cookie
ls ~/.config/*.env 2>/dev/null | grep -E 'pi-(browserbase|google-workspace|slack-mcp|stt-client|stt-worker|telegram|whatsapp|mcp-oauth|opengateway)\.env'; echo $?
```
- `shred -u`: overwrites each file then **u**nlinks it. After this the values live only in OpenBao
  and its encrypted snapshots: make sure H3 printed a `wrote` line for each first.
- Expect the `ls|grep` to print nothing and `1`.

### S2. Delete each sops key — Mac, one PR per key (or one for all) — IRREVERSIBLE (in the current tree)

In `~/dotfiles-work` on a new branch, for each of `pi-stt-worker.env pi-telegram.env pi-whatsapp.env pi-mcp-oauth.env pi-opengateway.env
fleet-provision-postgres.env fleet-provision-temporal.env`:

```sh
sops unset secrets/homelab.yaml '["<key>"]'
# remove its entry from sops.secrets in nix/modules/control-plane/default.nix
#   (the two fleet-provision keys are inside their lib.mkIf … enable blocks)
# remove its name from HOMELAB_PENDING_OWNER_DELETION in scripts/test-sops-secrets.py
just secrets-check && python3 scripts/test-sops-secrets.py; echo rc=$?
```
- `sops unset FILE '["KEY"]'`: removes one key from the encrypted file in place (needs your admin
  key). Git history still holds the old encrypted value.
- The three edits must land in one commit: sops-nix fails activation if a declared key is missing.
- Failure "still consumed by <file:line>": some Nix code still reads that key's file; do not delete it.
- When the list is empty, the test requires `secrets/homelab.yaml` to hold **exactly**
  `openbao-approle.json`, `openbao-init.json`, `openbao-snapshot-token`.
- After merging: on the homelab `git pull --ff-only && just switch`, then re-run H6's daemon checks.
- Note: after this, rolling back to a generation from before openbao S04 no longer works (those
  units read the deleted keys).

### S3. Revoke the superseded agent roles — homelab — IRREVERSIBLE

```sh
for a in pi-browserbase pi-stt-worker pi-telegram pi-whatsapp; do ssh homelab openbao-agents revoke "$a"; done
```
- The old per-agent AppRoles (the `agents` list in `nix/services/openbao.nix`, managed by
  `openbao-agents`) are superseded by the single `host-homelab` role. `revoke NAME` deletes the role,
  so every SecretID minted for it stops working. Do this only after H6 showed every daemon reading
  through `host-homelab`; then drop the `agents` list in a PR.

---

## Phase 7 — Outage and reboot drill (homelab + devbox)

Source: `docs/missions/openbao-secret-delivery/step-06.md`. Run after Phases 3–6. **Do not pull or
switch the devbox during this phase**: part (3) proves the devbox is unaffected.

Prerequisites:

```sh
ssh homelab 'systemctl --user cat openbao | grep -E "^(ExecStartPost|TimeoutStartSec)="'   # two lines
ssh homelab 'loginctl show-user avirus -p Linger'                                         # Linger=yes
ssh devbox 'git -C ~/dotfiles rev-parse HEAD'                                             # note it
```
- `Linger=yes` lets your user units start at boot without a login; without it nothing below starts
  after the reboot (`sudo loginctl enable-linger avirus` if it says `no`).

### R1. Reboot — DISRUPTIVE

On the homelab console: `sudo systemctl reboot`. Then from the Mac:

```sh
ssh homelab 'bao status >/dev/null; echo "bao status exit=$?"; bao status -format=json | jq .sealed'
ssh homelab 'b=$(date -d "$(uptime -s)" +%s)
  l=$(journalctl --user -b -u openbao -u openbao-unseal -o short-unix --no-pager | grep -m1 -E "openbao-unseal: (unsealed|already unsealed)")
  echo "$l"; echo "boot->unsealed: $(( ${l%%.*} - b )) s"
  systemctl --user show openbao-unseal -p ActiveState -p Result -p ExecMainStatus'
```
- Line 1: `exit=0`, `false` (unsealed, with nobody typing a key).
- Line 2: `uptime -s` is boot time; the journal line is the first unseal; the difference is how
  long OpenBao was sealed after boot. Record it. Expect `Result=success ExecMainStatus=0`.
- A post-step line `OPENBAO_INIT_FILE is unset or unreadable` early in boot is normal (sops-nix had
  not published the escrow yet); the `openbao-unseal` oneshot then unseals.

```sh
ssh homelab 'systemctl --user is-active pi-stt-worker pi-telegram pi-whatsapp semianalysis-sync.timer; pi --version; echo exit=$?'
ssh devbox 'git -C ~/dotfiles rev-parse HEAD; pi -p "Reply with the single word ok"; echo exit=$?'
```
- Expect `active` ×4 and `1.7.0`; the devbox shows the same commit as before and answers.

### R2. OpenBao down: everything fails closed — DISRUPTIVE

```sh
ssh homelab 'systemctl --user stop openbao; systemctl --user is-active openbao'          # inactive
ssh homelab 'wc -l < ~/.local/state/openbao/audit.log'                                    # note as A0
ssh devbox 'time pi -p "Reply with the single word ok"; echo exit=$?'
ssh homelab 'systemctl --user restart pi-telegram; sleep 3
  systemctl --user show pi-telegram -p ActiveState -p ExecMainStatus -p NRestarts'
ssh homelab 'wc -l < ~/.local/state/openbao/audit.log'                                    # still A0
```
- devbox Pi: within 10 s, `bao-exec: …: unreachable (HTTP 502 from the proxy in front of OpenBao …)`,
  `exit=69`. Proves Pi refuses to start without its secret rather than hang or fall back.
- pi-telegram: `activating`, `ExecMainStatus=69`, `NRestarts` growing every ~10 s.
- Audit count unchanged: no request reached OpenBao.

### R3. OpenBao back: everything recovers by itself

```sh
ssh homelab 'time systemctl --user start openbao; echo exit=$?'
ssh homelab 'bao status -format=json | jq .sealed; journalctl --user -u openbao --since -2min -o cat --no-pager | grep openbao-unseal:'
ssh homelab 's=$(date +%s); until systemctl --user is-active -q pi-telegram; do sleep 1; done; echo "pi-telegram active after $(( $(date +%s)-s )) s"'
ssh devbox 'pi -p "Reply with the single word ok"; echo exit=$?'
```
- `systemctl start` returns only after `ExecStartPost` (the unseal) ran: `exit=0`, `false`, and
  `progress 1/3`, `progress 2/3`, `unsealed`.
- pi-telegram active within ~20 s (two retry periods); devbox Pi answers again, with no change made
  on the devbox.
- If a unit hit its start limit: `systemctl --user reset-failed <unit>`.

Optional crash path (the only proof that an automatic restart also unseals):

```sh
ssh homelab 'systemctl --user kill -s KILL openbao; sleep 12; bao status -format=json | jq .sealed'   # false
```

---

## Phase 8 — Fresh machines and the fleet

### F0. Bootstrap a clean Ubuntu 24.04 VM — throwaway VM only

```sh
sudo apt-get update && sudo apt-get install -y curl xz-utils git sudo ca-certificates
git clone https://github.com/aviralmansingka/dotfiles ~/dotfiles
REV=$(git -C ~/dotfiles rev-parse HEAD)
~/dotfiles/scripts/bootstrap.sh fleet "github:aviralmansingka/dotfiles?rev=$REV"; echo rc=$?
. /nix/var/nix/profiles/default/etc/profile.d/nix-daemon.sh
home-manager generations | wc -l                     # 1
~/dotfiles/scripts/bootstrap.sh fleet "github:aviralmansingka/dotfiles?rev=$REV"; echo rc=$?
home-manager generations | wc -l                     # still 1: a re-run is a no-op
```
- `bootstrap.sh PROFILE FLAKE_REF`: installs Nix if absent (pinned installer, checksum-verified,
  multi-user, needs sudo), enables flakes if needed, writes `~/.config/fleet/profile`, then runs
  `home-manager switch --flake FLAKE_REF#PROFILE` straight from the flake.
- `?rev=` pins an exact commit, so the VM builds what you reviewed.
- Needs network to `releases.nixos.org`, GitHub archives, and `pkgs.superlogical.com` /
  `dl.superlogical.com` (the Rex input). A 403/exit 22 from curl = network block; it fails before
  touching the system.

Then on the VM:

```sh
readlink -f "$(command -v pi)"; pi --version; echo rc=$?    # /nix/store/…; the credential-file line; rc=65
rex --version; echo rc=$?                                   # rc=0
git config user.name                                        # set
git ls-remote --get-url https://github.com/x/y              # still https:// (no SSH rewrite on fleet)
readlink -f ~/.tmux.conf                                    # under /nix/store (pinned)
nvim --headless +'lua print(vim.fn.stdpath("config"))' +q   # loads the repo config
node -e "const p=require('fs').realpathSync(process.env.HOME+'/.pi/agent/extensions/web-fetch/index.ts');console.log(require('module').createRequire(p).resolve('turndown'))"   # a /nix/store path
cd ~/dotfiles && just switch-build; echo rc=$?              # rc=0
```
- `pi` exiting 65 is correct: a fresh fleet machine has no access file until it is enrolled (F2).
- Fleet links are **pinned** store copies (no checkout edits leak into a fleet host); the
  `node -e` line proves web-fetch's dependencies resolve from the store.

### F1. Bump the provisioner's pin — a PR — before any EC2 run

`ops/provision/config/profiles.yaml:51` pins `rev=704777b201e001fa6883426bd1205f1f18494f75`, which
predates `bootstrap.sh` and the `fleet` output. Change it to the full SHA of current main, update
`pinnedRevision` in `ops/provision/internal/config/profiles_flake_test.go:59`, then:

```sh
cd ops/provision && go test ./...; echo rc=$?
```

### F2. Legacy fleet cleanup and a provisioned host — homelab, root token — IRREVERSIBLE

Only when you re-enable the provisioner (`fleet.services.fleetProvision.enable`, currently false).
Follow `docs/provisioning.md` §3.2 (rewrites each `fleet-host-*` role to the single `fleet-host`
policy, moves `secret/hosts/<id>/*` to `secret/hosts/fleet-host-<id>/*`, deletes every
`fleet-policy-*`; a no-op if no fleet roles exist), then `ssh homelab openbao-fleet-token` (mints the
provisioner's management token into a 0600 file; prints only its accessor).

Enrol a host (from the lab, within the wrap token's 10-minute TTL):

```sh
ssh <host> "sh <bootstrap.sh> approle $(cat $D/approle-role-id)" < $D/approle-wrap-token
```
- The provisioner hands you a **response-wrapped** SecretID: a single-use token that can be unwrapped
  exactly once. `bootstrap.sh approle ROLE_ID` reads it from stdin, unwraps it on the host itself, and
  writes the access file 0600. The SecretID never exists anywhere but that host.
- HTTP 400 = expired or already used: mint again. Re-run with the same role_id: `nothing unwrapped`,
  exit 0; a different one: exit 1 unless `--force`.

On the provisioned host:

```sh
pi --version                                     # 1.7.0 now
systemctl --user is-enabled rex rex-serve        # enabled enabled
ss -ltn | grep 127.0.0.1:7297                    # one listener (Rex, loopback only)
tailscale serve status                           # https:443 -> http://127.0.0.1:7297
systemctl --user list-unit-files 'pi-*' 'whatsapp-*'   # none
```
From that `tag:aws-host` node, the tailnet grant check:

```sh
nc -vz -w 5 homelab.tail1b3b66.ts.net 22; echo exit=$?          # exit != 0: fleet cannot ssh the lab
curl -sS https://homelab.tail1b3b66.ts.net:8200/v1/sys/health | jq .sealed   # false: it can reach OpenBao
```
And from any **untagged** device that is not your Mac: `curl -m 10 https://homelab.tail1b3b66.ts.net:8200/v1/sys/health; echo exit=$?`
→ `exit=28` (timeout). A reply means the grant leaks.

### F3. Mumbai and Terraform — Mac — READ-ONLY first

```sh
terraform -chdir=ops/terraform state list | grep -i probe
terraform -chdir=ops/terraform plan
```
- The sops probe was deleted from the repo (nix-common-core S04). If state still lists probe
  resources, the next `apply` destroys them; check for `dotfiles-sops-probe` EC2 resources outside
  state too. `plan` should show no change to Mumbai.
- Mumbai's profile should become `fleet` (`echo fleet > ~/.config/fleet/profile`, unstow, switch).
  Note no artifact defines how a Terraform-managed host gets its OpenBao access file: Pi there exits
  65 until you decide (re-provision through `ops/provision`, or enrol it by hand).
- The Terraform GitHub workflow fails on main for its own reasons (no SSH public key on the runner,
  `GH_TOKEN` 401): refresh those repo secrets if you want that workflow green.

---

## Phase 9 — Decisions only you can make (nothing blocks on them)

1. **terminal-browser skill**: restoring the repo-owned skill conflicts with the `L5` layer check
   (nothing links it today). Keep the skip, or restore it and change the test in the same PR.
2. **`ops/packer/*`** still runs stow: delete or port.
3. **`google_workspace` in the shared `mcp.json`** runs `bao-exec host/homelab/…`, so it fails to
   start on the Mac, devbox and fleet. Move it into the homelab's host-local adapter config.
4. **`PI_WHATSAPP_PI_BIN`** on the homelab points at the npm Pi (`~/.local/bin/pi`), which bypasses
   bao-exec. Point it at the Nix Pi, then uninstall the npm global on the homelab.
5. **`mcp__www`** in the interactive-subagents worker is probably stale; host-local MCP servers
   (browserbase, oreilly, vanta, radius, icloud, slack) must exist in each host's own adapter config.
6. **sops-check admin guard** cannot tell the admin and lab keys apart while only one rule exists;
   moot once the devbox and macbook rules exist.
7. **Vault `repository.md`**: add the devbox and its checkout path (`/home/aviral/dotfiles`).
8. Follow-ups the missions left: bao-exec tokens live their full 15 min (no `revoke-self`); each Pi
   start on the homelab costs 2 logins + 2 reads (nested bao-exec); `scripts/test-service-units.py`
   now checks nothing; the fleet wrap-token hop is manual; the switch doc's "Rules for a switch" item 2
   still mentions stow; AGENTS.md mentions a terminal-browser `render.fps=30` pin nothing sets; the
   `ops/provision` readback lists 3 Rex links but fleet now has 7; the Terraform plan workflow is red
   on every PR for runner-credential reasons (not a mission regression).

## Appendix — the tools in one place

| Command | What it does | Changes |
|---|---|---|
| `just switch [-b SUFFIX]` | `scripts/switch`: reads `~/.config/fleet/profile`, runs `home-manager switch --flake <checkout>#<profile>`; prints `profile:`, `generation:` | new generation |
| `just switch-build` | same with `home-manager build`: result in `./result`, nothing activated | nothing |
| `<generation>/activate` | re-activates an older generation (from `home-manager generations`): instant rollback, no rebuild | generation |
| `scripts/bootstrap.sh PROFILE [REF]` | fresh machine: Nix, flakes, profile file, first switch | machine |
| `scripts/bootstrap.sh approle ROLE_ID < wrap-token` | unwrap a single-use SecretID into the access file (0600) | one file |
| `just bao-rotate HOST` | mint a SecretID over ssh, store it in `secrets/HOST.yaml` with sops, verify, destroy the others | OpenBao + repo |
| `openbao-hosts converge` | make roles and policies match the repo; CIDR-bind each host | OpenBao |
| `openbao-hosts status` | list roles, TTLs, CIDRs, SecretID counts | nothing |
| `openbao-hosts seed homelab` | copy the homelab's sops env keys into KV inside `sops exec-file` | OpenBao KV |
| `openbao-hosts put-env PATH < FILE` / `put-value PATH KEY < FILE` | write a KV entry from stdin (refuses a terminal) | OpenBao KV |
| `bao-exec PATH -- CMD` | log in, read PATH, export fields, exec CMD; exit 64–77 on any failure | nothing |
| `openbao-unseal` | posts the unseal shares from the escrow; runs after every OpenBao start | seal state |
| `openbao-fleet-token` | mint the provisioner's management token (prints the accessor only) | OpenBao |
| `openbao-agents revoke NAME` | delete a superseded agent AppRole | OpenBao |
| `scripts/nix-profile-dump --check tests/nix-baseline` | compare every output with the baselines | nothing |
| `scripts/test-nix-layers.sh [modes]` | evaluation-only layer assertions | nothing |
| `just secrets-check`, `scripts/test-sops-secrets.py` | offline sops structure checks | nothing |
| `sops unset FILE '["KEY"]'` | delete one key from an encrypted file | repo |
| `scripts/pi-settings-sync` | merge the tracked Pi settings with your local overrides | Pi settings |
