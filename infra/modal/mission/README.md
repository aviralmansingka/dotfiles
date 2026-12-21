# mission on Modal

The chat bus, Slack sync, schedules and agent turns run on Modal. The data lives in a hosted
Postgres. The holotable stays on your machine and talks to the bus over HTTPS.

```
holotable / mission CLI ──HTTPS──▶ api (mission serve) ──▶ Postgres (pgbus)
   MISSION_BUS=https://…            │  /v1/call/*  bus API, bearer tokens, presigned blob URLs
                                    │  /slack/events  Slack Events API ◀── Slack
                                    └─ after writes: wake.py ──spawn──▶ dispatch_sweep, slack_sync
tick (every minute) ──▶ schedules run · slack_sync · tracker_sync · dispatch sweep (safety net)
dispatch_sweep ──▶ mission dispatch --once --drain ──▶ one Modal Sandbox per agent turn
                                                       (pi / claude / codex, posts back over HTTPS)
holotable / mission CLI ──presigned PUT/GET──▶ Cloudflare R2 (attachment bytes) ◀── api, dispatch, Slack sync
```

| Function         | What it runs                                       | Started by                     |
|------------------|----------------------------------------------------|--------------------------------|
| `api`            | `mission serve` on port 8000 (`@modal.web_server`) | HTTPS requests                 |
| `dispatch_sweep` | `mission dispatch --once --drain`                  | a person's write, and `tick`   |
| `slack_sync`     | `mission slack sync` (one outbound pass)           | every write, and `tick`        |
| `tracker_sync`   | `mission tracker sync --once` (GitHub and Linear)  | `tick`                         |
| `tick`           | `mission schedules run`, then the three above      | `modal.Cron("* * * * *")`      |

Every function scales to zero. `slack_sync` runs one container at a time, so two passes never
post the same message.

## How it works

**Bus.** `MISSION_BUS` picks the adapter: a file path is SQLite, `postgres://` is pgbus, and
`https://` is httpbus. The Modal containers use pgbus. Your machine uses httpbus.

**Long-polls.** `tags --wait`, `inbox --wait`, the holotable's live updates and typing all wait on a
cursor. The server holds one wait for at most 25 s and then answers `{"timeout": true}`. The client
asks again until its own deadline. Each request stays well under the web endpoint's request limit,
and the client needs no long-lived connection.

**Database.** pgbus holds no session state: no LISTEN/NOTIFY, no named prepared statements, and only
transaction-scoped advisory locks. It works behind a PgBouncer-style transaction pooler. Waits poll
the cursor every 100 ms. The pool is small (`MISSION_PG_POOL`, 4 per container). Every text column
is `COLLATE "C"`, so ordering and prefix matches are byte order, as in SQLite, whatever the
database's locale.

**Search** is a generated `tsvector` column with a GIN index. It uses a `mission_search` text
search configuration: the `simple` dictionary behind the `unaccent` extension, which PlanetScale
Postgres supports. Each query word becomes a prefix term (`deplo:*`), the terms are ANDed, and hits
come newest first. Snippets come from `ts_headline`, with matches in «» and `…` where the text is cut,
as in SQLite. This differs from the SQLite FTS5 search in a few ways:

- Postgres keeps a URL host or an email address as one token, so `ci` finds
  `https://ci.example/run/7` but `example` does not. FTS5 splits it at the punctuation.
- `ts_headline` picks a slightly different 16-word window around the matches.

**Attachments** live in a Cloudflare R2 bucket, at `<bucket>/<sha256>`, with the bus's cap of 25 MB
per file and 10 files per message. R2 has no egress fees. Postgres keeps only the hash in its `blobs`
table. The bytes never pass through Modal:

1. The client asks `api` to presign a PUT. The URL is valid for 15 minutes and signed with
   `x-amz-content-sha256` set to the hash, so R2 refuses bytes that don't match their key.
2. The client uploads straight to R2.
3. The client posts the message with the hashes. `api` checks each object with a HEAD request and
   records its size.
4. To read, a client asks for a presigned GET. It checks the hash and caches the file on disk.

`api` signs URLs with the `mission-r2` keys, which never leave Modal. Containers that need the
bytes, for example to upload them to Slack, read them from R2 themselves. Without `mission-r2`
(deploy with `MISSION_R2=0`), the bytes are stored in Postgres as `bytea` and move through `api`,
as a local SQLite bus keeps them in a directory next to the database.

**Dispatch.** The leases, retries, per-thread ordering and the "couldn't start" reply are
`mission dispatch`'s own, unchanged, in Postgres. On Modal, `MISSION_DISPATCH_RUNNER` points at
`sandbox_run.py`, which runs each harness command in a fresh Modal Sandbox built from the harness
image. The sandbox gets only:

- the `mission-models` secret
- the public bus URL
- one bus token for the acting agent: its own if `MISSION_BUS_TOKENS` has one, else its user's,
  never the admin token
- with `mission-github-app`, a GitHub App installation token (`GH_TOKEN`, at most an hour) for the
  repos `dispatch.yaml`'s `github:` section gives the thread's channel; git reaches `github.com`
  through it. The App's private key stays in the dispatch container.
- with `mission-linear`, a Linear access token acting as the OAuth app (`LINEAR_API_KEY`, about a
  day). The client secret and the refresh token stay in the dispatch container; Linear can rotate the
  refresh token on each use, so the newest one lives AES-GCM sealed in Postgres (`credentials`),
  under `MISSION_LINEAR_STATE_KEY`.

**Harness sessions** resume across turns. After each turn the sandbox tars `~/.pi/agent/sessions`,
`~/.claude/projects` and `~/.codex/sessions`. Dispatch stores the tarball as a blob and records its
hash on the `(actor, thread)` row in `dispatch_sessions`. The next turn in that thread starts from
it. It lives in Postgres because that row already holds the session id: the two are written together
and never disagree, and nothing expires. A Modal Dict expires idle entries. A Volume needs commit
and reload between writers.

**Wake.** After a write, `mission serve` runs `MISSION_WAKE`, which is `wake.py`. A person's write
spawns `dispatch_sweep`. Every write spawns `slack_sync`. Wakes that arrive during a run coalesce
into one more run. `tick` repeats both every minute, so a lost spawn or an expired lease recovers
within a minute. While `api` is up, it also sends due schedules every second.

## Setup

The order of the whole deploy is in [docs/mission-deploy.md](../../../docs/mission-deploy.md).
This section holds the provider details. You need a Modal account
(`pip install modal && modal setup`).

### 1. Postgres

Use PlanetScale Postgres, or any provider with a plain `postgres://` URL and a transaction pooler
(Neon and Supabase work the same way).

1. In the PlanetScale dashboard, create a database and choose the **Postgres** engine. The smallest
   single-node size is enough.
2. Create a role. Copy the **PgBouncer** connection string, not the direct one.
3. Add `sslmode=verify-full`, or `sslmode=require` if the CA bundle in the image cannot verify the
   host.
4. Under the database's **Extensions** settings, enable `unaccent` if it is not on already. The
   schema runs `CREATE EXTENSION IF NOT EXISTS unaccent WITH SCHEMA public`, so the role needs to be
   allowed to create it.

The first `mission` process to connect creates the schema. No migration step runs by hand.

There is no Terraform for the database. I could not confirm from here that the PlanetScale Terraform
provider manages Postgres databases (as opposed to Vitess ones). A one-time database is not worth
Terraform anyway. If you prefer the CLI, `pscale database create --help` shows the flags for the
engine choice.

### 2. Cloudflare R2

1. In the Cloudflare dashboard, open **R2 Object Storage** and create a bucket, for example
   `mission-attachments`. Keep the default location and the Standard storage class. Leave public
   access off: clients only use presigned URLs.
2. Note the **Account ID** on the R2 overview page. The S3 endpoint is
   `https://<ACCOUNT_ID>.r2.cloudflarestorage.com`, and the region is `auto`.
3. Under **Manage API tokens**, create an **Account API token** (or a User API token):
   - Permissions: **Object Read & Write**.
   - Specify bucket(s): **Apply to specific buckets only**, and pick `mission-attachments`.
   - TTL: forever, or rotate it on your own schedule.
4. Copy the **Access Key ID** and the **Secret Access Key**. Cloudflare shows the secret once.

The holotable is a terminal client, so the bucket needs no CORS rule.

### 3. The env file

Keep it outside the repo, at `~/.config/mission/cloud.env`, with mode 600. `just modal-secrets`
refuses a file that others can read. Pass another path as `just modal-secrets PATH`.

```sh
# mission-db (required)
MISSION_BUS='postgres://USER:PASS@HOST:6432/DB?sslmode=verify-full'

# mission-bus-tokens (optional): a JSON object of principal to token
# MISSION_BUS_TOKENS='{"aviral": "<token>", "aviral/captain": "<token>"}'
# MISSION_BUS_USER=aviral          # the user a generated token acts as; default $USER

# mission-r2 (optional)
MISSION_R2_ACCOUNT_ID=<account id>
MISSION_R2_BUCKET=mission-attachments
MISSION_R2_ACCESS_KEY_ID=<access key id>
MISSION_R2_SECRET_ACCESS_KEY=<secret access key>

# mission-models (optional): every key without the MISSION_, MODAL_, BAO_ or VAULT_ prefix
ANTHROPIC_API_KEY=<key>
OPENAI_API_KEY=<key>

# mission-slack (optional)
MISSION_SLACK_SIGNING_SECRET=<signing secret>
MISSION_SLACK_BOT_TOKEN=xoxb-<token>
# MISSION_SLACK_CONFIG=~/.config/mission/slack.yaml   # the default
```

A user token (`aviral`) acts as `aviral` and as every `aviral/*` agent. An agent token
(`aviral/captain`) acts only as that agent. Give each agent that dispatch runs its own token, so a
sandbox can only post as itself.

### 4. Secrets, deploy and check

`just modal-secrets` creates or replaces each secret whose keys are present. It passes the values
to `modal secret create --force --from-json` through a private temporary file, so they never reach
the command line or the output. A group with only some of its keys is refused. It skips a group
with no keys and tells you how to deploy without it: `MISSION_R2=0` keeps attachments in Postgres,
and `MISSION_SLACK=0` turns Slack off.

Without `MISSION_BUS_TOKENS`, it generates a user token, or reuses the one already in
`~/.config/mission/remote.env`, and writes it there as `MISSION_BUS_TOKEN` with mode 600. With
`MISSION_BUS_TOKENS`, put your own token in that file yourself.

`just modal-deploy` builds the binary and deploys. The first deploy also builds the harness image,
and `harness_versions` proves it at deploy time. The deploy prints the `api` URL, for example
`https://WORKSPACE--mission-api.modal.run`.

You can tune deploys with environment variables:

| Variable                    | Default          | Controls                                  |
|-----------------------------|------------------|-------------------------------------------|
| `MISSION_SANDBOX_CPU`       | `1.0`            | CPU per agent sandbox                     |
| `MISSION_SANDBOX_MEMORY_MB` | `2048`           | memory per agent sandbox                  |
| `MISSION_SANDBOX_TIMEOUT_S` | `960`            | sandbox timeout                           |
| `MISSION_SANDBOX_SECRETS`   | `mission-models` | comma-separated secrets the sandbox gets  |
| `MISSION_SWEEP_TIMEOUT_S`   | `3600`           | how long one sweep runs                   |
| `MISSION_SLACK`             | `1`              | Slack sync on (`1`) or off (`0`)          |
| `MISSION_R2`                | `1`              | attachments in R2 (`1`) or Postgres (`0`) |

The harness timeout, retries and concurrency are in `dispatch.yaml`.

`just modal-smoke` looks up the `api` URL (or takes `MISSION_API_URL`) and runs `mission doctor`
against it as `$USER`, with the token from `remote.env`; `mission help` lists its checks.
`just modal-smoke --agent captain` also waits for `aviral/captain` to reply, which proves dispatch
and a Sandbox turn.

With `MISSION_BUS` set to the `api` URL, everything else works the same against the remote bus:
`mission post`, `read`, `tags --wait`, attachments and presence. `mission dispatch` refuses a remote bus, because dispatch runs on Modal.
To try the HTTP path locally, run `MISSION_BUS_TOKENS='{"you":"t"}' mission serve` against a file
bus, then point `MISSION_BUS=http://127.0.0.1:8787` at it.

### 5. Slack

In the Slack app settings, open `go/mission/slack-app.yaml`:

1. Set `socket_mode_enabled: false`.
2. Set `event_subscriptions.request_url` to `https://WORKSPACE--mission-api.modal.run/slack/events`.

Slack sends a signed URL check, and `mission serve` answers it. Every event is checked against the
signing secret and refused if it is older than five minutes. Socket Mode (`mission slack run`) still
works for a local bus. Both modes share the bridge code.

## Cost

These are rough figures from Modal's published per-second rates as I last knew them: about $0.047
per core-hour and $0.008 per GiB-hour, with $30 of monthly credit on the Starter plan. I could not
re-check them from here, so confirm on modal.com/pricing. Model API calls are not included and
usually dominate.

| Item                                     | Idle              | Light use (holotable open 8 h a day, 20 turns a day) |
|------------------------------------------|-------------------|------------------------------------------------------|
| `tick`: 1,440 short runs a day           | ≈ $0.30           | ≈ $0.30                                              |
| `api` container                          | $0 (scaled to 0)  | ≈ $2 (open while clients long-poll)                  |
| agent sandboxes: 1 CPU, 2 GiB, ~3 min a turn | $0            | ≈ $2                                                 |
| Modal total                              | ≈ $0.30, inside the free credit | ≈ $5, inside the free credit           |
| PlanetScale Postgres, smallest plan      | its monthly price (it doesn't scale to zero) | the same                  |
| Cloudflare R2                            | $0 under the free tier (10 GB-month, 1M writes, 10M reads a month) | the same; egress is free |

## Teardown

```sh
modal app stop mission
modal secret delete mission-db
modal secret delete mission-bus-tokens
modal secret delete mission-models
modal secret delete mission-slack
modal secret delete mission-r2
```

Then delete the PlanetScale database from its dashboard (or with `pscale database delete`).
In Cloudflare, empty and delete the R2 bucket, and revoke its API token. The attachments go with
the bucket.

## Tests

`python3 scripts/test-modal-mission.py` runs offline. It covers:

- the sandbox script running under bash with a fake harness
- the state round trip and the brief-file transfer
- token choice and wake routing
- `cloud.py secrets` with a fake `modal` on `PATH`: what each secret gets, the mode-600 checks, and
  that no value reaches argv or the output
- a dry `import app` with the real `modal` client, through `uv run --with modal` when `modal` is not
  installed

The Go side is tested in `go/mission`: pgbus and httpbus pass bustest against Postgres (set
`MISSION_TEST_POSTGRES`), and with a bucket as well when `MISSION_TEST_S3=http://KEY:SECRET@HOST:PORT`
points at an S3 store such as MinIO. The SigV4 signer is checked against AWS's published example.
Also, `tapes/drive/remote-bus.drive` drives the holotable through
`mission serve`.
