{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.fleet.mission;
  baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };
  postgres = cfg.bus == "postgres";
  filesInR2 = (cfg.files or "local") == "r2";
  storeEntries = lib.optional (postgres || filesInR2) "shared/mission-cloud";
  directBus = lib.optional filesInR2 "MISSION_BUS=%h/.local/state/mission/bus.db";
  githubRepos = cfg.githubRepos or [ ];
  github = githubRepos != [ ];
  dispatchEntries = storeEntries ++ lib.optional github "shared/mission-github-app" ++ lib.optional (cfg.linear or false) "shared/mission-linear";
  mission = "%h/.local/bin/mission";
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";
  serveListen = "127.0.0.1:7298";
  servePort = 7443;

  backup = pkgs.writeShellApplication {
    name = "mission-backup";
    runtimeInputs = with pkgs; [
      litestream
      rclone
      sqlite
      coreutils
      diffutils
    ];
    text = builtins.readFile ./mission-backup.sh;
  };
  backupUnit =
    {
      description,
      command,
      type ? "simple",
    }:
    let
      unit = daemon {
        inherit description;
        path = "shared/mission-cloud";
        command = "${backup}/bin/mission-backup ${command}";
        conditions = [
          "%h/.config/mission/backup"
          "%h/.local/state/mission/bus.db"
        ];
      };
    in
    unit // { Service = unit.Service // { Type = type; }; };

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
      environment ? [ ],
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
        Environment = [ "PATH=${unitPath}" ] ++ environment ++ shape.Service.Environment;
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
        "postgres"
      ];
      default = "local";
      description = ''
        Where the lab keeps the bus. "local": its own SQLite file. "postgres": PlanetScale and R2,
        with the credentials from shared/mission-cloud. Either way the lab runs the server every
        other device logs in to, the Slack bridge and the dispatcher. docs/mission-deploy.md has
        the move from one to the other.
      '';
    };

    files = lib.mkOption {
      type = lib.types.enum [
        "local"
        "r2"
      ];
      default = "local";
      description = ''
        Where a "local" bus keeps attachments and mission evidence. "local": beside its SQLite file,
        copied to R2 once the backup is on. "r2": in the bucket shared/mission-cloud names, which has
        to exist first; the lab drops its own copies an hour after it last fetched them.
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

    linear = lib.mkOption {
      type = lib.types.bool;
      default = false;
      description = "Give the lab dispatcher's turns a Linear token, from shared/mission-linear.";
    };

    dispatchConfig = lib.mkOption {
      type = lib.types.path;
      internal = true;
      readOnly = true;
      default = dispatchConfig;
      description = "The dispatch.yaml the lab's dispatcher runs with (evaluation-only).";
    };
  };

  config.home.packages = [ backup ];

  config.systemd.user.timers = lib.optionalAttrs (!postgres) {
    mission-backup-files = {
      Unit.Description = "Send the lab bus's attachments and evidence to R2 every five minutes";
      Timer = {
        OnCalendar = "*:0/5";
        Persistent = true;
      };
      Install.WantedBy = [ "timers.target" ];
    };
  };

  config.systemd.user.services = {
    mission-dispatch-commander = daemon {
      description = "Mission cold wake for Cody and the lab's mission crew";
      path = if dispatchEntries == [ ] then null else lib.last dispatchEntries;
      outerPaths = lib.init dispatchEntries;
      command = "${mission} dispatch --config ${dispatchConfig}";
      environment = directBus;
    };

    mission-slack = daemon {
      description = "Mission Slack bridge (Socket Mode): tag @Cody";
      path = "host/homelab/mission-slack";
      outerPaths = storeEntries;
      command = "${mission} slack run";
      environment = directBus;
      conditions = [ "%h/.config/mission/slack.yaml" ];
    };

    mission-serve = daemon {
      description = "The lab's mission bus over HTTP on loopback, for Tailscale Serve; follows GitHub and Linear";
      path = "host/homelab/mission-serve";
      outerPaths = storeEntries ++ [ "host/homelab/mission-tracker" ];
      command = "${mission} serve --listen ${serveListen}";
      environment = directBus;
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
  }
  // lib.optionalAttrs (!postgres) {
    mission-backup = backupUnit {
      description = "Stream the lab's mission bus to R2";
      command = "db";
    };

    mission-backup-files =
      removeAttrs
        (backupUnit {
          description = "Send the lab bus's attachments and evidence to R2";
          command = if filesInR2 then "evict" else "files";
          type = "oneshot";
        })
        [ "Install" ];
  };
}
