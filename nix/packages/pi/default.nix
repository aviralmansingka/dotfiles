# The Pi coding agent, from the npm package at one exact version.
#
# `pi` is installed on the Mac with its own installer (`npm install -g
# @earendil-works/pi-coding-agent@latest`, README "Pi agent"), which pins
# nothing and writes a managed tree under `~/.pi/agent/install`. A fleet host
# has no operator to run that installer, so the flake builds the same CLI from
# the registry tarball instead and every host resolves the version the lock
# file names.
#
# `package.json` here is a dependency root, not the agent: it names
# `@earendil-works/pi-coding-agent` at the single version this profile runs, and
# `package-lock.json` is the tree npm resolved for it. Provenance: generated
# once with `npm install --package-lock-only` (npm 11.19.0) at that version, then
# the deps hash came from `nix run nixpkgs#prefetch-npm-deps --
# ./package-lock.json`. Regenerate both together when the version moves: edit
# `package.json`, rerun the two commands, and expect a new `npmDepsHash`.
#
# The package ships pre-bundled (`dist/bundle/cli.js`), so there is no build
# step. Only the runtime tree, node, and a wrapper are installed; the agent's
# extensions, skills and settings are repository files and are wired by
# `nix/modules/remote/pi.nix`, never by this derivation.
{
  lib,
  buildNpmPackage,
  makeWrapper,
  nodejs,
  # The KV path (under `secret/`) holding OPENGATEWAY_API_KEY, read through
  # `bao-exec` (nix/packages/bao-exec) at every start. Empty (the default) means
  # no key: the wrapper runs node directly, so hosts without the secret keep
  # working. `models.json` references the variable by name only.
  baoExecPath ? "",
  # The bao-exec package and the address it uses; both required when
  # baoExecPath is set (nix/modules/remote/pi.nix passes nix/lib/bao-exec.nix's).
  baoExec ? null,
  baoAddr ? "",
}:

assert lib.assertMsg (
  baoExecPath == "" || (baoExec != null && baoAddr != "")
) "pi: baoExecPath needs baoExec and baoAddr";

let
  cli = "lib/node_modules/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js";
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
    if baoExecPath == "" then
      ''
        makeWrapper ${nodejs}/bin/node $out/bin/pi --add-flags "$out/${cli}"
      ''
    else
      # One process reads the Open Gateway key: bao-exec, which logs in with the
      # host's access file, reads the one KV entry, and execs node with the key in
      # node's environment alone. No file on disk holds it and no shell exports it.
      # When OpenBao is down, sealed or refuses, `pi` exits non-zero within 10 s
      # with bao-exec's message (address and cause); it never starts keyless.
      # BAO_EXEC_ADDR, not BAO_ADDR: bao-exec strips it from the child, so pi's
      # shells keep the session's BAO_ADDR (nix/lib/bao-exec.nix, `addr`).
      ''
        makeWrapper ${baoExec}/bin/bao-exec $out/bin/pi \
          --set BAO_EXEC_ADDR ${lib.escapeShellArg baoAddr} \
          --add-flags ${lib.escapeShellArg baoExecPath} \
          --add-flags -- \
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
