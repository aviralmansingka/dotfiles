{
  config,
  lib,
  pkgs,
  rexFlake,
  ...
}:

let
  listenPort = 7297;
  listenAddress = "127.0.0.1:${toString listenPort}";

  servePort = 443;

  tailscaleCommand = args:
    pkgs.writeShellScript "rex-serve" ''
      cli=/usr/bin/tailscale
      [ -x "$cli" ] || cli=${pkgs.tailscale}/bin/tailscale
      exec "$cli" ${lib.escapeShellArgs args}
    '';
  tailscaleServeStop = tailscaleCommand [
    "serve"
    "--https=${toString servePort}"
    "off"
  ];
  tailscaleServeStart = pkgs.writeShellScript "rex-serve-start" ''
    cli=/usr/bin/tailscale
    [ -x "$cli" ] || cli=${pkgs.tailscale}/bin/tailscale
    "$cli" wait
    exec "$cli" ${lib.escapeShellArgs [
      "serve"
      "--bg"
      "--https=${toString servePort}"
      "http://${listenAddress}"
    ]}
  '';
in
{
  imports = [
    rexFlake.homeManagerModules.default
  ];

  options.fleet.rex = lib.mkOption {
    internal = true;
    readOnly = true;
    type = lib.types.attrsOf lib.types.anything;
    default = {
      inherit listenAddress servePort;
      serveStart = tailscaleServeStart;
      serveStop = tailscaleServeStop;
    };
    description = "The fleet layer's Rex listener, Serve port and serve scripts (evaluation-only).";
  };

  config = {
    programs.rex.enable = true;
    programs.ssh.enable = true;

    fleet.pi.openGatewayKvPath = "shared/opengateway";

    services.rex = {
      enable = true;
      tailscale.enable = false;
      extraListen = [ listenAddress ];
      allowAnonymous = true;
    };

    systemd.user.services.rex-serve = {
      Unit = {
        Description = "Publish this host's Rex server through Tailscale Serve";
        After = [
          "network-online.target"
          "rex.service"
        ];
        Wants = [ "network-online.target" ];
      };
      Service = {
        Type = "oneshot";
        RemainAfterExit = true;
        ExecStart = tailscaleServeStart;
        ExecStop = "-${tailscaleServeStop}";
        Restart = "on-failure";
        RestartSec = 5;
      };
      Install.WantedBy = [ "default.target" ];
    };

    home.activation.rexLinger = lib.mkIf pkgs.stdenv.hostPlatform.isLinux (
      lib.hm.dag.entryAfter [ "writeBoundary" ] ''
        if [ ! -e /var/lib/systemd/linger/${config.home.username} ]; then
          run ${pkgs.systemd}/bin/loginctl enable-linger ${config.home.username} 2>/dev/null \
            || echo "rex: loginctl enable-linger ${config.home.username} failed; the Rex service stops when the last session closes" >&2
        fi
      ''
    );
  };
}
