{
  lib,
  buildNpmPackage,
  makeWrapper,
  nodejs,
  baoExecPaths ? [ ],
  baoExec ? null,
  baoAddr ? "",
  localEnvFile ? "",
}:

assert lib.assertMsg (
  baoExecPaths == [ ] || (baoExec != null && baoAddr != "")
) "pi: baoExecPaths needs baoExec and baoAddr";
assert lib.assertMsg (
  baoExecPaths == [ ] || localEnvFile == ""
) "pi: baoExecPaths and localEnvFile are exclusive";

let
  cli = "lib/node_modules/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js";
  envFile = "$HOME/${localEnvFile}";
  loadLocalKey =
    "if [ -z \"\${OPENGATEWAY_API_KEY:-}\" ] && [ -r \"${envFile}\" ]; then "
    + "OPENGATEWAY_API_KEY=\"$( . \"${envFile}\" >/dev/null 2>&1; printf '%s' \"\${OPENGATEWAY_API_KEY:-}\")\"; "
    + "if [ -n \"$OPENGATEWAY_API_KEY\" ]; then export OPENGATEWAY_API_KEY; else unset OPENGATEWAY_API_KEY; fi; fi";
  innerLayers = lib.concatMapStrings (p: " --add-flags ${baoExec}/bin/bao-exec --add-flags ${lib.escapeShellArg p} --add-flags --") (lib.drop 1 baoExecPaths);
in

buildNpmPackage rec {
  pname = "pi-coding-agent";
  version = "1.12.0";

  src = ./.;

  npmDepsHash = "sha256-NtyyV76sW9r+SwtQ0UsTM6OGGSBDhx8FT31GExZ5V4s=";

  dontNpmBuild = true;

  nativeBuildInputs = [ makeWrapper ];

  installPhase = ''
    runHook preInstall

    # Copying `node_modules` keeps npm's own layout: every `.bin` entry is a
    # relative symlink, and `@earendil-works/pi-coding-agent/dist/bundle/cli.js`
    # stays where its imports expect it.
    mkdir -p $out/lib/node_modules/pi
    cp -r node_modules $out/lib/node_modules/pi/node_modules

    mkdir -p $out/bin
  ''
  + (
    if baoExecPaths == [ ] then
      ''
        makeWrapper ${nodejs}/bin/node $out/bin/pi --add-flags "--import ${./withhold-key.mjs}" --add-flags "$out/${cli}"${
          lib.optionalString (localEnvFile != "") " --run ${lib.escapeShellArg loadLocalKey}"
        }
      ''
    else
      ''
        makeWrapper ${baoExec}/bin/bao-exec $out/bin/pi \
          --set BAO_EXEC_ADDR ${lib.escapeShellArg baoAddr} \
          --add-flags ${lib.escapeShellArg (builtins.head baoExecPaths)} \
          --add-flags -- ${innerLayers} \
          --add-flags ${nodejs}/bin/node \
          --add-flags "--import ${./withhold-key.mjs}" \
          --add-flags "$out/${cli}"
      ''
  )
  + ''

    runHook postInstall
  '';

  meta = {
    description = "Coding agent CLI with read, bash, edit, write tools and session management";
    homepage = "https://pi.dev/";
    license = lib.licenses.mit;
    mainProgram = "pi";
  };
}
