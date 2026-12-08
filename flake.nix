{
  description = "Dotfiles for the fleet, deployed by Home Manager on Linux and macOS";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

    home-manager = {
      url = "github:nix-community/home-manager";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Fleet secrets. The encrypted files live in `secrets/` and .sops.yaml names
    # their recipients; the module decrypts them at Home Manager activation with
    # the host's own age identity, so no plaintext enters the repo, the store, or
    # the deploy tree. The in-repo rataflow crate needs no input: it is a tracked
    # directory in this flake's own tree, passed as a plain path (`rataflowSrc`
    # below), so the flake sits at the repo root.
    sops-nix = {
      url = "github:Mic92/sops-nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };

    # Rex, from Superlogical's own flake. It packages the release binary, so no
    # source build and no apt repository: the server, the CLI and the terminfo
    # arrive through nix like every other package in the profile. The channel
    # URL always serves that channel's newest release; flake.lock pins the
    # exact one, and `nix flake update rex` moves to the next.
    rex.url = "https://pkgs.superlogical.com/rex/nix/preview.tar.gz";

    nix-index-database = {
      url = "github:nix-community/nix-index-database";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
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
      # Every host is a standalone Home Manager configuration: no system layer,
      # no NixOS, no macOS system module.
      homeConfigurations = {
        # core + linux + workstation + control-plane (nix/lib/fleet.nix).
        homelab = fleet.mkLinux "homelab";
        # core + linux + workstation: the homelab minus the control plane.
        devbox = fleet.mkLinux "devbox";
        # core + linux + fleet: every provisioned host, user ubuntu, managed
        # Rex behind tailscale serve.
        fleet = fleet.mkLinux "fleet";
        macbook = fleet.mkHome "macbook";
      };

      packages = {
        x86_64-linux.home-manager = home-manager.packages.x86_64-linux.home-manager;
        aarch64-darwin.home-manager = home-manager.packages.aarch64-darwin.home-manager;
        # The Pi coding agent at the version this profile runs, built from npm
        # under `nix/packages/pi` (lock file and provenance there). Both
        # platforms are listed because the fleet hosts are Linux and the Mac
        # builds the same derivation for a version check.
        x86_64-linux.pi = nixpkgs.legacyPackages.x86_64-linux.callPackage ./nix/packages/pi { };
        aarch64-darwin.pi = nixpkgs.legacyPackages.aarch64-darwin.callPackage ./nix/packages/pi { };
      };

      # Each layer evaluated on its own, per system, for
      # scripts/test-nix-layers.sh. Never deployed: no host names one.
      fleet.layers = lib.mapAttrs (_: l: lib.genAttrs l.systems (fleet.mkLayer l.modules)) fleet.layers;
    };
}
