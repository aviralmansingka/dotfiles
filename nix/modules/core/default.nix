# The core user environment. Every host and every profile imports this module, so
# anything here must be true on Ubuntu 24.04 and on macOS alike.
#
# Core is the union of every user-space tool any host carries, and nothing else:
# no host path (nothing under /home, /Users or /usr/local), no systemd unit, no
# launchd agent, no sops secret, and no package that fails to evaluate on either
# x86_64-linux or aarch64-darwin. Those belong to the platform and host modules
# that import this one. `scripts/test-nix-layers.sh core` enforces the rule.
{
  config,
  pkgs,
  lib,
  rataflowSrc ? null,
  ...
}:

let
  inherit (import ../../lib/dot-link.nix { inherit lib; }) dotLink dotLinkWith;

  # In-repo crate: the visualize skill's renderer. It arrives as a flake input
  # argument; when the module is evaluated outside the flake (a bare nix-build)
  # the package is simply absent instead of failing the whole profile.
  rataflow-view =
    if rataflowSrc == null then
      null
    else
      pkgs.callPackage ../../pkgs/rataflow-view.nix { inherit rataflowSrc; };

  # In-repo script package: vim keys for terminal-browser tabs. The source
  # lives in scripts/tb-vim, so no flake input is needed.
  tb-vim = pkgs.callPackage ../../pkgs/tb-vim.nix { };

  # In-repo script package: the attention-span collector and the `tasktrace-hook`
  # AeroSpace runs. AeroSpace hooks get a bare PATH, so this ships a wrapper
  # with python3 in it instead of a shim that would need `uv`.
  tasktrace = pkgs.callPackage ../../pkgs/tasktrace.nix { };

  # `bao-exec PATH -- COMMAND`: read one OpenBao KV entry into one command's
  # environment (mission openbao-secret-delivery, S03). Every host gets it,
  # because every host has, or will have, an OpenBao access file.
  bao-exec = (import ../../lib/bao-exec.nix { inherit lib pkgs; }).package;

  # The Playwright MCP server on CHROME_PATH (nix-common-core S06). It names no
  # browser, so core stays browser-free: the platform layer sets CHROME_PATH.
  playwright-mcp = pkgs.callPackage ../../pkgs/playwright-mcp.nix { };

  # Merges agent-mcp/{claude.json,codex.toml} into the two CLIs' own config
  # files at activation (the agentMcpServers step below). Not on PATH.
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
    ./sops.nix
    # dotLink's link half: live links into the host's checkout, or store copies.
    ./links.nix
    # The Pi CLI, its agent tree and its materialized settings, on every host.
    ./pi.nix
  ];

  config = {

    home.stateVersion = "24.11";

    home.packages =
      [
        tb-vim
        tasktrace
        bao-exec
        playwright-mcp
      ]
      ++ lib.optional (rataflow-view != null) rataflow-view
      ++ (
        with pkgs;
        [
          # gh is a profile tool on both platforms: the remote profile installed
          # it from the apt-owned set, and the Mac used to get it from Homebrew.
          # One package here covers both, and the `ghd` alias below assumes it is
          # on PATH.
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
          # User tools both profiles need; each profile used to declare its own
          # copy, and this module owns them once now.
          gnupg
          # The set the fleet used to install with apt from a hand-kept list. The
          # apt copies stay installed on the Ubuntu hosts, but these profile
          # packages are the ones a shell resolves, so one declaration serves
          # Ubuntu and NixOS alike. gh, git, jq, ripgrep, fd, fzf, bat and tmux
          # are already above; `go` and `nodejs` are what the NixOS module used to
          # add for itself.
          tree
          htop
          pandoc
          ffmpeg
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
          # The editor and the diff pager are profile tools, not version-managed
          # ones: the shell text calls plain `nvim`, and delta is on PATH on both
          # platforms.
          neovim
          delta
          # The two vendor coding-agent CLIs. They are profile tools: the flake
          # lock names the version, every host resolves the same binary, and no
          # host carries a second copy from Homebrew or npm. Both are subscription
          # clients — pi-claude-code and the pi Codex provider drive them as a
          # model transport — so the CLI version matters as much as the model list
          # behind it.
          claude-code
          codex
          just
          mermaid-cli
          openssh
          rsync
          rustup
          uv
          # The provisioning toolchain for ops/provision, pinned exactly like the
          # coding-agent CLIs: both binaries come from the flake pin, never from
          # Homebrew or a PATH entry the operator happens to have.
          #
          # The pinned nixpkgs resolves terraform 1.17.1 (one of the two versions
          # the live AWS runs used; 1.5.7 was the other) and awscli2 2.36.31, whose
          # package ships the `aws` executable this repository's runbooks call.
          # Both provisioning roots declare `required_version = ">= 1.5.0"`, so
          # 1.17.1 satisfies them without a range change. The assertions below fail
          # evaluation if a flake update moves either version, so bumping them is a
          # reviewed edit here rather than silent drift across runs.
          terraform
          awscli2
          # The OpenBao client the provisioning service talks to the secrets
          # store with. nixpkgs calls the attribute `openbao` though the package
          # ships the `bao` executable, which is the name every runbook and the
          # service config use (ops/provision/config/service.example.yaml). The
          # pinned nixpkgs resolves openbao 2.7.2, the version the homelab node
          # itself reports; the assertion below fails evaluation if a flake update
          # moves it, so a bump is a reviewed edit here rather than a client that
          # drifts under a live run.
          openbao
          # The 1Password CLI is how any host fetches the admin age key from
          # 1Password. Only the CLI is managed here, not the 1Password desktop
          # app. nixpkgs spells the attribute `_1password-cli` (leading
          # underscore) though the package name is plain `1password-cli`, and it
          # is unfree; both flake constructors set config.allowUnfree.
          _1password-cli
          # Cloud and cluster CLIs, declared once for every host. awscli2 and
          # terraform are above with the provisioning pins; terraform is unfree
          # (BUSL) like the CLI above, which is why both constructors set
          # config.allowUnfree. The Kubernetes trio and gcloud used to live in
          # the homelab and devbox modules only; core carries the union, so no
          # host module re-declares one.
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

    # Exact-version gate for the provisioning toolchain. Terraform, the AWS CLI
    # and the OpenBao client are the binaries ops/provision's runbooks name, so an
    # unnoticed flake update must not change them underneath a live run.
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

    # The repository's dotfiles every host carries, each placed by dotLink
    # (nix/lib/dot-link.nix): a live link into the host's checkout, or a store
    # copy on a pinned host (nix/modules/core/links.nix). These were the stow
    # packages git, nvim, tmux, starship, profile, gh-dash and tuicr; ./pi.nix
    # links the agents and pi packages, the platform layers the rest.
    fleet.dotLinks = lib.mkMerge [
      (
        # git and lazygit. ssh-rewrite (the `insteadOf` that turns GitHub
        # HTTPS URLs into SSH ones) is held back here and linked below on live
        # hosts only: a fleet host has no GitHub SSH key, so the rewrite would
        # break its HTTPS clones. The tracked config includes it by a relative
        # path, which git resolves next to ~/.config/git/config and skips when
        # the file is not there (scripts/test-nix-layers.sh `links`, L6).
        builtins.removeAttrs (dotLink ".config/git" "git/.config/git") [ ".config/git/ssh-rewrite" ]
        // dotLink ".config/lazygit" "git/.config/lazygit"
        // dotLink ".config/nvim" "nvim/.config/nvim"
        # The global markdownlint config every project picks up (the nvim
        # package's one root file).
        // dotLink ".markdownlint-cli2.yaml" "nvim/.markdownlint-cli2.yaml"
        // dotLink ".tmux.conf" "tmux/.tmux.conf"
        // dotLink ".config/starship.toml" "starship/.config/starship.toml"
        # Ubuntu's skeleton ships a ~/.profile, which would stop the first switch
        # on a fresh host; the profile's copy replaces it.
        // dotLinkWith { force = true; } ".profile" "profile/.profile"
        // dotLink ".config/gh-dash" "gh-dash/.config/gh-dash"
        // dotLink ".local/bin" "gh-dash/.local/bin"
        // dotLink ".config/tuicr" "tuicr/.config/tuicr"
      )
      # Live hosts only (a checkout, and so a GitHub SSH key: the macbook, the
      # devbox, the homelab).
      (lib.mkIf (config.fleet.dotfiles.mode == "live") (
        dotLink ".config/git/ssh-rewrite" "git/.config/git/ssh-rewrite"
      ))
    ];

    # The repository's MCP servers for Claude Code and Codex (today the one
    # Playwright server, `playwright-mcp` above), merged into each CLI's own
    # config on every switch: ~/.claude.json and ~/.codex/config.toml are
    # rewritten by the CLIs themselves, so neither can be a link
    # (scripts/agent-mcp-merge says exactly what is replaced and what is kept).
    home.activation.agentMcpServers = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      run ${lib.getExe agent-mcp-merge} ${../../../agent-mcp/claude.json} ${../../../agent-mcp/codex.toml}
    '';

    # Ghostty's terminfo entry is a compiled file, not a linked one. It used to be
    # a `tic` call in install.sh; the profile owns it now, so the activation
    # compiles it from the repo copy whenever `tic` is available.
    home.activation.ghosttyTerminfo = lib.hm.dag.entryAfter [ "writeBoundary" ] ''
      if command -v tic >/dev/null 2>&1; then
        mkdir -p "$HOME/.terminfo"
        tic -x -w ${../../../terminfo/xterm-ghostty.terminfo} >/dev/null 2>&1 || true
      fi
    '';

    # A stable editor and pager contract for tools that do not read the shell rc.
    # Every machine-neutral export the tracked zsh files carried lives here now:
    # Home Manager writes them to hm-session-vars.sh, ~/.zprofile sources that at
    # login, and zsh/.zshenv sources it for shells that never read ~/.zprofile.
    home.sessionVariables = {
      EDITOR = "nvim";
      VISUAL = "nvim";
      PAGER = "less";
      LESS = "-R";

      # Each profile declared these three before, and the MacBook copy hardcoded
      # /Users/aviral. Building them from the home directory is what lets one
      # declaration hold on both platforms.
      GOPATH = "${config.home.homeDirectory}/go";
      RUSTUP_HOME = "${config.home.homeDirectory}/.rustup";
      CARGO_HOME = "${config.home.homeDirectory}/.cargo";

      XDG_CONFIG_HOME = config.xdg.configHome;
      # Pi reads COLORTERM to decide whether to emit 24-bit colors under SSH/tmux.
      COLORTERM = "truecolor";
      # Also send copies over OSC 52 after the local clipboard write, so a remote
      # attach without SSH variables still copies.
      PI_CLIPBOARD_OSC52 = "1";
      HOMEBREW_NO_AUTO_UPDATE = "1";
    };

    # PATH, in Home Manager's one list: it prepends these to the inherited PATH in
    # this order, so the Nix profile comes first and beats a /usr/bin/nix a
    # distribution package may have left behind. Directories that belong to a
    # single platform are added by that platform's module (see nix/modules/linux).
    #
    # `~/.cargo/bin` is deliberately absent: it held only cargo-installed
    # duplicates of tools the profile now ships (`bob`, `delta`, `rataflow-view`),
    # and an earlier entry here kept shadowing the profile copies. `cargo` itself
    # is a profile package, so a `cargo install` is still possible; its output just
    # needs an explicit path, which is the point.
    home.sessionPath = [
      "$HOME/.nix-profile/bin"
      # pi and rex binaries; a login shell needs them for `sh -lc 'command -v rex'`.
      "$HOME/.pi/agent/bin"
      "$HOME/.local/bin"
      "$HOME/bin"
      "$HOME/go/bin"
      "$HOME/.bun/bin"
      # /usr/local/bin is a host path: the platform modules (nix/modules/linux,
      # nix/modules/macbook) append it, behind every entry above.
    ];

    # The shell is the profile's now: Home Manager writes ~/.zshenv, ~/.zprofile
    # and ~/.zshrc, so no link places the zsh directory. The editable text
    # stays in the repo and is read at evaluation time, which keeps the files the
    # single place a human edits them.
    programs.zsh = {
      enable = true;

      oh-my-zsh = {
        enable = true;
        # zsh-syntax-highlighting and zsh-autosuggestions are not oh-my-zsh
        # plugins upstream (the tracked .zshrc kept them in
        # ~/.oh-my-zsh/custom/plugins), so naming them here would only make
        # oh-my-zsh print "plugin not found" at every shell start. Their own
        # modules below load the same two features from real packages.
        plugins = [
          "git"
          "extract"
          "colored-man-pages"
          "history"
        ];
        # Read before oh-my-zsh.sh is sourced, which is when the framework decides
        # whether to program the terminal title.
        extraConfig = ''DISABLE_AUTO_TITLE="true"'';
      };
      syntaxHighlighting.enable = true;
      autosuggestion.enable = true;

      # zsh/.zshrc is the reference text for the interactive shell, zsh/.zshenv
      # for every zsh invocation. Both are read, never copied, so an edit in zsh/
      # lands on the next switch.
      initContent = builtins.readFile ../../../zsh/.zshrc;
      envExtra = builtins.readFile ../../../zsh/.zshenv;

      # The four aliases zsh/.zshrc used to define. Home Manager writes them at
      # the end of the generated ~/.zshrc, after every initContent line, so a
      # function of the same name in the shell text cannot shadow them.
      shellAliases = {
        ls = "eza --icons -l";
        rg = "rg --hidden";
        inv = "uv run inv";
        ghd = "gh dash";
      };
    };

    # The tool hooks zsh/.zshrc used to eval behind a `command -v` guard. Each
    # module writes the init line into programs.zsh.initContent itself, and its
    # zsh integration option defaults to `programs.zsh.enable`, so enabling the
    # program is the whole declaration.
    programs.starship.enable = true;
    programs.zoxide.enable = true;
    programs.direnv.enable = true;

    # FZF_DEFAULT_COMMAND, the same value .zshrc used to export. The module writes
    # it to the generated hm-session-vars.sh, so non-zsh callers keep it too.
    # enableZshIntegration brings fzf's completion and key bindings (`Ctrl-R`,
    # `Ctrl-T`, `Alt-C`), which no tracked file ever wired up.
    programs.fzf = {
      enable = true;
      defaultCommand = ''rg --hidden --ignore .git -g ""'';
    };
  };
}
