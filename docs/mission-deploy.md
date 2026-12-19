# Deploy the mission infrastructure

Install the CLI on the lab, connect Slack, GitHub and Linear, optionally move the bus
to Modal, and prove it with `mission doctor`. Tokens never go in the repo:
[secrets.md](secrets.md) covers OpenBao, [provisioning.md](provisioning.md) the lab.

1. Install on the lab. A new binary migrates a file bus when it first opens it, and
   older binaries then refuse that bus, so back it up first. To roll back, stop the
   services, reinstall the old revision and copy the backup over `bus.db`.

   ```sh
   ssh homelab
   cd ~/dotfiles && git pull --ff-only
   bus=${MISSION_BUS:-$HOME/.local/state/mission/bus.db}
   python3 -c 'import sqlite3, sys; sqlite3.connect(sys.argv[1]).backup(sqlite3.connect(sys.argv[2]))' "$bus" "$bus.$(date +%Y%m%d-%H%M%S).bak"
   ./scripts/install-missions
   mission doctor
   ```

2. Create the Slack app from the manifest `go/mission/slack-app.yaml` at
   api.slack.com/apps. Add an app-level token with `connections:write`, install the
   app, `/invite` it to each channel, and map channels and users in `slack.yaml`
   ([README](../go/mission/README.md#slack-sync)).

3. Map repos in `github.yaml` and teams in `linear.yaml`, also under
   `~/.config/mission/` ([GitHub](../go/mission/README.md#github-sync),
   [Linear](../go/mission/README.md#linear-sync)). Put `MISSION_SLACK_APP_TOKEN`,
   `MISSION_SLACK_BOT_TOKEN`, `GITHUB_TOKEN` and `LINEAR_API_KEY` in `sync.env` there,
   mode 600, and try one pass:

   ```sh
   set -a; . ~/.config/mission/sync.env; set +a
   mission github run --once
   mission linear run --once
   ```

4. Run every configured bridge as one user service:

   ```sh
   mkdir -p ~/.config/systemd/user
   cat > ~/.config/systemd/user/mission-sync.service <<'EOF'
   [Unit]
   Description=Mission Slack, GitHub and Linear sync
   [Service]
   EnvironmentFile=%h/.config/mission/sync.env
   ExecStart=%h/.local/bin/mission sync run
   Restart=on-failure
   [Install]
   WantedBy=default.target
   EOF
   systemctl --user daemon-reload && systemctl --user enable --now mission-sync
   ```

5. Optionally move the bus to Modal. Set up PlanetScale, R2 and `cloud.env` with
   steps 1 to 3 of the [Modal README](../infra/modal/mission/README.md#setup), and
   Slack with its step 5. Then deploy and smoke-test from the dotfiles checkout:

   ```sh
   just modal-secrets
   just modal-deploy
   just modal-smoke
   ```

   On each machine, set `MISSION_BUS=https://WORKSPACE--mission-api.modal.run` in
   the shell profile and `sync.env`, and copy `~/.config/mission/remote.env` (the
   token). On the lab, move `slack.yaml` aside, since Modal now runs Slack, and
   `systemctl --user restart mission-sync`.

6. Check it worked: `mission doctor` prints `ok` on every line (with dispatch up,
   `mission doctor --agent captain` also proves an agent turn).
   `journalctl --user -u mission-sync` is quiet, a Slack post shows in
   `mission read CHANNEL --last 1`, and PRs show in `mission read github/REPO`.

If it fails: `doctor` names the failing check; `FAIL token` means `MISSION_BUS_TOKEN`
or `~/.config/mission/remote.env` is wrong. `set ... in the environment` means
`sync.env` was not loaded. `store is at N, this build knows M` means an older
binary met a migrated bus: install the newer one or restore the backup.
