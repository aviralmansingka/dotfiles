# How a repository file reaches $HOME on every host: the link half of dotLink
# (nix/lib/dot-link.nix). A layer names what to link with
#
#   fleet.dotLinks = dotLink ".config/nvim" "nvim/.config/nvim";
#
# and this module decides what each link points at, once, for the whole host:
#
#   live    `fleet.dotfiles.checkout` is set (the macbook, the devbox, the
#           homelab: the host module names its checkout). Each target is
#           `config.lib.file.mkOutOfStoreSymlink "<checkout>/<path>"`, so the
#           link resolves into the working tree and an edit there takes effect
#           with no switch, as the stow links it replaces did.
#   pinned  no checkout (the fleet, and every layer evaluated alone). Each
#           target is a store copy of the file at the flake's revision, so a
#           provisioned host runs exactly the revision it was switched to and
#           needs no checkout at all.
#
# `fleet.links` records every link with its intended target, so
# scripts/test-nix-layers.sh (`links`) proves both modes by evaluation, without
# a build: an out-of-store symlink's own source is a tiny store derivation, and
# only this record says where it leads.
{
  config,
  lib,
  ...
}:

let
  cfg = config.fleet;
  root = ../../..; # the repository root, relative to nix/modules/core
  live = cfg.dotfiles.checkout != null;

  # A package directory (the first component of a source path, `pi`, `nvim`,
  # ...) as one store path at the flake's revision.
  pinnedPackage = pkg: "${root + "/${pkg}"}";

  # What the link at a target leads to: a path in the host's checkout (live),
  # or a path inside its package's store copy (pinned). The pinned string keeps
  # its store context, so Home Manager links that exact path instead of copying
  # each file into a store path of its own: a linked file's real path stays
  # inside its package's tree, where a relative import between two files (a Pi
  # extension's modules) still resolves.
  linkTarget =
    l:
    let
      parts = lib.splitString "/" l.path;
    in
    if live then
      "${cfg.dotfiles.checkout}/${l.path}"
    else if l.pinnedSource != null then
      l.pinnedSource
    else
      "${pinnedPackage (builtins.head parts)}/${lib.concatStringsSep "/" (builtins.tail parts)}";

  source = l: if live then config.lib.file.mkOutOfStoreSymlink (linkTarget l) else linkTarget l;
in
{
  options.fleet = {
    dotfiles.checkout = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      example = "/home/avirus/dotfiles";
      description = ''
        The absolute path of this host's dotfiles checkout. Set by the host
        module on a host that keeps a checkout: every dotLink is then a live
        out-of-store symlink into it. Null (the default) pins every link to a
        store copy at the flake's revision.
      '';
    };

    dotfiles.mode = lib.mkOption {
      type = lib.types.enum [
        "live"
        "pinned"
      ];
      readOnly = true;
      default = if live then "live" else "pinned";
      defaultText = lib.literalMD "`live` when `fleet.dotfiles.checkout` is set, else `pinned`";
      description = "How this host's dotLinks resolve (derived from `fleet.dotfiles.checkout`).";
    };

    dotLinks = lib.mkOption {
      type = lib.types.attrsOf (
        lib.types.submodule {
          options = {
            path = lib.mkOption {
              type = lib.types.str;
              description = "The source, relative to the repository root.";
            };
            force = lib.mkOption {
              type = lib.types.bool;
              default = false;
              description = "Replace whatever is at the target (home.file.<name>.force).";
            };
            pinnedSource = lib.mkOption {
              type = lib.types.nullOr lib.types.str;
              default = null;
              description = "Pinned mode only: link this store path instead of the flake's copy of `path`.";
            };
          };
        }
      );
      default = { };
      description = ''
        Repository files placed under $HOME, keyed by target (relative to
        $HOME). Set it with nix/lib/dot-link.nix's `dotLink`, never by hand.
      '';
    };

    links = lib.mkOption {
      type = lib.types.attrsOf lib.types.anything;
      internal = true;
      readOnly = true;
      default = lib.mapAttrs (_: l: {
        inherit (l) path;
        mode = cfg.dotfiles.mode;
        target = linkTarget l;
      }) cfg.dotLinks;
      description = "Every dotLink with its mode and the path it leads to (evaluation-only, for the tests).";
    };
  };

  config = {
    assertions = [
      {
        assertion =
          !live
          || (lib.hasPrefix "/" cfg.dotfiles.checkout && !lib.hasPrefix builtins.storeDir cfg.dotfiles.checkout);
        message = "fleet.dotfiles.checkout must be an absolute path outside the Nix store, got ${toString cfg.dotfiles.checkout}";
      }
    ];

    home.file = lib.mapAttrs (_: l: {
      source = source l;
      inherit (l) force;
    }) cfg.dotLinks;
  };
}
