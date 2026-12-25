{
  lib,
  writeShellApplication,
  bao-exec,
  baoAddr,
  curl,
  jq,
  coreutils,
}:

let
  mint = writeShellApplication {
    name = "google-workspace-mint";
    runtimeInputs = [
      curl
      jq
      coreutils
    ];
    text = ''
      GOOGLE_TOKEN_URL=https://oauth2.googleapis.com/token
    ''
    + builtins.readFile ./mint.sh;
  };
  runtimeInputs = [
    bao-exec
    mint
    coreutils
  ];
in
writeShellApplication {
  name = "google-workspace-exec";
  inherit runtimeInputs;
  text =
    builtins.replaceStrings
      [ "@ADDR@" "@RUNTIME_PATH@" ]
      [ baoAddr (lib.makeBinPath runtimeInputs) ]
      (builtins.readFile ./google-workspace-exec.sh);
}
