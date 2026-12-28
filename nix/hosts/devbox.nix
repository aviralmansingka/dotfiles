{ lib, pkgs, ... }:

let
  dispatcher = import ../lib/mission-dispatcher.nix { inherit lib pkgs; };
  dispatcherConfig = dispatcher.config {
    homedOnly = true;
    model = "opengateway/deepseek/deepseek-v4.1-flash-ultrafast";
  };
in
{
  imports = [
    ../services/claude-remote-control.nix
    (import ../services/dotfiles-deploy.nix "devbox")
  ];

  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  fleet.dotfiles.checkout = "/home/aviral/dotfiles";

  fleet.pi.openGatewayKvPath = "shared/opengateway";

  services.rex = {
    enable = true;
    tailscale = {
      enable = true;
      hostname = "devbox-rex";
    };
  };

  systemd.user.services.mission-dispatch-commander = dispatcher.daemon {
    description = "Mission cold wake for the repos and missions whose machine is this one";
    command = "%h/.local/bin/mission dispatch --config ${dispatcherConfig}";
    conditions = [ "%h/.config/mission/remote.env" ];
    after = [ "rex.service" ];
  };

  sops.defaultSopsFile = ../../secrets/devbox.yaml;
  sops.secrets."openbao-approle.json".mode = "0400";
}
