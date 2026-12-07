# The devbox: who the profile manages. Everything it carries comes from the
# layers (nix/lib/fleet.nix: core, linux, workstation); it is not the control
# plane, so its user units ship with no WantedBy.
{ lib, ... }:

{
  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  # This host's dotfiles checkout: every dotLink is a live link into it
  # (nix/modules/core/links.nix), so an edit there needs no switch. The vault's
  # repository note (6_missions/dotfiles/repository.md) lists the macbook and
  # the homelab only; this is ~/dotfiles under the devbox's home.
  fleet.dotfiles.checkout = "/home/aviral/dotfiles";

  # Pi reads OPENGATEWAY_API_KEY from OpenBao through bao-exec (mission
  # openbao-secret-delivery, S05). It fails closed until this host has its
  # OpenBao access file (see the S05 runbook).
  fleet.pi.openGatewayKvPath = "shared/opengateway";

  # No sops file: no layer this host imports declares a secret, and .sops.yaml
  # has no rule for a devbox file. When the devbox needs one, add
  # secrets/devbox.yaml with its own creation rule and set
  # `sops.defaultSopsFile = ../../secrets/devbox.yaml;` here.
}
