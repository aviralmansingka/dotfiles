{
  lib,
  writeShellApplication,
  curl,
  jq,
  coreutils,
}:

let
  runtimeInputs = [
    curl
    jq
    coreutils
  ];
in
writeShellApplication {
  name = "bao-exec";
  inherit runtimeInputs;
  text =
    builtins.replaceStrings [ "@RUNTIME_PATH@" ] [ (lib.makeBinPath runtimeInputs) ]
      (builtins.readFile ./bao-exec.sh);
}
