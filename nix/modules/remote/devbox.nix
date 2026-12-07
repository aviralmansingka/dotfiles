{ lib, ... }:

{
  fleet.services.enableUnits = false;

  home.username = lib.mkDefault "aviral";
  home.homeDirectory = lib.mkDefault "/home/aviral";

  # aws, terraform, gcloud, kubectl, helm and k9s all come from ../core now, so
  # the devbox keeps no package list of its own.
}
