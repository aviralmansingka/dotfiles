# The linux layer: what every Linux host carries on top of ../core, whatever it
# is for. A non-NixOS box (genericLinux), the tailscale client, the sops-nix
# identity path, the host toolchain directories, the Rex lua configs, and the
# agents' browser (chromium, named by CHROME_PATH).
#
# Layers are stacked by the constructor in nix/lib/fleet.nix (core, linux,
# workstation, control-plane); no layer imports another, so each one can be
# evaluated on its own stack by scripts/test-nix-layers.sh.
{
  config,
  pkgs,
  lib,
  ...
}:

let
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink;
in
{
  # The Rex lua configs (the rex package), on every Linux output: the fleet's
  # managed Rex reads them, and the devbox and the homelab carried the same
  # files before dotLink. So every Linux output links one set, and the macbook
  # links that set minus these (nix-common-core S05; scripts/test-nix-layers.sh
  # `links`). `ssh_config` is left out: `rex terminfo setup` writes it per
  # machine (its Match block names that account's home), and Rex rewrites it,
  # which a pinned store copy cannot take.
  fleet.dotLinks =
    dotLink ".config/rex/init.lua" "rex/.config/rex/init.lua"
    // dotLink ".config/rex/missions.lua" "rex/.config/rex/missions.lua"
    // dotLink ".config/rex/notes.lua" "rex/.config/rex/notes.lua"
    // dotLink ".config/rex/notify-ntfy.lua" "rex/.config/rex/notify-ntfy.lua"
    // dotLink ".config/rex/review.lua" "rex/.config/rex/review.lua"
    // dotLink ".config/rex/tools.lua" "rex/.config/rex/tools.lua"
    // dotLink ".config/rex/plugins" "rex/.config/rex/plugins";

  # A Linux box decrypts with a user-readable age key file, not with
  # /etc/ssh/ssh_host_ed25519_key. sops-nix's Home Manager module does the
  # decryption in a *user* oneshot unit (`sops-nix.service` runs
  # `sops-install-secrets` as the login user), and the SSH host key is 0600
  # root:root — sops-install-secrets only *warns* when it cannot read an SSH
  # identity (`Cannot read ssh key ...`) and then fails to decrypt the host's
  # secrets, so `sshKeyPaths` cannot work for a Home-Manager-managed host.
  # Naming a readable key file is the alternative and it is the one this layer
  # takes: a host-local identity in the user's home instead of the root-only
  # host key, in exchange for a switch that actually completes.
  #
  # The path is sops' own default lookup when `SOPS_AGE_KEY_FILE` is unset, so
  # interactive `sops`, `just secrets-edit`, `sops exec-env` and the activation
  # all read one identity on the host. Its content is
  # `ssh-to-age -private-key -i /etc/ssh/ssh_host_ed25519_key`, mode 0400, which
  # keeps the host's recipient already in .sops.yaml — so no recipient changes
  # and nothing has to be rotated in.
  sops.age.keyFile = "${config.home.homeDirectory}/.config/sops/age/keys.txt";

  # Generic Linux support tells Home Manager how to reach the system on a
  # non-NixOS box (XDG dirs such as /usr/local/share, session variables). It
  # names host paths, so it lives in this layer rather than in ../core.
  targets.genericLinux.enable = lib.mkDefault true;

  home.packages = [
    # The headless browser every agent drives (nix-common-core S06): the Pi
    # chrome tool (pi/.pi/agent/extensions/chrome/cdp.ts) and the Playwright
    # MCP server (`playwright-mcp`, ../core) both launch CHROME_PATH, below.
    # nixpkgs chromium, not google-chrome: it is free, it builds for every
    # Linux system, and it needs no vendor apt repository. ../core carries no
    # browser (`scripts/test-nix-layers.sh browser`); the Mac's Google Chrome
    # is a Homebrew cask (Brewfile), outside Nix.
    pkgs.chromium
    # The client only: tailscaled itself is the host's (apt), joined once by
    # the enrollment step, so no auth key is stored in the profile.
    pkgs.tailscale
  ];

  # The host toolchains are the Linux half of PATH: apt owns /usr/local/go, so
  # that directory is host state, not profile state. mkAfter keeps these behind
  # the core sessionPath, which starts with the Nix profile. /usr/local/bin is
  # host state too, so it is declared here rather than in ../core. The CUDA
  # directory follows them from ../workstation.
  home.sessionPath = lib.mkAfter [
    "/usr/local/bin"
    "/usr/local/go/bin"
  ];

  # The host class every Linux output has carried since before the layer split
  # ("remote": a Linux box, not the Mac). It was named FLEET_PROFILE until
  # nix-common-core S04, which collided with install.sh: that script reads
  # FLEET_PROFILE as the profile *name* (macbook, devbox, homelab, fleet), so a
  # Linux login shell handed it "remote". Nothing in the repository reads this
  # variable; the profile name lives in ~/.config/fleet/profile.
  home.sessionVariables.FLEET_HOST_CLASS = "remote";

  # The one browser binary agents launch. cdp.ts tries it before its fixed path
  # list, and the playwright-mcp wrapper passes it as --executable-path.
  home.sessionVariables.CHROME_PATH = "${pkgs.chromium}/bin/chromium";
}
