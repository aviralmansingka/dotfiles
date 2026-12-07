# Homelab deltas only. The lab has no libvirt guests today: libvirtd, QEMU and the
# kernel modules stay with apt, and the profile carries only the client package.
# The lab daemons, GPU driver, Docker and k3s stay with apt as well.
{ config, pkgs, lib, ... }:

{
  imports = [
    # The semianalysis sync pair is homelab-only (S01).
    ../../services/homelab.nix
    # The fleet provisioning stack: PostgreSQL, Temporal, and the provision API and
    # worker as user units (S06). The module always declares the options; the flag
    # below decides whether anything is enabled, so a host without Docker carries no
    # failing units.
    ../../services/fleet-provision.nix
    # OpenBao: the server unit, its rendered config, the unseal oneshot, and the
    # snapshot timer. Homelab-only because the preflight in docs/secrets.md
    # proved the lab is the only host with the ports free, the Linger session,
    # and the intent; the module declares its own units, and the two `sops`
    # secrets it reads are declared in this file below, because this is the file
    # that names the secrets file they live in.
    ../../services/openbao.nix
  ];

  # Off: the fleet was torn down and decommissioned in S04 of the
  # fleet-live-validation mission (2026-11-27). The host, its tailnet device, its
  # IAM role, and its per-host OpenBao objects are gone, so nothing needs the stack.
  # The flag stays a flag: the units remain declared, and re-enabling them needs a
  # credential source this file no longer supplies.
  fleet.services.fleetProvision.enable = false;

  # Pi reads OPENGATEWAY_API_KEY through bao-exec, from
  # `secret/data/shared/opengateway` (`pi/.pi/agent/models.json` names the
  # variable, never the value). The host-homelab policy grants that one shared
  # path (`hostSharedReads` in nix/services/openbao.nix). Until the owner writes
  # the KV entry, `pi` on the lab exits 73 (not found) instead of starting.
  fleet.pi.openGatewayKvPath = "shared/opengateway";

  # The pi-mcp-adapter's OAuth store key (S04). The adapter runs inside pi's node
  # process, so pi's wrapper nests a second bao-exec layer for it:
  # `bao-exec host/homelab/pi-mcp-oauth -- bao-exec shared/opengateway -- node …`.
  # It is a host path, not a shared one: shared/opengateway is read by other
  # hosts too (S05), and this key is the lab's alone.
  fleet.pi.mcpOAuthKvPath = "host/homelab/pi-mcp-oauth";

  home.username = lib.mkDefault "avirus";
  home.homeDirectory = lib.mkDefault "/home/avirus";

  # This host's secrets file. The rule in .sops.yaml carries the admin age key
  # plus this host's SSH-host-key recipient, so `sops.secrets.<name>` on any
  # module below needs only its key name.
  sops.defaultSopsFile = ../../../secrets/homelab.yaml;

  # Pending owner deletion (mission openbao-secret-delivery, S04). Every consumer
  # of these five keys reads OpenBao now: the three pi-* units run under bao-exec
  # (nix/services/default.nix), the MCP OAuth key reaches pi through its wrapper
  # (`fleet.pi.mcpOAuthKvPath` above), and the Open Gateway key since S03. No
  # module reads ~/.config/sops-nix/secrets/<name> any more, which
  # scripts/test-sops-secrets.py checks (HOMELAB_PENDING_OWNER_DELETION). The
  # declarations stay until the owner runs `sops unset` on each key, because
  # sops-nix refuses a declared key that is absent and a deployed key that is not
  # declared is simply ignored; the owner drops both in one change.
  sops.secrets = {
    "pi-stt-worker.env".mode = "0400";
    "pi-telegram.env".mode = "0400";
    "pi-whatsapp.env".mode = "0400";
    # The pi-mcp-adapter's encrypted OAuth store key (Notion and any other
    # OAuth MCP on this host). Headless Linux has no Secret Service, so the
    # adapter's `encrypted-file` backend is the only persistent store; this
    # key is the external secret mechanism the adapter's docs require.
    "pi-mcp-oauth.env".mode = "0400";
    "pi-opengateway.env".mode = "0400";
    # The two OpenBao keys are custody material, not unit environment:
    # `openbao-init.json` is `bao operator init`'s output (five unseal shares,
    # threshold 3, and the root token), and `openbao-snapshot-token` is the
    # periodic token `openbao-snapshot.service` reads. Neither is read at boot
    # except by `openbao-unseal.service`; see docs/secrets.md, "Runbook 5 —
    # OpenBao on the lab".
    "openbao-init.json".mode = "0400";
    "openbao-snapshot-token".mode = "0400";
  };

  # The fleet provisioning stack's two database passwords, pending owner deletion
  # like the five above: since S04 the stack reads them from OpenBao
  # (host/homelab/fleet-provision-{postgres,temporal}, through bao-exec), and no
  # unit reads these files. Declared only when the stack is enabled, as before.
  sops.secrets."fleet-provision-postgres.env" = lib.mkIf config.fleet.services.fleetProvision.enable {
    mode = "0400";
  };
  sops.secrets."fleet-provision-temporal.env" = lib.mkIf config.fleet.services.fleetProvision.enable {
    mode = "0400";
  };

  # kubectl, kubernetes-helm and k9s come from ../core now.
  home.packages = with pkgs; [
    # The libvirt client side, kept as a capability. The daemon, QEMU and the
    # kernel modules stay with apt; guest definitions are no longer tracked here.
    libvirt
  ];

  # No shell carries the MCP OAuth store key any more (S04). Pi gets it through
  # its wrapper; an adapter CLI run by hand runs under
  # `bao-exec host/homelab/pi-mcp-oauth -- <command>` (docs/secrets.md).
}
