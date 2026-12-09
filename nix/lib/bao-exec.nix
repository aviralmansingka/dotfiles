{ lib, pkgs }:

rec {
  package = pkgs.callPackage ../packages/bao-exec { };

  addr = "https://homelab.tail1b3b66.ts.net:8200";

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
