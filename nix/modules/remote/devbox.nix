{ lib, ... }:

{
  fleet.services.enableUnits = false;

  # Pi reads OPENGATEWAY_API_KEY from OpenBao through bao-exec (openbao-secret-delivery S05).
  fleet.pi.openGatewayKvPath = "shared/opengateway";

  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  # aws, terraform, gcloud, kubectl, helm and k9s all come from ../core now, so
  # the devbox keeps no package list of its own.
}
