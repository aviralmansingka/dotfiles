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
  fleet.dotLinks =
    dotLink ".config/rex/init.lua" "rex/.config/rex/init.lua"
    // dotLink ".config/rex/missions.lua" "rex/.config/rex/missions.lua"
    // dotLink ".config/rex/notes.lua" "rex/.config/rex/notes.lua"
    // dotLink ".config/rex/notify-ntfy.lua" "rex/.config/rex/notify-ntfy.lua"
    // dotLink ".config/rex/review.lua" "rex/.config/rex/review.lua"
    // dotLink ".config/rex/tools.lua" "rex/.config/rex/tools.lua"
    // dotLink ".config/rex/plugins" "rex/.config/rex/plugins";

  sops.age.keyFile = "${config.home.homeDirectory}/.config/sops/age/keys.txt";

  targets.genericLinux.enable = lib.mkDefault true;

  home.packages = [
    pkgs.chromium
    pkgs.tailscale
  ];

  home.sessionPath = lib.mkAfter [
    "/usr/local/bin"
    "/usr/local/go/bin"
  ];

  home.sessionVariables.FLEET_HOST_CLASS = "remote";

  home.sessionVariables.CHROME_PATH = "${pkgs.chromium}/bin/chromium";
}
