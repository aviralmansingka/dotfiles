{ lib, ... }:

{
  imports = [ ../services/claude-remote-control.nix ];

  home.username = lib.mkDefault "avirus";
  home.homeDirectory = lib.mkDefault "/home/avirus";

  fleet.dotfiles.checkout = "/home/avirus/dotfiles";

  fleet.mission.files = "r2";

  sops.defaultSopsFile = ../../secrets/homelab.yaml;

  services.rex = {
    enable = true;
    tailscale = {
      enable = true;
      hostname = "homelab-rex";
    };
  };
}
