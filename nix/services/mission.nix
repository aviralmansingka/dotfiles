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
  githubRepos = cfg.githubRepos or [ ];
  github = githubRepos != [ ];
  dispatchEntries = lib.optional cloud "shared/mission-cloud" ++ lib.optional github "shared/mission-github-app";
  mission = "%h/.local/bin/mission";
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";
  serveListen = "127.0.0.1:7298";
  servePort = 7443;

  dispatchConfig = pkgs.writeText "mission-dispatch-commander.yaml" (
    ''
      claim: [commander, "captain-*", "trooper-*", "scout-*", "judge-*"]
      concurrency: 2
      actors:
        commander:
          harness: pi
          cwd: ~/dotfiles
          prompt_file: ${../../pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md}
    ''
    + lib.optionalString github ''
      github:
        repos: [${lib.concatStringsSep ", " githubRepos}]
    ''
  );

  daemon =
    {
      description,
      command,
      path ? null,
      outerPaths ? [ ],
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
          baoExec.service { inherit path command outerPaths; };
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
        Slack bridge over Socket Mode (host/homelab/mission-slack) and the dispatcher for Cody
        and the crew. "cloud": Postgres from shared/mission-cloud; Slack runs on Modal, so the
        lab runs only that dispatcher. docs/mission-slack.md has the switch.
      '';
    };

    githubRepos = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = [ ];
      example = [
        "dotfiles"
        "vault"
      ];
      description = ''
        Repos the lab dispatcher's turns get a GitHub App installation token for. Non-empty
        wraps the dispatcher in bao-exec shared/mission-github-app (docs/mission-deploy.md).
      '';
    };

    dispatchConfig = lib.mkOption {
      type = lib.types.path;
      internal = true;
      readOnly = true;
      default = dispatchConfig;
      description = "The dispatch.yaml the lab's dispatcher runs with (evaluation-only).";
    };
  };

  config.systemd.user.services = {
    mission-dispatch-commander = daemon {
      description = "Mission cold wake for Cody and the lab's mission crew";
      path = if dispatchEntries == [ ] then null else lib.last dispatchEntries;
      outerPaths = lib.init dispatchEntries;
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

    mission-serve = daemon {
      description = "The lab's mission bus over HTTP on loopback, for Tailscale Serve";
      path = "host/homelab/mission-serve";
      command = "${mission} serve --listen ${serveListen}";
    };

    mission-serve-tailnet = {
      Unit = {
        Description = "Publish the lab's mission bus on the tailnet through Tailscale Serve";
        After = [
          "network-online.target"
          "mission-serve.service"
        ];
        Wants = [ "network-online.target" ];
      };
      Service = {
        Type = "oneshot";
        RemainAfterExit = true;
        ExecStart = "/bin/sh -c 'tailscale wait && exec tailscale serve --bg --https=${toString servePort} http://${serveListen}'";
        ExecStop = "-/bin/sh -c 'exec tailscale serve --https=${toString servePort} off'";
        Restart = "on-failure";
        RestartSec = 5;
        Environment = [ "PATH=${unitPath}" ];
        StandardOutput = "journal";
        StandardError = "journal";
      };
      Install.WantedBy = [ "default.target" ];
    };
  };
}
