# The Linux renderer for the user units, owned by the flake instead of stow.
#
# Two of these units are folds of nix/services/jobs.nix, the shared job
# declaration the Mac's launchd renderer (nix/services/launchd.nix) reads too.
# The four remaining units (the pi-* daemons and the WhatsApp bridge) are
# Linux-only and stay declared here. Rendering the shared jobs from that file
# must not change a single byte of what this module emitted before — `nix eval`
# of `systemd.user.services` diffs empty, and that is the safety net for the
# port to one declaration.
#
# S05 moved the eight units out of `systemd/.config/systemd/user` (a stow
# package) into this module; S06 split them: the six that run for aviral on
# both Linux hosts stay here, and the semianalysis-sync pair moved to
# homelab.nix (S01 proved the devbox has neither). Home Manager writes each unit into the store and
# symlinks it under `~/.config/systemd/user`, so a unit file resolves from
# /nix/store, and the enablement symlinks under `default.target.wants` /
# `timers.target.wants` point through that symlink. Home Manager reloads the
# user daemon whenever a unit changes, so no manual `daemon-reload` is needed
# after a switch.
#
# State policy, preserved from before the move (verified in the S04/S05
# artifacts):
#   enabled + active   pi-stt-worker, pi-telegram, pi-whatsapp, vault-auto-sync,
#                      whatsapp-bridge (homelab only: the control-plane layer
#                      enables them; elsewhere they are unenabled files)
#   linked, inactive   dotfiles-auto-sync (no [Install] enablement; it was never
#                      started and the journal has no record of it — kept as-is)
#   homelab only       semianalysis-sync.service + .timer (nix/services/homelab.nix,
#                      imported by nix/modules/control-plane)
#
# The launchers under `~/bin` are dotLinks of pi/bin (nix/modules/core/pi.nix);
# the unit files move to the flake. The three pi-* daemons read their environment from OpenBao (mission
# openbao-secret-delivery, S04): each ExecStart is `bao-exec host/homelab/<name>
# -- <launcher>`, rendered by nix/lib/bao-exec.nix's `service`, so the values
# reach the daemon's environment alone and no file under ~/.config holds them.
# Before S04 they were sops-deployed EnvironmentFiles, and before that plaintext
# files under ~/.config. The KV layout is the table in docs/secrets.md.
#
# `sops-nix.service` stays in After/Wants: it deploys the host access file
# (`openbao-approle.json`) bao-exec logs in with. The old env-file keys stay
# declared in nix/modules/control-plane/default.nix until the owner deletes them.
{
  lib,
  pkgs,
  ...
}:

let
  baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };

  # A daemon whose environment comes from OpenBao: the helper's ExecStart,
  # restart and start-limit settings, merged under the unit's own fields.
  # `outerPaths` adds entries the daemon needs beyond its own (the helper reads
  # its own path last, so its own values win a shared name).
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

  # Every unit gets the profile on PATH first. Without it a unit sees only
  # /usr/local/bin:/usr/bin:/bin, so `git` and anything else the profile owns
  # would silently fall back to the apt copy. This is what makes retiring the
  # apt copies safe.
  unitPath = "%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin";

  # The two auto-sync jobs, declared once in nix/services/jobs.nix.
  jobs = import ./jobs.nix;

  # @home@ is the shared placeholder for the user's home; systemd spells it %h.
  toHome = lib.replaceStrings [ "@home@" ] [ "%h" ];

  # The systemd half of a job record. `enable.linux` is three-valued: `true`
  # pins a WantedBy here, `false` and "host" render none. "host" leaves the
  # decision to the control-plane layer's switch
  # (`fleet.controlPlane.piDaemons.enable`, nix/modules/control-plane), which
  # adds the WantedBy on the host that runs the job.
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
        # PATH first, then the job's own variables in declared order.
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
  # Enablement is not this file's: every unit below ships with no WantedBy.
  # The homelab runs the daemons because the control-plane layer's one switch
  # (`fleet.controlPlane.piDaemons.enable`, nix/modules/control-plane) adds
  # `default.target` to them; aviral@devbox carries the same unit files but has
  # none of their runtime state (no env files, no vault, no venvs — S01/S06),
  # so it imports no control-plane layer and its copies stay unenabled files.
  systemd.user.services = lib.mapAttrs' (
    _label: job: lib.nameValuePair job.name (render job)
  ) jobs // {
    # The STT worker reads two entries: its settings (PI_STT_HOST, _PORT,
    # _MODEL, ...) and, outside them, its client tokens. PI_STT_TOKENS holds what
    # ~/.config/pi-stt-tokens used to (`client:token` lines); the worker reads
    # it from the environment (pi/bin/pi-stt-worker.py).
    pi-stt-worker = baoDaemon {
      path = "host/homelab/pi-stt-worker";
      outerPaths = [ "host/homelab/pi-stt-tokens" ];
      command = "/bin/bash %h/bin/pi-stt-worker-run";
      unit = {
        Unit = {
          Description = "Pi speech-to-text worker";
          After = [
            "network-online.target"
            # sops-nix deploys the access file bao-exec logs in with.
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

    # The Telegram daemon reads its own entry and, outside it, the STT client's
    # (PI_STT_URL, PI_STT_TOKEN, ...): the daemon runs pi/bin/pi-stt-client.py as
    # its voice-transcription command, and the client reads those variables from
    # the environment it inherits. Its own entry is read last, so a name both
    # define keeps the daemon's own value, as before.
    pi-telegram = baoDaemon {
      path = "host/homelab/pi-telegram";
      outerPaths = [ "host/homelab/pi-stt-client" ];
      # Explicit interpreter: the venv carries the daemon's only third-party
      # dependency (Telethon); see the venv decision in the S05 artifact.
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
      # The daemon's only third-party dependency (cryptography) lives in a
      # uv venv, same method as the other two daemons; system python is
      # PEP 668-managed. The venv is host state, documented in the S05
      # artifact; a missing venv fails this line instead of crashing later.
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
            # The daemon hard-codes ~/.nvm/versions/node/v22.22.3/bin/pi as its
            # default pi binary, but nvm no longer carries a global `pi`; the
            # live one is ~/.local/bin/pi (symlink into ~/.pi/agent/bin). The
            # daemon's own override variable points it at the real binary.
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
