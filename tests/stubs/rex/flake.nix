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
        options.programs.rex = freeform "the Rex CLI (stub)";
        options.services.rex = freeform "the Rex server user service (stub)";

        config = lib.mkMerge [
          { programs.rex.package = lib.mkDefault placeholder; }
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
