# The control-plane layer: what only the fleet's control plane (the homelab)
# runs. OpenBao, the fleet provisioning stack and its flag, the semianalysis
# sync, the OpenBao bootstrap secrets, and the one switch that starts the Pi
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

      # The pi-mcp-adapter's OAuth store key (S04). The adapter runs inside
      # pi's node process, so pi's wrapper nests a second bao-exec layer for it:
      # `bao-exec host/homelab/pi-mcp-oauth -- bao-exec shared/opengateway -- node …`.
      # It is a host path, not a shared one: shared/opengateway is read by
      # other hosts too (S05), and this key is the lab's alone.
      fleet.pi.mcpOAuthKvPath = "host/homelab/pi-mcp-oauth";

      # sops holds only the OpenBao bootstrap on this host. Every other secret
      # is in OpenBao KV and reaches its consumer through bao-exec.
      sops.secrets = {
        # The host's OpenBao AppRole access file, minted by `just bao-rotate homelab`;
        # bao-exec reads it to fetch every daemon's env from KV.
        "openbao-approle.json".mode = "0400";
        # `openbao-init.json` is `bao operator init`'s output (five unseal
        # shares, threshold 3, and the root token), and `openbao-snapshot-token`
        # is the periodic token `openbao-snapshot.service` reads; see
        # docs/secrets.md, "Runbook 5 — OpenBao on the lab".
        "openbao-init.json".mode = "0400";
        "openbao-snapshot-token".mode = "0400";
      };

      # No shell carries the MCP OAuth store key any more (S04). Pi gets it
      # through its wrapper; an adapter CLI run by hand runs under
      # `bao-exec host/homelab/pi-mcp-oauth -- <command>` (docs/secrets.md).
    }

    (lib.mkIf cfg.piDaemons.enable {
      systemd.user.services = lib.genAttrs piDaemons (_: {
        Install.WantedBy = [ "default.target" ];
      });
    })
  ];
}
