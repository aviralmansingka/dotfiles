{
  lib,
  buildNpmPackage,
}:

buildNpmPackage {
  pname = "pi-web-fetch";
  version = "0-unstable";

  src = ../../../pi/.pi/agent/extensions/web-fetch;

  npmDepsHash = "sha256-TOq+4ICQMvlTo81UMI2YFR6377sqrrtAINFuYTqKO4Y=";

  npmFlags = [ "--ignore-scripts" ];
  dontNpmBuild = true;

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
