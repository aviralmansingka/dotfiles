{
  config,
  pkgs,
  azure-nixpkgs,
  lib,
  rataflowSrc ? null,
  rexFlake,
  ...
}:

let
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink dotLinkWith;

  rataflow-view =
    if rataflowSrc == null then
      null
    else
      pkgs.callPackage ../../pkgs/rataflow-view.nix { inherit rataflowSrc; };

  tb-vim = pkgs.callPackage ../../pkgs/tb-vim.nix { };

  tasktrace = pkgs.callPackage ../../pkgs/tasktrace.nix { };

  baoExec = import ../../lib/bao-exec.nix { inherit lib pkgs; };
  bao-exec = baoExec.package;
  google-workspace-exec = pkgs.callPackage ../../packages/google-workspace-exec {
    inherit bao-exec;
    baoAddr = baoExec.addr;
  };

  playwright-mcp = pkgs.callPackage ../../pkgs/playwright-mcp.nix { };

  agent-mcp-merge = pkgs.writeShellApplication {
    name = "agent-mcp-merge";
    runtimeInputs = with pkgs; [
      jq
      coreutils
      gawk
      gnused
      gnugrep
      diffutils
    ];
    text = builtins.readFile ../../../scripts/agent-mcp-merge;
  };
in

{
  imports = [
    rexFlake.homeManagerModules.default
    ./sops.nix
    ./links.nix
    ./pi.nix
  ];

  config = {

    home.stateVersion = "24.11";

    home.packages =
      [
        tb-vim
        tasktrace
        bao-exec
        google-workspace-exec
        playwright-mcp
      ]
      ++ lib.optional (rataflow-view != null) rataflow-view
      ++ (
        with pkgs;
        [
          gh
          git
          jq
          yq-go
          ripgrep
          fd
          fzf
          bat
          eza
          zoxide
          starship
          tmux
          less
          coreutils
          gnugrep
          gnused
          curl
          wget
          unzip
          lazygit
          gnupg
          tree
          htop
          pandoc
          ffmpeg
          vhs
          imagemagick
          vim
          zsh
          mosh
          screen
          byobu
          go
          nodejs
          luarocks
          jdk21_headless
          neovim
          delta
          claude-code
          codex
          just
          mermaid-cli
          openssh
          rsync
          rustup
          uv
          terraform
          awscli2
          azure-nixpkgs.legacyPackages.${pkgs.stdenv.hostPlatform.system}.azure-cli
          openbao
          _1password-cli
          kubectl
          kubernetes-helm
          k9s
          google-cloud-sdk
          antigravity-cli
        ]
      )
      ++ [ config.fleet.pi.package ];

    programs.home-manager.enable = true;

    programs.nix-index.enable = true;

    programs.rex = {
      enable = true;
      sshGuard = lib.mkDefault config.programs.ssh.enable;
    };

    assertions = [
      {
        assertion = pkgs.terraform.version == "1.17.1";
        message = "terraform is ${pkgs.terraform.version}, but the provisioning runbooks and live runs pin 1.17.1 (ops/provision/terraform/*/README.md). Update those runbooks in the same change as this pin, or hold nixpkgs.";
      }
      {
        assertion = pkgs.awscli2.version == "2.36.31";
        message = "awscli2 is ${pkgs.awscli2.version} (the `aws` executable), but the provisioning runbooks pin 2.36.31 (ops/provision/terraform/*/README.md). Update those runbooks in the same change as this pin, or hold nixpkgs.";
      }
      {
        assertion = pkgs.openbao.version == "2.7.2";
        message = "openbao is ${pkgs.openbao.version} (the `bao` executable), but the homelab OpenBao node runs 2.7.2 and the client must speak it. Bump the pin here in a reviewed change, or hold nixpkgs.";
      }
    ];

    fleet.dotLinks = lib.mkMerge [
      (
        builtins.removeAttrs (dotLink ".config/git" "git/.config/git") [ ".config/git/ssh-rewrite" ]
        // dotLink ".config/lazygit" "git/.config/lazygit"
        // dotLink ".config/nvim" "nvim/.config/nvim"
        // dotLink ".markdownlint-cli2.yaml" "nvim/.markdownlint-cli2.yaml"
        // dotLink ".tmux.conf" "tmux/.tmux.conf"
        // dotLink ".config/starship.toml" "starship/.config/starship.toml"
        // dotLinkWith { force = true; } ".profile" "profile/.profile"
        // dotLink ".config/gh-dash" "gh-dash/.config/gh-dash"
        // dotLink ".local/bin" "gh-dash/.local/bin"
        // dotLink ".config/tuicr" "tuicr/.config/tuicr"
      )
      (lib.mkIf (config.fleet.dotfiles.mode == "live") (
        dotLink ".config/git/ssh-rewrite" "git/.config/git/ssh-rewrite"
      ))
    ];

    home.activation.agentMcpServers = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      run ${lib.getExe agent-mcp-merge} ${../../../agent-mcp/claude.json} ${../../../agent-mcp/codex.toml}
    '';

    home.activation.rexClaudeHook = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      run ${lib.getExe config.programs.rex.package} skill setup --agent claude --autostart=false >/dev/null \
        || echo "rex: rex skill setup --agent claude failed; Claude Code sessions will not resume after a Rex restart" >&2
    '';

    home.sessionVariables = {
      EDITOR = "nvim";
      VISUAL = "nvim";
      PAGER = "less";
      LESS = "-R";

      GOPATH = "${config.home.homeDirectory}/go";
      RUSTUP_HOME = "${config.home.homeDirectory}/.rustup";
      CARGO_HOME = "${config.home.homeDirectory}/.cargo";

      XDG_CONFIG_HOME = config.xdg.configHome;
      COLORTERM = "truecolor";
      PI_CLIPBOARD_OSC52 = "1";
      HOMEBREW_NO_AUTO_UPDATE = "1";
      BAO_EXEC_ADDR = baoExec.addr;
    };

    home.sessionPath = [
      "$HOME/.nix-profile/bin"
      "$HOME/.pi/agent/bin"
      "$HOME/.local/bin"
      "$HOME/bin"
      "$HOME/go/bin"
      "$HOME/.bun/bin"
    ];

    programs.zsh = {
      enable = true;

      oh-my-zsh = {
        enable = true;
        plugins = [
          "git"
          "extract"
          "colored-man-pages"
          "history"
        ];
        extraConfig = ''DISABLE_AUTO_TITLE="true"'';
      };
      syntaxHighlighting.enable = true;
      autosuggestion.enable = true;

      initContent = builtins.readFile ../../../zsh/.zshrc;
      envExtra = builtins.readFile ../../../zsh/.zshenv;

      shellAliases = {
        ls = "eza --icons -l";
        rg = "rg --hidden";
        inv = "uv run inv";
        ghd = "gh dash";
      };
    };

    programs.starship.enable = true;
    programs.zoxide.enable = true;
    programs.direnv.enable = true;

    programs.fzf = {
      enable = true;
      defaultCommand = ''rg --hidden --ignore .git -g ""'';
    };
  };
}
