{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.fleet.mission;
  baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };
  cloud = cfg.bus == "cloud";
  mission = "%h/.local/bin/mission";
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";

  dispatchConfig = pkgs.writeText "mission-dispatch-commander.yaml" ''
    claim: [commander]
    concurrency: 2
    actors:
      commander:
        harness: pi
        cwd: ~/dotfiles
        prompt_file: ${../../pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md}
  '';

  daemon =
    {
      description,
      command,
      path ? null,
      conditions ? [ ],
    }:
    let
      shape =
        if path == null then
          {
            Unit = baoExec.startLimits;
            Service = {
              ExecStart = command;
              Restart = "on-failure";
              RestartSec = 10;
              Environment = [ ];
            };
          }
        else
          baoExec.service { inherit path command; };
    in
    {
      Unit = shape.Unit // {
        Description = description;
        After = [ "network-online.target" ];
        Wants = [ "network-online.target" ];
        ConditionPathExists = [ "%h/.local/bin/mission" ] ++ conditions;
      };
      Service = shape.Service // {
        Type = "simple";
        WorkingDirectory = "%h/dotfiles";
        Environment = [ "PATH=${unitPath}" ] ++ shape.Service.Environment;
        StandardOutput = "journal";
        StandardError = "journal";
      };
      Install.WantedBy = [ "default.target" ];
    };
in
{
  options.fleet.mission = {
    bus = lib.mkOption {
      type = lib.types.enum [
        "local"
        "cloud"
      ];
      default = "local";
      description = ''
        Which bus the lab's mission services use. "local": the lab's own store; the lab runs the
        Slack bridge over Socket Mode (host/homelab/mission-slack) and Cody's dispatcher.
        "cloud": Postgres from shared/mission-cloud; Slack runs on Modal, so the lab runs only
        Cody's dispatcher. docs/mission-slack.md has the switch.
      '';
    };

    dispatchConfig = lib.mkOption {
      type = lib.types.path;
      internal = true;
      readOnly = true;
      default = dispatchConfig;
      description = "The dispatch.yaml Cody's dispatcher runs with (evaluation-only).";
    };
  };

  config.systemd.user.services = {
    mission-dispatch-commander = daemon {
      description = "Mission cold wake for Cody, the commander";
      path = if cloud then "shared/mission-cloud" else null;
      command = "${mission} dispatch --config ${dispatchConfig}";
    };
  }
  // lib.optionalAttrs (!cloud) {
    mission-slack = daemon {
      description = "Mission Slack bridge (Socket Mode): tag @Cody";
      path = "host/homelab/mission-slack";
      command = "${mission} slack run";
      conditions = [ "%h/.config/mission/slack.yaml" ];
    };
  };
}
