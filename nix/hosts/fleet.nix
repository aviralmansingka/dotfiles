# The fleet output: who the profile manages. Everything it carries comes from
# the layers (nix/lib/fleet.nix: core, linux, fleet). A provisioned host is a
# vanilla Ubuntu 24.04 image, and its login user is the image default, so the
# profile manages that same user and the switch needs no user change.
{ lib, ... }:

{
  home.username = lib.mkDefault "ubuntu";
  home.homeDirectory = lib.mkDefault "/home/ubuntu";

  # No checkout: a provisioned host switches from a pinned flake revision, so
  # `fleet.dotfiles.checkout` stays null and every dotLink is a store copy at
  # that revision (nix/modules/core/links.nix).

  # No sops file: Rex needs no secret, and the host's own tailscaled is joined
  # once by the enrollment step that hands it the tailnet, so no auth key is
  # stored in the profile. A fleet host's credentials come from OpenBao
  # (ops/provision's per-host bundles), never from a sops file in this repo.
}
