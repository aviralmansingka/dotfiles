# Pi on every host, the Mac included: the CLI from nix/packages/pi, this
# repository's agent tree, the two settings files Pi writes, and (on a host
# whose role sets a KV path) its OpenBao reads.
#
# What is a link and what is a real file is decided by what Pi writes:
#   * extensions/, prompts/, themes/, keybindings.json, APPEND_SYSTEM.md,
#     mcp.json and every skill are read-only inputs, so they are dotLinks
#     (nix/lib/dot-link.nix): live links into the checkout on the macbook, the
#     devbox and the homelab, store copies on the fleet.
#   * settings.json and models.json are rewritten by a running Pi (model choice,
#     `/settings`, the changelog marker), so they are materialized as real files
#     in an activation step on every output. A link would either fail that
#     write or carry it into the checkout. The repository copy stays the
#     source of truth: the base-hash stamp below replaces a live file only when
#     the tracked base changed.
#
# The pi stow package's other files go the same way as before: `pi/bin`
# (the daemon launchers the nix/services units run from ~/bin) and the
# `pi/.config/*.env.example` templates.
#
# Deliberately absent: `~/.pi/agent/auth.json` and every session/cache file (host
# credentials and runtime state, never in the repository), `~/.pi/agent/npm`
# (Pi's package manager installs `npm:pi-mcp-adapter` there at runtime), and
# `mcp-adapter.json` (the host's own adapter config, where a server that needs
# a credential lives).
#
# web-fetch is the one extension with npm dependencies. Pi imports an extension
# from its real path, so on a pinned host its files are linked from
# nix/packages/web-fetch (the extension plus the node_modules its lock names)
# rather than from the flake's tree, and `node_modules` is linked beside them.
# A live host resolves them from the checkout, where `npm ci` in that
# directory provides node_modules (README "Pi agent").
{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.fleet.pi;
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink dotLinkWith;

  # The address and the package (nix/lib/bao-exec.nix): the Serve name, because
  # every host role is bound to the host's tailnet /32 as Serve forwards it.
  baoExec = import ../../lib/bao-exec.nix { inherit lib pkgs; };

  # The CLI. `nix/packages/pi` builds it from the npm package at the version the
  # lock file pins. With a KV path set, its wrapper runs node through
  # `bao-exec`, the only reader of the Open Gateway key, so the value never
  # reaches a file, a shell environment, another process, or the store. Both
  # paths default to empty (plain node, as in a layer evaluated alone); the
  # outputs set them where the host can read them (openbao-secret-delivery
  # S05): `shared/opengateway` on every host (nix/modules/control-plane,
  # nix/hosts/devbox.nix, nix/modules/macbook, nix/modules/fleet), plus the MCP
  # OAuth path on the homelab.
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
    // lib.optionalAttrs (cfg.localEnvFile != "") { inherit (cfg) localEnvFile; }
  );

  webFetch = pkgs.callPackage ../../packages/web-fetch { };
  webFetchTarget = ".pi/agent/extensions/web-fetch";
  pinned = config.fleet.dotfiles.mode == "pinned";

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
  options.fleet.pi = {
    # The Pi CLI core installs on every host (../core/default.nix). This module
    # sets it to the nix/packages/pi build, keyed when `openGatewayKvPath` is set.
    package = lib.mkOption {
      type = lib.types.package;
      description = "The Pi CLI derivation core installs on every host (nix/packages/pi).";
    };

    # The web-fetch build the pinned links use, as data for
    # scripts/test-nix-layers.sh (`links`), which proves by evaluation that the
    # pinned extension and its node_modules are siblings in this one store path.
    webFetch = lib.mkOption {
      type = lib.types.package;
      internal = true;
      readOnly = true;
      default = webFetch;
      description = "The nix/packages/web-fetch derivation (evaluation-only).";
    };

    # Mission openbao-secret-delivery, S03: the KV path (under `secret/`) holding
    # OPENGATEWAY_API_KEY. A host sets it once its role can read the path (since
    # openbao-secret-delivery S05 every output does); left empty, pi runs
    # keyless. The sops key `pi-opengateway.env` stays declared
    # on the lab until the owner retires it.
    openGatewayKvPath = lib.mkOption {
      type = lib.types.str;
      default = "";
      example = "shared/opengateway";
      description = "KV v2 path under secret/ that pi reads OPENGATEWAY_API_KEY from through bao-exec; empty for none.";
    };

    # A personal machine that keeps its secrets local instead of in OpenBao
    # (the Mac): a file relative to $HOME whose OPENGATEWAY_API_KEY, and only
    # that, pi gets at start (nix/packages/pi). Exclusive with the KV paths.
    localEnvFile = lib.mkOption {
      type = lib.types.str;
      default = "";
      example = ".env";
      description = "File under $HOME that pi takes OPENGATEWAY_API_KEY from at start, instead of OpenBao; empty for none.";
    };

    # Mission openbao-secret-delivery, S04: the KV path holding the pi-mcp-adapter's
    # OAuth store key (the adapter runs inside pi's node, so it reads the key from
    # pi's environment). Before S04 the lab's ~/.zshenv sourced a sops-deployed
    # env file into every shell; now only pi's node process holds it.
    mcpOAuthKvPath = lib.mkOption {
      type = lib.types.str;
      default = "";
      example = "host/homelab/pi-mcp-oauth";
      description = "KV v2 path under secret/ that pi reads the MCP adapter's OAuth store key from through bao-exec; empty for none.";
    };
  };

  config = {
    fleet.pi.package = pi;

    fleet.dotLinks =
      dotLink ".pi/agent/extensions" "pi/.pi/agent/extensions"
      // dotLinkWith (lib.optionalAttrs pinned {
        pinnedSource = "${webFetch}";
      }) webFetchTarget "pi/.pi/agent/extensions/web-fetch"
      // dotLink ".pi/agent/prompts" "pi/.pi/agent/prompts"
      // dotLink ".pi/agent/themes" "pi/.pi/agent/themes"
      // dotLink ".pi/agent/keybindings.json" "pi/.pi/agent/keybindings.json"
      // dotLink ".pi/agent/APPEND_SYSTEM.md" "pi/.pi/agent/APPEND_SYSTEM.md"
      // dotLink ".pi/agent/mcp.json" "pi/.pi/agent/mcp.json"
      // dotLink ".agents/skills" "agents/.agents/skills"
      // dotLink "bin" "pi/bin"
      // dotLink ".config/pi-stt-client.env.example" "pi/.config/pi-stt-client.env.example"
      // dotLink ".config/pi-stt-worker.env.example" "pi/.config/pi-stt-worker.env.example"
      // dotLink ".config/pi-telegram.env.example" "pi/.config/pi-telegram.env.example"
      // dotLink ".config/pi-whatsapp.env.example" "pi/.config/pi-whatsapp.env.example";

    # A build output, not a repository file, so not a dotLink: the extension's
    # dependencies next to its pinned files. Live hosts resolve the checkout's.
    home.file = lib.mkIf pinned {
      "${webFetchTarget}/node_modules".source = "${webFetch}/node_modules";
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
