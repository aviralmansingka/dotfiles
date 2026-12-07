{ pkgs, config, lib, ... }:

{
  imports = [
    ../core
    # The per-user launch agents, rendered from nix/services/jobs.nix — the same
    # job declaration the Linux systemd renderer folds. Home Manager's launchd
    # module writes them into ~/Library/LaunchAgents, which is why that path is
    # no longer stowed.
    ../../services/launchd.nix
  ];

  home.username = "aviral";
  home.homeDirectory = "/Users/aviral";

  # `go` and `node` come from ../core and are pinned in neither place: two
  # node derivations in the profile collide on bin/node in buildEnv. `bun` stays
  # local because ../core does not carry it. `age` and `age-plugin-se` are
  # local for the same reason: `age-plugin-se` mints the Secure Enclave identity
  # this Mac decrypts with, and it is Darwin-only, so ../core cannot carry it.
  home.packages = with pkgs; [
    bun
    age
    age-plugin-se
  ];

  home.sessionVariables = {
    BUN_INSTALL = "/Users/aviral/.bun";
  };

  # A host path, so it lives here and not in ../core; mkAfter keeps it behind
  # every core entry, where it always was.
  home.sessionPath = lib.mkAfter [ "/usr/local/bin" ];

  # The admin age identity: this machine is the workstation that edits and
  # re-encrypts the fleet, so it holds the one key every rule in .sops.yaml
  # carries. sops-nix fails activation when the file is missing, which is the
  # loud failure we want: no admin key, no editing. The Mac has no SSH host key
  # to derive an identity from, so keyFile is the whole story here.
  sops.age.keyFile = "${config.home.homeDirectory}/.config/sops/age/keys.txt";

  # Pi reads OPENGATEWAY_API_KEY from OpenBao through bao-exec (openbao-secret-delivery S05).
  fleet.pi.package = let b = import ../../lib/bao-exec.nix { inherit lib pkgs; }; in pkgs.callPackage ../../packages/pi { baoExecPaths = [ "shared/opengateway" ]; baoExec = b.package; baoAddr = b.addr; };
}
