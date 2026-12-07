# The control-plane layer: what only the fleet's control plane (the homelab)
# runs. OpenBao, the fleet provisioning stack and its flag, the semianalysis
# sync, the sops secrets those read, and the one switch that starts the Pi
# daemons.
#
# It sits on top of ../workstation: the daemon units are declared there with no
# WantedBy, and this layer only adds the WantedBy. The host's secrets file is
# the host's (nix/hosts/homelab.nix sets sops.defaultSopsFile), so the secrets
# below name only their keys.
{
  config,
  lib,
  ...
}:

let
  cfg = config.fleet.controlPlane;

  # The daemons the switch starts: the three pi-* daemons, the WhatsApp bridge
  # pi-whatsapp talks to, and the vault auto-sync job (nix/services/jobs.nix,
  # `enable.linux = "host"`). dotfiles-auto-sync is not here: it has never been
  # enabled on any host.
  piDaemons = [
    "pi-stt-worker"
    "pi-telegram"
    "pi-whatsapp"
    "whatsapp-bridge"
    "vault-auto-sync"
  ];
in
{
  imports = [
    # The semianalysis sync pair, homelab-only since S01 of the flake work.
    ../../services/homelab.nix
    # The fleet provisioning stack: PostgreSQL, Temporal, and the provision API
    # and worker as user units. The module always declares the options; the flag
    # below decides whether anything is enabled, so a host without Docker
    # carries no failing units.
    ../../services/fleet-provision.nix
    # OpenBao: the server unit, its rendered config, the unseal oneshot, and the
    # snapshot timer. Control-plane only because the preflight in
    # docs/secrets.md proved the lab is the only host with the ports free, the
    # Linger session, and the intent; the module declares its own units, and
    # the two `sops` secrets it reads are declared below.
    ../../services/openbao.nix
  ];

  # The one switch for the daemons. On by default: importing this layer is the
  # decision to be the control plane. Off ships the units exactly as the
  # workstation layer does, with no WantedBy.
  options.fleet.controlPlane.piDaemons.enable = lib.mkOption {
    type = lib.types.bool;
    default = true;
    description = ''
      Start the Pi daemons (${lib.concatStringsSep ", " piDaemons}) at login:
      each gets `Install.WantedBy = [ "default.target" ]`.
    '';
  };

  config = lib.mkMerge [
    {
      # Off: the fleet was torn down and decommissioned in S04 of the
      # fleet-live-validation mission (2026-11-27). The host, its tailnet
      # device, its IAM role, and its per-host OpenBao objects are gone, so
      # nothing needs the stack. The flag stays a flag: the units remain
      # declared, and re-enabling them needs a credential source this file no
      # longer supplies.
      fleet.services.fleetProvision.enable = false;

      # Pi reads OPENGATEWAY_API_KEY through bao-exec, from
      # `secret/data/shared/opengateway` (`pi/.pi/agent/models.json` names the
      # variable, never the value). The host-homelab policy grants that one
      # shared path (`hostSharedReads` in nix/services/openbao.nix). Until the
      # owner writes the KV entry, `pi` on the lab exits 73 (not found) instead
      # of starting.
      fleet.pi.openGatewayKvPath = "shared/opengateway";

      # The three units that used to read a plaintext env file under ~/.config
      # now read a sops-deployed copy. One sops key per file, holding that
      # file's whole text, so the unit contract does not change: systemd still
      # parses KEY=value lines, and the daemons never learn where their
      # environment came from.
      #
      # The key name is the file name, so the deployed path is
      # ~/.config/sops-nix/secrets/<name>; nix/services/default.nix names
      # exactly that path in EnvironmentFile.
      #
      # `mode` is declared rather than inherited: sops-install-secrets writes
      # the file with precisely this mode in `%r/secrets.d/<generation>/<name>`.
      # The ~/.config path is a symlink to that file, so
      # `stat "$(readlink -f ~/.config/sops-nix/secrets/pi-telegram.env)"` is
      # the check that it holds.
      sops.secrets = {
        "pi-stt-worker.env".mode = "0400";
        "pi-telegram.env".mode = "0400";
        "pi-whatsapp.env".mode = "0400";
        # The pi-mcp-adapter's encrypted OAuth store key (Notion and any other
        # OAuth MCP on this host). Headless Linux has no Secret Service, so the
        # adapter's `encrypted-file` backend is the only persistent store; this
        # file is the external secret mechanism the adapter's docs require.
        # Sourced from ~/.zshenv below so every shell — interactive pi sessions
        # and ssh commands alike — carries the key.
        "pi-mcp-oauth.env".mode = "0400";
        # The Open Gateway key's former home. Since S03 of
        # openbao-secret-delivery the Pi wrapper reads the key from OpenBao
        # (`fleet.pi.openGatewayKvPath` above), so nothing reads this file any
        # more. It stays declared until the owner retires it (after C02 and
        # S04); deleting it is not this step's call.
        "pi-opengateway.env".mode = "0400";
        # The two OpenBao keys are custody material, not unit environment:
        # `openbao-init.json` is `bao operator init`'s output (five unseal
        # shares, threshold 3, and the root token), and `openbao-snapshot-token`
        # is the periodic token `openbao-snapshot.service` reads. Neither is
        # read at boot except by `openbao-unseal.service`; see docs/secrets.md,
        # "Runbook 5 — OpenBao on the lab".
        "openbao-init.json".mode = "0400";
        "openbao-snapshot-token".mode = "0400";
      };

      # The fleet provisioning stack's two database passwords. Declared only
      # when the stack is enabled: a missing key then fails activation with a
      # clear message, which beats a unit that starts without its password and
      # restarts in a loop — but the declaration must not fire on a host that
      # runs no stack.
      #
      # Add to secrets/homelab.yaml when enabling (values never enter this repo):
      #   fleet-provision-postgres.env   FLEET_POSTGRES_PASSWORD=<32 alnum chars>
      #   fleet-provision-temporal.env   FLEET_TEMPORAL_DB_PASSWORD=<32 alnum chars>
      #
      # 0400 because each file is read once by an ExecStartPre that copies the
      # value into a 0600 tmpfs file; no container ever reads the sops file
      # itself.
      sops.secrets."fleet-provision-postgres.env" = lib.mkIf config.fleet.services.fleetProvision.enable {
        mode = "0400";
      };
      sops.secrets."fleet-provision-temporal.env" = lib.mkIf config.fleet.services.fleetProvision.enable {
        mode = "0400";
      };

      # Every zsh reads this, interactive or not, so the OAuth store key reaches
      # the environment wherever pi or the adapter CLI runs. The guard keeps a
      # missing deployment from breaking shells on a fresh box.
      programs.zsh.envExtra = ''
        if [ -f "$HOME/.config/sops-nix/secrets/pi-mcp-oauth.env" ]; then
          source "$HOME/.config/sops-nix/secrets/pi-mcp-oauth.env"
        fi
      '';
    }

    (lib.mkIf cfg.piDaemons.enable {
      systemd.user.services = lib.genAttrs piDaemons (_: {
        Install.WantedBy = [ "default.target" ];
      });
    })
  ];
}
