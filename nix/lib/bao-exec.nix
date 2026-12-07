# How a consumer reads a secret through `bao-exec` (nix/packages/bao-exec):
# the address, and the systemd shape a unit that does so takes. Mission
# openbao-secret-delivery, S03. The Pi wrapper (nix/modules/remote/pi.nix) uses
# `addr`; S04 moves the pi-* daemons onto `service`.
#
#   baoExec = import ../lib/bao-exec.nix { inherit lib pkgs; };
#   systemd.user.services.pi-telegram = lib.recursiveUpdate
#     (baoExec.service { path = "host/homelab/pi-telegram"; command = "..."; })
#     { Unit.Description = "..."; Install.WantedBy = [ "default.target" ]; };
#
# Pure apart from `pkgs.callPackage`, so scripts/test-bao-exec.sh evaluates
# `service` with a stub package and plain nixpkgs lib, offline.
{ lib, pkgs }:

rec {
  package = pkgs.callPackage ../packages/bao-exec { };

  # The address bao-exec uses on every host, the lab included. Every host role
  # (S02, `openbao-hosts converge`) is bound to that host's tailnet /32 as OpenBao
  # sees it through `tailscale serve`, which forwards the caller's tailnet address
  # in X-Forwarded-For. A login to 127.0.0.1:8200 arrives from 127.0.0.1 with no
  # forwarded header, so the homelab's own role refuses it (400, "source address
  # unauthorized"). So the homelab, too, goes through its own Serve name.
  #
  # It reaches bao-exec as BAO_EXEC_ADDR, not BAO_ADDR: bao-exec prefers it and
  # strips it from the child, so the session's BAO_ADDR (127.0.0.1 on the lab,
  # what the operator `bao` commands use) is what the child still inherits.
  addr = "https://homelab.tail1b3b66.ts.net:8200";

  # Retry shape for a unit whose secret comes from OpenBao. bao-exec fails
  # within 10 s while OpenBao is down or sealed, and the unit retries every
  # `restartSec` seconds for as long as the outage lasts:
  #
  #   - Restart=on-failure: every bao-exec refusal is a non-zero exit;
  #   - RestartSec=10: one login attempt, and one audited read, per 10 s at most;
  #   - StartLimitIntervalSec=300 with StartLimitBurst=40: at RestartSec=10 a unit
  #     starts at most 31 times in 300 s, so the limit never stops the retries
  #     during an outage, but it still stops a unit that loops with no delay
  #     (for example, RestartSec overridden to 0).
  #
  # The two StartLimit* keys belong to [Unit]; the rest to [Service].
  #
  # `outerPaths` (S04): further KV paths the same command needs. Each becomes
  # one more bao-exec layer *outside* `path`, so `path`, the unit's own entry,
  # is read last and wins any name two entries share:
  #
  #   bao-exec OUTER1 -- bao-exec OUTER2 -- bao-exec PATH -- COMMAND
  #
  # The outer layer hands an inner bao-exec its address, access-file path and
  # deadline (nix/packages/bao-exec/bao-exec.sh, "Nesting"), so the chain keeps
  # one 9 s budget, and the command sees every layer's keys and no BAO_EXEC_*.
  startLimits = {
    StartLimitIntervalSec = 300;
    StartLimitBurst = 40;
  };

  service =
    {
      path,
      command,
      outerPaths ? [ ],
      restartSec ? 10,
      credentialFile ? null,
    }:
    let
      bin = "${package}/bin/bao-exec";
      # The same pattern bao-exec enforces at run time, so a bad path fails the
      # evaluation instead of a unit start.
      checked =
        p:
        assert lib.assertMsg (
          builtins.match "[A-Za-z0-9_][A-Za-z0-9_.-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)*" p != null
          && !lib.hasInfix ".." p
        ) "bao-exec.service: '${p}' is not a KV path like host/homelab/pi-telegram";
        p;
      layers = map checked (outerPaths ++ [ path ]);
    in
    {
      Unit = startLimits;
      Service = {
        ExecStart = builtins.concatStringsSep " " (map (p: "${bin} ${p} --") layers) + " ${command}";
        Restart = "on-failure";
        RestartSec = restartSec;
        Environment = [
          "BAO_EXEC_ADDR=${addr}"
        ]
        ++ lib.optional (credentialFile != null) "BAO_EXEC_CREDENTIAL_FILE=${credentialFile}";
      };
    };
}
