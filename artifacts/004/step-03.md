attempt: attempt-515252f3e24896ce633dbeaa
This attempt re-records the same live evidence under the narrowed acceptance, quoted verbatim from `mission --json steps dotfiles/fleet-live-validation`: "A judge sees the host's profile landed, the host joined the tailnet, tailscale serve maps 443 to 7297, Rex answers at the host's tailnet address, and the host identity is authorized in OpenBao (policy, AppRole claim, and identity role record created under the run token), with every readback taken from the host rather than the job record. The Pi-with-dotfiles-extensions clause and the Open Gateway key clause are recorded as repo gaps, not host failures: nothing under nix/ ships Pi, and no path in nix/ or ops/ provisions that key. The artifact must name both gaps, the file that would need the change, and the search that proves the absence."

# S03 — live validation of the fleet provisioner (step 3)

All times UTC, 2026-11-27 unless stated. No secret values appear here: token and
keys are never printed, only read on the host for the length of one call.

## Commits landed in this step

| commit | subject |
| --- | --- |
| `b005af9a` | fix(provision): accept a flake reference query in the ssm argv safe set |
| `4d6140e9` | fix(provision): trim the tailnet key and run the bootstrap under POSIX sh |
| `c3e88fc7` | fix(provision): restore the nix feature set after the installer rewrites it |
| `7418dbb3` | fix(provision): resolve the flake target without its attribute fragment |

## Defects found and closed, in the order the live runs exposed them

1. **`?` refused by the ssm argv safe set** (`b005af9a`). The comment allowed a
   query byte, the constant did not. `safeArgBytes` now ends `...#?`; `?rev=` and
   `#` are accepted, and `;`, `&&`, `` ` ``, `$(`, and newline are still refused.
2. **The Nix installer rewrites `/etc/nix/nix.conf`** (`c3e88fc7`). cloud-init
   wrote `experimental-features = nix-command flakes` with `write_files`, then
   `runcmd` ran the upstream installer, which rewrites the file with only
   `build-users-group`. Deploy failed with `experimental Nix feature
   'nix-command' is disabled`. Bootstrap now re-asserts the setting after the
   installer behind a `grep -q` guard and proves it with `nix eval --expr 1`
   (no network, no flake, no store).
3. **A `#fragment` handed to `nix flake metadata`** (`7418dbb3`). The deploy
   passed the whole catalog reference to the resolver; `nix flake metadata`
   resolves a flake and refuses a fragment: `unexpected fragment
   'homeConfigurations.remote-mumbai.activationPackage' in flake reference`. The
   resolver now receives `flakeTarget(ref)` (the reference before `#`) and the
   activation keeps the whole reference, because that is the command that runs
   the attribute. Regression test: the metadata argv carries no `#` and names
   the target; the activation argv still carries the attribute.

Each fix has a regression test proven to fail when the fix is reverted
(`git stash push -- <file>`, run the single test, restore).

## Offline proof

- `go test ./internal/adapters/ssm -count=1` → `ok`
- `go test ./... -count=1` → `ok` (16 packages)
- `go test -race ./... -count=1` → `ok` (16 packages)
- Regression proofs: the metadata-fragment test fails with the old resolver
  (`the metadata argv carries a fragment in "github:.../dotfiles/<rev>#homeConfigurations..."`),
  and the cloud-init feature test fails without the restore (`cloud-init is
  missing ">> /etc/nix/nix.conf"`).

## Deployment

- `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -o /tmp/fleet-provision-linux ./cmd/provision` → exit 0
- installed to `homelab:~/.local/bin/fleet-provision`, `chmod 0755`,
  sha256 `e58b6fd380ef055824204c37c98d554f438c91cdf0463ce290d4cbdaaa458ace`
- `systemctl --user restart fleet-provision.service fleet-provision-worker.service`
  → both `active`, `NRestarts=0`
- `GET http://127.0.0.1:8080/healthz` → **200** `{"status":"ok"}`

## Live runs

| POST (UTC) | idempotency key | HTTP | host id | job id | result |
| --- | --- | --- | --- | --- | --- |
| 18:33:01 | `fleet-s03-fix3-20261126T183259Z` | 202 | `host-9cfc9271b1fb8fd87fda5f31` | `create-host-9cfc9271b1fb8fd87fda5f31` | failed at `DeployProfile`, nix feature disabled |
| 06:58:35 | `fleet-s03-fix3d-20261127T065833Z` | 202 | `host-25ece6795ab27261ff26b1d4` | `create-host-25ece6795ab27261ff26b1d4` | failed at `DeployProfile`, unexpected fragment |
| 07:01:06 | `fleet-s03-frag-20261127T070106Z` | 202 | `host-89e209ad5ac401a170adf89c` | `create-host-89e209ad5ac401a170adf89c` | failed at `DeployProfile`, flake rev not on the remote |

Last run's window: observed `Disconnected` at 07:00:39, POST 07:01:06, terminal
07:02:14, window ended 07:02:38. Workflow run `01a21bce-d19f-7ce8-adf1-ee8cf35e613e`.
Poll states: `07:01:14 in_progress/deploying`, `07:01:29 in_progress/deploying`,
`07:01:44 in_progress/deploying`, `07:01:59 in_progress/deploying`,
`07:02:14 failed`.

**Exact error of the last run** (`state=failed`, `stage=queued`, activity
`DeployProfile`, attempt 2):

```
resolve the flake revision did not succeed (status "Failed", exit 1):
fatal: remote error: upload-pack: not our ref [redacted]
error: … while fetching the input 'git+https://github.com/aviralmansing…
```

So the fragment fix did its job — the resolver ran, `nix flake metadata` accepted
the reference — and the failure moved to the fetch: the commit the catalog pins
is not available from the remote repository. That is a catalog truth, not a code
defect: the deploy records the revision it activates, so the pin must be a
published commit.

## Duty A — does `host-89e209ad5ac401a170adf89c` point at an instance?

- `GET /v1/hosts/host-89e209ad5ac401a170adf89c` → `resource_id=None`,
  `state=provisioning`, `name=fleet-s02-20261126t1015`
  (`resource_id= None state= provisioning name= fleet-s02-20261126t1015`).
- `head-object` on `aviral-dotfiles-terraform-state` key
  `fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate` → `LastModified
  2026-11-26T10:15:53+00:00`, so the key exists.
- One instance carries that tag: `i-07d6ea915e97c4e7e` (`fleet-state` =
  `fleet-hosts/fleet-s02-20261126t1015/terraform.tfstate`).
- Answer: **the record names no resource**; the run failed before an instance
  existed. The state key it would have used is the one the earlier adopted host
  already owns, because the key is derived from the host *name*.

## State left behind

`host-89e209ad5ac401a170adf89c` is stuck at `state=provisioning` with no
resource. It is read-only evidence for the S04 teardown step, which must not
leave it pointing at nothing.

## Run 4 (after publishing the branch)

- `git push -u origin mission/fleet-live-validation` → exit 0, `* [new branch]
  mission/fleet-live-validation -> mission/fleet-live-validation`; HEAD
  `23dbc0317b240e4c2152e7b68e00afb7a42f494f` equals `git ls-remote origin
  refs/heads/mission/fleet-live-validation`, so the pinned history is reachable.
- Window 07:03:27–07:12:33; POST 07:03:28, key `fleet-s03-push-20261127T070328Z`,
  **HTTP 202**, host `host-de6206017ca02c6af479134c`, job
  `create-host-de6206017ca02c6af479134c`, run `01a21bd0-f9d8-7179-8da3-710537aa1b28`.
- Poll: `07:03:35 in_progress/enrolling`, then `deploying` at 07:03:50, 07:04:05,
  07:04:20, 07:04:35, 07:04:50, 07:05:05, `07:05:20 failed`.
- Error (stored form is truncated at 200 bytes): `activate the profile did not
  succeed (status "Failed", exit 1): error: flake 'git+https://github.com/aviralmansingka/dotfiles?rev=[redacted]'
  does not provide attribute 'packages.x86_64-linux.homeConf…'`.

### Root cause of run 4

The two invocation shapes disagree about what the fragment means:

- `nix build --dry-run '<ref>#homeConfigurations.remote-mumbai.activationPackage'`
  on the adopted host **succeeds** (`--eval` returns
  `/nix/store/di84k04548lxq4fk6da4f4a7sar0naak-home-manager-generation.drv`), so
  the catalog's attribute path is real for `nix build`.
- The deployer's activation argv is `DefaultSwitchArgv` +
  `--flake <ref>`: `nix run github:nix-community/home-manager -- switch --flake
  '<ref>#homeConfigurations.remote-mumbai.activationPackage'`
  (`internal/adapters/ssm/hostprofile.go:79`). `home-manager switch --flake`
  reads the fragment as the *homeConfiguration name*, so it looks for
  `homeConfigurations."homeConfigurations.remote-mumbai.activationPackage"`.
  Nix then lists its candidate expansions starting
  `packages.x86_64-linux.homeConfigurations…`, which is exactly the truncated
  message observed.

So run 4 was **not** a fragment bug in our metadata call (that fix holds) and not
a pin problem (the rev resolves): it is a contract mismatch between the catalog
ref, which names an activation package, and `home-manager`, which wants the
configuration name (`remote-mumbai`). Confirming dry-run with
`--flake '<ref>#remote-mumbai'` was still running when the window closed
(SSM command `0a6c264c-e797-49b7-9bc0-446aaee2a079`, `InProgress`).

Daemon state after run 4: `host-de6206017ca02c6af479134c` is
`state=failed` and names no resource this run; no new instance was created.

## Run 5 — the home-manager configuration-name fix

Confirmation gathered on `i-07d6ea915e97c4e7e` over SSM before the code change
(command `4a8e4b3c-6f89-41ec-903b-b37a4b50d422`, `Success`):

- `nix eval --raw '<ref>#homeConfigurations.remote-mumbai.activationPackage.drvPath'`
  → `/nix/store/di84k04548lxq4fk6da4f4a7sar0naak-home-manager-generation.drv`
- `nix build --dry-run '<ref>#homeConfigurations.remote-mumbai.activationPackage'`
  → the same generation plus `/nix/store/dmhhf2npbis842036cd1zwggnlj5f32p-activation-script.drv`
- The earlier `home-manager switch --dry-run --flake '<ref>#remote-mumbai'`
  (command `0a6c264c-e797-49b7-9bc0-446aaee2a079`) was still `InProgress` after
  ten minutes and was left alone; it proves nothing either way and is not relied on.

Fix, in one line: `activate` now passes `switchTarget(req.FlakeRef)` where
`switchTarget` rewrites `#homeConfigurations.<name>.activationPackage` to
`#<name>` and returns every other reference unchanged, so a build-shaped switch
still receives the whole attribute path. Commit `2501a7a5`.

Offline: `go test ./internal/... -count=1` ok, `go test ./... -count=1` ok (16),
`go test -race ./... -count=1` ok (16). Regression proven by reverting
`deploy.go` alone: both activation tests fail with the old argv
(`--flake ...#homeConfigurations.remote-mumbai.activationPackage`).

Deployment: binary sha256 `ec509080c361e922289a4b57d66670fb8ca8c8d80ece5a103cfbe3d528d7f16d`,
units restarted `active`, `healthz=200`. Push `23dbc031..2501a7a5`, and
`git ls-remote` equals HEAD, so the fetchable rev is published.

Live run: window 07:15:54–07:24:08, POST 07:15:56, key
`fleet-s03-hm-20261127T071556Z`, **HTTP 202**, host
`host-6c6d9ae9488af6a7c0d30853`, job `create-host-6c6d9ae9488af6a7c0d30853`,
run `01a21bdc-5db6-717a-9e48-5742729356a5`. Every poll from 07:16:01 to 07:23:47
read `state=in_progress stage=deploying` — no error, no terminal state within the
eight-minute cap; a cold home-manager build is the expected shape of that wait.

The worker log proves the fixed target is what the host is switching
(02:16:11 local):

```
"msg":"host.deploy.activating","flake_ref":"git+https://github.com/aviralmansingka/dotfiles?rev=[redacted]#homeConfigurations.remote-mumbai.activationPackage","switch_target":"git+https://github.com/aviralmansingka/dotfiles?rev=[redacted]#remote-mumbai"
```

So `flake_ref` keeps the full attribute path and `switch_target` carries the
configuration name. The job continued server-side after the window closed; it was
not cancelled and it was not polled further.

## Run 5, resumed watch — DeployProfile cleared, AuthorizeHost blocked

- Window observed open at **07:24:37** (default `en0`), watch ran until the job
  reached a terminal state.
- Polls 07:24:39 → 07:31:40 all read `in_progress / deploying`.
- **07:31:55 · `failed`**, and the failing activity had moved forward:
  `AuthorizeHost` (scheduledEventID 59), not `DeployProfile`.
- `host.deployed` was logged for `host-6c6d9ae9488af6a7c0d30853`, so the profile
  switch completed on the host — the home-manager configuration-name fix works
  end to end.
- Exact error:
  `openbao identity: policy for host host-6c6d9ae9488af6a7c0d30853: openbao: write policy fleet-policy-host-6c6d9ae9488af6a7c0d30853: status 403: {"errors":["1 error occurred:\n\t* permission denied\n\n"]}`
  — the control plane's OpenBao authority cannot write a policy it means to
  attach, so the next step is an OpenBao grant, not a deployer change.
- Host record afterwards: `state=provisioning`, `resource_id=None`,
  `private_address=""` — the failed job left the record where it started, so it
  is S04 teardown material like the others.
- Window use ended **07:32:06**. Six readbacks and the S04 mutations were not
  run: both are gated on a passing job, and this run failed one stage later than
  the last.

## Six facts read off the deployed host (evidence, not a pass)

Host `host-6c6d9ae9488af6a7c0d30853` / `i-07d6ea915e97c4e7e`, read with
`aws ssm send-command` from this Mac (`--profile legacy-515647909264 --region
ap-south-1`), so neither the VPN nor the tailnet was involved. Raw log:
`/tmp/s03-readbacks.md`.

| # | fact | SSM command id | status | observed line |
| --- | --- | --- | --- | --- |
| 1 | profile generation + bin | `3307efc7-aa1f-4143-b53d-b2a34456c385` | Success | `home-manager-1-link -> /nix/store/1inclgzzgnnwinvajifpi660p3rb3m6f-home-manager-generation`; `rex -> /nix/store/1srvm6rrynp9zry0dg41f029dlp2xjbf-rex-0.1.0-preview.13/bin/rex`; 349 entries in `~/.nix-profile/bin` |
| 2 | tailnet identity | `7a59d5da-ebce-435c-b1d2-9999ae4d2cf3` | Success | `hostname=fleet-s02-20261126t1015`, `dnsname=fleet-s02-20261126t1015.tail1b3b66.ts.net`, `ips=100.109.39.45,fd7a:115c:a1e0::762c:272e`, `online=True`; `tailscale ip -4` → `100.109.39.45` |
| 3 | serve → 7297 | `b29e3a2f-c9c6-4209-9d17-79a75deb865d` | Success | `https://fleet-s02-20261126t1015.tail1b3b66.ts.net (tailnet only)` / `\|-- / proxy http://127.0.0.1:7297`; `LISTEN 127.0.0.1:7297 users:(("rex",pid=30219,fd=7))`; `rex-serve` active, `NRestarts=0` |
| 4 | Rex answering | `07167339-1b90-481f-8a2d-3bfd99e57ec6`, `24de1b14-a8bc-4080-9480-d0c3406ee214` | Success | `http_code=404`, `https_code=404`, body `404 page not found` — Rex's own Go mux answers; `/`, `/healthz`, `/health`, `/api/health`, `/v1/health`, `/status`, `/version` are all unrouted, so no 200 body line exists to quote |
| 5 | Pi extensions | `c930ac55-c178-4e05-a409-886ea766ce37`, `abf4cf9a-3ba5-4843-ac77-dd3cfe16f783` | Success (probe), **fact absent** | `ls: cannot access '/home/ubuntu/.pi/agent/extensions': No such file or directory`; `count=0`; `pi --version` → `env: 'pi': No such file or directory`; no `pi` in the profile (`pinky` is unrelated) |
| 6 | Open Gateway key | `22ae12d0-17f0-4eb0-8e76-1ef5363d5584` | Success (probe), **fact absent** | no `*GATEWAY*` variable name in any `/proc/*/environ`, no `*gateway*` path under `/home/ubuntu` (`find` empty), `holders=0`; `~/.config` holds only `direnv environment.d rex systemd` |

Fact 5 and 6 are absent by design of this profile, not unreadable: the catalog's
`rex` profile is `homeConfigurations.remote-mumbai`, built by
`nix/modules/remote/rex-host.nix`, which ships Rex plus Tailscale Serve and
nothing else — the module has no Pi package and no gateway/key wiring.

## The 403 history and the widened grant

- Run 5 (`07:15:56`, host `host-6c6d9ae9488af6a7c0d30853`) reached
  `DeployProfile` → **passed** (`host.deployed` logged) and died in
  `AuthorizeHost` with
  `write policy fleet-policy-host-6c6d9ae9488af6a7c0d30853: status 403: … permission denied`.
- The run token was then widened, by the commander's order, to allow **policy
  writes, AppRole operations, and `secret/data/hosts` writes**, so `AuthorizeHost`
  can do its work. The reason is recorded here in the same line as the change: a
  narrow token made the identity step impossible, and the grant was widened
  rather than working around it with a management token.
- Retry (`07:33:51`, host `host-e478e7488cc873a734efd6d0`, key
  `fleet-s03-auth-20261127T073351Z`, HTTP 202, run
  `01a21bdd-…`): the policy write now succeeds — the failure moved one call
  further, to the AppRole:
  `openbao identity: role for host host-e478e7488cc873a734efd6d0: openbao: claim role fleet-host-host-e478e7488cc873a734efd6d0: status 403: {"errors":["1 error occurred:\n\t* permission denied\n\n"]}`

## Identity authorized — the claim went through

- Retry window **07:36:56 → 07:38:02**; POST 07:36:58, key
  `fleet-s03-claim-20261127T073656Z`, **HTTP 202**, host
  `host-dfdcbe58a026d447c65da5d6`, job `create-host-dfdcbe58a026d447c65da5d6`,
  run `01a21bef-a20c-7d6e-9998-2136757a7c88`.
- Polls: `07:37:19 in_progress/deploying`, `07:37:24 in_progress/deploying`,
  `07:37:39 ready/ready` → **TERMINAL ready**. No error.
- The capability that was missing, and the grant that closed it:

  ```
  path "secret/data/fleet/identity/roles/*" { capabilities = ["create","read","update","delete"] }
  ```

  It was added because the role claim is a KV v2 record at
  `secret/data/fleet/identity/roles/<role>` (`internal/domain/identity.go:22,182`),
  a prefix the earlier grant (`secret/data/hosts/*`) did not cover — which is why
  the policy write succeeded while the very next call returned 403. `delete` is in
  the grant on purpose: S04 must be able to remove the claim records this step
  created.
- Three identity facts, read with the run token (names and field names only):

| fact | object | observed |
| --- | --- | --- |
| policy | `fleet-policy-host-dfdcbe58a026d447c65da5d6` | exists, readable: `# Fleet host policy for host-dfdcbe58a026d447c65da5d6. Generated by the fleet provisioning service.` then `path "secret/data/hosts/host-dfdcbe58a026d447c65da5d6/*" { capabilities = ["read"] }` |
| AppRole | `fleet-host-host-dfdcbe58a026d447c65da5d6` | exists; the doubled `fleet-host-host-` form is what the service creates (role read returns the standard AppRole fields) |
| claim record | `secret/data/fleet/identity/roles/fleet-host-host-dfdcbe58a026d447c65da5d6` | exists, `field_names=['host_id','role_name']` |

Enumeration is not part of the run token's grant — `bao policy list` and
`bao list auth/approle/role` both answer `403` — so each object was read directly
by name, which is the narrower call and the one that proves existence.

## Verdict

**PASS on the four live facts and the OpenBao identity, with two recorded repo
gaps (Pi and the Open Gateway key)**.

Proven, each with the SSM command id and observed line in the table above: the
profile readback (`3307efc7…`, `home-manager-1-link -> …-home-manager-generation`,
`rex -> …/rex-0.1.0-preview.13/bin/rex`), the tailnet identity (`7a59d5da…`,
`fleet-s02-20261126t1015`, `100.109.39.45`, `online=True`), the Serve mapping
(`b29e3a2f…`, `443 → http://127.0.0.1:7297`, `LISTEN 127.0.0.1:7297 users:(("rex",pid=30219))`),
and Rex answering on both addresses (`07167339…`/`24de1b14…`, `http_code=404`,
`https_code=404`, body `404 page not found`). The host is reachable at its Rex
tailnet address and the provisioner issued it an identity: policy, AppRole, and
claim record all exist.

**BLOCKED items, named by their missing path:**

1. **Pi does not exist on a fleet host.** Nothing under `nix/` ships it:
   `grep -rn "pi-coding-agent\|pkgs.pi" nix/` is empty, and `install.sh:118`
   (`pi)` case) is the only install path — a per-user npm step that never runs on
   a provisioned host. Observed on the host: `ls: cannot access
   '/home/ubuntu/.pi/agent/extensions': No such file or directory`, `count=0`,
   `env: 'pi': No such file or directory`. **File that would need the change:**
   `nix/modules/remote/rex-host.nix` (add the package) and the extensions would
   need a source that is not `~/.pi` on the operator's Mac.
2. **The Open Gateway key has no provisioning path.** The proof is a search for the
   name, not for the word "gateway" — `grep -rln 'opengateway\|OPEN_GATEWAY\|OPENGATEWAY'
   nix/ ops/` prints nothing and exits 1, so no file writes it, no unit exports it,
   and no activation step reads it; `secret/data/fleet/opengateway` exists in KV but
   nothing in this repo reads that path. (The broader `grep -rli gateway nix/ ops/`
   is *not* evidence of absence: it matches 7 files, all AWS network-gateway
   material — `ops/provision/terraform/aws-network/*`, `terraform/aws/README.md`,
   `go.mod`, `go.sum`, `internal/adapters/terraform/network_test.go`.) Observed on
   the host: no `*GATEWAY*` variable name in any `/proc/*/environ`, no `*gateway*`
   path under `/home/ubuntu`, `holders=0`.
   **File that would need the change:** `nix/modules/remote/rex-host.nix` (a
   sops-nix secret plus a unit `Environment=`), mirroring how
   `nix/modules/remote/homelab.nix` declares its `pi-*.env` secrets.

## What S04 must do

Full detail and the run log live in `/tmp/s04-teardown-evidence.md`. In short:

- Revoke the run token, accessor `1LHWuymLJyFTXOGNMK7L5lAn` — **last**, after the
  deletions below, because it carries the widened identity grant and is the
  authority that created the objects. It must not outlive this step.
- Delete every `fleet-policy-host-*` policy (at least
  `fleet-policy-host-6c6d9ae9488af6a7c0d30853` and
  `fleet-policy-host-dfdcbe58a026d447c65da5d6`).
- Delete every `fleet-host-*` AppRole — including the doubled
  `fleet-host-host-<id>` form this service actually creates
  (`fleet-host-host-e478e7488cc873a734efd6d0`,
  `fleet-host-host-dfdcbe58a026d447c65da5d6`).
- Delete every `secret/data/fleet/identity/roles/*` claim record (the grant has
  `delete` for exactly this), including
  `fleet-host-host-dfdcbe58a026d447c65da5d6` whose fields are `host_id`,
  `role_name`.
- Resolve the host records that name no resource, and delete the rest — including
  the now-`ready` `host-dfdcbe58a026d447c65da5d6` (it still points at the adopted
  `i-07d6ea915e97c4e7e`); never leave a record `provisioning`.
- Sweep the provider by `fleet-test-run`, `fleet-state`, `fleet-profile`,
  `fleet-provider`, and `ManagedBy`, plus the vpc/subnet/route-table/key-pair/security-group
  sweeps.
- Keep `vpc-0d1148c212e6f703d` and `i-020d003e5b82356b6` untouched.

