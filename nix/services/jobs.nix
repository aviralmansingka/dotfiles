let
  home = "@home@";
in
{
  "com.aviral.dotfiles-auto-sync" = {
    name = "dotfiles-auto-sync";
    description = "Auto-sync dotfiles with remote every 5 minutes";

    argv = [ "${home}/dotfiles/scripts/auto-git-sync" "--daemon" ];
    workingDirectory = "${home}/dotfiles";
    interpreter = {
      linux = "/bin/bash";
      darwin = "/bin/zsh";
    };

    environment = [
      {
        name = "REPO_DIR";
        value = "${home}/dotfiles";
      }
      {
        name = "TARGET_BRANCH";
        value = "main";
      }
      {
        name = "SYNC_INTERVAL_SECONDS";
        value = "300";
      }
      {
        name = "STATE_DIR";
        value = "${home}/.local/state/auto-git-sync/dotfiles";
      }
    ];

    restart = {
      policy = "always";
      delaySeconds = 15;
    };

    enable = {
      darwin = true;
      linux = false;
    };
  };

  "com.aviral.vault-auto-sync" = {
    name = "vault-auto-sync";
    description = "Auto-sync Obsidian vault with remote every 5 minutes";

    argv = [ "${home}/dotfiles/scripts/auto-git-sync" "--daemon" ];
    workingDirectory = "${home}/dotfiles";
    interpreter = {
      linux = "/bin/bash";
      darwin = "/bin/zsh";
    };

    environment = [
      {
        name = "REPO_DIR";
        value = "${home}/vault";
      }
      {
        name = "TARGET_BRANCH";
        value = "main";
      }
      {
        name = "SYNC_INTERVAL_SECONDS";
        value = "300";
      }
      {
        name = "STATE_DIR";
        value = "${home}/.local/state/auto-git-sync/vault";
      }
    ];

    restart = {
      policy = "always";
      delaySeconds = 15;
    };

    enable = {
      darwin = true;
      linux = "host";
    };
  };
}
