{ lib, ... }:

{
  home.username = lib.mkDefault "avirus";
  home.homeDirectory = lib.mkDefault "/home/avirus";

  fleet.dotfiles.checkout = "/home/avirus/dotfiles";

  sops.defaultSopsFile = ../../secrets/homelab.yaml;
}
