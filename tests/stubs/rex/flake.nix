# Offline stand-in for the `rex` flake input (Superlogical's Rex flake), used by
# scripts/nix-profile-dump through `--override-input rex path:./tests/stubs/rex`
# when the real tarball is not in the local store (or FLEET_REX_STUB=1).
#
# It mirrors only what this repo consumes from the real flake:
# `homeManagerModules.default`, imported by nix/modules/fleet/default.nix
# (via the `rexFlake` module argument from nix/lib/fleet.nix). The options are
# the ones the fleet layer sets, as freeform submodules so any further setting
# type-checks, and the config keeps the dump shape of the real module: one
# package named `rex` in home.packages plus the real module's four terminfo
# files (.terminfo/{72,r}/rex and .terminfo/{78,x}/xterm-rex) in home.file
# (programs.rex.enable), and one systemd user service named `rex` wanted by
# default.target (services.rex.enable).
#
# No inputs: the module uses the `pkgs` Home Manager passes in, so the stub
# evaluates offline on every system the fleet runs on. Nothing here is ever
# built or deployed.
{
  description = "Test stub of the Rex flake: shape-faithful home-manager module, no binaries";

  outputs = _: {
    homeManagerModules.default =
      {
        config,
        lib,
        pkgs,
        ...
      }:
      let
        freeform =
          description:
          lib.mkOption {
            default = { };
            inherit description;
            type = lib.types.submodule {
              freeformType = with lib.types; attrsOf anything;
              options.enable = lib.mkEnableOption description;
            };
          };
        placeholder = pkgs.writeShellScriptBin "rex" ''
          echo "rex: test stub from tests/stubs/rex, not the real binary" >&2
          exit 1
        '';
        terminfo = name: {
          source = pkgs.writeText "${name}-terminfo-stub" ''
            ${name}: test stub from tests/stubs/rex, not a compiled terminfo entry
          '';
        };
      in
      {
        # programs.rex.enable; services.rex.{enable, tailscale.enable,
        # extraListen, allowAnonymous} are what nix/modules/fleet sets.
        options.programs.rex = freeform "the Rex CLI (stub)";
        options.services.rex = freeform "the Rex server user service (stub)";

        config = lib.mkMerge [
          (lib.mkIf config.programs.rex.enable {
            home.packages = [ placeholder ];
            home.file = {
              ".terminfo/72/rex" = terminfo "rex";
              ".terminfo/78/xterm-rex" = terminfo "xterm-rex";
              ".terminfo/r/rex" = terminfo "rex";
              ".terminfo/x/xterm-rex" = terminfo "xterm-rex";
            };
          })
          (lib.mkIf config.services.rex.enable {
            systemd.user.services.rex = {
              Unit.Description = "Rex server (test stub)";
              Service.ExecStart = "${placeholder}/bin/rex server run";
              Install.WantedBy = [ "default.target" ];
            };
          })
        ];
      };
  };
}
