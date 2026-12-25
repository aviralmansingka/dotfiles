{ lib, pkgs }:

let
  baoExec = import ./bao-exec.nix { inherit lib pkgs; };
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";
in
{
  inherit unitPath;

  config =
    {
      githubRepos ? [ ],
      linearTeams ? [ ],
      homedOnly ? false,
      model ? null,
    }:
    pkgs.writeText "mission-dispatch-commander.yaml" (
      ''
        claim: [commander, "captain-*", "trooper-*", "scout-*", "judge-*"]
      ''
      + lib.optionalString homedOnly ''
        homed_only: true
      ''
      + lib.optionalString (model != null) ''
        model: ${model}
      ''
      + ''
        concurrency: 2
        actors:
          commander:
            harness: pi
            cwd: ~/dotfiles
            prompt_file: ${../../pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md}
      ''
      + lib.optionalString (githubRepos != [ ]) ''
        github:
          repos: [${lib.concatStringsSep ", " githubRepos}]
      ''
      + lib.optionalString (linearTeams != [ ]) ''
        linear:
          teams: [${lib.concatStringsSep ", " linearTeams}]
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
      after ? [ ],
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
        After = [ "network-online.target" ] ++ after;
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
}
