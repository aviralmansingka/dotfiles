{ lib }:

let
  root = ../..;
  listSourceFiles = import ./source-files.nix { inherit lib; };

  entry =
    opts: path: sub:
    builtins.removeAttrs opts [ "pinnedSource" ]
    // {
      inherit path;
    }
    // lib.optionalAttrs (opts ? pinnedSource) {
      pinnedSource = if sub == "" then opts.pinnedSource else "${opts.pinnedSource}/${sub}";
    };

  dotLinkWith =
    opts: target: source:
    let
      type = builtins.readFileType (root + "/${source}");
    in
    if type == "directory" then
      builtins.listToAttrs (
        map (
          file:
          let
            rel = lib.removePrefix "${toString root}/" (toString file);
            sub = lib.removePrefix "${source}/" rel;
          in
          {
            name = "${target}/${sub}";
            value = entry opts rel sub;
          }
        ) (listSourceFiles (root + "/${source}"))
      )
    else if type == "regular" then
      { ${target} = entry opts source ""; }
    else
      throw "dotLink: ${source} is a ${type}, not a tracked file or directory";
in
{
  inherit dotLinkWith;
  dotLink = dotLinkWith { };
}
