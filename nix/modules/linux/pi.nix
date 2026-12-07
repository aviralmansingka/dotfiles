# Pi on a fleet host: the CLI, this repository's agent tree, and its OpenBao reads.
#
# The Mac does not use this module. It installs Pi with its own npm installer and
# links `~/.pi/agent` with `stow pi agents` (`scripts/stow-packages`), and a
# `home.file` link would collide with those stow symlinks — so this file is
# imported by the Linux layer only (`nix/modules/linux/default.nix`). A
# provisioned host runs no stow at all, which is the reason the profile owns the
# files there: bootstrap.sh switches from a pinned flake revision, and nothing on
# a fleet host links the checkout.
#
# What is a link and what is a real file is decided by what Pi writes:
#   * extensions/, prompts/, themes/, keybindings.json, APPEND_SYSTEM.md and
#     every skill are read-only inputs, so they are store symlinks (`home.file`),
#     exactly like the fleet layer (`nix/modules/fleet`) links Rex's lua configs.
#   * settings.json and models.json are rewritten by a running Pi (model choice,
#     `/settings`, the changelog marker), so they are materialized as real files
#     in an activation step. A store symlink would either fail that write or be
#     replaced by it, and `docs/pi-live-config.md` already records the rule:
#     `~/.pi/agent/settings.json` is "materialized, real runtime file; Pi may
#     update it". The repository copy stays the source of truth.
#
# Deliberately absent: `~/.pi/agent/auth.json` and every session/cache file (host
# credentials and runtime state, never in the repository), `~/.pi/agent/npm`
# (Pi's package manager installs `npm:pi-mcp-adapter` there at runtime, and it
# needs network), `mcp.json.example` (a template, no host value), and
# `extensions/web-fetch/node_modules` (gitignored; `npm ci` in that directory is
# an off-profile step, recorded in the README).
{ config, lib, pkgs, ... }:

let
  cfg = config.fleet.pi;

  # The address and the package (nix/lib/bao-exec.nix): the Serve name, because
  # every host role is bound to the host's tailnet /32 as Serve forwards it.
  baoExec = import ../../lib/bao-exec.nix { inherit lib pkgs; };

  # The CLI. `nix/packages/pi` builds it from the npm package at the version the
  # lock file pins. With a KV path set, its wrapper runs node through
  # `bao-exec`, the only reader of the Open Gateway key, so the value never
  # reaches a file, a shell environment, another process, or the store.
  #
  # The paths nest, outermost first: the MCP OAuth entry, then the Open Gateway
  # entry, so on a name both define the Open Gateway entry wins.
  baoExecPaths = lib.filter (p: p != "") [
    cfg.mcpOAuthKvPath
    cfg.openGatewayKvPath
  ];
  pi = pkgs.callPackage ../../packages/pi (
    lib.optionalAttrs (baoExecPaths != [ ]) {
      inherit baoExecPaths;
      baoExec = baoExec.package;
      baoAddr = baoExec.addr;
    }
  );

  # Every file under a tracked directory, minus any symlink that leaves the
  # checkout (`agents/.agents/skills` can carry one); see the helper's header.
  listSourceFiles = import ../../lib/source-files.nix { inherit lib; };

  # One `home.file` entry per tracked file under a directory, named by its path
  # relative to that directory. Whole trees are linked rather than a hand-kept
  # list, so a new extension or skill ships with the next switch and the
  # deployed tree keeps the repository's shape.
  linkTree =
    targetRoot: sourceDir:
    builtins.listToAttrs (
      map (path: {
        name = targetRoot + "/" + lib.removePrefix "${toString sourceDir}/" (toString path);
        value.source = path;
      }) (listSourceFiles sourceDir)
    );

  agentJson = name: {
    # Paths stay relative to this file, so every read lands inside the flake's
    # own `pi/` directory rather than a root-relative binding that reads `.`.
    base = ../../../pi/.pi/agent/${name};
    live = ".pi/agent/${name}";
    mode = if name == "settings.json" then "0600" else "0644";
  };
  syncTargets = map agentJson [
    "settings.json"
    "models.json"
  ];
in
{
  # Mission openbao-secret-delivery, S03: the KV path (under `secret/`) holding
  # OPENGATEWAY_API_KEY. A host sets it once its role can read the path (the
  # control-plane layer, nix/modules/control-plane); every other host leaves it
  # empty and runs pi keyless, as before. The sops key `pi-opengateway.env`
  # stays declared on the lab until the owner retires it.
  options.fleet.pi.openGatewayKvPath = lib.mkOption {
    type = lib.types.str;
    default = "";
    example = "shared/opengateway";
    description = "KV v2 path under secret/ that pi reads OPENGATEWAY_API_KEY from through bao-exec; empty for none.";
  };

  # Mission openbao-secret-delivery, S04: the KV path holding the pi-mcp-adapter's
  # OAuth store key (the adapter runs inside pi's node, so it reads the key from
  # pi's environment). Before S04 the lab's ~/.zshenv sourced a sops-deployed
  # env file into every shell; now only pi's node process holds it.
  options.fleet.pi.mcpOAuthKvPath = lib.mkOption {
    type = lib.types.str;
    default = "";
    example = "host/homelab/pi-mcp-oauth";
    description = "KV v2 path under secret/ that pi reads the MCP adapter's OAuth store key from through bao-exec; empty for none.";
  };

  config = {
    # ../core installs `fleet.pi.package` on every host; a fleet host swaps in the
    # build whose wrapper reads the Open Gateway key, so there is one `bin/pi`.
    fleet.pi.package = pi;

    home.file =
      linkTree ".pi/agent/extensions" ../../../pi/.pi/agent/extensions
      // linkTree ".pi/agent/prompts" ../../../pi/.pi/agent/prompts
      // linkTree ".pi/agent/themes" ../../../pi/.pi/agent/themes
      // linkTree ".agents/skills" ../../../agents/.agents/skills
      // {
        ".pi/agent/keybindings.json".source = ../../../pi/.pi/agent/keybindings.json;
        ".pi/agent/APPEND_SYSTEM.md".source = ../../../pi/.pi/agent/APPEND_SYSTEM.md;
      };

    # Materialize the two files Pi writes. The stamp holds the hash of the base
    # that was copied last time, so a switch replaces a live file only when the
    # checked-in base changed — a host's own model or settings edits survive an
    # unchanged base instead of being reset on every activation.
    home.activation.piAgentSettings = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      pi_agent_dir="$HOME/.pi/agent"
      run mkdir -p "$pi_agent_dir"

      # $1 base (a store path), $2 live path, $3 mode, $4 hash of the base.
      sync_pi_file() {
        stamp="$pi_agent_dir/.$(basename "$2").base"
        if [ ! -e "$2" ] || [ "$(cat "$stamp" 2>/dev/null)" != "$4" ]; then
          run install -m "$3" "$1" "$2"
          printf '%s\n' "$4" > "$stamp"
        fi
      }

      ${lib.concatMapStringsSep "\n" (
        target: ''sync_pi_file ${target.base} "$HOME/${target.live}" ${target.mode} ${builtins.hashFile "sha256" target.base}''
      ) syncTargets}
    '';
  };
}
