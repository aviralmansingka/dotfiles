{
  lib,
  pkgs,
  ...
}:

let
  baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };
  shape = baoExec.service {
    path = "host/homelab/pi-semianalysis-cookie";
    command = "/usr/bin/python3 %h/dotfiles/scripts/semianalysis_sync.py";
  };
in
{
  systemd.user.services.semianalysis-sync = {
    Unit = shape.Unit // {
      Description = "Sync new SemiAnalysis research into the vault";
      After = [
        "network-online.target"
        "sops-nix.service"
      ];
      Wants = [
        "network-online.target"
        "sops-nix.service"
      ];
    };
    Service = shape.Service // {
      Type = "oneshot";
      WorkingDirectory = "%h/vault";
      Environment = [ "PATH=%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin" ]
        ++ shape.Service.Environment;
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ ];
  };

  systemd.user.timers.semianalysis-sync = {
    Unit.Description = "Run the SemiAnalysis vault sync hourly";
    Timer = {
      OnCalendar = "hourly";
      Persistent = true;
      RandomizedDelaySec = 120;
      Unit = "semianalysis-sync.service";
    };
    Install.WantedBy = [ "timers.target" ];
  };
}
