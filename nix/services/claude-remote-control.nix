{
  systemd.user.services.claude-remote-control = {
    Unit = {
      Description = "Claude Remote Control: this machine as a device for claude.ai projects";
      After = [ "network-online.target" ];
      Wants = [ "network-online.target" ];
      ConditionPathExists = [ "%h/.claude/.credentials.json" ];
      StartLimitIntervalSec = 0;
    };
    Service = {
      Type = "simple";
      WorkingDirectory = "%h/dotfiles";
      ExecStart = "%h/.nix-profile/bin/claude remote-control --spawn same-dir";
      Restart = "always";
      RestartSec = 30;
      Environment = [ "PATH=%h/.nix-profile/bin:%h/.local/bin:/usr/local/bin:/usr/bin:/bin" ];
      StandardOutput = "journal";
      StandardError = "journal";
    };
    Install.WantedBy = [ "default.target" ];
  };
}
