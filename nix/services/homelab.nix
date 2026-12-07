# Homelab-only services. S01 proved these exist on the homelab and not for
# aviral on the devbox: the sync needs ~/vault and an upstream credential that
# only the homelab carries.
#
# The credential is the SemiAnalysis passport cookie. Since S04 of mission
# openbao-secret-delivery it lives in OpenBao at host/homelab/pi-semianalysis-cookie
# (one key, PI_SEMIANALYSIS_COOKIE) and reaches the script through bao-exec,
# instead of the script opening ~/.config/pi-semianalysis-cookie by path.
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
      # sops-nix deploys the access file bao-exec logs in with.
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
      # The script shells out to tools the profile owns.
      Environment = [ "PATH=%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin" ]
        ++ shape.Service.Environment;
      StandardOutput = "journal";
      StandardError = "journal";
    };
    # No [Install]: the timer pulls it. `linked` is its steady state.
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
