{
  description = "Dotfiles for the fleet, deployed by Home Manager on Linux and macOS";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    azure-nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    sops-nix = {
      url = "github:Mic92/sops-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    rex.url = "https://pkgs.superlogical.com/rex/nix/stable.tar.gz";

    nix-index-database = {
      url = "github:nix-community/nix-index-database";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      azure-nixpkgs,
      home-manager,
      sops-nix,
      rex,
      nix-index-database,
    }:
    let
      lib = nixpkgs.lib;
      fleet = import ./nix/lib/fleet.nix {
        inherit
          nixpkgs
          azure-nixpkgs
          home-manager
          sops-nix
          rex
          nix-index-database
          lib
          ;
        rataflowSrc = ./rataflow;
      };
    in
    {
      homeConfigurations = {
        homelab = fleet.mkLinux "homelab";
        devbox = fleet.mkLinux "devbox";
        fleet = fleet.mkLinux "fleet";
        macbook = fleet.mkHome "macbook";
      };

      packages = {
        x86_64-linux.home-manager = home-manager.packages.x86_64-linux.home-manager;
        aarch64-darwin.home-manager = home-manager.packages.aarch64-darwin.home-manager;
        x86_64-linux.pi = nixpkgs.legacyPackages.x86_64-linux.callPackage ./nix/packages/pi { };
        aarch64-darwin.pi = nixpkgs.legacyPackages.aarch64-darwin.callPackage ./nix/packages/pi { };
      };

      fleet.layers = lib.mapAttrs (_: l: lib.genAttrs l.systems (fleet.mkLayer l.modules)) fleet.layers;
    };
}
