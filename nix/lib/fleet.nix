# Profile constructors. One place knows how a profile becomes a flake output, so
# the flake file stays a table of contents and the deploy script has one
# attribute name to look up per target.
{
  nixpkgs,
  home-manager,
  sops-nix,
  rex,
  rataflowSrc,
  lib,
}:

let
  # A profile is bound to a system, not to a machine. Both Linux hosts are
  # x86_64; the Mac is aarch64.
  systems = {
    homelab = "x86_64-linux";
    devbox = "x86_64-linux";
    # A vanilla Ubuntu 24.04 EC2 box, kept cheap and disposable. Its login user
    # is the image default (`ubuntu`), so the profile manages that user and no
    # `su` is needed the way the devbox needs it.
    probe = "x86_64-linux";
    # The Mumbai EC2 box (ap-south-1): the fleet's Rex server host, same shape
    # as the probe — vanilla Ubuntu, image default user — but long-lived.
    mumbai = "x86_64-linux";
    mac = "aarch64-darwin";
  };

  modules = ../modules; # nix/modules, relative to nix/lib

  # Modules that need the in-repo crate receive it as an argument: the crate is
  # a flake input, so it is not reachable as a relative path from a module.
  # `rexFlake` follows the same pattern, so a host module can import the Rex
  # home-manager module without the flake knowing which hosts want Rex.
  crateArgs = {
    inherit rataflowSrc;
    rexFlake = rex;
  };

  # Every host that is not a Linux layer stack: the system its packages are
  # built for, and the one module that carries the host delta. A standalone Home
  # Manager configuration has no system layer to put anything else in, so this
  # stays a small explicit table rather than a hierarchy.
  homeHosts = {
    macbook = {
      system = systems.mac;
      module = modules + "/macbook/home.nix";
    };
  };
in
rec {
  # Target -> system. The deploy script refuses a target absent here, so an
  # unknown host can never reach a switch.
  hostSystems = systems;

  # A Linux host is a stack of layers plus one host file. The layers, in the
  # order they are stacked:
  #
  #   core           nix/modules/core           every host, macOS included
  #   linux          nix/modules/linux          every Linux host
  #   workstation    nix/modules/workstation    a box a person works on; user
  #                                             units shipped with no WantedBy
  #   control-plane  nix/modules/control-plane  the homelab only: OpenBao,
  #                                             provisioning, the Pi daemons
  #
  # The host file carries only what this host proves different (username,
  # home, secrets file). No layer imports another, so the stack is written
  # out here and `layers` below can evaluate each one on its own stack.
  linuxHosts = {
    homelab = {
      layers = [ "core" "linux" "workstation" "control-plane" ];
      module = ../hosts/homelab.nix;
    };
    devbox = {
      layers = [ "core" "linux" "workstation" ];
      module = ../hosts/devbox.nix;
    };
    # The probe and Mumbai keep their pre-layer shape until the generic fleet
    # output replaces them.
    probe = {
      layers = [ "core" "linux" "workstation" ];
      module = modules + "/remote/probe.nix";
    };
    mumbai = {
      layers = [ "core" "linux" "workstation" ];
      module = modules + "/remote/mumbai.nix";
    };
  };

  layerModule = name: modules + "/${name}";

  mkLinux =
    host:
    home-manager.lib.homeManagerConfiguration {
      # google-chrome is unfree. The flag belongs where pkgs is instantiated,
      # not in a module: a standalone Home Manager configuration evaluates one
      # pkgs set, so `nixpkgs.config` in a module would be a second, ignored
      # decision.
      pkgs = import nixpkgs {
        system = systems.${host};
        config.allowUnfree = true;
      };
      extraSpecialArgs = crateArgs;
      modules = [
        # Fleet secrets: the Home Manager module owns decryption at activation,
        # nix/modules/core/sops.nix and nix/modules/linux say where the age
        # identity is.
        sops-nix.homeManagerModules.sops
      ]
      ++ map layerModule linuxHosts.${host}.layers
      ++ [ linuxHosts.${host}.module ]
      # A deploy to an ad-hoc ssh host stages its own identity module (the login
      # user is only known at deploy time), so pick it up when it is there. It
      # overrides the per-host defaults above.
      ++ lib.optional (builtins.pathExists ../adhoc/identity.nix) ../adhoc/identity.nix;
    };

  # A macOS host: the same user layer as the Linux profile, built as a standalone
  # Home Manager configuration. Nothing is left for a system profile to own — no
  # fonts, no captured defaults, no per-user system profile — so the switch is a
  # plain `home-manager switch` as aviral, never a system activation.
  mkHome =
    host:
    home-manager.lib.homeManagerConfiguration {
      pkgs = import nixpkgs {
        system = homeHosts.${host}.system;
        config.allowUnfree = true;
      };
      extraSpecialArgs = crateArgs;
      modules = [
        # The sops module is a constructor argument, not something `core`
        # pulls in, so it is listed here for the same reason mkLinux lists it:
        # nix/modules/core/sops.nix sets `sops.*` options.
        sops-nix.homeManagerModules.sops
        (modules + "/core")
        homeHosts.${host}.module
      ];
    };

  # A layer alone, for a system rather than a host: the sops module (an option
  # set; it declares no secret by itself), the layer's modules, and a
  # placeholder identity, because Home Manager needs a user and a home to
  # evaluate at all. The placeholder home sits under no real home root (/home,
  # /Users), so a host path that leaks into a layer is not hidden by the
  # identity's own prefix. scripts/test-nix-layers.sh evaluates these; nothing
  # deploys them.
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
        {
          home.username = "layer-check";
          home.homeDirectory = "/var/empty/layer-check";
          home.stateVersion = lib.mkDefault "24.11";
        }
      ]
      ++ layerModules;
    };

  # `base` is Home Manager and sops-nix with none of this repository's modules:
  # what a layer is measured against, since Home Manager declares a few units
  # of its own (tray.target) on every configuration. Every other entry is a
  # layer on the stack it needs (`workstation` is core + linux + workstation),
  # so what a layer adds is the difference between its entry and the one
  # below it. Each lists the systems it is built for: the Linux layers carry
  # Linux-only packages and are never evaluated for the Mac.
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
    };

  # Every system an output is built for, once each.
  layerSystems = lib.unique (builtins.attrValues systems);

  hostNames = builtins.attrNames systems;
}
