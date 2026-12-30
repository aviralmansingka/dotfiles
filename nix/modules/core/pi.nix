{
  config,
  lib,
  pkgs,
  ...
}:

let
  cfg = config.fleet.pi;
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink dotLinkWith;

  baoExec = import ../../lib/bao-exec.nix { inherit lib pkgs; };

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
    package = lib.mkOption {
      type = lib.types.package;
      description = "The Pi CLI derivation core installs on every host (nix/packages/pi).";
    };

    webFetch = lib.mkOption {
      type = lib.types.package;
      internal = true;
      readOnly = true;
      default = webFetch;
      description = "The nix/packages/web-fetch derivation (evaluation-only).";
    };

    openGatewayKvPath = lib.mkOption {
      type = lib.types.str;
      default = "";
      example = "shared/opengateway";
      description = "KV v2 path under secret/ that pi reads OPENGATEWAY_API_KEY from through bao-exec; empty for none.";
    };

    localEnvFile = lib.mkOption {
      type = lib.types.str;
      default = "";
      example = ".env";
      description = "File under $HOME that pi takes OPENGATEWAY_API_KEY from at start, instead of OpenBao; empty for none.";
    };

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
      // dotLink ".config/pi/prompts/worktree.md" "pi-roam/.config/pi/prompts/worktree.md"
      // dotLink ".config/pi/worktree.mjs" "pi-roam/.config/pi/worktree.mjs"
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

    home.file = lib.mkIf pinned {
      "${webFetchTarget}/node_modules".source = "${webFetch}/node_modules";
    };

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
