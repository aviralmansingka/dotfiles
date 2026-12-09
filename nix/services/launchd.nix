{ config, lib, ... }:

let
  jobs = import ./jobs.nix;

  user = config.home.username;
  home = config.home.homeDirectory;

  agentPath = "${home}/.nix-profile/bin:/etc/profiles/per-user/${user}/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin";

  toHome = lib.replaceStrings [ "@home@" ] [ home ];

  script =
    job:
    "exec /usr/bin/env ${lib.escapeShellArgs (
      [ "PATH=${agentPath}" ]
      ++ map (e: "${e.name}=${toHome e.value}") job.environment
      ++ map toHome job.argv
    )}";

  render =
    label: job:
    {
      Label = label;
      ProgramArguments = [
        job.interpreter.darwin
        "-lc"
        (script job)
      ];
      EnvironmentVariables = lib.listToAttrs (
        map (e: lib.nameValuePair e.name (toHome e.value)) job.environment
      ) // {
        PATH = agentPath;
      };
      WorkingDirectory = toHome job.workingDirectory;
      RunAtLoad = true;
      KeepAlive = job.restart.policy == "always";
      ThrottleInterval = job.restart.delaySeconds;
      ProcessType = "Background";
      StandardOutPath = "${home}/Library/Logs/${label}.log";
      StandardErrorPath = "${home}/Library/Logs/${label}.error.log";
    };
in
{
  launchd.agents = lib.mapAttrs' (
    label: job: lib.nameValuePair label {
      enable = true;
      config = render label job;
    }
  ) (lib.filterAttrs (_label: job: job.enable.darwin) jobs);
}
