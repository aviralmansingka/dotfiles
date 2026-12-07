# Fleet recipes. `just switch` applies this checkout to the host you are on,
# using the profile named in ~/.config/fleet/profile; see docs/nix-profiles.md.
# Nothing here pushes to another machine: run `just switch` on that host, or
# scripts/bootstrap.sh <profile> on a fresh one.
#
#   just switch                   # home-manager switch --flake .#<profile>
#   just switch-build             # the same build, not activated
#   just pi-bump 1.8.0            # move nix/packages/pi to another Pi release
#
#   just sandbox                      # Ubuntu box, best-latency region, 30 min
#   just sandbox --nix                # the same, with Nix bootstrapped
#   just sandbox --files              # Nix plus the dotfiles linked
#   just sandbox list
#   just sandbox down --all

# List recipes.
default:
    @just --list

# Reads ~/.config/fleet/profile and builds from this checkout, so uncommitted
# edits apply. Prints the profile, then the new generation.
# Switch this host to its profile from this checkout.
switch *flags:
    scripts/switch {{flags}}

# Build this host's profile from this checkout without activating it.
switch-build *flags:
    scripts/switch --build {{flags}}

# Regenerates nix/packages/pi's package.json, package-lock.json and
# npmDepsHash together (scripts/pi-bump); the same version is a no-op.
# Move the Nix-built Pi to another npm version.
pi-bump version:
    scripts/pi-bump {{version}}

# Spin up a short-lived Ubuntu EC2 sandbox in the lowest-latency region.
# It terminates itself after 30 minutes (SANDBOX_MINUTES to change that).
sandbox *flags:
    scripts/sandbox up {{flags}}

# List running sandboxes.
sandbox-list:
    scripts/sandbox list

# Terminate a sandbox by id, or every sandbox with --all.
sandbox-down *args:
    scripts/sandbox down {{args}}

# ---- secrets: sops over the encrypted files in secrets/ ----
#
#   just secrets-edit secrets/homelab.yaml     # open in $EDITOR, re-encrypt on save
#   just secrets-rotate secrets/homelab.yaml   # fresh data key for every value
#   just secrets-check                         # offline: rules vs files, no keys
#   just secrets-import pi-telegram=/tmp/x.env # move a plaintext env file into sops
#   just secrets-import-dry                    # the same, printing no value
#
# The recipients are in .sops.yaml and the runbook is docs/nix-profiles.md.
# Editing needs the admin age key at ~/.config/sops/age/keys.txt; checking does
# not, which is why the check is the one a CI job can run.

# Open one secrets file in $EDITOR through sops; it stays encrypted on disk.
secrets-edit file:
    sops {{file}}

# Re-encrypt every value in a file with a fresh data key (`sops updatekeys`
# re-wraps the key for new recipients instead; see .sops.yaml).
secrets-rotate file:
    sops rotate --in-place {{file}}

# Check secret files offline: one rule per file, plaintext rejected.
secrets-check:
    python3 scripts/sops-check.py

# Move plaintext env files into the host's secrets file, one sops key per file
# named after it (`pi-telegram` -> key `pi-telegram.env`). A bare name reads
# ~/.config/<name>.env; NAME=PATH reads that path instead, which is how a file
# pulled from the homelab gets in. No value is printed: the script reports the
# name, byte count and sha256 and verifies the decrypt round trip.
#
# sops comes from $SOPS_BIN, then ~/.nix-profile/bin, /etc/profiles/per-user/$USER/bin,
# /run/current-system/sw/bin, PATH, and last `nix build nixpkgs#sops` — so this
# works before a switch has installed the profile that carries sops. The script
# prints which binary it picked and its version before it reads a file.
#
#   just secrets-import pi-stt-worker=/tmp/pi-stt-worker.env
secrets-import *sources:
    python3 scripts/sops-import-env.py {{sources}}

# The same import, reading and hashing only (`~/.config/<name>.env` by default).
secrets-import-dry *sources:
    python3 scripts/sops-import-env.py --dry-run {{sources}}

# Mints a SecretID on the lab over ssh, stores it as `openbao-approle.json` in
# secrets/HOST.yaml (creating the file under its .sops.yaml rule if needed),
# then destroys the old SecretIDs. Prints path, bytes and sha256 only; deploy
# HOST afterwards. Fleet hosts are refused. Runbook: docs/secrets.md.
# Rotate one workstation's OpenBao credential (homelab, devbox, macbook)
bao-rotate host:
    python3 scripts/bao-rotate.py {{host}}

# ---- from main: the build recipes ----

# Build the repo's three CLI binaries straight from this checkout.
# Nothing is installed or fetched beyond what the Go and Rust toolchains need:
# no `go install`, no `cargo install`, no `curl | sh`.
#
#   just build     -> ~/.local/bin/mission, ~/.local/bin/quicknote and
#                     rataflow/target/release/rataflow-view
#
# `mission` is compiled into the repo's gitignored build dir and moved into
# place; `rataflow-view` stays in the crate's target dir, because the installed
# copy comes from the Nix profile (nix/pkgs/rataflow-view.nix). Set BIN_DIR to
# override the mission destination directory.

bin_dir := env("BIN_DIR", home_directory() / ".local/bin")

# Dependencies run in order and stop on the first failure, so a Go error
# never hides behind a Rust build.
# Build mission and quicknote into BIN_DIR, rataflow-view into its target dir.
build: build-mission build-quicknote build-rataflow-view

# Compile the mission CLI from go/mission.
build-mission:
    mkdir -p {{bin_dir}}
    cd go/mission && GOTOOLCHAIN=local go build -trimpath -o bin/mission ./cmd/mission
    mv -f go/mission/bin/mission {{bin_dir}}/mission
    @echo "built {{bin_dir}}/mission"

# Compile the quicknote CLI from go/quicknote.
build-quicknote:
    mkdir -p {{bin_dir}}
    cd go/quicknote && GOTOOLCHAIN=local go build -trimpath -o bin/quicknote ./cmd/quicknote
    mv -f go/quicknote/bin/quicknote {{bin_dir}}/quicknote
    @echo "built {{bin_dir}}/quicknote"

# The installed rataflow-view is a profile package (nix/pkgs/rataflow-view.nix),
# so this recipe only compiles the checkout: the release binary lands in
# rataflow/target/release/ and nothing is moved or installed.
build-rataflow-view:
    cargo build --release --locked --manifest-path rataflow/Cargo.toml
    @echo "built rataflow/target/release/rataflow-view"
