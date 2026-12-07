# local-switch S03: The provisioner uses the bootstrap script

Mission: `6_missions/dotfiles/local-switch` (vault). Branch: `mission/local-switch`.

## Changes

### cloud-init (`ops/provision/terraform/aws/cloud-init.yaml`)
cloud-init no longer installs Nix. These are gone:
- the inline installer
- the `write_files` copy of `/etc/nix/nix.conf` and its restore
- every `nix` command

It keeps `set -eu`, exports HOME and USER, enables linger for ubuntu, installs tailscaled and the AWS CLI, and writes the sentinel last. The curl, git and xz-utils packages stay because bootstrap.sh and the Nix installer need them. cloud-init is static user data and never knows the pinned revision, so Nix now arrives with the deploy.

### SSM deploy (`ops/provision/internal/adapters/ssm/`)
1. Validate the request. Two new refusals: a reference with no pinned `rev`, and a source that isn't on GitHub.
2. Agent gate (unchanged).
3. Adoption check against the pinned revision (unchanged; it needs no Nix).
4. If the host isn't on that revision, activate in two calls:
   - `fetch-bootstrap`, as root, under the short command timeout:
     `curl -fsSL --proto =https --create-dirs -o /var/lib/fleet/bootstrap/<rev>.sh https://raw.githubusercontent.com/<owner>/<repo>/<rev>/scripts/bootstrap.sh`
   - `activate`, under the unchanged activation timeout (`DeployCommandTimeoutSeconds` = 2700):
     `runuser -u ubuntu -- env HOME=/home/ubuntu USER=ubuntu LOGNAME=ubuntu sh /var/lib/fleet/bootstrap/<rev>.sh fleet git+https://github.com/aviralmansingka/dotfiles?rev=<rev>`
5. Revision resolution, kept: `nix flake metadata --json <target with no fragment>`, run as ubuntu. The resolved revision must equal the pin, or nothing is recorded. This now runs **after** activation, because a fresh host has no Nix until bootstrap.sh installs it.
6. Record, operator grant and Serve are unchanged.

### What stayed and what went
- Kept: the argv safe set (`safeArgBytes`, enforced by `render`), the revision resolution and the activation timeout.
- Removed, because only their own tests used them: `DeployConfig.Switch`, `DefaultSwitchArgv`, `switchTarget` and `validateArgv` (and `switchtarget_test.go` with them).
- `domain.PinnedFlakeRevision(ref)` is new.

### `scripts/bootstrap.sh`: the installer is pinned (commander's request)
- The Linux installer is now `https://releases.nixos.org/nix/nix-2.28.3/install`. The provisioner had used the unversioned `nixos.org/nix/install` and pinned no version, so I chose 2.28.3.
- The script's sha256 must equal a digest hard-coded in bootstrap.sh: `46b8d7165dceb471f4346366b3a93f1009407b99729b843b8664918f4cc800a0`. The release's published `install.sha256` must name the same digest.
- A mismatch or an empty file stops the script before the installer runs.
- Why the constant is the authority: the published file comes from the same server as the script, so on its own it only catches a corrupt download. The constant stops a swapped script, and requiring both to match exposes a stale pin.
- macOS (Determinate) is unchanged.

### Other files
- `scripts/test-bootstrap.sh` has three new checksum cases: wrong pin, wrong published sum, empty published file. Each asserts the stub installer never ran, and that no Nix, profile file or switch was produced.
- `scripts/test-provision.sh` lists `scripts/bootstrap.sh` in `# Paths:`, because the provision tests read it.
- One row changed in `ops/provision/terraform/aws/README.md`, and `docs/ci-tests/bootstrap.md` is updated.

## Checks

| Command | Exit | Tail |
|---|---|---|
| `cd ops/provision && go test ./... && go test -race ./...` | 0 | all packages `ok` |
| `! git grep -n -e 'nixos.org/nix/install' -e 'install.determinate' -e 'nix-installer' -- ops/provision` | 0 | no matches |
| `bash scripts/test-provision.sh` | 0 | `7 pass, 0 fail of 7 steps` |
| `bash scripts/test-bootstrap.sh` | 0 | `19 passed, 0 failed` |
| `sh -n scripts/bootstrap.sh && shellcheck -s sh scripts/bootstrap.sh` | 0 | (no output) |
| `node scripts/test-ci-self.mjs` | 0 | discovery ok |

The two test ban-lists build the installer names from pieces (for example `"nixos.org/nix/" + "install"`), so that the grep check stays meaningful.

## Acceptance

**(1)** Both `cmd:` checks pass, so no Nix install logic remains in ops/provision.

**(2)** `TestDeployActivatesWithBootstrapAtThePinnedRevision` asserts that the fetch argv and the activation argv are exactly equal to the expected values, and checks both timeouts. The activation argv ends in `sh /var/lib/fleet/bootstrap/<rev>.sh fleet git+https://github.com/aviralmansingka/dotfiles?rev=<rev>`. The test also checks that no other step installs Nix or runs a switch.

**(3)** The fleet-live-validation S03 regression tests still guard the same three defects:

- **Query byte in argv.** `TestCommandRenderAcceptsAFlakeReference` is kept as it was. New: `TestDeployCarriesTheQueryByteIntactInOneArgument`. The test fixture now uses the catalog form `git+https://…?rev=<sha>#…`.
- **nix.conf restore.** The fix now lives in bootstrap.sh, so the guard moved with it. `TestDeployRunsBootstrapBeforeTheFirstNixCommand` checks two things:
  - no deploy step runs `nix` before the bootstrap.sh activation;
  - `scripts/bootstrap.sh` contains, in order: the installer, the `grep -q '^experimental-features'` guard, the append, and the `nix eval --expr 1 --json` proof.
- **Metadata with no fragment.** `TestDeployResolvesTheFlakeWithoutTheAttributeFragment`: the metadata argv and the bootstrap argv must carry no `#`.

Also new: a resolved revision that differs from the pin is refused; a failed fetch means no activation; a non-GitHub source fails closed.

### Break proofs

Each break ran `go test -count=1 -run <test> ./internal/adapters/...`. Each file was restored and checked with `cmp`, and every restored run exited 0.

| Test | Reverted | Exit | Failing line |
|---|---|---|---|
| Query byte (both tests) | `?` dropped from `safeArgBytes` | 1 | `deploy_test.go:213: … refusing argument "git+https://…?rev=9f3c…": '?' is not a bare word`; `argv_test.go:99: flake reference … was refused` |
| nix.conf restore | restore block removed from bootstrap.sh | 1 | `deploy_test.go:261: scripts/bootstrap.sh is missing "if ! grep -q '^experimental-features' \"$NIX_CONF\""` |
| nix.conf restore | grep guard removed (unconditional append) | 1 | same, line 261 |
| nix.conf restore | old order (resolve before bootstrap) | 1 | `deploy_test.go:251: step "flake-metadata" runs nix before bootstrap.sh restored nix.conf` |
| No fragment | `flakeTarget` returns the ref unchanged | 1 | `deploy_test.go:191: the flake-metadata argv carries a fragment in "…#homeConfigurations.remote-mumbai.activationPackage"` |
| Exact argv | profile `fleet` → `devbox` | 1 | `deploy_test.go:145: activation argv = [… "devbox" …], want exactly bootstrap.sh, profile fleet and the pinned revision` |
| Exact argv | pinned ref → `github:aviralmansingka/dotfiles` | 1 | `deploy_test.go:145` (same assertion) |
| Installer checksum | `verify_installer` call removed | 1 | `16 passed, 3 failed`; `FAIL checksum mismatch: exit 0, log [curl … nix-2.28.3/install …` |

## Docker proof, rerun (clean ubuntu:24.04)

Setup: apt over https through the session proxy, the proxy CA, the `ubuntu` user with passwordless sudo, the working tree copied in, and a nix-daemon watcher in place of systemd. Then:

```
runuser -u ubuntu -- env HOME=/home/ubuntu USER=ubuntu ... sh scripts/bootstrap.sh fleet /home/ubuntu/dotfiles
```

- **run3 → exit 1.** The installer downloaded, passed the sha256 check and installed. It then failed with `opening lock file '/nix/var/nix/db/big-lock': Permission denied`, because the test watcher had not started nix-daemon yet. That is a harness race; on a real host systemd starts the daemon.
- **run4 (fresh container) → exit 1.** It got this far:
  1. `installing Nix 2.28.3 (upstream multi-user installer, sha256-pinned)`: real download, checksum passed, installed.
  2. `nix installed: nix (Nix) 2.28.3`
  3. `restoring experimental-features in /etc/nix/nix.conf`. The eval proof passed; nix.conf ends as `build-users-group = nixbld` plus `experimental-features = nix-command flakes`.
  4. `profile: fleet (written to /home/ubuntu/.config/fleet/profile)`
  5. `switch: home-manager switch --flake /home/ubuntu/dotfiles#fleet`, which then **stopped** at: `unable to download 'https://github.com/nix-community/home-manager/archive/b787c48e….tar.gz': HTTP error 403`

  This session's proxy refuses that GitHub repository archive. I did not work around it. The run therefore never reached the missing `fleet` output or the `pkgs.superlogical.com` rex input. The installer's default-channel fetch from `nixos.org/channels` also got a 403, which the installer treats as non-fatal.

S02 acceptance (1)–(4) has moved forward: the Nix install, the nix.conf restore and the profile file are now proven live in a clean container. The first switch is still pending. It needs network access to GitHub flake-input archives (nix-community/home-manager) and to pkgs.superlogical.com, plus the `fleet` output from nix-common-core.

## Live verification — pending owner

These were not run here and need a real EC2 host:

1. **A provisioner run on a fresh EC2 host.**
   - The SSM `fetch-bootstrap` should exit 0 and leave `/var/lib/fleet/bootstrap/<rev>.sh`.
   - `activate` should exit 0 inside 2700 s.
   - `sudo -u ubuntu nix flake metadata --json git+https://github.com/aviralmansingka/dotfiles?rev=<rev>` on the host should report `revision == <rev>`.
   - On the host, `cat ~ubuntu/.config/fleet/profile` should print `fleet`, and `sudo -u ubuntu home-manager generations | wc -l` should print `1`.
2. **`sudo` under `runuser` on stock EC2 Ubuntu.** bootstrap.sh relies on ubuntu's passwordless sudo for the daemon install. Check `runuser -u ubuntu -- sudo -n true; echo $?`, which should print `0`.

This depends on dotfiles/nix-common-core S03/S04 for the `fleet` output.

## Follow-ups (flagged, not done)

- In `profiles.yaml`, `flake_ref` still carries a `#homeConfigurations.remote-mumbai.activationPackage` fragment. The domain still requires a fragment, but activation now ignores it and always uses profile `fleet`.
- The doc text in `ops/provision/terraform/aws/README.md` (beyond one table row), the egress comments in `main.tf`, and the timing comments in `ssm/bootstrap.go` and `ports.go` that mention "the Nix installer" are left for S04's doc rewrite.
