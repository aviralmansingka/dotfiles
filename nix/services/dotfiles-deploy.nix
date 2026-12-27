role:
{
  lib,
  pkgs,
  ...
}:

let
  script = pkgs.writeShellScript "dotfiles-deploy" (builtins.readFile ../../scripts/deploy);
  unitPath = "/nix/var/nix/profiles/default/bin:%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";
  environment = [
    "PATH=${unitPath}"
    "DEPLOY_ROLE=${role}"
  ]
  ++ lib.optional (role == "homelab") "BAO_ADDR=http://127.0.0.1:8200";
in
{
  systemd.user.services.dotfiles-deploy = {
    Unit = {
      Description = "Deploy the newest green dotfiles commit on main";
      After = [ "network-online.target" ];
      Wants = [ "network-online.target" ];
      X-SwitchMethod = "keep-old";
      StartLimitIntervalSec = 0;
    };
    Service = {
      Type = "oneshot";
      ExecStart = script;
      TimeoutStartSec = "infinity";
      Environment = environment;
      StandardOutput = "journal";
      StandardError = "journal";
    };
  };

  systemd.user.timers.dotfiles-deploy = {
    Unit.Description = "Run the dotfiles deploy every two minutes";
    Timer = {
      OnCalendar = "*:0/2";
      Unit = "dotfiles-deploy.service";
    };
    Install.WantedBy = [ "timers.target" ];
  };
}
