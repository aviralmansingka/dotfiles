# The web-fetch Pi extension with its npm dependencies installed next to it.
#
# Pi loads an extension from its real path (it canonicalizes the symlink
# before importing), so the extension's imports (`turndown`,
# `@mozilla/readability`, `linkedom`, `unpdf`) resolve from a `node_modules`
# beside the *real* `index.ts`. On a live host that is the checkout, where the
# owner's `npm ci` puts it. A pinned host (the fleet) has no checkout, so this
# derivation is the extension directory at the flake's revision plus the
# `node_modules` its tracked package-lock.json names, and the pinned dotLinks
# of `~/.pi/agent/extensions/web-fetch/*` point into it
# (nix/modules/core/pi.nix).
#
# npmDepsHash is `prefetch-npm-deps pi/.pi/agent/extensions/web-fetch/package-lock.json`
# (nixpkgs#prefetch-npm-deps); a lock change needs a new hash.
{
  lib,
  buildNpmPackage,
}:

buildNpmPackage {
  pname = "pi-web-fetch";
  version = "0-unstable";

  src = ../../../pi/.pi/agent/extensions/web-fetch;

  npmDepsHash = "sha256-TOq+4ICQMvlTo81UMI2YFR6377sqrrtAINFuYTqKO4Y=";

  # Plain JavaScript dependencies: no install scripts, no build script, and
  # the extension itself is TypeScript that Pi transpiles at load time.
  npmFlags = [ "--ignore-scripts" ];
  dontNpmBuild = true;

  # The extension tree as tracked, plus node_modules: not `npm pack`, which
  # would need a package version and drop the test file and the lock.
  installPhase = ''
    runHook preInstall
    mkdir -p $out
    cp -r . $out/
    runHook postInstall
  '';

  meta = {
    description = "The web-fetch Pi extension with its node_modules (pinned hosts)";
  };
}
