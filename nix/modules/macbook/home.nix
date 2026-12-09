{ pkgs, config, lib, ... }:

let
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink;
in
{
  imports = [
    ../core
    ../../services/launchd.nix
  ];

  home.username = "aviral";
  home.homeDirectory = "/Users/aviral";

  fleet.dotfiles.checkout = "/Users/aviral/dotfiles";

  fleet.dotLinks =
    dotLink ".config/ghostty/config" "ghostty/.config/ghostty/config"
    // dotLink ".aerospace.toml" "aerospace/.aerospace.toml";

  home.packages = with pkgs; [
    bun
    age
    age-plugin-se
  ];

  home.sessionVariables = {
    BUN_INSTALL = "/Users/aviral/.bun";
    CHROME_PATH = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
  };

  home.sessionPath = lib.mkAfter [ "/usr/local/bin" ];

  sops.age.keyFile = "${config.home.homeDirectory}/.config/sops/age/keys.txt";

  fleet.pi.localEnvFile = ".env";
}
