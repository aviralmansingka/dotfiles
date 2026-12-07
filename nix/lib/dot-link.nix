# dotLink: place a repository file (or every file under a repository
# directory) under $HOME. Every layer uses it, and nothing else in nix/ links
# a repository file into home.file.
#
#   dotLink ".tmux.conf" "tmux/.tmux.conf"
#   dotLink ".config/nvim" "nvim/.config/nvim"       # a directory: one entry
#                                                    # per file under it
#
# The first argument is the target, relative to $HOME; the second is the
# source, relative to the repository root. The result is a value for the
# `fleet.dotLinks` option (nix/modules/core/links.nix), which turns each entry
# into a home.file link: an out-of-store symlink into the host's checkout in
# live mode, a store copy of the flake's own tree in pinned mode. The helper
# only names files; the mode is the host's (`fleet.dotfiles.checkout`).
#
# A directory is linked file by file, never as one directory link, so a link
# set has the same shape in both modes. Its files come from
# nix/lib/source-files.nix, which skips any tracked symlink that leaves the
# checkout (`agents/.agents/skills/terminal-browser`): such a link is never a
# target on any output.
#
# `dotLinkWith opts target source` is the same helper with per-entry options
# for the link module:
#   force         replace whatever is at the target (a distribution's
#                 skeleton file, such as Ubuntu's ~/.profile)
#   pinnedSource  in pinned mode, link this store path (a directory for a
#                 directory source) instead of the flake's copy of the source;
#                 for a tree whose files must sit next to built artifacts
{ lib }:

let
  root = ../..; # the repository root, relative to nix/lib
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
