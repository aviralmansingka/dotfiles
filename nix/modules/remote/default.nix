{
  config,
  pkgs,
  lib,
  ...
}:

{
  imports = [
    ../core
    # The eight user units, owned by the flake (S05).
    ../../services
    # The Pi coding agent plus this repository's extensions, prompts and skills.
    # Mac-only stow links on the workstation, profile files on a provisioned
    # host: see the module header for why the file is not in ../core.
    ./pi.nix
  ];

  # A Linux box decrypts with a user-readable age key file, not with
  # /etc/ssh/ssh_host_ed25519_key. That is the decision S01 left open, settled
  # here (S02): sops-nix's Home Manager module does the decryption in a *user*
  # oneshot unit (`sops-nix.service` runs `sops-install-secrets` as the login
  # user), and the SSH host key is 0600 root:root — sops-install-secrets only
  # *warns* when it cannot read an SSH identity (`Cannot read ssh key ...`) and
  # then fails to decrypt the host's secrets, so `sshKeyPaths` cannot work for
  # a Home-Manager-managed host. Naming a readable key file is the alternative
  # and it is the one this profile takes; the trade is recorded in the S02
  # artifact (a host-local identity in the user's home instead of the root-only
  # host key, in exchange for a switch that actually completes).
  #
  # The path is sops' own default lookup when `SOPS_AGE_KEY_FILE` is unset, so
  # interactive `sops`, `just secrets-edit`, `sops exec-env` and the activation
  # all read one identity on the host. Its content is
  # `ssh-to-age -private-key -i /etc/ssh/ssh_host_ed25519_key`, mode 0400, which
  # keeps the recipient already in .sops.yaml (age17swx…, the lab's host key) —
  # so no recipient changes and nothing has to be rotated in.
  sops.age.keyFile = "${config.home.homeDirectory}/.config/sops/age/keys.txt";

  # Generic Linux support tells Home Manager how to reach the system on a
  # non-NixOS box (XDG dirs such as /usr/local/share, session variables). It
  # names host paths, so it lives in this Linux module rather than in ../core.
  targets.genericLinux.enable = lib.mkDefault true;

  home.packages = [
    pkgs.google-chrome
    pkgs.tailscale
  ];

  # The host toolchains are the Linux half of PATH: apt owns /usr/local/go and
  # the CUDA toolkit, so these directories are host state, not profile state.
  # mkAfter keeps them behind the core sessionPath, which starts with the Nix
  # profile. /usr/local/bin is host state too, so it is declared here rather
  # than in ../core, ahead of the two toolchain directories as before.
  home.sessionPath = lib.mkAfter [
    "/usr/local/bin"
    "/usr/local/go/bin"
    "/usr/local/cuda/bin"
  ];

  home.sessionVariables = {
    FLEET_PROFILE = "remote";
    CUDA_HOME = "/usr/local/cuda";
  };

  home.sessionSearchVariables.LD_LIBRARY_PATH = [ "/usr/local/cuda/lib64" ];
}
