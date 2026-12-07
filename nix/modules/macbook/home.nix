{ pkgs, config, lib, ... }:

let
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink;
in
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

  # This Mac's dotfiles checkout (vault: 6_missions/dotfiles/repository.md).
  # Setting it makes every dotLink a live link into it
  # (nix/modules/core/links.nix), so an edit there needs no switch.
  fleet.dotfiles.checkout = "/Users/aviral/dotfiles";

  # The two Mac-only dotfiles (the ghostty and aerospace packages); every
  # other link comes from ../core. The Rex lua configs are the linux layer's,
  # so this host links core's set plus these two.
  fleet.dotLinks =
    dotLink ".config/ghostty/config" "ghostty/.config/ghostty/config"
    // dotLink ".aerospace.toml" "aerospace/.aerospace.toml";

  # `go` and `node` come from ../core and are pinned in neither place: two
  # node derivations in the profile collide on bin/node in buildEnv. `bun` stays
  # local because ../core does not carry it. `age` and `age-plugin-se` are
  # local for the same reason: `age-plugin-se` mints the Secure Enclave identity
  # this Mac decrypts with, and it is Darwin-only, so ../core cannot carry it.
  home.packages = with pkgs; [
    bun
    age
    age-plugin-se
    # Charm's terminal recorder. The holotable mission renders a VHS tape on
    # every step as a required check, so missions seated on this Mac need it.
    # It drives a browser through ttyd; on the Mac that is the Chrome named by
    # CHROME_PATH below.
    vhs
  ];

  home.sessionVariables = {
    BUN_INSTALL = "/Users/aviral/.bun";
    # The browser agents launch (the Pi chrome tool, the playwright-mcp
    # wrapper). Google Chrome stays a Homebrew cask (Brewfile), outside Nix:
    # nixpkgs has no Darwin Chromium, and Chrome keeps the Mac's passkeys and
    # sign-ins. Linux outputs point this at nixpkgs chromium (../linux).
    CHROME_PATH = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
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
  # ../core/pi.nix builds the keyed wrapper from this path, as on every host.
  fleet.pi.openGatewayKvPath = "shared/opengateway";
}
