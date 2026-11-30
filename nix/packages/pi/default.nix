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
  # Absolute path of a sops-nix env file holding OPENGATEWAY_API_KEY. Empty (the
  # default) means no key: the wrapper then reads nothing, so a build of the
  # package on its own keeps working. `models.json` references the variable by
  # name only.
  #
  # With a path, the wrapper exports the file's key for the agent alone (see
  # ./opengateway-env.sh). That prelude is a refusal, not a best effort: an unset
  # `OPENGATEWAY_API_KEY` with no readable file is a clear error at the first `pi`
  # command instead of a Pi that starts and then cannot call a model.
  sopsEnvFile ? "",
}:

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
    makeWrapper ${nodejs}/bin/node $out/bin/pi \
      --add-flags "$out/lib/node_modules/pi/node_modules/@earendil-works/pi-coding-agent/dist/bundle/cli.js" \
      ${lib.optionalString (sopsEnvFile != "") (lib.escapeShellArgs [
        "--set"
        "PI_OPENGATEWAY_ENV"
        sopsEnvFile
        "--run"
        # The prelude lives in its own file so the error path is a shell script a
        # test can run, instead of a heredoc inside this derivation that only a
        # Linux host would ever exercise.
        (builtins.readFile ./opengateway-env.sh)
      ])}

    runHook postInstall
  '';

  meta = {
    description = "Coding agent CLI with read, bash, edit, write tools and session management";
    homepage = "https://pi.dev/";
    license = lib.licenses.mit;
    mainProgram = "pi";
  };
}
