{
  lib,
  pkgs,
  ...
}:

let
  baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };

  baoDaemon =
    { path, command, outerPaths ? [ ], unit }:
    let
      shape = baoExec.service { inherit path command outerPaths; };
    in
    lib.recursiveUpdate unit {
      Unit = shape.Unit;
      Service = shape.Service // {
        Environment = (unit.Service.Environment or [ ]) ++ shape.Service.Environment;
      };
    };

  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";

  jobs = import ./jobs.nix;

  toHome = lib.replaceStrings [ "@home@" ] [ "%h" ];

  render =
    job:
    let
      wantedBy = if job.enable.linux == true then [ "default.target" ] else [ ];
    in
    {
      Unit = {
        Description = job.description;
        After = [ "network-online.target" ];
        Wants = [ "network-online.target" ];
      };
      Service = {
        Type = "simple";
        WorkingDirectory = toHome job.workingDirectory;
        Environment = [ "PATH=${unitPath}" ]
          ++ map (e: "${e.name}=${toHome e.value}") job.environment;
        ExecStart = "${job.interpreter.linux} ${lib.concatStringsSep " " (map toHome job.argv)}";
        Restart = job.restart.policy;
        RestartSec = toString job.restart.delaySeconds;
        StandardOutput = "journal";
        StandardError = "journal";
      };
      Install.WantedBy = wantedBy;
    };
in

{
  systemd.user.services = lib.mapAttrs' (
    _label: job: lib.nameValuePair job.name (render job)
  ) jobs // {
    pi-stt-worker = baoDaemon {
      path = "host/homelab/pi-stt-worker";
      outerPaths = [ "host/homelab/pi-stt-tokens" ];
      command = "/bin/bash %h/bin/pi-stt-worker-run";
      unit = {
        Unit = {
          Description = "Pi speech-to-text worker";
          After = [
            "network-online.target"
            "sops-nix.service"
          ];
          Wants = [
            "network-online.target"
            "sops-nix.service"
          ];
        };
        Service = {
          Type = "simple";
          Environment = [ "PATH=${unitPath}" ];
        };
        Install.WantedBy = [ ];
      };
    };

    pi-telegram = baoDaemon {
      path = "host/homelab/pi-telegram";
      outerPaths = [ "host/homelab/pi-stt-client" ];
      command = "%h/.local/share/pi-telegram/.venv/bin/python %h/bin/pi-telegram-daemon.py";
      unit = {
        Unit = {
          Description = "Pi over Telegram daemon";
          After = [
            "network-online.target"
            "sops-nix.service"
          ];
          Wants = [
            "network-online.target"
            "sops-nix.service"
          ];
        };
        Service = {
          Type = "simple";
          WorkingDirectory = "%h/vault";
          TimeoutStopSec = "10";
          Environment = [ "PATH=%h/.nix-profile/bin:%h/.nvm/versions/node/v22.22.3/bin:%h/.local/bin:%h/go/bin:/usr/local/bin:/usr/bin:/bin" ];
        };
        Install.WantedBy = [ ];
      };
    };

    pi-whatsapp = baoDaemon {
      path = "host/homelab/pi-whatsapp";
      command = "%h/.local/share/pi-whatsapp/.venv/bin/python %h/bin/pi-whatsapp-daemon.py";
      unit = {
        Unit = {
          Description = "Pi over WhatsApp daemon";
          After = [
            "network-online.target"
            "whatsapp-bridge.service"
            "sops-nix.service"
          ];
          Wants = [
            "network-online.target"
            "whatsapp-bridge.service"
            "sops-nix.service"
          ];
        };
        Service = {
          Type = "simple";
          WorkingDirectory = "%h/vault";
          Environment = [
            "PATH=%h/.nix-profile/bin:%h/.nvm/versions/node/v22.22.3/bin:%h/.local/bin:%h/go/bin:/usr/local/bin:/usr/bin:/bin"
            "PI_WHATSAPP_PI_BIN=%h/.local/bin/pi"
          ];
        };
        Install.WantedBy = [ ];
      };
    };

    whatsapp-bridge = {
      Unit = {
        Description = "WhatsApp MCP bridge";
        After = [ "network-online.target" ];
        Wants = [ "network-online.target" ];
      };
      Service = {
        Type = "simple";
        WorkingDirectory = "%h/projects/whatsapp-mcp/whatsapp-bridge";
        ExecStart = "%h/projects/whatsapp-mcp/whatsapp-bridge/whatsapp-bridge";
        Restart = "always";
        RestartSec = "5";
        Environment = [ "PATH=%h/.nix-profile/bin:%h/.nvm/versions/node/v22.22.3/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin" ];
      };
      Install.WantedBy = [ ];
    };
  };
}
