{
  config,
  lib,
  ...
}:

let
  cfg = config.fleet.controlPlane;

  piDaemons = [
    "pi-stt-worker"
    "pi-telegram"
    "pi-whatsapp"
    "whatsapp-bridge"
    "vault-auto-sync"
  ];
in
{
  imports = [
    ../../services/homelab.nix
    ../../services/mission.nix
    ../../services/fleet-provision.nix
    ../../services/openbao.nix
  ];

  options.fleet.controlPlane.piDaemons.enable = lib.mkOption {
    type = lib.types.bool;
    default = true;
    description = ''
      Start the Pi daemons (${lib.concatStringsSep ", " piDaemons}) at login:
      each gets `Install.WantedBy = [ "default.target" ]`.
    '';
  };

  config = lib.mkMerge [
    {
      fleet.services.fleetProvision.enable = false;

      fleet.pi.openGatewayKvPath = "shared/opengateway";

      fleet.pi.mcpOAuthKvPath = "host/homelab/pi-mcp-oauth";

      sops.secrets = {
        "openbao-approle.json".mode = "0400";
        "openbao-init.json".mode = "0400";
        "openbao-snapshot-token".mode = "0400";
      };

    }

    (lib.mkIf cfg.piDaemons.enable {
      systemd.user.services = lib.genAttrs piDaemons (_: {
        Install.WantedBy = [ "default.target" ];
      });
    })
  ];
}
