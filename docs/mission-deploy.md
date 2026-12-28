# Deploy the mission infrastructure

The lab runs the bus, Slack and every agent turn, and serves the bus to the other devices over
Tailscale. Nothing is on the public internet. Every value lives in OpenBao on the lab
([secrets.md](secrets.md)), so no value sits in a file you edit or on a command line:

| Entry | Holds | Readable by |
| --- | --- | --- |
| `host/homelab/mission-serve` | `MISSION_BUS_TOKENS`, the tokens `mission-serve` accepts | homelab |
| `host/homelab/mission-tracker` | how `mission-serve` reads trackers: `LINEAR_API_KEY`, `MISSION_LINEAR_OWNER` (your Linear user id), `MISSION_TRACKER_OWNER_ACTOR`; GitHub uses the lab's `gh` login unless `GITHUB_TOKEN` is here | homelab |
| `shared/mission` | `MISSION_BUS_URL` (the lab's tailnet address), `MISSION_BUS_TOKEN` (your user token), `MISSION_USER` (your bus user) | macbook, homelab, devbox |
| `shared/mission-cloud` | the four `MISSION_R2_*`, and `MISSION_BUS` (a Postgres URL) only if the bus moves to Postgres | macbook, homelab |
| `shared/mission-linear` | `MISSION_LINEAR_CLIENT_ID`, `MISSION_LINEAR_CLIENT_SECRET`, `MISSION_LINEAR_REFRESH_TOKEN` (from the login), `MISSION_LINEAR_STATE_KEY` (generated) | macbook, homelab |
| `shared/mission-github-app` | `MISSION_GITHUB_APP_ID`, `MISSION_GITHUB_INSTALLATION_ID`, `MISSION_GITHUB_APP_PRIVATE_KEY` (the PEM, base64) | macbook, homelab |

The grants are in `nix/services/openbao-host-shared.json`. After a change there, apply them on the lab:
`ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`.

## 1. Serve the bus (lab)

```sh
cd ~/dotfiles && git pull --ff-only && ./scripts/install-missions
just mission-lab-init
just switch
systemctl --user restart mission-serve mission-dispatch-commander
```

`mission-serve` does not start without `host/homelab/mission-tracker`; on a new lab, write it first with
`openbao-hosts put-env host/homelab/mission-tracker`.

`mission-lab-init` puts fresh tokens in `host/homelab/mission-serve` and the lab's address in
`shared/mission`. `mission-serve` serves the bus on loopback, and `mission-serve-tailnet` publishes
it at `https://<lab>.ts.net:7443` through Tailscale Serve, which holds the TLS certificate. Running
`mission-lab-init` again rotates the tokens, so skip it on an update; rerun step 2 on each device after it.
The restart puts the services on the new `mission`; `just switch` leaves them on the old one.

## 2. Point each device at the bus (Mac, devbox, lab)

```sh
cd ~/dotfiles && git pull --ff-only && ./scripts/install-missions
just mission-remote
mission doctor
```

The device must be on the tailnet. A device with no OpenBao login of its own reads the entry over
`ssh homelab` instead (`MISSION_LAB_HOST` names another host). This writes `~/.config/mission/remote.env` (mode 600) with
`MISSION_BUS`, `MISSION_BUS_TOKEN` and `MISSION_USER`, so a Mac whose login differs from the lab's
still acts as your bus user. `mission` uses that bus whenever `MISSION_BUS` is unset in the
environment, and so do Pi's missions extension and anything else that runs `mission`. An exported
`MISSION_BUS` still wins. Delete `remote.env` to return a device to its local bus.

### Run agents on another machine (devbox)

The devbox's Nix config runs `mission-dispatch-commander` with `homed_only: true`, so it answers only
for repos and missions that name it. On that machine, after the steps above:

```sh
just switch
mission repo add REPO --checkout ~/REPO
mission repo machine REPO "$(hostname)"
```

A `machine:HOSTNAME` label on one issue does the same for one mission. `mission repo machine REPO any`
gives the repo back to the lab. Update the lab first: the devbox's dispatcher needs a `mission-serve` that
serves the queue.

## 3. Verify

- `mission doctor` on each device prints `ok` on every line.
- `mission doctor --agent commander` also proves dispatch and an agent turn on the lab.

If it fails: `FAIL token` means the device's `remote.env` is stale (run `just mission-remote`).
`bao-exec: … 73` from `mission-remote` means step 1 has not run, and `72` means the device has no
grant (run `just switch`, then `openbao-hosts converge`, on the lab).

## 4. Back up the bus to R2 (lab)

The bus is a SQLite file on the lab, and this streams it to R2 within seconds of each change. Attachments and
mission evidence live in the bucket itself, because `nix/hosts/homelab.nix` sets `fleet.mission.files = "r2"`.
Devices send and fetch them there directly, and the lab drops any copy it fetched after an hour.

With that setting the bus services need `shared/mission-cloud`, so on a new lab do steps 1 and 2's
`just mission-cloud-init` before section 1.

1. In Cloudflare R2, create a bucket with public access off (the lab's is `battlefront`). Then, under
   **Manage API tokens**, create a token with **Object Read & Write** on that bucket only. Copy the
   account ID, the access key ID and the secret access key; the secret shows once.
2. On the lab, after step 1's `just switch`:

   ```sh
   cd ~/dotfiles && just mission-cloud-init
   just mission-lab-backup
   ```

   `mission-cloud-init` prompts silently for each value and writes `shared/mission-cloud` through
   `openbao-hosts put-env`. Press Enter at `MISSION_BUS`. To rotate one value, run it again and press
   Enter to keep the others, then rerun `just mission-lab-backup`.

   `mission-lab-backup` starts the backup, then restores a copy from R2 and compares it with the live
   bus. Expected: `restored a copy from R2 up to message N, with all K files`.

**Move existing files off the lab.** After `fleet.mission.files` first becomes `"r2"`, run section 1's
`install-missions`, `just switch` and restart together. The old `mission-serve` cannot read a file once it has
left the lab. Then run `just mission-remote` on the lab as well: only its bus services hold the R2 key, so its
own `mission` commands and agents have to go through `mission-serve`. Last, `systemctl --user start mission-backup-files` sends what is left and deletes local copies
older than an hour, each only after R2's checksum matches. To go back, set `"local"`, switch, and copy the
files down before the restart: `bao-exec shared/mission-cloud -- mission-backup fetch`. Delete the lab's
`~/.config/mission/remote.env` after it.

Check it again at any time: `bao-exec shared/mission-cloud -- mission-backup check`. A message posted in
the last few seconds can make it say `the backup is behind`; run it again.

**Restore.** On the lab, or on a new lab after step 1 and `just mission-cloud-init` (OpenBao lives on the
lab too, so make a new R2 token if you no longer have the old one):

```sh
just mission-lab-restore
just mission-lab-restore 2026-12-21T18:00:00Z
```

The first line restores the latest copy; the second, the bus as it was at that UTC time, up to seven days
back. The bus it replaces stays beside it in `bus.db.before-restore-<time>/`. To undo a restore, stop the
mission services and move those files back. `the backup in R2 is ahead of this bus` from
`mission-lab-backup` means the lab started with an empty bus: restore instead.

## 5. Move the bus to Postgres (optional)

The bus stays in SQLite unless something else has to read the database directly. To move it, create a
**PlanetScale Postgres** database in the region nearest the lab. Under **Settings → Roles**, press
**New role** and let it inherit `postgres`, since it creates the tables and the `unaccent` extension. Run
`just mission-cloud-init` again and give `MISSION_BUS` its **PgBouncer** URL (port 6432), not the direct
one, with `sslmode=verify-full`. Then merge `fleet.mission.bus = "postgres";` in
`nix/hosts/homelab.nix`, which also stops the backup in step 4. On the lab:

```sh
cd ~/dotfiles && git pull --ff-only && ./scripts/install-missions
just mission-lab-move
```

It points the lab's own `mission` at the lab's server, copies the whole bus once as a rehearsal and
rolls that back, then stops the bus services, copies for real, runs `just switch` and ends with
`mission doctor`. Message and mission ids do not change. Attachments and mission evidence go to R2.
`missing_files` in the output lists evidence whose file was already gone from the lab.

- The old file is closed to new writes, so a Holotable or agent that still has it open gets an error
  instead of losing a message. Restart those. A backup stays beside it as
  `bus.db.before-move-<time>`.
- If it stops before the copy commits, the services go back to the old file. If it stops after,
  run `just mission-lab-move` again and it finishes the switch.
- `already holds other data` means something wrote to the new database first. Empty it, or create a
  new one, and rerun `just mission-cloud-init`.
- If the lab runs the GitHub or Linear bridges (`mission-sync.service`), they need the database itself.
  Set `ExecStart=/bin/sh -lc 'exec bao-exec shared/mission-cloud -- mission sync run'`, then run
  `systemctl --user daemon-reload && systemctl --user restart mission-sync`.

To go back, set `fleet.mission.bus = "local";`, move `bus.db.before-move-<time>` over `bus.db`, delete
`bus.db-wal` and `bus.db-shm`, and run `just switch`. Anything written after the move stays in
PlanetScale.

## 6. GitHub App for agent turns

Agents reach GitHub as an App, never as you. Each turn gets an installation token that lasts an
hour and covers only the repos its channel maps to; the App's private key stays in the dispatcher.

1. On the Mac, signed in to GitHub as yourself, open this link. It fills in the registration with
   the permissions agents need (Contents, Issues and Pull requests read and write, Checks, Commit statuses and Metadata read)
   and no webhook. Change the name if GitHub says it is taken, then press **Create GitHub App**.

   ```
   https://github.com/settings/apps/new?name=mission-agents&description=Mission%20agent%20turns&url=https%3A%2F%2Fgithub.com%2Faviralmansingka%2Fdotfiles&public=false&webhook_active=false&contents=write&issues=write&pull_requests=write&checks=read&statuses=read&metadata=read
   ```

2. On the App's **General** page, note the **App ID**. Under **Private keys**, press **Generate a
   private key**; the browser downloads `<name>.<date>.private-key.pem`.
3. **Install App**, pick your account, choose **Only select repositories** and select `dotfiles`,
   `vault`. After **Install**, the page's URL ends in the
   installation ID: `github.com/settings/installations/<ID>`.
4. Store the three values (Mac). It prompts silently for the App ID and the installation ID, reads
   the key from the file, and writes `shared/mission-github-app` through
   `ssh homelab openbao-hosts put-env`:

   ```sh
   cd ~/dotfiles && just mission-cloud-github-app ~/Downloads/<name>.<date>.private-key.pem
   rm ~/Downloads/<name>.<date>.private-key.pem
   ```

   Expected: one `wrote secret/shared/mission-github-app version N … field(s): …` line.
5. Set `fleet.mission.githubRepos = [ "dotfiles" "vault" ];` in `nix/hosts/homelab.nix` and merge it.
   Then `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`
   grants the entry and wraps the lab's dispatcher in it.
6. On the lab, check it with the dispatcher's own config. Expect `ok    github      minted a token for …`.

   ```sh
   export MISSION_DISPATCH_CONFIG=$(systemctl --user show -p ExecStart mission-dispatch-commander |
     grep -o '/nix/store/[^ ;]*mission-dispatch-commander.yaml' | head -1)
   bao-exec shared/mission-github-app -- mission doctor
   ```

`githubRepos` names repos the App's installation covers. A repo it does not cover fails the turn with
GitHub's 422. To rotate the key, generate a new one on the App's page, rerun step 4 (Enter keeps both
IDs), restart `mission-dispatch-commander`, then delete the old key on GitHub.

## 7. Linear OAuth app for agent turns

Agents act in Linear as the app (`actor=app`), never as you. Each turn gets an access token that
lasts about a day. Linear can rotate the refresh token on each use, so after the first refresh the
current one lives in the bus database (table `credentials`), AES-GCM sealed under
`MISSION_LINEAR_STATE_KEY`; the copy in OpenBao only seeds it. A new login replaces the chain.

1. In Linear, open <https://linear.app/settings/api/applications/new>. Name it (agents' comments show
   this name), set **Callback URLs** to `http://localhost:8719/callback`, and create it. Keep the
   page open: it shows the **Client ID** and **Client secret**.
2. On the Mac, signed in to Linear as a workspace admin:

   ```sh
   cd ~/dotfiles && just mission-cloud-linear
   ```

   It prompts silently for the client ID and secret, prints an authorization link (open it,
   check the scopes `read, write, issues:create, comments:create`, and approve for the
   workspace), takes Linear's redirect on `localhost:8719`, and writes `shared/mission-linear`
   with the client, the refresh token and a generated state key through
   `ssh homelab openbao-hosts put-env`. Expected: `authorized the app in <workspace> as <app>`
   and one `wrote secret/shared/mission-linear version N … field(s): …` line.
3. A new app reaches every public team. Open <https://linear.app/settings/applications>, pick the app
   under **Authorized applications**, and under **App user**, **Team access** choose **Only select
   teams…** and the teams agents may use. Press **Update**, then **Confirm**. The app's own **Edit
   application** form does not have this setting.
4. List the keys of those teams: `fleet.mission.linearTeams = [ "MTEST" ];` in `nix/hosts/homelab.nix`, and
   merge it. While the app can reach any other team, turns get no Linear token and fail naming that
   team. Then
   `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`
   grants the entry and wraps the lab's dispatcher in it.

`FAIL linear … invalid_grant` means the refresh token was revoked or the chain broke: rerun step 2.
To rotate the client secret, rotate it on the app's page, then rerun step 2 (Enter keeps the client
ID). Rerunning step 2 keeps the state key; delete the entry first to change it.

## 8. Deploys by themselves (homelab, devbox)

Every merge to `main` reaches the homelab and then the devbox without anyone touching them.
`dotfiles-deploy.timer` runs `scripts/deploy` from the Nix store every two minutes on both machines.
`nix/hosts/homelab.nix` and `nix/hosts/devbox.nix` import `nix/services/dotfiles-deploy.nix`, which
sets the role of the machine (`DEPLOY_ROLE=homelab` or `devbox`). Fleet hosts and the Mac do not get
the unit, so the Mac stays manual.

- **Homelab, first.** It picks the newest commit on `main` whose `CI result` check is green. The devbox
  deploys only the commit the homelab last reported healthy.
- **The timer waits.** A run takes as long as it takes; the timer does not start a second run while
  one is going. The unit runs with `X-SwitchMethod = keep-old`, so a switch it makes does not stop
  the deploy that runs it.
- **A green commit that touches neither `go/mission` nor the profile** only moves the checkout.
- **Rex is never restarted.** If a deploy brings a new Rex, the report says it waits for a restart by
  hand. Open holotable windows keep the old version until they are reopened.
- **Successful deploys** post in the bus channel `deploys`.

**Pause.** On the machine, stop the timer:

```sh
systemctl --user stop dotfiles-deploy.timer
```

A run that is already going finishes. **Go on** with `systemctl --user start dotfiles-deploy.timer`.
To pause a machine for good, remove its import of `nix/services/dotfiles-deploy.nix` and switch.

**Deploy by hand.** Start the same unit once, or run the script in the checkout:

```sh
systemctl --user start dotfiles-deploy.service
~/dotfiles/scripts/deploy
```

The manual way stays available for a paused machine: `git pull --ff-only && ./scripts/install-missions`,
then `just switch` when Nix changed, then the restarts in sections 1 to 3. `scripts/deploy --check`
says what a run would pick and build, and changes nothing.

**A failure in the inbox.** A message with `mission.reason=failure` names the failed commit, what
failed and what runs now. The commit is marked failed and is not tried again; the next green commit
is tried. A failed build changes nothing and is tried three times before it reports. A failed check
after installing puts the old binary, checkout, Nix generation and, if the new version migrated the
bus, the bus snapshot back. `what runs now: <commit> (rolled back)` means the old version is live
again.

The report also says when the Mac needs `git pull --ff-only` and `./scripts/install-missions`, when
Rex waits for a restart, and when a file under `nix/services/openbao-*.json` or `*.hcl` changed: run
`openbao-hosts converge` on the lab. A checkout with local changes, local commits or another branch
is not touched; that report comes once and deploys go on when the checkout is clean.

**If the bus stays down.** A rollback that cannot bring the bus services back leaves nothing to
report with. The reason is then only in `journalctl --user -u dotfiles-deploy` on the homelab.
