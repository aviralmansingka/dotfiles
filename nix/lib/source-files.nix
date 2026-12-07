# Every file under a directory of this flake's source, for `home.file` trees.
#
# `lib.filesystem.listFilesRecursive` returns a symlink as if it were a file,
# and Home Manager then reads its target. A tracked symlink that points outside
# the checkout (an absolute path such as a Homebrew Caskroom directory) is not
# readable in pure evaluation, so one such link would fail every output that
# links the tree. This lister skips it instead.
#
# Nix has no readlink, so "inside the checkout" is decided by resolution:
# `builtins.pathExists "<link>/."` resolves the whole chain and is true only for
# a link to a directory pure evaluation may read, which for a flake means a
# directory inside its own source. Such a link is listed as an entry, exactly as
# listFilesRecursive would list it. Every other symlink — one that leaves the
# checkout, dangles, or names a single file — is left out; nothing tracked today
# links an in-tree file.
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
