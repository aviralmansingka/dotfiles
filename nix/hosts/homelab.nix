# The homelab: who the profile manages and which secrets file is its own.
# Everything it runs comes from the layers (nix/lib/fleet.nix: core, linux,
# workstation, control-plane).
{ lib, ... }:

{
  home.username = lib.mkDefault "avirus";
  home.homeDirectory = lib.mkDefault "/home/avirus";

  # This host's dotfiles checkout: every dotLink is a live link into it
  # (nix/modules/core/links.nix), so an edit there needs no switch. The path is
  # the vault's (6_missions/dotfiles/repository.md).
  fleet.dotfiles.checkout = "/home/avirus/dotfiles";

  # This host's secrets file. The rule in .sops.yaml carries the admin age key
  # plus this host's SSH-host-key recipient, so `sops.secrets.<name>` in any
  # layer needs only its key name.
  sops.defaultSopsFile = ../../secrets/homelab.yaml;
}
