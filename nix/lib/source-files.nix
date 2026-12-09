{ lib }:

let
  inherit (builtins) readDir pathExists attrNames concatMap;

  listFiles =
    dir:
    concatMap (
      name:
      let
        path = dir + "/${name}";
        type = (readDir dir).${name};
      in
      if type == "directory" then
        listFiles path
      else if type == "symlink" then
        lib.optional (pathExists "${toString path}/.") path
      else
        [ path ]
    ) (attrNames (readDir dir));
in
listFiles
