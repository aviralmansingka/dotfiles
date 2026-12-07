# The linux layer: what every Linux host carries on top of ../core, whatever it
# is for. A non-NixOS box (genericLinux), the tailscale client, the sops-nix
# identity path, the host toolchain directories, and the Pi agent tree.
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

{
  imports = [
    # The Pi coding agent plus this repository's extensions, prompts and skills.
    # Mac-only stow links on the workstation, profile files on a provisioned
    # host: see the module header for why the file is not in ../core.
    ./pi.nix
  ];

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
    pkgs.google-chrome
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
}
