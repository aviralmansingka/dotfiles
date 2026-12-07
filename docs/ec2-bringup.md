# Bring up a bare EC2 Ubuntu host

## What this gives you

The profile half is deterministic: the `fleet` output (core + linux + the fleet
layer) carries the shared tool set, the two Rex user units, and generated state
files. The lock decides the result.

The files come with the profile: the `fleet` output has no checkout, so every
dotfile is a store copy at the switched revision (dotLink,
`nix/lib/dot-link.nix`). Secrets and host data stay behind, as the last section
lists.

## Prerequisites

- An AWS account with CLI access and working credentials. The `aws` CLI is a
  profile tool (`awscli2`, pinned to 2.36.31 in `nix/modules/core/default.nix`),
  so it comes from the flake profile and not from Homebrew:

  ```sh
  command -v aws >/dev/null || {
    echo "aws is missing: it is a profile tool (nix/modules/core/default.nix, package awscli2); run 'home-manager switch' for this host" >&2; exit 1; }
  aws --version   # must report aws-cli/2.36.31
  ```

- An SSH key pair that exists in the region.
- A flake checkout on the Mac, with `just` and `git` available.
- The region. This recipe uses `ap-south-1` (Mumbai).

## Step 1 — Make the instance

```sh
# 1. newest Ubuntu 24.04 amd64 server image
aws ec2 describe-images --region ap-south-1 --owners 099720109477 \
  --filters "Name=name,Values=ubuntu/images/hvm-ssd*/ubuntu-noble-24.04-amd64-server-*" --query 'sort_by(Images,&CreationDate)[-1].[ImageId,Name]' --output text
# 2. default VPC, then one of its subnets
aws ec2 describe-vpcs --region ap-south-1 --filters Name=is-default,Values=true --query 'Vpcs[0].VpcId' --output text
# If that prints None, the account has no default VPC. List what exists and use
# its VPC id and a subnet in it:
aws ec2 describe-vpcs --region ap-south-1 --query 'Vpcs[].[VpcId,CidrBlock]' --output text
aws ec2 describe-subnets --region ap-south-1 --query 'Subnets[].[SubnetId,VpcId,AvailabilityZone]' --output text
aws ec2 describe-subnets --region ap-south-1 --filters "Name=vpc-id,Values=<vpc-id>" --query 'Subnets[0].SubnetId' --output text
# The default image root volume is 8 GiB. The block-device mapping above makes
# it 30 GiB, which the Nix store needs.
# 3. security group, SSH from your own address only
aws ec2 create-security-group --region ap-south-1 --group-name probe-ssh --vpc-id <vpc-id>
aws ec2 authorize-security-group-ingress --region ap-south-1 --group-id <group-id> \
  --protocol tcp --port 22 --cidr "$(curl -s https://checkip.amazonaws.com)/32"
# 4. start the instance
aws ec2 run-instances --region ap-south-1 --image-id <ami-id> --instance-type t3.micro \
  --key-name <key-pair> --subnet-id <subnet-id> --security-group-ids <group-id> \
  --block-device-mappings 'DeviceName=/dev/sda1,Ebs={VolumeSize=30,VolumeType=gp3,DeleteOnTermination=true}' \
  --tag-specifications 'ResourceType=instance,Tags=[{Key=Name,Value=nix-fleet-probe}]' \
  --query 'Instances[0].[InstanceId,PublicDnsName]' --output text
# 5. wait, then read the public DNS name
aws ec2 wait instance-running --region ap-south-1 --instance-ids <instance-id>
aws ec2 describe-instances --region ap-south-1 --instance-ids <instance-id> \
  --query 'Reservations[0].Instances[0].PublicDnsName' --output text
# 6. note the instance id and the DNS name. The box has no Nix and no checkout
```

## Step 2 — Name it

```sh
ssh ubuntu@<public-dns> sudo hostnamectl set-hostname probe
```
Nothing selects a profile by hostname any more (bootstrap.sh writes
`~/.config/fleet/profile`), but a named box keeps prompts and logs readable.

## Step 2b — Add swap on a 1 GiB instance

`t3.micro` has 909 MiB of usable RAM. A Nix switch needs more, so add a swapfile
before the first build:

```sh
ssh ubuntu@<public-dns> 'set -e
  sudo fallocate -l 2G /swapfile && sudo chmod 600 /swapfile
  sudo mkswap -q /swapfile >/dev/null && sudo swapon /swapfile
  echo "/swapfile none swap sw 0 0" | sudo tee -a /etc/fstab >/dev/null
  free -m | grep Swap'
```

## Step 3 — Point ssh at it

Put this in `~/.ssh/config` on the Mac, so the later steps can say `ssh probe`.

```
Host probe
  HostName <public-dns>
  User ubuntu
  IdentityFile ~/.ssh/<key-pair>.pem
```

## Step 4 — Bootstrap the profile on the box

Nothing is pushed from the Mac. The box clones the repository and runs
`scripts/bootstrap.sh` itself, which installs Nix (the pinned upstream
multi-user installer), restores `experimental-features` in `/etc/nix/nix.conf`,
writes `~/.config/fleet/profile`, and runs the first switch:

```sh
ssh probe 'git clone https://github.com/aviralmansingka/dotfiles ~/dotfiles'
ssh probe '~/dotfiles/scripts/bootstrap.sh fleet'
```
Five checks show the result:

```sh
ssh probe 'just --version'                           # from the profile
ssh probe 'command -v bat fd fzf rg tmux tree htop go node' # the shared set, from the profile
ssh probe 'for t in bat fd fzf rg tmux tree htop go node; do readlink -f "$(command -v $t)"; done | grep -v /nix/store'  # no output
ssh probe 'ls ~/.config/systemd/user/'                 # rex.service, rex-serve.service, default.target.wants
ssh probe 'ls ~/.config/systemd/user/default.target.wants'  # rex.service, rex-serve.service
ssh probe 'sha256sum ~/dotfiles/flake.lock'
shasum -a 256 flake.lock
```
The second command names the core of the set `shared` installs; the third
prints nothing when each of them resolves into `/nix/store` instead of
`/usr/bin`. The fourth and fifth show the only two user units the fleet output
has, both enabled. The last two digests must match:
the box then built from the same lock as the Mac's checkout.

Pi is installed but fails closed on a fresh box: its wrapper reads
`OPENGATEWAY_API_KEY` through `bao-exec`, and the box has no OpenBao access
file until the provisioner's approle step (`docs/provisioning.md` §2). So check
the build, and expect the refusal:

```sh
ssh probe 'readlink -f "$(command -v pi)"'   # /nix/store/…-pi-coding-agent-<version>/bin/pi
ssh probe 'pi --version; echo exit=$?'        # bao-exec: …: cannot read the credential file …/openbao-approle.json (missing or unreadable); not running …/bin/node, exit=65
```

`pi --version` prints the version, exit 0, only once the access file exists and
`secret/shared/opengateway` is written.

## Step 5 — Later changes: `just switch` on the box

```sh
ssh probe
cd ~/dotfiles && git pull
just switch
```
`just switch` reads `~/.config/fleet/profile` and switches this checkout on the
box itself. There is no command that switches another machine.

## Step 6 — The file half

Nothing to run: since nix-common-core S05 the switch in step 5 placed every
dotfile (`ssh probe 'readlink ~/.tmux.conf'` leads into `/nix/store`).

## What still needs a human

- The env files and keys: `~/.config/pi-*.env`, the whatsapp-bridge credentials
  in `~/projects/whatsapp-mcp`, and the semianalysis sync credential.
- `~/vault`: clone the Obsidian vault. Three units work from it.
- `~/projects/whatsapp-mcp`, with the `whatsapp-bridge` binary its unit runs.
- The uv venvs under `~/.local/share/<name>/.venv`. See `docs/nix-profiles.md`.
- `sudo loginctl enable-linger ubuntu` if a unit must run with no login session.

## Teardown

```sh
aws ec2 terminate-instances --region ap-south-1 --instance-ids <instance-id>
# the security group probe-ssh and the key pair stay in the account
```

## Troubleshooting

| Symptom | Cause and fix |
| --- | --- |
| `bootstrap.sh` stops with "unknown profile" | The profile must be one of `macbook`, `devbox`, `homelab`, `fleet`; an EC2 box is `fleet`. |
| The switch stops with "does not match the caller's username" | The profile's `home.username` differs from the user running `bootstrap.sh`. On an EC2 box both are `ubuntu`; run it as that user, not root. |
| The switch fails on a missing flake input | The box has no network, or no `nix-command flakes` feature. Check `curl -sI https://cache.nixos.org` and the `experimental-features` line in `/etc/nix/nix.conf`. |
| `rex-serve` failed | Expected until the box's own `tailscaled` is joined and the operator grant is made (`sudo tailscale set --operator=$USER`); see `nix/modules/fleet/default.nix`. A sandbox never joins the tailnet. |

## The sandbox recipe

`just sandbox` does steps 1 to 3 for you: it measures TLS connect time against
every enabled region's EC2 endpoint, picks the lowest, resolves the newest
Ubuntu 24.04 image there, and launches a `t3.micro` with a 30 GiB disk.

```sh
just sandbox                # 30 minutes, no Nix
just sandbox --nix          # the same, then install Nix in the background
just sandbox --minutes 90   # a longer prototype
just sandbox list           # running sandboxes
just sandbox down --all     # terminate them now
```

Three properties worth knowing:

- **It cannot leak.** The launch sets
  `--instance-initiated-shutdown-behavior terminate`, and the instance's
  user_data runs `shutdown -P +N`. The box kills itself even if the laptop
  sleeps or the agent dies. `SANDBOX_MINUTES` changes the default of 30.
- **The box is the fleet's `probe` host.** Its hostname is `probe` and the ssh
  alias is `probe`, so `ssh probe` works with no extra setup; step 4
  (`scripts/bootstrap.sh fleet` on the box) is the next thing to run.
- **It clears a stale host key.** AWS recycles public addresses, so a previous
  sandbox can leave a `known_hosts` entry at the new box's IP and ssh then
  refuses with "Host key verification failed". The script removes that entry
  before it writes the alias.
- **It picks a key it can actually use.** It prefers a regional key pair whose
  private key sits at `~/.ssh/<name>`, `~/.ssh/<name>.pem` or
  `~/.aws/keypairs/<name>.pem`. `SANDBOX_KEY` overrides the choice.
  `SANDBOX_REGION` pins the region; `SANDBOX_TYPE` changes the instance type.

`--nix` uses the upstream multi-user installer, not the Determinate one: with
`--init none` the daemon is absent and a switch dies on
`/nix/var/nix/db/big-lock`.

The offline test covers the region choice, the key selection, the self-destruct
minutes, the ssh alias and the terminate call:

```sh
scripts/test-sandbox.sh      # 29 pass, 0 fail, no network
```

## Recorded run (2026-11-05, ap-south-1b)

The steps above were executed once, from a bare instance. The values:

| Fact | Value |
| --- | --- |
| Region, zone | ap-south-1, ap-south-1b |
| AMI | `ami-0fc5120b2d80d4749`, `ubuntu/images/hvm-ssd-gp3/ubuntu-noble-24.04-amd64-server-20261023` |
| Instance | `i-020d003e5b82356b6`, t3.micro, 30 GiB gp3, key pair `rack-bench-iperf` |
| VPC, subnet | `vpc-00d2dd5dcd01d0bc5` (no default VPC in this account), `subnet-0facbe1bbe0bdb5d4` |
| Security group | `sg-0572582eda138f317`, SSH from the owner address only |
| Image release | Ubuntu 24.04.5 LTS, x86_64, 2 vCPU, 909 MiB RAM, 29 GB root |
| Nix | 2.35.4, multi-user, `nix-daemon` active |
| Push from the Mac | the push-deploy script this recipe used then (removed by local-switch S04), 6m27s, `switch complete on probe` |
| Switch on the box | the same script from its staged copy on the box, `switch complete` |
| Lock | `b7dfd2482e03fde36c5cf18b481a89111ab7f8320bd6a8e69b88473dd93cd040`, equal to the homelab |

Checks after the deploy: `just 1.59.0`; both `just --version` and the shared set
(`bat`, `fd`, `fzf`, `rg`, `tmux`, `tree`, `htop`, `go`, `node`) resolve into
`/nix/store`; the six unit files resolve and there is no `default.target.wants`,
so all six read `linked`/`inactive`; all seventeen probed tools resolve from the
profile; `zsh -lic` works.

The checkout landed on `main`, which predated this branch, so the file half
ran as the stow set of the time, by hand (stow is gone since nix-common-core
S05; the profile now links these files):

```sh
git clone https://github.com/aviralmansingka/dotfiles.git ~/dotfiles
for p in zsh tmux nvim starship ghostty aerospace rex gh-dash tuicr agents pi herdr git; do
  stow -d ~/dotfiles -t ~ "$p"
done
```

After it, `~/.zshrc`, `~/.tmux.conf`, `~/.config/nvim` and 64 files under
`~/.pi/agent/extensions` resolved into the checkout.

Missing on a bare box, by design: `~/vault`, `~/projects/whatsapp-mcp`, the
`.env` files, the uv venvs, and `Linger=no`. The profile ships the unit files
and leaves them unenabled.
