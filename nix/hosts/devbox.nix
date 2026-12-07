# The devbox: who the profile manages. Everything it carries comes from the
# layers (nix/lib/fleet.nix: core, linux, workstation); it is not the control
# plane, so its user units ship with no WantedBy.
{ lib, ... }:

{
  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  # No sops file: no layer this host imports declares a secret, and .sops.yaml
  # has no rule for a devbox file. When the devbox needs one, add
  # secrets/devbox.yaml with its own creation rule and set
  # `sops.defaultSopsFile = ../../secrets/devbox.yaml;` here.
}
