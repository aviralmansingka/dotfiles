{
  nixpkgs,
  azure-nixpkgs,
  home-manager,
  sops-nix,
  rex,
  nix-index-database,
  rataflowSrc,
  lib,
}:

let
  systems = {
    homelab = "x86_64-linux";
    devbox = "x86_64-linux";
    fleet = "x86_64-linux";
    mac = "aarch64-darwin";
  };

  modules = ../modules;

  crateArgs = {
    inherit rataflowSrc azure-nixpkgs;
    rexFlake = rex;
  };

  homeHosts = {
    macbook = {
      system = systems.mac;
      module = modules + "/macbook/home.nix";
    };
  };
in
rec {
  linuxHosts = {
    homelab = {
      layers = [ "core" "linux" "workstation" "control-plane" ];
      module = ../hosts/homelab.nix;
    };
    devbox = {
      layers = [ "core" "linux" "workstation" ];
      module = ../hosts/devbox.nix;
    };
    fleet = {
      layers = [ "core" "linux" "fleet" ];
      module = ../hosts/fleet.nix;
    };
  };

  layerModule = name: modules + "/${name}";

  mkLinux =
    host:
    home-manager.lib.homeManagerConfiguration {
      pkgs = import nixpkgs {
        system = systems.${host};
        config.allowUnfree = true;
      };
      extraSpecialArgs = crateArgs;
      modules = [
        sops-nix.homeManagerModules.sops
        nix-index-database.homeModules.nix-index
      ]
      ++ map layerModule linuxHosts.${host}.layers
      ++ [ linuxHosts.${host}.module ];
    };

  mkHome =
    host:
    home-manager.lib.homeManagerConfiguration {
      pkgs = import nixpkgs {
        system = homeHosts.${host}.system;
        config.allowUnfree = true;
      };
      extraSpecialArgs = crateArgs;
      modules = [
        sops-nix.homeManagerModules.sops
        nix-index-database.homeModules.nix-index
        (modules + "/core")
        homeHosts.${host}.module
      ];
    };

  mkLayer =
    layerModules: system:
    home-manager.lib.homeManagerConfiguration {
      pkgs = import nixpkgs {
        inherit system;
        config.allowUnfree = true;
      };
      extraSpecialArgs = crateArgs;
      modules = [
        sops-nix.homeManagerModules.sops
        nix-index-database.homeModules.nix-index
        {
          home.username = "layer-check";
          home.homeDirectory = "/var/empty/layer-check";
          home.stateVersion = lib.mkDefault "24.11";
        }
      ]
      ++ layerModules;
    };

  layers =
    let
      linux = [ "x86_64-linux" ];
      stack = names: map layerModule names;
    in
    {
      base = {
        systems = layerSystems;
        modules = [ ];
      };
      core = {
        systems = layerSystems;
        modules = stack [ "core" ];
      };
      linux = {
        systems = linux;
        modules = stack [ "core" "linux" ];
      };
      workstation = {
        systems = linux;
        modules = stack [ "core" "linux" "workstation" ];
      };
      control-plane = {
        systems = linux;
        modules = stack [ "core" "linux" "workstation" "control-plane" ];
      };
      fleet = {
        systems = linux;
        modules = stack [ "core" "linux" "fleet" ];
      };
    };

  layerSystems = lib.unique (builtins.attrValues systems);
}
