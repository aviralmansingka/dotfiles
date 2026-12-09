{ lib, ... }:

{
  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  fleet.dotfiles.checkout = "/home/aviral/dotfiles";

  fleet.pi.openGatewayKvPath = "shared/opengateway";

  sops.defaultSopsFile = ../../secrets/devbox.yaml;
  sops.secrets."openbao-approle.json".mode = "0400";
}
