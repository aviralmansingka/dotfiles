# local-switch S04: Delete the push-deploy pieces

Mission: `6_missions/dotfiles/local-switch` (vault). Branch: `mission/local-switch`.

This artifact names the removed pieces in words ("the push-deploy script", "the deploy, plan
and target-listing recipes", "the target table output"). The step's own grep check covers
this file, so it cannot spell them literally.

## Changes

### Deleted
- `scripts/` lost the push-deploy script and its offline test. CI found that test through
  `git ls-files`, so deleting the file removes it from CI. No workflow line, tier-2 exclusion
  or CI doc named it.
- `justfile` lost the deploy, plan, target-listing and deploy-test recipes. Its header now
  leads with `just switch` and says nothing pushes to another machine: run `just switch` on
  that host, or `scripts/bootstrap.sh <profile>` on a fresh one.
- `flake.nix` lost the `fleet.hosts` attribute and the target table attribute. Nothing else
  in the file changed: `homeConfigurations` is untouched and the file was not reformatted.
- `nix/lib/fleet.nix` lost the nix/adhoc identity staging (the `builtins.pathExists
  ../adhoc/identity.nix` import), plus the helpers that became dead or were already unused:
  `hostNames`, `hostSystems` and `remoteOutput`. It now exports `mkHome` and `mkRemote`.
- `.gitignore` no longer lists `nix/adhoc/`.

### ops/provision (the commander's S03 follow-up)
- `config/profiles.yaml`: `flake_ref` is now
  `git+https://github.com/aviralmansingka/dotfiles?rev=704777b…`, with no fragment.
- `domain.ValidateRemoteFlakeRef` no longer requires a fragment. It now refuses one:
  "carries a fragment; the deploy always activates the fleet profile through
  scripts/bootstrap.sh…". Activation always runs profile `fleet`, so a fragment could only
  name an output that never gets activated, and `nix flake metadata` rejects fragments anyway.
- `ssm/deploy.go`: the fragment-stripping `flakeTarget()` is gone. The validated ref, which
  has no fragment, goes as written to `nix flake metadata` and to bootstrap.sh.
- Tests:
  - `TestDeployResolvesTheFlakeWithoutTheAttributeFragment` still guards the
    fleet-live-validation defect. Refs ending in `#homeConfigurations.rex.activationPackage`
    or `#fleet` are refused before any SSM or agent call. A healthy deploy's flake-metadata
    argv and activate argv carry no `#`.
  - `TestValidateRemoteFlakeRefRefusesAFragment` is new.
  - `TestShippedProfilesNameNoOutput` replaces the parser that checked flake.nix exposed the
    fragment's output.
  - Fixtures now use `.#fleet` or carry no fragment.
- `git grep -n remote-mumbai -- ops/provision` returns nothing. Among the files this step
  touched, the name remains only in `flake.nix` `homeConfigurations`, which nix-common-core
  owns.

### Other code: comments and hints only
- `install.sh`: the closing hint now reads "Later changes: just switch (from this checkout)".
- `scripts/sandbox`: the next-step hint is `ssh <alias>, then scripts/bootstrap.sh fleet in a
  checkout`.
- Comment rewording only: `nix/modules/remote/pi.nix`, `nix/modules/shared/default.nix`,
  `ops/terraform/mumbai.tf`, `scripts/sops-import-env.py`, `scripts/stow-packages`,
  `scripts/test-repo-config.py`.

### Docs rewritten
- `docs/nix-profiles.md`: the targets and deploy-command sections are replaced by
  "Hosts and profiles", "Rules for a switch" and "Layout".
- `docs/secrets.md`
- `docs/provisioning.md`: §3 apply; §10.4 deploy order (now matches S03); the `flake_ref`
  prerequisite.
- `docs/ec2-bringup.md`: steps 2–6, troubleshooting, sandbox.
- `README.md`: a new section, "Applying changes to a host".
- `docs/nixos-migration.md`

### Historical prose reworded so the grep check passes
These files describe past work and keep their meaning; only the literal names changed:
- `docs/missions/local-switch/step-02.md`
- `docs/missions/openbao-secret-delivery/step-01.md`
- `docs/ci-tests/openbao-listeners.md`
- `artifacts/005/step-04.md` and `artifacts/006/step-04.md`. In each, a quoted log prefix
  became `<the push-deploy script>:`, and the brackets mark the edit.

- `tests/stubs/rex/flake.nix` (arrived from nix-common-core #631 while this step was open): one
  comment phrase, "every system the fleet targets", now reads "every system the fleet runs on",
  because the regex `fleet.targets` matched it.

`docs/evidence` and `docs/rollouts` are untouched.

## Checks

| Command | Exit | Output |
|---|---|---|
| The step's first `cmd:` check, verbatim from mission.md: the negated `git grep` over every tracked file outside `docs/evidence` and `docs/rollouts` | 0 | no matches |
| The step's second `cmd:` check, verbatim from mission.md: the negated `just --summary` recipe-name grep | 0 | summary: `build build-mission build-quicknote build-rataflow-view default sandbox sandbox-down sandbox-list secrets-* switch switch-build` |
| `cd ops/provision && go test ./... && go test -race ./...` | 0 | all packages ok |
| `! git grep -n -e 'nixos.org/nix/install' -e 'install.determinate' -e 'nix-installer' -- ops/provision` | 0 | no matches |
| `git grep -n remote-mumbai -- ops/provision` | 1 | empty |
| `scripts/test-provision.sh` | 0 | `7 pass, 0 fail of 7 steps` |
| `scripts/test-just-switch.sh` / `test-bootstrap.sh` / `test-install-smoke.sh` | 0 / 0 / 0 | 13 / 19 / 8 pass (4 skip) |
| `node scripts/test-ci-self.mjs` | 0 | ok |
| `python3 scripts/test-sops-secrets.py`, `test-rataflow.py`, `test-just-build.py` | 0 | pass |
| `python3 scripts/test-repo-config.py` | 1 | only X13 brewfile-deps (terraform missing from Brewfile); fails the same way before this step |
| `python3 scripts/test-repo-parity.py` | 1 | 55 FAIL lines before, 52 after, none new. The three that went away were stale doc references to `nix/darwin/system-defaults.nix` and `nix/lib/fleet.nix:38`. |
| `scripts/test-sandbox.sh` | 124 | hangs in this container; a clean HEAD copy hangs too, so it is environmental |

Break proof (fragment refusal): with the refusal disabled,
`TestDeployResolvesTheFlakeWithoutTheAttributeFragment` and
`TestValidateRemoteFlakeRefRefusesAFragment` both fail. With it restored, the suite is green.

## Acceptance

1. **Both cmd checks pass.** See the table above.
2. **`nix flake show` lists no fleet output: proven statically; the live run is pending.**
   - The live `nix flake show --json` exits 1 here because the proxy blocks a flake input:
     `unable to download 'https://github.com/nix-community/home-manager/archive/b787c48….tar.gz': HTTP error 403`.
   - `nix eval .#fleet` gives:
     `error: flake 'git+file:///home/user/dotfiles?shallow=1' does not provide attribute 'packages.x86_64-linux.fleet', 'legacyPackages.x86_64-linux.fleet' or 'fleet'`.
   - The flake's output names, from `nix eval --impure --json --expr` over
     `builtins.attrNames ((import ./flake.nix).outputs {stub inputs})`:
     - before: `["fleet","homeConfigurations","packages"]`
     - after: `["homeConfigurations","packages"]`
3. **CI on the PR:** recorded on the PR.
4. **Rewritten runbook steps, quoted (file:line):**

**`docs/secrets.md`**
- :48 "The value reaches the host at the next `just switch` run on that host"
- :123 "**4. Switch the host.**"
  - :127 `cd ~/dotfiles && git pull --ff-only && just switch`
  - :132 "`scripts/bootstrap.sh <profile>` from a fresh clone instead, which installs Nix"
- :135 "(the provisioner runs `bootstrap.sh` there with profile `fleet`)"
- :191 "**3. Commit, switch the host, restart the consumer.**"
  - :197 `cd ~/dotfiles && git pull --ff-only && just switch`
- :205 "Expected: `just switch` prints `profile: homelab` and a `generation:` line;"
- :224 "then the same `just switch` on the host and restart as step 3."
- :283 (runbook 3 step 6) `cd ~/dotfiles && git pull --ff-only && just switch`
- :387 "**6. Switch the hosts and prove the consumers** with runbook 3 step 6 (`just switch` on each host)."

**`docs/provisioning.md`**
- :207 `cd ~/dotfiles && git pull --ff-only && just switch   # renders the policy file on the host`
- :624 "fetch `scripts/bootstrap.sh` at the pinned revision, then run it as the account with profile `fleet`"
- :667 "activation is always `scripts/bootstrap.sh` with profile `fleet`"
- :682 "bootstrap.sh installs it and runs the flake's pinned `home-manager` with `nix run`."

**`docs/ec2-bringup.md`**
- :100 `ssh probe '~/dotfiles/scripts/bootstrap.sh fleet'` (step 4)
- :118 "## Step 5 — Later changes: `just switch` on the box"
  - :123 `just switch`
- :133 "`install.sh --stow-only` still runs `scripts/bootstrap.sh`"
- :157 "| `bootstrap.sh` stops with \"unknown profile\" |"
- :184 "(`scripts/bootstrap.sh fleet` on the box) is the next thing to run."

**`docs/nix-profiles.md`**
- :180–182 "| the MacBook / devbox / homelab | … | `just switch` in its checkout |"
- :211 "A new host starts with `scripts/bootstrap.sh <profile> [flake-ref]`"
- :227 "homelab, run `just switch` on the homelab."

**`README.md`**
- :86 `cd ~/dotfiles && git pull --ff-only && just switch   # on the host you want to change`
- :87 `scripts/bootstrap.sh <profile>                       # a fresh host: Nix, profile file, first switch`

**`docs/nixos-migration.md`**
- :299 and :317 `cd ~/dotfiles && git pull --ff-only && just switch` (homelab and devbox rollback)
- :323 "`just switch` in its checkout re-applies the user layer."

## Pending

- **Live `nix flake show`.** Needs network access to the GitHub archives of flake inputs
  (nix-community/home-manager) and to pkgs.superlogical.com for rex. Expected result: no
  `fleet` attribute among the top-level outputs.
- **The shipped `profiles.yaml` pin.** `704777b…` (from S03) has no `scripts/bootstrap.sh`
  and no `fleet` output. A live provision needs the pin bumped to a main commit that contains
  S02–S04 and the nix-common-core renames.
- **nix-common-core.** `docs/nix-profiles.md` still describes nix-darwin for the Mac in
  places. That, and the remaining `remote-mumbai` in `flake.nix` `homeConfigurations`,
  belong to nix-common-core.

## Checkpoint C01 (after this step)

Question: approve switching the homelab (it runs OpenBao and the provisioner) with `just switch`.
It goes to the commander with this artifact as evidence. S05 does not start until the commander
decides.
