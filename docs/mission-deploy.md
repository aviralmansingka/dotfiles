# Deploy the mission infrastructure

The bus runs on Modal over PlanetScale Postgres and R2. Every value lives in OpenBao on the lab
([secrets.md](secrets.md)), so the Mac, the lab, the devbox and Claude cloud sessions all reach one
bus with no value in a file you edit or on a command line. Two KV entries hold everything:

| Entry | Holds | Readable by |
| --- | --- | --- |
| `shared/mission-cloud` | `MISSION_BUS` (Postgres URL), `MISSION_BUS_TOKENS`, the four `MISSION_R2_*`, `MODAL_TOKEN_ID`, `MODAL_TOKEN_SECRET`, optionally `MISSION_SLACK_SIGNING_SECRET`, `MISSION_SLACK_BOT_TOKEN`, `ANTHROPIC_API_KEY` | macbook, homelab |
| `shared/mission` | `MISSION_BUS_URL` (the `api` URL), `MISSION_BUS_TOKEN` (your user token), `MISSION_USER` (your bus user) | macbook, homelab, devbox |
| `shared/mission-linear` | `MISSION_LINEAR_CLIENT_ID`, `MISSION_LINEAR_CLIENT_SECRET`, `MISSION_LINEAR_REFRESH_TOKEN` (from the login), `MISSION_LINEAR_STATE_KEY` (generated) | macbook, homelab |
| `shared/mission-github-app` | `MISSION_GITHUB_APP_ID`, `MISSION_GITHUB_INSTALLATION_ID`, `MISSION_GITHUB_APP_PRIVATE_KEY` (the PEM, base64) | macbook, homelab |

Pi's sandboxed turns use OpenGateway through `shared/opengateway`, which is already there.

## Before the cloud: share the lab's bus

Until the accounts in step 1 exist, the lab serves its own bus to the Mac over the tailnet, so a
tag from the Mac reaches Cody and the crew on the lab. On the lab:

```sh
cd ~/dotfiles && git pull --ff-only && ./scripts/install-missions
just mission-lab-init
just switch
```

`mission-lab-init` puts fresh tokens in `host/homelab/mission-serve` and the lab's address in
`shared/mission`. `mission-serve` serves the bus on loopback, and `mission-serve-tailnet` publishes
it at `https://<lab>.ts.net:7443` through Tailscale Serve, which holds the TLS certificate. Then run
step 4 on the Mac. Running `mission-lab-init` again rotates the tokens; rerun step 4 after it.
`just mission-cloud-deploy` later replaces `shared/mission`, so step 4 moves every host to the cloud.

## 1. Accounts

Do these once, in a browser. Keep each value at hand for step 2; nothing is saved yet.

- **Modal**: modal.com, Settings, API Tokens, **New Token**. Copy the token ID and secret.
- **PlanetScale Postgres**: create a database with the **Postgres** engine, create a role, copy the
  **PgBouncer** URL with `sslmode=verify-full`, and enable `unaccent` under **Extensions**.
- **Cloudflare R2**: create the bucket `mission-attachments`, then an API token with **Object Read &
  Write** on that bucket only. Copy the account ID, access key ID and secret access key.
- **Slack** (optional): create the app from `go/mission/slack-app.yaml` and copy the signing secret
  and bot token. Map channels in `~/.config/mission/slack.yaml` on the deploying machine
  ([Modal README, step 5](../infra/modal/mission/README.md#5-slack)).
  To tag Cody, the commander, from Slack, see [mission-slack.md](mission-slack.md).

The grants for both entries are in `nix/services/openbao-host-shared.json`. Apply them once on the
lab after a switch, since Nix renders the host policies from that file:
`ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`.

## 2. Store the values (Mac)

```sh
cd ~/dotfiles && just mission-cloud-init
```

It prompts silently for each value, generates the bus tokens for `$USER` and
`$USER/commander`, and writes `shared/mission-cloud` through `ssh homelab openbao-hosts put-env`
from stdin. Expected: one `wrote secret/shared/mission-cloud version N … field(s): …` line, with
no values. On the lab it calls `openbao-hosts` directly.

## 3. Deploy (Mac or lab)

```sh
just mission-cloud-deploy
```

Under `bao-exec shared/mission-cloud -- bao-exec shared/opengateway`, it creates the Modal secrets,
builds, runs `modal deploy`, and runs `mission doctor` against the new `api` URL with your user
token. Only when doctor passes does it write `shared/mission` and print the URL, for example
`https://WORKSPACE--mission-api.modal.run`.

## 4. Point each host at the bus (Mac, lab, devbox)

```sh
cd ~/dotfiles && git pull --ff-only && ./scripts/install-missions
just mission-remote
mission doctor
```

It writes `~/.config/mission/remote.env` (mode 600) with `MISSION_BUS`, `MISSION_BUS_TOKEN` and
`MISSION_USER`, so a Mac whose login differs from the lab's still acts as your bus user.
`mission` uses that bus whenever `MISSION_BUS` is unset in the environment, and so do Pi's missions
extension and anything else that runs `mission`. An exported `MISSION_BUS` still wins. Delete
`remote.env` to return a host to its local bus.

On the lab, Modal now runs Slack, so move `~/.config/mission/slack.yaml` aside. The GitHub and
Linear bridges (`github.yaml`, `linear.yaml` and `sync.env`, see the
[README](../go/mission/README.md#github-sync)) write links that need the database itself, so give
`mission-sync.service` this `ExecStart`:

```ini
ExecStart=/bin/sh -lc 'exec bao-exec shared/mission-cloud -- mission sync run'
```

Then run `systemctl --user daemon-reload && systemctl --user restart mission-sync`.

## 5. Claude cloud sessions

The parent session configures the cloud environment, not you:

- the setup script is `infra/cloud-session/setup.sh`, which builds `mission` and installs the
  missions skill;
- the environment variables are `MISSION_BUS=<api URL>`, `MISSION_BUS_TOKEN=proxy-injected`,
  `USER=<your user>` and `MISSION_ACTOR=commander`;
- a network credential for the `api` host is the value `just mission-cloud-token` prints (run it on
  the Mac, paste it into the credential form, never into chat). The proxy swaps it into the
  `Authorization: Bearer` header, so the session only ever sees the placeholder and acts as
  `$USER/commander`: it may define and edit missions, retry steps and chat, but only you start,
  stop, accept or cancel.

## 6. Verify

- `mission doctor` on each host prints `ok` on every line.
- `just modal-smoke --agent captain` also proves dispatch and a sandboxed agent turn.
- In a cloud session, `mission doctor` passes as `$USER/commander`.

If it fails: `FAIL token` means the host's `remote.env` is stale (run `just mission-remote`).
`bao-exec: … 73` from `mission-remote` means step 3 has not run, and `72` means the host has no
grant (run `just switch`, then `openbao-hosts converge`, on the lab).

## 7. GitHub App for agent turns

Agents reach GitHub as an App, never as you. Each turn gets an installation token that lasts an
hour and covers only the repos its channel maps to; the App's private key stays in the dispatch
container.

1. On the Mac, signed in to GitHub as yourself, open this link. It fills in the registration with
   the permissions agents need (Contents, Issues and Pull requests read and write, Metadata read)
   and no webhook. Change the name if GitHub says it is taken, then press **Create GitHub App**.

   ```
   https://github.com/settings/apps/new?name=mission-agents&description=Mission%20agent%20turns&url=https%3A%2F%2Fgithub.com%2Faviralmansingka%2Fdotfiles&public=false&webhook_active=false&contents=write&issues=write&pull_requests=write&metadata=read
   ```

2. On the App's **General** page, note the **App ID**. Under **Private keys**, press **Generate a
   private key**; the browser downloads `<name>.<date>.private-key.pem`.
3. **Install App**, pick your account, choose **Only select repositories** and select `dotfiles`,
   the vault notes repo and the missions repo. After **Install**, the page's URL ends in the
   installation ID: `github.com/settings/installations/<ID>`.
4. Store the three values (Mac). It prompts silently for the App ID and the installation ID, reads
   the key from the file, and writes `shared/mission-github-app` through
   `ssh homelab openbao-hosts put-env`:

   ```sh
   cd ~/dotfiles && just mission-cloud-github-app ~/Downloads/<name>.<date>.private-key.pem
   rm ~/Downloads/<name>.<date>.private-key.pem
   ```

   Expected: one `wrote secret/shared/mission-github-app version N … field(s): …` line.
5. Grant the entry: `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`.
6. `just mission-cloud-deploy`. It creates the `mission-github-app` Modal secret, and its doctor
   run prints `ok    github      minted a token for <owner>/dotfiles, …`. Without the entry the
   deploy goes on and says agent turns get no GitHub token.

The repos are config: `github:` in `infra/modal/mission/dispatch.yaml` lists the default repos
(names the App's installation covers) and maps channels to their own, e.g.
`channels: {"m/notes-*": [vault]}`. A repo the installation does not cover fails the turn with
GitHub's 422. On the lab, set `fleet.mission.githubRepos` to wrap its dispatcher in the same
entry. To rotate the key, generate a new one on the App's page, rerun step 4 (Enter keeps both
IDs), deploy, then delete the old key on GitHub.

## 8. Linear OAuth app for agent turns

Agents act in Linear as the app (`actor=app`), never as you. Each turn gets an access token that
lasts about a day. Linear can rotate the refresh token on each use, so after the first refresh the
current one lives in Postgres (table `credentials`), AES-GCM sealed under
`MISSION_LINEAR_STATE_KEY`; the copy in OpenBao only seeds it. A new login replaces the chain.

1. In Linear, **Settings → API → OAuth applications → New**. Name it (agents' comments show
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
3. Grant the entry: `ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch && openbao-hosts converge'`.
4. `just mission-cloud-deploy`. It creates the `mission-linear` Modal secret, and its doctor run
   refreshes against Postgres and prints `ok    linear      minted a token for <workspace> as <app>, …`.

`FAIL linear … invalid_grant` means the refresh token was revoked or the chain broke: rerun step 2
and deploy. To rotate the client secret, rotate it on the app's page, then rerun step 2 (Enter
keeps the client ID). Rerunning step 2 keeps the state key; delete the entry first to change it.

## Rotate a value

1. Change it at its provider (a new Modal token, R2 key, Postgres password…).
2. `just mission-cloud-init`: press Enter to keep every other value; paste only the new one. Add
   `--rotate-tokens` to replace both bus tokens.
3. `just mission-cloud-deploy`.
4. After rotating tokens: `just mission-remote` on each host, and replace the cloud credential with
   the new `just mission-cloud-token` value.
