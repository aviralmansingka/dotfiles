# The Pi coding agent, from the npm package at one exact version.
#
# Every output installs this build, the Mac included (nix/modules/core/pi.nix):
# Pi's own installer (`npm install -g @earendil-works/pi-coding-agent@latest`)
# pins nothing, so the flake builds the CLI from the registry tarball instead
# and every host resolves the version the lock file names.
#
# `package.json` here is a dependency root, not the agent: it names
# `@earendil-works/pi-coding-agent` at the single version this profile runs, and
# `package-lock.json` is the tree npm resolved for it. Provenance: generated
# once with `npm install --package-lock-only` (npm 11.19.0) at that version, then
# the deps hash came from `nix run nixpkgs#prefetch-npm-deps --
# ./package-lock.json`. `just pi-bump VERSION` (scripts/pi-bump) regenerates
# package.json, package-lock.json, `version` and `npmDepsHash` together.
#
# The package ships pre-bundled (`dist/bundle/cli.js`), so there is no build
# step. Only the runtime tree, node, and a wrapper are installed; the agent's
# extensions, skills and settings are repository files and are wired by
# `nix/modules/core/pi.nix`, never by this derivation.
{
  lib,
  buildNpmPackage,
  makeWrapper,
  nodejs,
  # The KV paths (under `secret/`) whose keys node gets, read through `bao-exec`
  # (nix/packages/bao-exec) at every start, one nested layer per path, the last
  # path innermost: `bao-exec P1 -- bao-exec P2 -- node cli.js`. On the lab that
  # is the MCP adapter's OAuth store key, then OPENGATEWAY_API_KEY. Empty (the
  # default) means no key: the wrapper runs node directly, so hosts without the
  # secrets keep working. `models.json` references the variable by name only.
  baoExecPaths ? [ ],
  # The bao-exec package and the address it uses; both required when
  # baoExecPaths is not empty (nix/modules/core/pi.nix passes nix/lib/bao-exec.nix's).
  baoExec ? null,
  baoAddr ? "",
  # A personal machine that keeps its own secrets (the Mac): a file under $HOME,
  # sourced in a subshell at every start, from which only OPENGATEWAY_API_KEY is
  # taken into node's environment (unless the caller already has one). No other
  # variable of the file reaches pi, and nothing is read from OpenBao.
  # Exclusive with baoExecPaths; empty means none.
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
  # Every layer after the first is the bao-exec binary again: the outer layer
  # recognises it by name and hands it the address, the access-file path and the
  # shared deadline, so the chain needs BAO_EXEC_ADDR set once, here.
  envFile = "$HOME/${localEnvFile}";
  loadLocalKey =
    "if [ -z \"\${OPENGATEWAY_API_KEY:-}\" ] && [ -r \"${envFile}\" ]; then "
    + "OPENGATEWAY_API_KEY=\"$( . \"${envFile}\" >/dev/null 2>&1; printf '%s' \"\${OPENGATEWAY_API_KEY:-}\")\"; "
    + "if [ -n \"$OPENGATEWAY_API_KEY\" ]; then export OPENGATEWAY_API_KEY; else unset OPENGATEWAY_API_KEY; fi; fi";
  innerLayers = lib.concatMapStrings (p: " --add-flags ${baoExec}/bin/bao-exec --add-flags ${lib.escapeShellArg p} --add-flags --") (lib.drop 1 baoExecPaths);
in

buildNpmPackage rec {
  pname = "pi-coding-agent";
  version = "1.7.0";

  # `package.json` + `package-lock.json`, nothing else.
  src = ./.;

  npmDepsHash = "sha256-eX+bjJaBLJNCfcNNXtmcnEHefdCJAxKQdf+10OP0Jrw=";

  # No `build` script exists in the dependency root and the CLI arrives
  # compiled, so npm ci is the whole build.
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
        makeWrapper ${nodejs}/bin/node $out/bin/pi --add-flags "$out/${cli}"${
          lib.optionalString (localEnvFile != "") " --run ${lib.escapeShellArg loadLocalKey}"
        }
      ''
    else
      # bao-exec reads the keys: each layer logs in with the host's access file,
      # reads its one KV entry, and execs the next layer, the last one node, with
      # the keys in node's environment alone. No file on disk holds them and no
      # shell exports them. When OpenBao is down, sealed or refuses, `pi` exits
      # non-zero within 10 s with bao-exec's message (address and cause); the
      # layers share one budget, and pi never starts keyless.
      # BAO_EXEC_ADDR, not BAO_ADDR: bao-exec strips it from the child, so pi's
      # shells keep the session's BAO_ADDR (nix/lib/bao-exec.nix, `addr`).
      ''
        makeWrapper ${baoExec}/bin/bao-exec $out/bin/pi \
          --set BAO_EXEC_ADDR ${lib.escapeShellArg baoAddr} \
          --add-flags ${lib.escapeShellArg (builtins.head baoExecPaths)} \
          --add-flags -- ${innerLayers} \
          --add-flags ${nodejs}/bin/node \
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
