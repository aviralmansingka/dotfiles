# Architecture decisions

The rules this repo's code follows, and why. Code comments were removed in favour of this file:
read the section for the area you are changing before you change it, and update the entry in the
same PR when a decision changes. Each entry says what to preserve under **For agents**.

## Index

- [Provisioning, OpenBao and secrets](#provisioning-openbao-and-secrets)
  - [OpenBao server and unseal](#openbao-server-and-unseal) (8)
  - [Identities and credential lifecycle](#identities-and-credential-lifecycle) (13)
  - [Secret handling rules](#secret-handling-rules) (8)
  - [Secret storage and consumption](#secret-storage-and-consumption) (8)
  - [Provisioning API and catalog](#provisioning-api-and-catalog) (13)
  - [Cloud baseline and Terraform](#cloud-baseline-and-terraform) (15)
  - [Host enrollment over SSM](#host-enrollment-over-ssm) (15)
  - [Host activation and readiness](#host-activation-and-readiness) (10)
  - [Teardown and ownership](#teardown-and-ownership) (6)
  - [Workstation dotfiles extras](#workstation-dotfiles-extras) (5)
- [Nix hosts, install and CI](#nix-hosts-install-and-ci)
  - [Secrets and OpenBao](#secrets-and-openbao) (10)
  - [Fleet services](#fleet-services) (6)
  - [Host layout and Home Manager](#host-layout-and-home-manager) (10)
  - [Linking and activation](#linking-and-activation) (5)
  - [Packages and pins](#packages-and-pins) (7)
  - [Shell, install and build](#shell-install-and-build) (10)
  - [CI and test gating](#ci-and-test-gating) (8)
  - [Audits and lint guards](#audits-and-lint-guards) (10)
  - [Sandboxes and edge tools](#sandboxes-and-edge-tools) (5)
- [Pi agent harness, extensions and skills](#pi-agent-harness-extensions-and-skills)
  - [Spawn permissions and tools](#spawn-permissions-and-tools) (11)
  - [Subagent lifecycle and waits](#subagent-lifecycle-and-waits) (16)
  - [Rex and tmux surfaces](#rex-and-tmux-surfaces) (15)
  - [Worktrees and cleanup](#worktrees-and-cleanup) (8)
  - [tuicr review subagents](#tuicr-review-subagents) (6)
  - [Professor quizzes and lessons](#professor-quizzes-and-lessons) (12)
  - [Pop-up UI and rendering](#pop-up-ui-and-rendering) (21)
  - [Editors, providers and MCP config](#editors-providers-and-mcp-config) (13)
  - [Telegram and WhatsApp daemon](#telegram-and-whatsapp-daemon) (15)
  - [Tests, evals and builds](#tests-evals-and-builds) (12)
- [Missions](#missions)
  - [Architecture and ports](#architecture-and-ports) (6)
  - [Ledger integrity](#ledger-integrity) (6)
  - [Paths, files and secrets](#paths-files-and-secrets) (4)
  - [Worktrees and lifecycle](#worktrees-and-lifecycle) (5)
  - [Seats, launch and attach](#seats-launch-and-attach) (16)
  - [Roles, briefs and reports](#roles-briefs-and-reports) (8)
  - [Checks and evidence](#checks-and-evidence) (5)
  - [Chat message bus](#chat-message-bus) (8)
  - [Mission desk UI](#mission-desk-ui) (7)
- [Editor, terminal and shell](#editor-terminal-and-shell)
  - [Terminal and clipboard](#terminal-and-clipboard) (5)
  - [Neovim core setup](#neovim-core-setup) (12)
  - [Language servers and tests](#language-servers-and-tests) (11)
  - [Debugging](#debugging) (3)
  - [Markdown editing and viewing](#markdown-editing-and-viewing) (10)
  - [Octo GitHub review](#octo-github-review) (9)
  - [Sidekick agent sessions](#sidekick-agent-sessions) (7)
  - [Rex layers and workspace](#rex-layers-and-workspace) (15)
  - [Merge queue and notifications](#merge-queue-and-notifications) (2)
- [Rataflow, tasktrace and quicknote](#rataflow-tasktrace-and-quicknote)
  - [Specs and canvases](#specs-and-canvases) (8)
  - [Layout engine](#layout-engine) (8)
  - [Edge routing](#edge-routing) (9)
  - [Labels and gutters](#labels-and-gutters) (2)
  - [Flow animation](#flow-animation) (7)
  - [Viewer and checks](#viewer-and-checks) (6)
  - [Packaging and validation](#packaging-and-validation) (3)
  - [Quicknote capture](#quicknote-capture) (7)
  - [Tasktrace and system probes](#tasktrace-and-system-probes) (7)

## Provisioning, OpenBao and secrets

This part of the repo runs OpenBao, provisions fleet hosts in AWS and delivers secrets to them. A Temporal-backed provisioning API creates a host through Terraform and SSM, enrolls it on the tailnet, activates it at a pinned revision and later tears it down. Three ideas shape most decisions: secret values never appear in argv, logs or payloads; every step is idempotent, ordered and fails closed; and each identity gets the narrowest scope and shortest lifetime that works.

### OpenBao server and unseal

Runs OpenBao on the lab node, unseals it unattended, and protects the audit trail and snapshots. Decisions keep key material out of argv, environment and output.

#### Keep unseal shares and the root token out of argv, environment and output

**Context.** Unattended unseal is the owner's approved custody choice, so a lab reboot ends with a serving node and no human at a terminal. `bao operator unseal` reads the key with a tty-only prompt or takes it as an argument, and jq errors quote the value they choke on.

**Decision.** `openbao-unseal` reads the escrow once into a mode-600 `mktemp` file and posts each share to `POST /v1/sys/unseal` with `curl --data-binary @-` on stdin, one request per `while read` line. Tracing is turned off before the escrow is read, even under `bash -x`. jq's stderr is dropped. A share is never retried, because a second submission could count twice. Both unseal callers get only path and number variables (`BAO_ADDR`, `OPENBAO_INIT_FILE`, `OPENBAO_UNSEAL_WAIT`).

**Rejected.** `bao operator unseal`: it needs a tty and its only other input is the key as an argument. `head -1` over the pipe: it over-reads and swallows shares.

**For agents.** Never put a share, the threshold or a token into argv, an environment variable or a printed line; the listener and unseal test suites fail on any of these.

**Where.** `nix/services/openbao-unseal.sh`, `nix/services/openbao.nix`, `scripts/test-openbao-listeners.py`, `scripts/test-openbao-unseal.sh`

#### Serve OpenBao on two loopback listeners, one of which requires X-Forwarded-For

**Context.** The audit log must name the real caller, so the listener behind `tailscale serve` must trust and require Serve's header. Local clients send none.

**Decision.** Every listener binds 127.0.0.1. Local 8200 has no forwarded-for settings and serves the host CLI (`BAO_ADDR`), unseal, snapshot, operator scripts and the provisioner. Forwarded 8210 is Serve's backend only: authorized address 127.0.0.1, header required, `hop_skips` 0, anything else refused with 400. `api_addr` stays on the local listener. `BAO_ADDR` is written to session vars so non-login ssh shells also use the local listener.

**For agents.** Never point a header-less client at 8210 or bind the tailnet address; the listener suite checks the rendered config.

**Where.** `nix/services/openbao.nix`, `scripts/test-openbao-listeners.py`

#### Declare a blocking file audit device in config

**Context.** OpenBao 2.7 refuses `bao audit enable` via the API.

**Decision.** The audit device is a stanza in the rendered config, re-asserted on every switch and attached at unseal. It is blocking: if the file cannot be opened, the server refuses to serve.

**For agents.** Keep audit in the config file, not a runbook command.

**Where.** `nix/services/openbao.nix`

#### Encrypt raft snapshots to the admin age key only

**Context.** A snapshot is the whole cluster's KV data, tokens included, so a host identity must not be able to read it.

**Decision.** `openbao-snapshot` age-encrypts each snapshot to the admin recipient only; the plaintext is a mode-600 file in a temp dir removed by trap. The recipient is read from `.sops.yaml` (first `age1…` after the homelab rule), and a failed parse throws at evaluation. The token is a periodic, snapshot-only token read from a file, and the timer renews it. A sealed or unreachable server is a logged skip with exit 0.

**Rejected.** Copying the recipient into the module: a snapshot encrypted to the wrong person is worse than a switch that stops.

**For agents.** Never add a host recipient to snapshot encryption or pass the token in argv.

**Where.** `nix/services/openbao-snapshot.sh`, `nix/services/openbao.nix`

#### Never replace a live `secret/` mount that is not kv-v2

**Context.** Replacing a live mount destroys its data.

**Decision.** `openbao-agents provision` stops when `secret/` is something other than kv-v2 and leaves the choice to a human.

**For agents.** Do not add an automatic upgrade or remount path.

**Where.** `nix/services/openbao-agents.sh`

#### Unseal on every server start and at boot from one shared invocation

**Context.** The boot oneshot runs once and stays active, so a restart or crash left the node sealed and bao-exec consumers failing. `After=` only orders units; without `Wants=` the escrow was never published and the node stayed sealed after boot.

**Decision.** `openbao.service` runs the unseal script as `ExecStartPost=-`, and `openbao-unseal.service` runs the same store path with the same three variables. The oneshot has `Wants=` plus `After=` on sops-nix and the server and `RemainAfterExit`. The server has no sops dependency. The script waits for the listener itself and is idempotent, and the server's `TimeoutStartSec` exceeds the wait.

**Rejected.** `Requires=` on sops-nix: a sops failure would cancel the unseal and hide the reason.

**For agents.** Keep both callers on one invocation; the listener and unseal suites check it.

**Where.** `nix/services/openbao.nix`, `scripts/test-openbao-unseal.sh`

#### Publish OpenBao with the lab's own tailscale CLI, independent of the server

**Context.** A newer profile CLI against the older apt daemon makes Serve fail for no visible reason, and a user unit can start before tailscaled reconnects.

**Decision.** `openbao-serve.service` and `openbao-hosts` use `/usr/bin/tailscale` beside the apt daemon. The serve unit runs `tailscale wait` first, uses `--bg`, and takes its mapping from the unit Environment. It is not `PartOf=openbao.service`. The lab needs a one-time `sudo tailscale set --operator=$USER`.

**For agents.** Do not tie the serve unit's lifecycle to the server.

**Where.** `nix/services/openbao.nix`

#### Run OpenBao as a Home Manager user unit with mlock disabled

**Context.** The lab login has no root or passwordless sudo, and a user unit holds no CAP_IPC_LOCK, so OpenBao refuses to start with mlock.

**Decision.** OpenBao is a `systemd.user.services` unit with `disable_mlock = true`, ports above 1024, and single-node raft with absolute paths under `~/.local`, because HCL expands neither `~` nor XDG. Config changes trigger SIGHUP, which reloads without resealing. ExecStart and helper scripts use store paths, not profile binaries.

**For agents.** Keep data paths absolute and the SIGHUP trigger.

**Where.** `nix/services/openbao.nix`

### Identities and credential lifecycle

Defines who may read what: one fixed host policy plus per-host, workstation and agent AppRoles. It also covers how SecretIDs and tokens are issued, capped, rotated and revoked, so credentials stay narrow and short-lived.

#### Declare the provisioning service's OpenBao policy in the flake and pin role writes to `fleet-host`

**Context.** A management-token policy that lived only on the cluster drifted from the code: teardown failed with `403 permission denied` because the hand-edited `fleet-run` grant lacked `sudo`. The token could also write `sys/policies/acl/*` and attach any policy to a role it created, so it could read any KV path.

**Decision.** `fleetProvisionServicePolicy` in `openbao.nix` grants no `sys/` path, `sudo` on the token accessor endpoints, and one AppRole rule narrowed to `auth/approle/role/fleet-host-*`. That rule's `allowed_parameters` admits `token_policies` only as the single string `"fleet-host"` and lists no key that widens a role. The service writes no ACL policy, and it sends `token_policies` as that one string because OpenBao compares the whole value. A longer path rule lets the service write its own role claims.

**Rejected.** A bare `auth/approle/role/*`, which would reach the workstation (`host-*`) and agent (`pi-*`) roles. Sending `token_policies` as a JSON list.

**For agents.** Any new endpoint the adapter calls needs its capability in this declaration; `policy_declaration_test.go` and `scripts/test-bao-fleet.sh` fail on drift.

**Where.** `nix/services/openbao.nix`, `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/identity_test.go`, `ops/provision/internal/adapters/openbao/policy_declaration_test.go`, `ops/provision/internal/domain/identity.go`, `scripts/test-bao-fleet.sh`, `scripts/test-bao-hosts.sh`

#### Scope every fleet host with one fixed, role-templated `fleet-host` policy

**Context.** The provisioning service must not author policies, yet each host may read only its own tree.

**Decision.** Every fleet-host role carries the Nix-rendered `fleet-host` policy. ACL templating on the login's entity-alias `role_name` scopes it to `secret/data/hosts/<role name>/*`, read only, plus exact shared paths from `openbao-host-shared.json`. AppRole stamps `role_name` after any SecretID metadata, so a SecretID cannot spoof it. `@APPROLE_ACCESSOR@` is filled at load by `openbao-hosts converge`, because the accessor exists only on the cluster. The domain puts the role name in the `hosts/` segment so it matches what the template resolves to.

**For agents.** Keep the KV layout `hosts/fleet-host-<id>/` aligned with the template; `fleet_host_policy_test.go` reads the rendered text.

**Where.** `nix/services/openbao-fleet-host-policy.hcl`, `nix/services/openbao.nix`, `ops/provision/config/profiles.yaml`, `ops/provision/internal/adapters/openbao/fleet_host_policy_test.go`, `ops/provision/internal/domain/identity.go`

#### Derive each host's AppRole from its id and claim it create-only

**Context.** Two hosts must never share a role, and a role must never move to another host.

**Decision.** The role name is `fleet-host-<host id>`, a pure function of a server-generated id. Before writing a role, the service creates a non-secret claim at `secret/data/fleet/identity/roles/<role>`, create-only. A lost race re-reads the claim and refuses. A role carrying anything but exactly `fleet-host` (a legacy `fleet-policy-<id>` role or a foreign one) is refused, not rewritten. The RoleID is read from the role, never derived from the name.

**For agents.** Keep EnsureAppRole refusing foreign claims and legacy roles; legacy migration is an explicit operator step.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/identity_test.go`, `ops/provision/internal/application/identity.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/ports/identity.go`

#### Give each workstation one AppRole bound to its tailnet /32

**Context.** A workstation credential used from another address must be refused. The fleet provisioner can write anything under `secret/data/hosts/`.

**Decision.** `openbao-hosts` creates role `host-<name>` per entry of the `hosts` list: 15 minute token with no renewal past it, SecretID without expiry and unlimited uses, token and SecretID bound to the host's tailnet /32. The policy reads only `secret/{data,metadata}/host/<name>/*` (singular `host/`, outside the provisioner's `hosts/`) plus exact shared paths with no glob or `..`. The /32 is resolved at run time, must be one IPv4 in 100.64.0.0/10, and has no default; loopback is admitted only under `OPENBAO_HOSTS_TEST_LOOPBACK=1`. CIDR lists are normalized because OpenBao stores a single address without `/32`.

**For agents.** Keep the `fleet-host` policy file name off the `host-*.hcl` glob, which is read as the workstation list.

**Where.** `nix/services/openbao-host-policy.hcl`, `nix/services/openbao-hosts.sh`, `nix/services/openbao.nix`, `scripts/test-bao-hosts.sh`

#### Give each agent one flake-rendered AppRole that reads only its own entry

**Context.** A policy must be reviewed in git and loaded exactly as reviewed, and one agent's token must get a 403 on another agent's path.

**Decision.** Each entry in the `agents` list renders `agent-<name>.hcl`, and `openbao-agents provision` turns it into a role; the script carries no inline policy. The policy grants `read` on the agent's own data and metadata paths only. Roles set one `token_policies` entry and `token_no_default_policy`, because `default` grants self-management this identity does not need. Lifetimes are a 15 minute token, a 1 hour hard cap and a 24 hour secret_id TTL, overridable by env for rehearsal. Revoke deletes the role, which kills every secret_id at once.

**For agents.** Add agents only through the `agents` list in `openbao.nix`, never by editing a policy on the cluster.

**Where.** `nix/services/openbao-agents.sh`, `nix/services/openbao.nix`

#### Mint the fleet management token only from the flake-declared policy list

**Context.** An issued token's policies cannot be edited, and hand-made tokens drifted from the repo. The default 768h lease lapsed silently on a token read once at start.

**Decision.** `openbao-fleet-token` loads the flake-rendered policies, then mints a periodic token with exactly `fleetProvisionTokenPolicies`. A policy is on the cluster before a token names it, since a missing policy makes the token silently weaker. The token goes through jq into a 0600 file in the target directory and is renamed into place atomically. Only the accessor is printed.

**Rejected.** An operator typing `bao token create`.

**For agents.** Change the set by editing the list and re-running the script, not by minting a token by hand.

**Where.** `nix/services/openbao-fleet-token.sh`, `nix/services/openbao.nix`

#### Never let a SecretID exist outside OpenBao and the host

**Context.** A SecretID in the service process could reach a payload, log or error.

**Decision.** The service mints SecretIDs only with response wrapping and refuses an unwrapped reply without echoing it. It returns only the wrapping token, delivers it out of band, and destroys its own copy before returning. The host client holds only the wrapping token and its session token. It marks the wrapping token consumed before the unwrap call, so a replay is refused locally; the wrapping token travels as the request token, never in a body or URL.

**For agents.** Keep the "reply must be wrapped" check and the no-SecretID-field port types; adding a SecretID field anywhere breaks the property.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/application/identity.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/hostsession/session.go`, `ops/provision/internal/ports/identity.go`, `ops/provision/internal/ports/session.go`

#### Cap every host token at 900 seconds

**Context.** A leaked host token should expire while an operator can still see the job that minted it.

**Decision.** Host token TTL defaults to 600 s and its hard maximum is at most 900 s. A zero TTL or a max below the TTL is refused at construction. Renewal never asks for more than the remaining maximum. The host session refuses a token the service cannot bound.

**For agents.** Do not raise `MaxAuthorizationTokenTTL` or the config bound above 900.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/application/identity.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/hostsession/session.go`, `ops/provision/internal/ports/session.go`

#### Use a separate rotating login SecretID for reboots

**Context.** The one-use bootstrap SecretID cannot be the credential a host logs in with after a reboot.

**Decision.** A separate login SecretID has a real lifetime and at least two uses (eight by default), and rotates on an interval shorter than its TTL. The previous one stays usable for a grace period. Rotation mints the new one before destroying the old.

**For agents.** Keep the rotation interval below the TTL and keep at least two uses.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/hostsession/session.go`, `ops/provision/internal/ports/identity.go`

#### Rotate workstation SecretIDs as mint, store, then prune

**Context.** A failed rotation must not lock a host out.

**Decision.** `bao-rotate` mints a new SecretID over ssh, writes it into `secrets/HOST.yaml` with `sops set --value-stdin` and verifies it by decrypting back, and only then prunes the old SecretIDs. Fleet hosts and unknown names are refused. No value is printed, passed in argv, or written to disk in plaintext.

**For agents.** Never prune before the store step has been verified.

**Where.** `scripts/bao-rotate.py`

#### Revoke issued tokens by accessor before deleting the AppRole

**Context.** Deleting an AppRole stops future logins but leaves issued tokens working until they expire. OpenBao has no "revoke every token of this role" endpoint, and every fleet token carries the same policy.

**Decision.** Teardown revokes tokens as its own step first: it lists accessors (`sudo` required), looks each one up, attributes it by AppRole `role_name`, and revokes matches. A token that expired between list and lookup, or an accessor already gone, counts as success. The step reports revoked and remaining counts, and a non-zero remainder is a partial revocation. Credential revocation (role delete, which deletes SecretIDs and the claim) runs second.

**For agents.** Never fold token revocation into role deletion or attribute tokens by policy; the fake identity backend reproduces the surviving-token behaviour.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/identity_revoke_test.go`, `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/application/identity.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/domain/tombstone.go`, `ops/provision/internal/ports/identity.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/testsupport/fakes/identity.go`, `ops/provision/internal/workflows/types.go`, `scripts/test-bao-fleet.sh`

#### Unwrap the host's AppRole credential once, with no token in argv

**Context.** The wrapping token is single-use, and the host writes the credential file without a JSON encoder.

**Decision.** `scripts/bootstrap.sh approle ROLE_ID` reads the token on stdin and passes it to curl as a header file. The RoleID must be a UUID; the role name or anything needing escaping is refused. An existing credential file means the token is never unwrapped: the same RoleID is a no-op and another is refused unless `--force`. The missing credential directory is created 0700 and the file is 0600.

**For agents.** Never unwrap before checking for an existing credential.

**Where.** `ops/provision/internal/domain/identity.go`, `scripts/bootstrap.sh`, `scripts/test-bao-fleet.sh`

#### Deliver bootstrap material as owner-only files in an approved directory

**Context.** A wrapping token is a credential. A Nix store path is world-readable, a Git checkout gets committed, and Terraform state is uploaded and shared.

**Decision.** `BootstrapWriter` is the only writer of bootstrap material. It writes the RoleID file first, then the wrapping token, under fixed names, so the host command needs no argument. The directory is chmod 0700 and files 0600 on every delivery, and the final mode is asserted, because MkdirAll does not tighten and umask affects creation. The directory is refused if it is in the Nix store, inside a Git checkout (parents are walked), in Terraform state, or at `/`. Only the path is returned or logged.

**For agents.** Keep all bootstrap writes in this one writer so the mode and location rules stay testable.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/openbao/bootstrap.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/ports/identity.go`

### Secret handling rules

Sets the rules for keeping credential values out of argv, logs, errors, payloads and configuration. The same fail-closed, reference-only stance applies to every tool and service.

#### Make bao-exec fail closed with one exit code per cause

**Context.** A consumer must never run without its secrets. A unit start is allowed 10 s to fail, and two slow requests could add up past that.

**Decision.** `bao-exec PATH -- COMMAND` exits non-zero, naming the address and the cause, when OpenBao is unreachable, sealed, refuses the login or the read, or the entry is missing or empty. Each cause has its own code (64-77) and COMMAND never runs; once it runs, the exit code is COMMAND's own because bao-exec execs. A 503 counts as sealed only when `sys/seal-status` says so. The whole run shares one 9 s budget, and an inherited `BAO_EXEC_DEADLINE_MS` can only shorten it.

**Rejected.** A cache or a fallback to an empty value.

**For agents.** Keep the exit-code table, the exec, and the shared deadline; `scripts/test-bao-exec.sh` checks each cause against a real dev-mode OpenBao.

**Where.** `nix/packages/bao-exec/bao-exec.sh`, `nix/packages/bao-exec/default.nix`, `scripts/test-bao-exec.sh`

#### Keep every bao-exec credential out of argv, output and the child

**Context.** The AppRole credential and token must not be visible to other processes or reach the command. `exec` skips EXIT traps, and a KV key could otherwise overwrite how the child loads programs or put a credential back into it.

**Decision.** role_id and secret_id reach curl as a body file and the token as a header file, in a private 0700 temp dir that is removed before exec. The KV path must match a strict segment pattern. Keys must be valid identifiers that are not reserved (PATH, LD_*, BAO_*, ...); an invalid key is refused, not skipped. `BAO_TOKEN`, `VAULT_TOKEN` and every `BAO_EXEC_*` are stripped from the child, as is the PATH prefix that writeShellApplication added. Stripping uses `${!BAO_EXEC_@}`, because the Nix bash has no `compgen` and a failing `compgen` strips nothing silently.

**For agents.** Run no secret through argv or stderr (keep jq stderr dropped) and never enable `set -x`; the test suite logs curl argv and scans all output.

**Where.** `nix/packages/bao-exec/bao-exec.sh`, `nix/packages/bao-exec/default.nix`, `scripts/test-bao-exec.sh`

#### Keep operator-script secrets out of argv and terminals

**Context.** A secret_id in argv is visible to every process on the host.

**Decision.** `openbao-agents`, `openbao-hosts` and `openbao-fleet-token` read the root token from the 0400 init escrow with jq straight into `BAO_TOKEN`; it is never printed or passed as an argument. Login bodies go on stdin, KV bodies as `@file` in a 0600 file inside a 0700 dir, and credential responses are merged by jq. Credentials printed by `provision`/`rotate`/`mint` go to a file or a non-terminal stdout.

**For agents.** Redirect credential output to a file; never read a token into an argument.

**Where.** `nix/services/openbao-agents.sh`, `nix/services/openbao-fleet-token.sh`

#### Sanitize every error, log line and job record

**Context.** Server error bodies can echo the request, host programs can print anything to stderr, and SSM stdout can hold a parameter value or node status.

**Decision.** Failure bodies are sanitized before they are quoted. SSM stdout is never echoed, and only sanitized, bounded stderr is quoted. A redacting logger scrubs every message and value and drops values under credential-named keys. Messages name commits by 12-character abbreviations, because the scrubber redacts any 40-hex run. Cleanup reasons, identity failures and JobErrors are bounded and credential-free.

**For agents.** Never quote a raw server body or host stdout into an error, and never print a full SHA in a message.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/identity_revoke_test.go`, `ops/provision/internal/adapters/openbao/secret.go`, `ops/provision/internal/adapters/ssm/client.go`, `ops/provision/internal/adapters/ssm/deploy_test.go`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`, `ops/provision/internal/adapters/ssm/readback.go`, `ops/provision/internal/adapters/ssm/readback_test.go`, `ops/provision/internal/adapters/tailscale/client.go`, `ops/provision/internal/application/identity.go`, `ops/provision/internal/application/redact_log.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/domain/job.go`, `ops/provision/internal/domain/redact.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/delete_host.go`, `ops/provision/internal/workflows/types.go`

#### Keep credential values out of workflow payloads

**Context.** Anything in Temporal workflow history persists.

**Decision.** Workflows and activity payloads carry only resolved, non-secret values and OpenBao references. Activities acquire secret values themselves. No enrollment key is a field of any payload.

**For agents.** Never add a credential field to a workflow input or output type.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/domain/profile.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/types.go`

#### Hold credentials only in a non-rendering Secret, fetched by reference

**Context.** Accidental rendering in a log or payload is how a credential leaks.

**Decision.** `domain.Secret` returns a placeholder for `%s`, `%v`, `%#v` and JSON. It copies in and out and is revealed only by `Bytes`. Keys, tokens and parameter values use it. Credentials are read through `SecretSource` by a `bao:<kv-path>` reference whose shape cannot spell a flag, URL or shell word, and an empty value is refused. OpenBao tokens travel in headers, never in a URL, log line or argument.

**For agents.** New credential fields must be `Secret` and go through `FetchSecretFrom`.

**Where.** `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/secret.go`, `ops/provision/internal/domain/enrollment.go`, `ops/provision/internal/domain/secret.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/ports/secret.go`

#### Put only references and paths in service configuration

**Context.** Config files and profiles are copied, committed and read by humans.

**Decision.** Service config and profiles hold paths, URLs, lifetimes and OpenBao references, never a credential value. Unknown YAML keys fail to decode, so an inline secret is a configuration error. Token files are mode 0600 and read once at start, never from the environment at call time.

**For agents.** Add a reference field, not a value field, when a new credential is needed.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/openbao/identity.go`, `ops/provision/internal/adapters/openbao/secret.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/profile.go`

#### Read the Tailscale OAuth secret at call time and only into the token body

**Context.** On the lab, `fleet/tailscale-oauth` carried a trailing newline from a file write, and Tailscale answered `401 API token invalid`, which looked like a revoked credential.

**Decision.** Only the public client id is configured. The client secret is read from its OpenBao reference at call time, trimmed of surrounding whitespace, and placed only in the token request form body. The returned Secret holds only the issued API token. Replies are size-bounded.

**For agents.** Keep the trim at the point the value becomes a form field.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/tailscale/client.go`, `ops/provision/internal/config/config.go`

### Secret storage and consumption

Moves secrets into OpenBao from sops and env files, then delivers them to consumers on each host. Consumers chain bao-exec per path and render bundles from templates.

#### Check sops recipients and files offline

**Context.** One identity must read the whole fleet, and a rule edited without `sops updatekeys` must fail.

**Decision.** `sops-check.py` checks, without keys: rules parse, the admin is on every rule, each file matches exactly one rule and vice versa, every recipient is wrapped, and no value is plaintext.

**For agents.** Run `just secrets-check` after any `.sops.yaml` edit.

**Where.** `scripts/sops-check.py`

#### Import env files into sops via stdin and verify by hash

**Context.** Values must stay out of process listings and shell history.

**Decision.** `sops-import-env.py` reads each file once, passes the bytes as JSON to `sops set --value-stdin`, decrypts back and compares sha256, and prints only name, size and hash. All sources are checked before any is read.

**For agents.** Never pass a value as an argument.

**Where.** `scripts/sops-import-env.py`

#### Seed KV from sops through `sops exec-file`, all-or-nothing, as flat field maps

**Context.** `sops exec-env` runs `/bin/sh`; on Ubuntu that is dash, which drops env names containing a dot, so on 2026-11-06 the `pi-telegram.env` keys exported nothing. `bao kv put path @file` reads a flat field object.

**Decision.** `seed` runs under `sops exec-file`, so plaintext is a fifo. Each body is the flat field map, not a `{"data": ...}` envelope. A field bao-exec would refuse aborts the run before any write. Seeding goes one key at a time, just before its consumer switches. Output names paths, versions and fields, never values.

**Rejected.** `sops exec-env`: it silently exports nothing on the lab and makes the value an identifier.

**For agents.** Keep exec-file and the all-or-nothing parse; a partial seed leaves the runbook unsure which consumers may switch.

**Where.** `nix/services/openbao-agents.sh`, `nix/services/openbao-hosts.sh`, `scripts/test-bao-hosts.sh`

#### Render secret bundles per host from a single-placeholder template

**Context.** A shared literal path would let two hosts read each other's secrets.

**Decision.** A profile bundle maps a name to a template under `bao:secret/data/hosts/` with exactly one `{host}` placeholder in the host segment. A shared literal is refused at load. The service renders the template against the generated host identity before anything is recorded, and `ValidateHostBundle` checks each rendered reference against the host's own tree again.

**For agents.** Never let an unrendered template reach a record, payload or policy.

**Where.** `ops/provision/internal/application/host_bundles_test.go`, `ops/provision/internal/application/service.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/bundles.go`, `ops/provision/internal/domain/identity.go`, `ops/provision/internal/domain/profile.go`

#### Read homelab secrets through nested bao-exec, not sops-nix files

**Context.** Secrets come from OpenBao, not files on disk.

**Decision.** Each migrated unit's ExecStart is bao-exec layers, one per KV path, with the unit's own path innermost. Units have no EnvironmentFile or ExecStartPre, and they set Restart=on-failure, the helper's start limits and `BAO_EXEC_ADDR`. The pi-stt worker has no env or token file and stays stopped until its KV entries exist.

**For agents.** Do not add an EnvironmentFile under `sops-nix/secrets/`; the units suite fails.

**Where.** `ops/pi-stt/install-host.sh`, `scripts/test-bao-units.py`

#### Chain one bao-exec per KV path

**Context.** One bao-exec reads one path, and a systemd unit session has no `BAO_ADDR`.

**Decision.** A consumer needing two paths runs `bao-exec A -- bao-exec B -- COMMAND`. When COMMAND's basename is `bao-exec`, the outer layer passes exactly `BAO_EXEC_ADDR`, `BAO_EXEC_CREDENTIAL_FILE` (a path) and `BAO_EXEC_DEADLINE_MS`, set before any KV key is exported. The inner entry wins a shared key, and the final command gets no `BAO_EXEC_*`.

**For agents.** Keep `BAO_*` reserved so no KV entry can overwrite the handed-down variables.

**Where.** `nix/packages/bao-exec/bao-exec.sh`, `scripts/test-bao-exec.sh`

#### Point bao-exec at the tailnet Serve name on every host

**Context.** Host roles are bound to the tailnet /32 that Serve forwards in X-Forwarded-For. A login to 127.0.0.1:8200 has no such header and is refused.

**Decision.** bao-exec uses the homelab Serve URL everywhere, the lab included, passed as `BAO_EXEC_ADDR`. bao-exec strips it from the child, so the session's `BAO_ADDR` (127.0.0.1 on the lab) is what the child inherits.

**For agents.** Do not switch bao-exec to `BAO_ADDR` or the local listener.

**Where.** `nix/lib/bao-exec.nix`, `nix/modules/core/pi.nix`

#### Allow one access file per host, with an approved key set

**Context.** Key names are plaintext in sops YAML, so the rule can be checked offline.

**Decision.** Every `secrets/*.yaml` is a known host file holding only allowed keys. Workstations hold `openbao-approle.json`. OpenBao custody (`openbao-init.json`, `openbao-snapshot-token`) stays in the homelab file. Fleet hosts get no sops file. A pending homelab key is allowed only while nothing in `nix/` consumes it, and the host list must equal `hosts` in `openbao.nix`.

**For agents.** Update `HOST_FILES` and the `hosts` list together.

**Where.** `scripts/test-sops-secrets.py`

### Provisioning API and catalog

Accepts create requests, authenticates callers and resolves everything from the catalog. The API stays on loopback behind Tailscale Serve, and Temporal owns job execution.

#### Gate every API route on a bearer token stored only as a digest

**Context.** The API must not start with an open token set or leak which hosts exist.

**Decision.** Only SHA-256 digests of client tokens are stored; a missing, empty or malformed digest file stops startup. Every route requires a valid token except GET `/healthz`, which reports only that the process serves, and unknown paths still hit the auth gate. A host or job owned by another client reads as not found.

**For agents.** Do not add unauthenticated routes or return 403 for another client's resource.

**Where.** `ops/provision/internal/adapters/http/server.go`, `ops/provision/internal/adapters/http/server_test.go`, `ops/provision/internal/adapters/tokenstore/file.go`, `ops/provision/internal/application/service.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/token/token.go`

#### Bind the provisioning API to loopback and publish it through Tailscale Serve

**Context.** The backend must not face the network.

**Decision.** The listener defaults to loopback and is published only via Tailscale Serve, which terminates TLS. Binding elsewhere requires `allow_non_loopback: true` and both TLS files.

**For agents.** Keep loopback the default.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/http/server.go`, `ops/provision/internal/config/config.go`

#### Accept only names in a create request and resolve everything from the catalog

**Context.** A client must not choose an executable, flake, OpenBao path, state path, IAM role, tag or shape.

**Decision.** The create body takes name, profile, region and size names only, and the decoder rejects unknown fields with 400. Every concrete value comes from `profiles.yaml`. The provider re-resolves instance type and disk size from the catalog and treats a differing request as a divergence, not an override. An unknown profile is refused.

**For agents.** Add new knobs to the catalog, never to the request body.

**Where.** `ops/provision/config/profiles.yaml`, `ops/provision/internal/adapters/http/dto.go`, `ops/provision/internal/adapters/http/server.go`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/config/profiles_flake_test.go`, `ops/provision/internal/domain/profile.go`, `ops/provision/internal/domain/request.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/provider/contract.go`, `ops/provision/terraform/aws/variables.tf`

#### Take the tailnet tag only from the approved profile

**Context.** A host on the wrong tag would be reachable under the wrong tailnet policy.

**Decision.** The profile's `tailnet_tag` is the only source of a tag. The create body has no field for one, and a client-supplied tag is refused even when it equals the approved value. A profile with no tag fails enrollment closed. The minter, the device lookup and the host script all use the server-resolved tag.

**For agents.** Never add a tag field to a request or config outside profiles.

**Where.** `ops/provision/config/profiles.yaml`, `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/http/tag_test.go`, `ops/provision/internal/application/enrollment.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/enrollment.go`, `ops/provision/internal/domain/profile.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/types.go`

#### Mint only single-use, preauthorized, short-lived auth keys

**Context.** A leaked or reused key must not register extra nodes.

**Decision.** `AuthKeyPolicy` is fixed: preauthorized, not ephemeral, not reusable, expiry between documented bounds. Relaxing any field is a validation failure. The minter re-checks the tag and the policy before opening a connection, and refuses an issued key whose expiry is missing, past, or beyond the window.

**For agents.** Treat the policy as one rule; do not set its fields at call sites.

**Where.** `ops/provision/internal/adapters/tailscale/mint.go`, `ops/provision/internal/domain/enrollment.go`, `ops/provision/internal/ports/ports.go`

#### Deduplicate creates through an idempotency-key ledger

**Context.** Client retries must not create duplicate hosts.

**Decision.** `Reserve` is compare-and-set. The same key and request fingerprint returns the same host and job, and a different body is a conflict. A reservation is released if no durable operation started.

**For agents.** Keep keys within the safe pattern; they become workflow-id fragments.

**Where.** `ops/provision/internal/application/service.go`, `ops/provision/internal/domain/request.go`, `ops/provision/internal/ports/ports.go`

#### Use real adapters or fail; keep refusing stubs only for unconfigured blocks

**Context.** A worker that cannot authorize, deploy or create would build a paid instance and fail at the last stage. A stub must never look like success.

**Decision.** The worker fails to start if the identity, deploy or host-provider adapter cannot be built. Enrollment and identity fall back to refusing stubs only when their config block is absent, and a half-configured block is refused at load. Stubs and the unimplemented provider refuse every call with a non-retryable error.

**For agents.** Never make a stub return success.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/stub.go`, `ops/provision/internal/adapters/terraform/stub.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/provider/contract.go`, `ops/provision/internal/workflows/create_host.go`

#### Keep the provider contract to five idempotent operations

**Context.** Retried workflows are safe only if create and destroy converge.

**Decision.** Providers expose create, status, destroy, bootstrap-address and trusted-host-key. Create adopts an existing resource, destroy of a gone resource succeeds, and "not recorded" is not a failure. Status and destroy requests carry only the values that address one host's state.

**For agents.** Put cloud-specific concepts in the adapter, not the contract.

**Where.** `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/provider/aws.go`, `ops/provision/internal/provider/contract.go`

#### Let Temporal own job execution with deterministic, duplicate-rejecting workflows

**Context.** Two API processes racing must not run one job twice.

**Decision.** Workflow ids carry a job-kind prefix and duplicates are rejected. Workflows do no I/O, use no wall clock, and follow fixed ladders. Activities register under the workflow package's names. Worker and activity concurrency are bounded and must be non-zero and finite.

**For agents.** Never rename an activity without updating the registered name.

**Where.** `ops/provision/internal/adapters/temporal/orchestrator.go`, `ops/provision/internal/adapters/temporal/worker.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/config/limits_test.go`, `ops/provision/internal/domain/job.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/types.go`

#### Keep SDKs out of the domain and application layers

**Context.** Rules must be testable in isolation, and integrations must be swappable.

**Decision.** `domain` imports no Temporal, cloud or transport package. `ports` is a leaf, and `application` imports only ports, domain and token. Adapters implement ports.

**For agents.** Add new SDK imports only under `internal/adapters`.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/application/service.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/ports.go`

#### Keep the provisioner test suite offline

**Context.** Automated CI must never create a cloud resource.

**Decision.** `test-provision.sh` refuses to run when `PROVISION_LIVE_AWS` or `AWS_PROFILE` is set, and compiles the integration tag without running it.

**For agents.** Never remove the two guards.

**Where.** `scripts/test-provision.sh`

#### Re-read the JSON store before every write

**Context.** The API and worker share one store. Writes from a stale startup snapshot answered `resource not found` for a host the API had created, and could overwrite the document.

**Decision.** The interim jsonstore reloads the file on every write path and rewrites it atomically. No PostgreSQL store is part of this delivery.

**For agents.** Do not cache the document across writes.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/store/jsonstore/persistence_test.go`, `ops/provision/internal/adapters/store/jsonstore/store.go`, `ops/provision/internal/config/config.go`

#### Resolve sops and nix from the profile before PATH

**Context.** A fresh host has no sops before the first switch, and a login shell can resolve a system nix whose store the user cannot write.

**Decision.** `sops-import-env.py` tries `$SOPS_BIN`, then the profile paths, then PATH, then `nix build nixpkgs#sops`, preferring the profile nix. It prints the resolution before reading any source.

**For agents.** Keep profile paths ahead of PATH.

**Where.** `scripts/sops-import-env.py`

### Cloud baseline and Terraform

Builds the AWS side: a dedicated VPC, locked-down ingress and egress, IMDSv2, a minimal instance role and ownership tags. Terraform holds no credentials, and each host gets one serialized run directory and state object.

#### Run fleet hosts in a dedicated, explicitly wired VPC

**Context.** A default-VPC lookup can be missing (`VPCIdNotSpecified`) or pick the wrong network.

**Decision.** A separate network root creates a /16 fleet VPC with one public subnet, an internet gateway, no NAT, and fixed CIDRs once. It outputs `vpc_id` and `subnet_id`, which the host root requires as validated input. Neither root references a default VPC or the Mumbai VPC.

**Rejected.** A NAT gateway, which costs more than the host. Default-VPC fallback.

**For agents.** Keep network resources out of the host root.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/adapters/terraform/network_test.go`, `ops/provision/internal/adapters/terraform/root_test.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/bootstrap.go`, `ops/provision/terraform/aws-network/main.tf`, `ops/provision/terraform/aws-network/variables.tf`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/variables.tf`

#### Keep account-wide resources out of the per-host root

**Context.** A host destroy must never reach account IAM and DNS.

**Decision.** The per-host root holds only the AMI lookup, key pair, security group, instance profile and instance. It does not extend `ops/terraform`.

**For agents.** Put shared infrastructure in `ops/terraform` or the network root.

**Where.** `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/versions.tf`

#### Pin one region and one explicit provider

**Context.** Nothing should follow `AWS_DEFAULT_REGION` or an ambient profile.

**Decision.** us-east-1 is the only approved region, refused otherwise by config and adapter. The provider version is pinned exactly to the repo lock, and every resource names the single provider alias, with no default provider.

**For agents.** Do not add a default provider block.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/domain/bootstrap.go`, `ops/provision/terraform/aws/versions.tf`

#### Tag every resource with `owner` and `fleet-test-run`

**Context.** A live acceptance run must find and destroy exactly what it created.

**Decision.** Every taggable resource carries `owner` (never `fleet-owner`) and `fleet-test-run`, with values from config. A request cannot inject a different key.

**For agents.** Never rename the `owner` key.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/adapters/terraform/root_test.go`, `ops/provision/internal/config/config.go`, `ops/provision/terraform/aws-network/main.tf`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/variables.tf`

#### Apply the name prefix once and never truncate names

**Context.** A truncated name could collide with another host.

**Decision.** AWS names are `fleet-` plus the host name, with the prefix applied at most once, all from one local. A name over 32 characters is refused in Go and in `variables.tf`. Host names follow an allow-list plus a forbidden-character set.

**For agents.** Keep every resource on `local.name`.

**Where.** `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/adapters/terraform/root_test.go`, `ops/provision/internal/domain/host.go`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/variables.tf`

#### Open no SSH ingress by default

**Context.** Enrollment runs over SSM, so inbound SSH is needed only for a human debugging session.

**Decision.** `bootstrap_ssh_cidr` defaults to empty, which emits zero ingress rules; one value emits exactly one 22/tcp rule. Wildcards are refused by name, and any mask wider than /8 is refused in config, domain and Terraform. `nullable = false` keeps the adapter's empty `-var` an empty string. No literal ingress block exists in either root, and nothing feeds an SSH key to enrollment.

**For agents.** Keep the ternary gate and the variable validations; a literal ingress block would open a rule even when empty.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/iam_test.go`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/adapters/terraform/aws_test.go`, `ops/provision/internal/adapters/terraform/egress_test.go`, `ops/provision/internal/adapters/terraform/network_test.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/bootstrap.go`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/variables.tf`

#### Allow host egress only on TCP 80 and 443

**Context.** On 2026-11-30 the group allowed 443 only, apt's plain-HTTP mirror was dropped, and bootstrap took ~196 s instead of ~90 s.

**Decision.** The host group has two single-port IPv4 egress rules: 443 for Nix, Tailscale, HTTPS archive and SSM, and 80 for apt's HTTP mirror. There is no range, no protocol -1 and no IPv6 rule. The HTTP rule documents its reason in the block.

**For agents.** Do not delete the port 80 rule as a mistake.

**Where.** `ops/provision/internal/adapters/terraform/egress_test.go`, `ops/provision/terraform/aws/main.tf`

#### Require IMDSv2 and attach a minimal instance profile before boot

**Context.** Token-less metadata reads could let a bootstrap step be tricked into signing with the instance profile. SSM registration races first boot if the profile is late.

**Decision.** Fleet instances require IMDSv2. The instance role carries the EC2 SSM service role plus the scoped parameter grant, with no wildcard action and no inline policy, and the instance waits for the profile.

**For agents.** Keep IMDSv1 off and the profile dependency in place.

**Where.** `ops/provision/internal/adapters/ssm/iam_test.go`, `ops/provision/terraform/aws/main.tf`

#### Scope each instance role to its own enrollment prefix

**Context.** A shared parameter store is only safe if one host cannot read another host's key.

**Decision.** The role allows only `ssm:GetParameter` on `<prefix>/<this host>/*`, built from the account id; it has no Put or Delete. `kms:Decrypt` uses resource `*` but only with a `kms:ViaService` condition for SSM in us-east-1. The prefix and parameter shape are domain constants, and a test binds the Terraform default to the Go constant.

**For agents.** Change the prefix only in both places; drift either breaks enrollment or widens the grant.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/iam_test.go`, `ops/provision/internal/adapters/ssm/parameter.go`, `ops/provision/internal/adapters/ssm/ssm.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/ssm.go`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/variables.tf`

#### Give Terraform no credentials and only public key material

**Context.** Terraform state, plans and instance metadata must stay credential-free.

**Decision.** Terraform runs with the worker's own credential source; no config field or variable carries a credential, account id or state path. The SSH key is a `.pub` file holding one OpenSSH public key line; private key material is refused by header in Go and in `variables.tf`.

**For agents.** Never add a credential variable to the root.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/bootstrap.go`, `ops/provision/terraform/aws/variables.tf`

#### Keep cloud-init user data public

**Context.** User data is visible in instance metadata and copied into each run directory.

**Decision.** `cloud-init.yaml` holds no secret, token, key, auth key or tailnet tag. Enrollment happens later over SSM.

**For agents.** Never add credential material to user data; a test scans for it.

**Where.** `ops/provision/internal/adapters/terraform/cloudinit_install_test.go`, `ops/provision/internal/adapters/terraform/cloudinit_test.go`, `ops/provision/terraform/aws/main.tf`

#### Give each host one Terraform run directory and one state object

**Context.** Two hosts sharing state could let a destroy reach a sibling.

**Decision.** The adapter copies the read-only template root into `<run_dir>/<host>` and runs there. `StateKey` derives `fleet-hosts/<host>/terraform.tfstate` from the host name, and create, destroy and the lock all use it. The key is passed only as `-backend-config`.

**For agents.** Never write to the template root or accept a state path from elsewhere.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/config/config.go`

#### Supply the S3 backend at init, not in tracked files

**Context.** `-backend=false` plus apply was refused, and the tracked files must not carry backend details.

**Decision.** The backend block is empty. The adapter passes bucket, key, region and `encrypt=true` at init. Smoke runs use a local-backend override file.

**For agents.** Keep the backend block partial in both roots.

**Where.** `ops/provision/internal/adapters/terraform/root_test.go`, `ops/provision/terraform/aws-network/main.tf`, `ops/provision/terraform/aws/main.tf`, `ops/provision/terraform/aws/versions.tf`

#### Serialize Terraform runs per host and per state path

**Context.** Temporal retries can run two activities for one host at once.

**Decision.** `KeyedLocker` holds one key per host name and one per state path, acquired in sorted order to avoid deadlock. Gates live for the process lifetime.

**For agents.** Do not drop gates while callers may hold them.

**Where.** `ops/provision/internal/adapters/terraform/locker.go`

#### Destroy with the same variable set that created the host

**Context.** Terraform needs every declared variable to plan a destroy.

**Decision.** The delete spec carries name, profile, region, size, resource id and device id from the inventory record. The adapter re-resolves the shape from the catalog and passes the variable set that apply uses.

**For agents.** Fill every DeleteHostSpec field from the record.

**Where.** `ops/provision/internal/adapters/temporal/orchestrator_test.go`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/provider/contract.go`, `ops/provision/internal/workflows/types.go`

### Host enrollment over SSM

Delivers the tailnet enrollment key through SSM Parameter Store and gates enrollment on cloud-init completion. Remote commands are built safely and hosts are addressed only by instance id.

#### Run the cloud-init bootstrap as one POSIX sh block with `set -eu`

**Context.** On 2026-11-09, with no HOME, the Nix installer aborted, separate runcmd entries swallowed the failure, and `final_message` reported success. Under dash, `set -o pipefail` exits 2 before the first real line.

**Decision.** runcmd is one block scalar under `set -eu` with no pipefail, `[[` or arrays. It sets HOME, USER and PATH explicitly. Every step ends with a failing check, with no `|| true`, and the success line is the last line of the guarded script.

**For agents.** Never split runcmd into separate entries or add bash-only syntax.

**Where.** `ops/provision/internal/adapters/terraform/cloudinit_install_test.go`, `ops/provision/terraform/aws/cloud-init.yaml`

#### Install tailscaled and the AWS CLI in cloud-init, and never Nix

**Context.** tailscaled owns the tun device and must be up before any user profile. Ubuntu 24.04 ships the AWS CLI only as a snap, and enrollment fails closed without it.

**Decision.** cloud-init installs tailscaled as a system unit (with a socket readiness probe), then the AWS CLI, then verifies it. It installs no Nix and runs no nix command, because `bootstrap.sh` is the one installer. Installer names are split in tests because a repository check forbids them under `ops/provision`.

**For agents.** Do not add a second Nix install path to cloud-init.

**Where.** `ops/provision/internal/adapters/terraform/cloudinit_install_test.go`, `ops/provision/internal/adapters/terraform/cloudinit_test.go`, `ops/provision/terraform/aws/cloud-init.yaml`

#### Configure the SSM CLI once, with a pinned binary and explicit region

**Context.** SSM names are regional, the host may have no default region, and a multi-line script must stay one value.

**Decision.** One client config serves every call: the pinned AWS CLI v2 constant, an explicit region and no pager, with the worker's own credentials and no credential field. `send-command` input goes as a `--cli-input-json` file. `InvocationDoesNotExist` right after send is not an error.

**For agents.** Never make the CLI binary configurable.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/client.go`, `ops/provision/internal/adapters/ssm/runner.go`, `ops/provision/internal/adapters/ssm/script.go`, `ops/provision/internal/adapters/ssm/ssm.go`

#### Pin the Linux Nix installer by version and sha256

**Context.** A stale pin or a re-cut release must stop the bring-up instead of one side winning silently.

**Decision.** `bootstrap.sh` fetches one versioned installer. It checks the file against the pinned `NIX_LINUX_INSTALLER_SHA256` and the published `.sha256`, and any mismatch or empty file ends the run before execution.

**For agents.** Update the version and the digest together.

**Where.** `scripts/bootstrap.sh`

#### Gate enrollment on the cloud-init completion sentinel, not the SSM agent

**Context.** On 2026-11-30 enrollment gated on the agent being Online (~25 s), delivered the key at 28-44 s, and failed with `aws: not found`; the bootstrap finished at ~196 s.

**Decision.** Nothing is minted and no command is sent until `/var/lib/fleet/bootstrap-complete` exists, polled over Run Command with backoff and a 900 s default ceiling. A missing invocation, transport error or absent file is "not yet". Failure is non-retryable and names the sentinel, the wait and the last cloud-init line. The agent check stays for deploy and readback.

**Rejected.** SSM agent PingStatus as the readiness signal.

**For agents.** Keep the sentinel path in sync with `cloud-init.yaml`.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/bootstrap.go`, `ops/provision/internal/adapters/ssm/bootstrap_test.go`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/terraform/cloudinit_install_test.go`, `ops/provision/internal/application/sanitize.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/codes.go`, `ops/provision/internal/ports/ports.go`

#### Write the bootstrap sentinel as the last guarded command

**Context.** The sentinel must mean "every install succeeded", and nothing weaker.

**Decision.** The one guarded runcmd shell writes the sentinel with a timestamp as its final command, then verifies it under `set -e`. It is never written in `write_files`, by a trap, or by any cleanup path.

**For agents.** Add new install steps before the sentinel line, never after.

**Where.** `ops/provision/internal/adapters/terraform/cloudinit_install_test.go`, `ops/provision/terraform/aws/cloud-init.yaml`

#### Hand the enrollment key over through SSM Parameter Store, never the command

**Context.** SSM command history keeps command parameters, comments and output.

**Decision.** Each attempt stores the key as a SecureString at `<prefix>/<host>/<nonce>`. The Run Command script carries only the parameter name and nonce, and refuses a path without that nonce. On the host the script runs `set +x`, keeps the value in an unexported variable, writes it with one redirect under `umask 077` to a 0600 tmpfs file (`/run`), runs `tailscale up --auth-key=file:`, and removes the file by trap. The worker deletes the parameter on success and failure with an uncancellable context; already gone is success.

**Rejected.** SSH-based enrollment; the key in the command line.

**For agents.** Never put the key in a command, comment, or output; `TestEnrollmentKeyNeverAppearsInParametersCommentsOrOutput` guards this.

**Where.** `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/enroll_test.go`, `ops/provision/internal/adapters/ssm/parameter.go`, `ops/provision/internal/adapters/ssm/runner.go`, `ops/provision/internal/adapters/ssm/script.go`, `ops/provision/internal/adapters/ssm/ssm.go`, `ops/provision/internal/ports/ports.go`

#### Pass the parameter value to the AWS CLI as a private file

**Context.** The CLI has no stdin form for a parameter value, and an argument shows in `ps` and debug output.

**Decision.** `PutSecureParameter` passes `--value file://<file>`, with the file created 0600 in a 0700 dir, chmod-asserted, and removed before the call returns. It sets no `--description` or `--allowed-pattern`, because SSM keeps metadata.

**For agents.** Never pass the value as an argument or add parameter metadata.

**Where.** `ops/provision/internal/adapters/ssm/parameter.go`, `ops/provision/internal/adapters/ssm/parameter_test.go`

#### Encrypt enrollment parameters with the AWS-managed `alias/aws/ssm` key

**Context.** Owner decision of 2026-11-09: the fleet should create, hold and rotate no key.

**Decision.** Every enrollment parameter names `alias/aws/ssm` explicitly. There is no key setting, key resource, alias lookup or key policy anywhere in config, code or Terraform.

**For agents.** Do not add a KMS key field; `TestEnrollmentHasNoKeySetting` fails if one appears.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/iam_test.go`, `ops/provision/internal/adapters/ssm/parameter_test.go`, `ops/provision/internal/adapters/ssm/ssm.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/config/config_test.go`, `ops/provision/internal/domain/ssm.go`, `ops/provision/terraform/aws/main.tf`

#### Build remote commands as argument arrays and refuse unsafe bytes

**Context.** AWS-RunShellScript carries shell text, so a provider value spliced into it could be re-read by the shell.

**Decision.** Every remote call is an argument array of bare words from a fixed safe set. `#` and `?` are allowed because flake refs need them. The array is rendered as `exec 'arg0' 'arg1' ...` after `set -eu` and `set +x`, under a fixed PATH. Unsafe values are refused, never escaped. Local CLI and Terraform calls go straight to `os/exec` with no shell. Identifiers interpolated into scripts or URLs (instance id, host name, nonce, sentinel path, device id) are validated by allow-list first.

**For agents.** Add new bytes to the safe set only with a matching test; nothing may escape a value.

**Where.** `ops/provision/internal/adapters/ssm/argv.go`, `ops/provision/internal/adapters/ssm/bootstrap.go`, `ops/provision/internal/adapters/ssm/client.go`, `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/deploy_test.go`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/profile_test.go`, `ops/provision/internal/adapters/ssm/script.go`, `ops/provision/internal/adapters/terraform/runner.go`, `ops/provision/internal/ports/ports.go`

#### Refuse SSM replies that belong to another invocation or host

**Context.** A mismatched reply could make the worker act on another host's answer.

**Decision.** Every SSM call is addressed by instance id and carries a comment as a correlation token. A reply whose instance id or comment does not match is refused, including during the sentinel poll.

**For agents.** Keep the instance-id and comment checks on every runner path.

**Where.** `ops/provision/internal/adapters/ssm/agent.go`, `ops/provision/internal/adapters/ssm/bootstrap.go`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`, `ops/provision/internal/ports/ports.go`

#### Address hosts only over SSM by instance id, with no SSH fallback

**Context.** With no SSH ingress, SSM is the only channel, and IAM authorizes each call against one instance.

**Decision.** Enrollment, deploy and readback address the instance id, which is required and validated. An agent that never registers fails the job non-retryably before anything is minted. Nothing reaches for SSH or dials a guessed address. A never-seen instance is "not yet" until the timeout.

**Rejected.** An SSH host-key trust flow; a bootstrap address derived from a name.

**For agents.** Refuse an empty resource id rather than guessing a transport.

**Where.** `ops/provision/internal/adapters/ssm/agent.go`, `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/domain/enrollment.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/codes.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/provider/aws.go`, `ops/provision/internal/provider/contract.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/types.go`

#### Retry failed key delivery within a window with a fresh key each time

**Context.** On 2026-11-30 three attempts within seconds failed a host still installing packages. Reusing a key would fail on a host that consumed it mid-join.

**Decision.** A delivery that another attempt could fix is retried inside `key_delivery_retry_seconds` (600 default), each attempt minting its own single-use key. Build failures and a host that joined with the wrong identity are not retried.

**For agents.** Never reuse a key across attempts.

**Where.** `ops/provision/config/service.example.yaml`, `ops/provision/internal/adapters/ssm/enroll.go`, `ops/provision/internal/adapters/ssm/retry_test.go`, `ops/provision/internal/config/config.go`, `ops/provision/internal/config/config_test.go`

#### Resume an already-running tailnet device before minting a key

**Context.** A retry must not register a second node or waste a single-use key.

**Decision.** Enrollment first checks the record's device id, then looks up the device by exact host name and approved tag. A running device is resumed with no key. A registered but idle device is re-bootstrapped. A lookup failure stops enrollment instead of minting.

**For agents.** Never let a lookup error fall through to the mint path.

**Where.** `ops/provision/internal/adapters/tailscale/devices.go`, `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/application/enrollment.go`, `ops/provision/internal/ports/ports.go`

#### Record allocations in the inventory immediately and adopt them on retry

**Context.** A worker that dies between allocation and its milestone must not leave an orphan, and inventory must outlive workflow history.

**Decision.** The provider resource id and device id are written to the inventory the moment they are reported, and that write must succeed. A record that names a resource is adopted, not re-allocated. Milestones carry the job kind and resource ids, and only the use case moves counters. A failed host stays visible and never becomes ready.

**For agents.** Keep the record authoritative over the provider on retry.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/adapters/temporal/activities_test.go`, `ops/provision/internal/domain/host.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/types.go`

### Host activation and readiness

Activates each host from a pinned revision with bootstrap.sh and reports ready only after a separate readback. It records deployments so retries can adopt live state.

#### Keep `bootstrap.sh` POSIX, idempotent and self-sufficient

**Context.** The provisioner runs it under dash with no login environment. The upstream installer rewrites `nix.conf` with only `build-users-group`, which broke the 2026-11-26 deploy.

**Decision.** Each step is skipped when already done. The script puts the Nix profile dirs first on PATH and passes HOME and USER to the installer. It restores `experimental-features` behind a grep guard only when Nix cannot run flake commands, and runs `nix run FLAKE_REF#home-manager` for the first switch. It prints no secret and never runs with `set -x`.

**For agents.** Keep the restore before any nix command the deploy issues.

**Where.** `ops/provision/internal/adapters/ssm/deploy_test.go`, `scripts/bootstrap.sh`

#### Activate every host with `scripts/bootstrap.sh` at the pinned revision

**Context.** One activation path keeps provisioned and hand-built hosts identical.

**Decision.** The deploy checks the request, waits for the agent, fetches `bootstrap.sh` from the pinned commit over `--proto =https`, and runs it as the account with profile `fleet`. It then resolves the revision, records the deployment, grants the operator role, and restarts rex-serve. Only github sources are accepted. Nothing else under `ops/provision` installs Nix or switches a profile.

**For agents.** Keep the step order; tests assert it as the security and recovery property.

**Where.** `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/deploy_test.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`

#### Pin the catalog flake ref to a full commit with no fragment

**Context.** A provisioned host has no checkout, branches move, and `nix flake metadata` refuses a fragment. On 2026-11-27 every job died at deploy with `unexpected fragment`.

**Decision.** The catalog ref is a fully qualified `git+https` (or `github:`) URL with an exact 40-character lowercase-hex `?rev=` and no `#`. `bootstrap.sh` appends its own fragments. Relative, floating or fragment refs are refused before any remote call, and the error names the fix.

**For agents.** Push the commit before deploying, and keep the shipped ref fragment-free.

**Where.** `ops/provision/config/profiles.yaml`, `ops/provision/internal/adapters/ssm/deploy_test.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`, `ops/provision/internal/adapters/ssm/profile_test.go`, `ops/provision/internal/config/profiles_flake_test.go`, `ops/provision/internal/domain/profile.go`, `ops/provision/internal/domain/profile_test.go`, `ops/provision/internal/ports/ports.go`

#### Refuse a resolved revision that is not the pin

**Context.** What is recorded must be what was built.

**Decision.** After activation, the deploy runs `nix flake metadata` on the host as the account and refuses any resolved revision other than the pin, before writing a record.

**For agents.** Keep resolution after `bootstrap.sh`, which installs Nix on a fresh host.

**Where.** `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/deploy_test.go`

#### Record deployments as revision symlinks and adopt only when the live binary agrees

**Context.** A retry after a Serve failure must not rebuild the profile for another twenty minutes, and a store path cannot carry a revision.

**Decision.** Right after the switch, the deploy writes a symlink named by the revision under `DefaultDeployedRoot`, outside the store, pointing at the rex binary (`ln -sfn`). A retry adopts only when the record exists and the account's rex resolves to it. A record pointing outside the store is ignored.

**For agents.** Keep the record write before any Serve work.

**Where.** `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/deploy_test.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`

#### Report a host ready only from a separate readback

**Context.** A deploy's own word does not prove what the host runs.

**Decision.** A separate readback activity checks five named facts on the host: rex in the store for the requested revision, user unit active, Serve mapping to the module's loopback target, profile links, and linger. The workflow persists the revision and Rex URL only from the readback. A wrong fact is a permanent `ProfileNotReadyError`. The requested revision is always scanned despite the record bound.

**For agents.** Never persist the deploy's reported revision directly.

**Where.** `ops/provision/internal/adapters/ssm/hostprofile.go`, `ops/provision/internal/adapters/ssm/readback.go`, `ops/provision/internal/adapters/ssm/readback_test.go`, `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/types.go`

#### Grant the tailscaled operator role and restart rex-serve from the deploy

**Context.** Serve is a user unit that fails without the operator grant, and a run-command has no login session.

**Decision.** The deploy runs `tailscale set --operator` for the account, then reloads, enables and restarts rex-serve with `systemctl --user -M <account>@.host`. Account, port and links are constants from the fleet module.

**For agents.** Keep the grant in the deploy rather than leaving it to an operator note.

**Where.** `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`

#### Enable linger so Rex user units run without a login

**Context.** Without linger a user unit stops with the last session and never starts at boot.

**Decision.** Fleet cloud-init enables linger, and readback refuses a host with linger off.

**For agents.** Keep linger in the fleet bootstrap.

**Where.** `ops/provision/internal/adapters/ssm/readback_test.go`, `ops/provision/terraform/aws/cloud-init.yaml`

#### Size step timeouts from measurements

**Context.** A real deploy took 22 minutes on 2026-11-09, and SSM cancels a command that outlives its TimeoutSeconds. On 2026-11-30 a five-minute enroll bound would have cut the sentinel wait short.

**Decision.** Deploy uses a separate runner with a 2700 s control-plane bound, a 45-minute start-to-close, and two attempts. Readback gets 10 minutes. Enroll covers the 15-minute gate plus the 10-minute retry window, with two attempts. The workflow timeout is three hours. Every step has a start-to-close bound and a retry ceiling, and the milestone write is short.

**For agents.** Change a bound only together with `options_test.go`.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/internal/adapters/ssm/deploy.go`, `ops/provision/internal/adapters/ssm/hostprofile.go`, `ops/provision/internal/adapters/temporal/orchestrator.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/options_test.go`

#### Mark refusals that cannot change as non-retryable

**Context.** Permanent failures must not burn retries, and transient ones must retry.

**Decision.** Validation, not-implemented, identity refusals, bootstrap-incomplete, agent-unavailable and wrong readback facts are non-retryable with sanitized messages. Other errors use the SDK retry policy. Retryability travels as a failure type across the SDK boundary.

**For agents.** Give each new permanent refusal its own non-retryable type.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/application/sanitize.go`, `ops/provision/internal/workflows/create_host.go`, `ops/provision/internal/workflows/options_test.go`, `ops/provision/internal/workflows/types.go`

### Teardown and ownership

Tears hosts down in a fixed order and removes tailnet devices by recorded id. Ambiguous ownership blocks destruction, and a partial teardown is never called deleted.

#### Run teardown in a fixed order, run every step, and never call a partial teardown deleted

**Context.** A failing OpenBao endpoint must not leave a billable instance running, and a record that claims deletion while a token or instance survives is worse than one that visibly needs work.

**Decision.** Teardown runs revoke tokens, revoke credentials, remove device, destroy resources, in that order. Every step runs even when an earlier one fails, and each outcome is persisted after the step. A partial teardown is a retryable failure that names the incomplete steps and keeps the host out of "deleted". A tombstone is written only when every step released. Unknown step names in a payload are dropped, so a stale name cannot fail a milestone after destructive work.

**For agents.** Keep credentials first and the continue-on-failure rule; a "deleted" milestone with an unfinished step is refused.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/adapters/temporal/activities_test.go`, `ops/provision/internal/domain/host.go`, `ops/provision/internal/domain/job.go`, `ops/provision/internal/domain/tombstone.go`, `ops/provision/internal/ports/codes.go`, `ops/provision/internal/workflows/delete_host.go`

#### Refuse to destroy or remove anything whose ownership is ambiguous

**Context.** Destroying a resource another job owns, or a device with a similar name, is irreversible.

**Decision.** A destroy without a recorded provider resource id is refused permanently, and so is a state that names a different instance than the record. A device the record cannot identify is refused rather than looked up by name. The refusal is non-retryable, the other cleanup steps still run, the step is reported incomplete, and the record is not tombstoned. An operator reconciles by hand.

**For agents.** Never add a name-based fallback to destroy or device removal.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/adapters/terraform/aws.go`, `ops/provision/internal/application/sanitize.go`, `ops/provision/internal/domain/errors.go`, `ops/provision/internal/ports/ports.go`, `ops/provision/internal/workflows/recovery_test.go`

#### Start each teardown retry as a new job

**Context.** Temporal refuses to re-run a closed execution under the same id.

**Decision.** A tombstoned host answers with its tombstone job, and an in-flight teardown answers with its job. A failed or expired teardown starts a new attempt with id `delete-<host>-<attempt>`. Only `BeginTeardown` moves the attempt counter.

**For agents.** Never reuse a failed teardown's job id.

**Where.** `ops/provision/internal/application/delete_test.go`, `ops/provision/internal/application/service.go`, `ops/provision/internal/domain/host.go`, `ops/provision/internal/ports/ports.go`

#### Keep tombstones small and sanitized

**Context.** A deleted record must not keep details of infrastructure or credentials that no longer exist.

**Decision.** A tombstone keeps the destroyed resource and device ids, the approved shape for cost, and step outcomes. It drops addresses, Rex URL, flake revision, tag map and credential references. `Sanitized` refuses a tombstone that carries any of these.

**For agents.** Add tombstone fields only if they answer "what was destroyed and what did it cost".

**Where.** `ops/provision/internal/adapters/http/dto.go`, `ops/provision/internal/domain/host.go`, `ops/provision/internal/domain/tombstone.go`

#### Remove tailnet devices by recorded id and treat 404 as success

**Context.** Teardown retries must be idempotent, and a name lookup could match a node this host does not own.

**Decision.** `RemoveDevice` deletes exactly the recorded device id, validated against an allow-list before it enters the URL. A 404 is success, and any other error, including 403, fails. A record with no device id is refused. The Tailscale adapter alone holds the tailnet credential.

**For agents.** Do not tolerate 403 as success.

**Where.** `ops/provision/cmd/provision/worker.go`, `ops/provision/internal/adapters/tailscale/client.go`, `ops/provision/internal/adapters/tailscale/devices.go`, `ops/provision/internal/domain/enrollment.go`, `ops/provision/internal/ports/ports.go`

#### Keep a cancelled job's allocation owned

**Context.** Cancellation is not a failure or a teardown, and ownership must not be dropped silently.

**Decision.** A cancelled create keeps its allocation in a record that stays "provisioning", and a cancelled teardown stays visibly unfinished. The milestone is written through a disconnected context. An operator reconciles or tears down deliberately.

**For agents.** Never destroy anything on cancellation.

**Where.** `ops/provision/internal/adapters/temporal/activities.go`, `ops/provision/internal/adapters/temporal/orchestrator.go`, `ops/provision/internal/domain/job.go`, `ops/provision/internal/ports/codes.go`, `ops/provision/internal/workflows/create_host.go`

### Workstation dotfiles extras

Holds small decisions about GPU return, the Packer image and user tooling.

#### Return the GPU to the host without reboot or VM changes

**Context.** Runtime rebinding takes effect at once, and VM decommissioning is a separate, verified step.

**Decision.** `return-gpu-to-host.sh` refuses while the pi-stt domain runs. It never reboots or touches the VM definition or disks. It binds the HDMI audio function explicitly, because modprobe is a no-op when `snd_hda_intel` is already loaded, and retries `nvidia-smi` because RM init trails module load.

**For agents.** Keep VM teardown out of this script.

**Where.** `ops/pi-stt/return-gpu-to-host.sh`

#### Stow git config last in the Packer image

**Context.** git's `url.insteadOf` rewrites HTTPS to SSH and would break the shell plugin installs' clones.

**Decision.** `deploy_dotfiles.sh` skips git, and `cleanup.sh` stows it after the plugin installs.

**For agents.** Do not move git into the main stow list.

**Where.** `ops/packer/scripts/deploy_dotfiles.sh`

#### Install mmdflux into `~/.local/bin`

**Context.** That is the first candidate path in pi's mermaid extension and `mermaid.corpus.mjs`, so the pre-merge gate runs unattended.

**Decision.** The Packer script installs the linux-x86_64 mmdflux build there, the only platform it ships.

**For agents.** Keep the install path in sync with the extension's first candidate.

**Where.** `ops/packer/scripts/install_cli_tools.sh`

#### Let TPM self-bootstrap from tmux.conf

**Context.** `.tmux.conf` installs TPM into `~/.local/share/tmux/plugins` on first load.

**Decision.** The Packer image does not clone TPM.

**For agents.** Do not add a TPM clone to image scripts.

**Where.** `ops/packer/scripts/install_shell_plugins.sh`

## Nix hosts, install and CI

This area defines how fleet hosts are built, installed and tested with Nix and Home Manager. Secrets stay encrypted in git and reach processes through sops and OpenBao. Hosts are composed from layers, and repository files are linked live or pinned. CI runs evaluation-only lanes gated inside one workflow, with audits and lints guarding invariants. Three ideas shape most decisions: no plaintext secrets anywhere, pinned reproducible inputs, and each concern declared once at a shared point.

### Secrets and OpenBao

Fleet secrets live in git as sops files with machine-local age identities. Daemons and tools receive runtime secrets through bao-exec and OpenBao, never through files or shells.

#### Keep fleet secrets as sops files and put the admin age key on every rule

**Context.** The fleet needs secrets in git without plaintext. The admin age key is the only identity that can read the fleet from a machine that is not a member, so losing it loses the fleet.

**Decision.** Encrypted files live in `secrets/` and recipients live in `.sops.yaml`. There is one creation rule per secrets file, and every rule carries the admin key. Home Manager decrypts at activation, so no plaintext enters the repo, the store or the deploy tree. Plaintext and private keys are untracked. Host identities are machine-local age keys, not SSH host keys, so a login-user compromise no longer yields the host SSH key and the SSH key's exposure no longer yields the secrets. Each regex is anchored at the file name, because sops matches `path_regex` against the path as given.

**Rejected.** Host-key-derived age recipients (retired as fleet identity).

**For agents.** A new or changed rule must still list the admin key, and its `path_regex` must be anchored at the file name.

**Where.** `.sops.yaml`, `flake.nix`, `nix/modules/core/sops.nix`, `nix/hosts/devbox.nix`, `nix/modules/macbook/home.nix`

#### Decrypt on Linux with a user-readable age key file

**Context.** `sops-nix.service` runs `sops-install-secrets` as the login user. `/etc/ssh/ssh_host_ed25519_key` is 0600 root:root, so sops only warns that it cannot read it and then fails to decrypt.

**Decision.** `sops.age.keyFile` is `~/.config/sops/age/keys.txt` on Linux hosts. That is sops' own default lookup, so interactive `sops`, `just secrets-edit`, `sops exec-env` and the activation share one identity. The file is mode 0400 or 0600. Each host mints its own identity with `age-keygen -o`; host-key-derived recipients (`ssh-to-age`) are retired (see `docs/secrets.md`, Runbook 1).

**Rejected.** `sshKeyPaths`, which cannot work for a Home-Manager-managed host.

**For agents.** Do not point sops at the SSH host key; the user-level activation cannot read it.

**Where.** `nix/modules/linux/default.nix`, `nix/modules/core/sops.nix`, `.sops.yaml`

#### Name the sops key file only in machine-aware modules; give each host its own sops file

**Context.** `sops-install-secrets` fails the whole activation when the key file it names is missing. The Mac holds the admin key. Fleet hosts take credentials from OpenBao.

**Decision.** `core/sops.nix` sets no `sops.age.keyFile`; only a module that knows the machine names it. Host modules set `sops.defaultSopsFile`, so a secret in any layer needs only its key name. The rule carries the admin key plus the host recipient. The Mac fails loudly without the admin key ("no admin key, no editing"). The fleet output has no sops file; the host's tailscaled is joined once by the enrollment step, so no auth key is stored. The devbox's file holds only its OpenBao access file.

**For agents.** Do not set `sops.age.keyFile` or a sops file in core or fleet; it breaks activation on hosts without the key.

**Where.** `nix/modules/core/sops.nix`, `nix/hosts/devbox.nix`, `nix/hosts/homelab.nix`, `nix/hosts/fleet.nix`, `nix/modules/macbook/home.nix`, `nix/lib/fleet.nix`

#### Deliver Pi and daemon secrets through bao-exec, never files or shells

**Context.** Secret values must not reach a file, a shell environment, another process or the store.

**Decision.** Pi's wrapper runs node under `bao-exec`, and each daemon unit runs `bao-exec host/homelab/<name> -- <launcher>`. Each layer logs in with the host's access file, reads one KV entry and execs the next. The last layer is the command, and it alone holds the keys. When OpenBao is down, sealed or refusing, `pi` exits non-zero within 10 s with bao-exec's message, and never starts keyless. An empty KV path means plain node, so hosts without secrets keep working. The address is passed as `BAO_EXEC_ADDR`, not `BAO_ADDR`, because bao-exec strips it and pi's shells keep the session's `BAO_ADDR`. `models.json` names the variable, never the value. The STT worker and Telegram daemon each read a second entry (STT tokens, STT client settings) as an outer layer.

**For agents.** Keep values out of files, exports and arguments; pass them only as the command's environment.

**Where.** `nix/packages/pi/default.nix`, `nix/modules/core/pi.nix`, `nix/services/default.nix`, `nix/modules/control-plane/default.nix`, `nix/modules/fleet/default.nix`, `nix/hosts/devbox.nix`

#### Run bao-exec units with fixed retry and start limits, and nest outer paths

**Context.** A unit that reads OpenBao must survive an outage without hammering it, and must still stop if it loops with no delay.

**Decision.** `ExecStart` is `bao-exec PATH -- COMMAND` with `Restart=on-failure` and `RestartSec=10`, so there is at most one login and one audited read per 10 s. `StartLimitIntervalSec=300` with `StartLimitBurst=40` allows at most 31 starts in 300 s, so the limit never stops retries during an outage but stops a zero-delay loop. The two StartLimit keys belong to `[Unit]`, the rest to `[Service]`. Extra `outerPaths` become further bao-exec layers outside `path`. The unit's own path is read last and wins any shared name. The chain shares one 9 s budget. The path pattern is the same one bao-exec enforces at run time, so a bad path fails evaluation, not unit start.

**For agents.** A change to RestartSec or the limits must keep burst x interval consistent with the outage-tolerance math above.

**Where.** `nix/lib/bao-exec.nix`, `nix/services/default.nix`, `nix/packages/pi/default.nix`, `nix/services/fleet-provision.nix`

#### Give each workstation its own OpenBao access file

**Context.** Each host's grant must stay separate.

**Decision.** `openbao-approle.json` is minted per host by `just bao-rotate HOST` and delivered by sops-nix, which is why `sops-nix.service` stays in After/Wants of the units. bao-exec reads it. On fleet hosts, `scripts/bootstrap.sh approle` writes it; the fixed `fleet-host` policy grants every fleet host `shared/opengateway`. Pi fails closed until that step has run.

**For agents.** Do not share one access file across hosts; keep the sops-nix ordering on units that use bao-exec.

**Where.** `nix/modules/control-plane/default.nix`, `nix/modules/fleet/default.nix`, `nix/services/default.nix`, `nix/hosts/devbox.nix`

#### Keep the MCP OAuth store key on a host path with an external secret

**Context.** The pi-mcp-adapter runs inside pi's node process. Headless Linux has no Secret Service, so the adapter's `encrypted-file` backend is the only persistent store, and its docs require an external secret mechanism.

**Decision.** The store key is read from the host path `host/homelab/pi-mcp-oauth`, not a shared path, because `shared/opengateway` is read by other hosts too and this key is the lab's alone. Pi's wrapper nests it as the outer layer, so only pi's node process holds it. No shell carries it; a hand-run adapter CLI uses `bao-exec host/homelab/pi-mcp-oauth -- <command>`. On a name both define, the Open Gateway entry wins.

**For agents.** Never export the OAuth key into shells or a shared KV path.

**Where.** `nix/modules/control-plane/default.nix`, `nix/modules/core/pi.nix`

#### Let the Mac keep its key in a local env file

**Context.** The Mac is a personal device. It has no access file and no Tailscale dependency.

**Decision.** `fleet.pi.localEnvFile` names a file under `$HOME` (`~/.env`). It is sourced in a subshell at every start. Only `OPENGATEWAY_API_KEY` goes into node's environment, and only if the caller has none. Nothing is read from OpenBao. The option is exclusive with the KV paths.

**For agents.** Do not set both `localEnvFile` and the KV paths on one output.

**Where.** `nix/modules/core/pi.nix`, `nix/modules/macbook/home.nix`, `nix/packages/pi/default.nix`

#### Run OpenBao only on the control plane

**Context.** The preflight in `docs/secrets.md` showed the lab is the only host with the ports free, the Linger session and the intent.

**Decision.** The OpenBao server, unseal oneshot and snapshot timer sit in the control-plane layer. `openbao-init.json` (five unseal shares, threshold 3, root token) and `openbao-snapshot-token` are custody material, not unit environment. Only `openbao-unseal.service` reads them at boot.

**For agents.** Do not move OpenBao units to another layer or feed custody files to other units.

**Where.** `nix/modules/control-plane/default.nix`

#### Read the SemiAnalysis cookie from bao-exec, with the old file as fallback

**Context.** The articles stream needs the `passport_session_id` cookie, which expires every few weeks. A 401 or 403 on the stream means it went stale.

**Decision.** The homelab unit runs the sync under `bao-exec host/homelab/pi-semianalysis-cookie`, which puts `passport_session_id=<value>` (pairs `;`- or newline-separated) in `PI_SEMIANALYSIS_COOKIE`. With that variable unset, the script falls back to `~/.config/pi-semianalysis-cookie`. The sync pair is homelab-only, since it needs `~/vault` and the upstream credential.

**Where.** `scripts/semianalysis_sync.py`, `scripts/test-semianalysis-sync.py`, `nix/services/homelab.nix`

### Fleet services

Provisioning and Rex run as user units on fleet hosts. They carry no secrets or AWS identity in unit files and converge safely at boot.

#### Keep provisioning passwords out of unit files, arguments and env files

**Context.** The provisioning stack needs the PostgreSQL and Temporal passwords. A value in a unit file, process list or environment file would leak.

**Decision.** No secret is a Nix expression. Each unit that needs one runs `bao-exec <kv path> -- <script>`. The PostgreSQL password is written to a 0600 file in a 0700 tmpfs directory under `$XDG_RUNTIME_DIR`, recreated on every start, bind-mounted for `POSTGRES_PASSWORD_FILE`; that file is the only copy outside OpenBao. The Temporal password reaches containers by name (`docker run --env NAME`). The role password travels over stdin, and `temporal-sql-tool` reads `SQL_PASSWORD`. PostgreSQL has no `-p`, so the database is reachable only from the private container network.

**For agents.** A change must keep every password out of arguments, unit text and env files.

**Where.** `nix/services/fleet-provision.nix`

#### Give provisioning units no AWS identity

**Context.** The stack used to read `%h/.config/fleet-provision/aws-credentials` through `AWS_SHARED_CREDENTIALS_FILE` and `AWS_PROFILE`. A disabled stack must not keep a host AWS identity in its environment or on disk.

**Decision.** Neither variable is set and the file is gone. A re-enable must provision a credential source deliberately, not inherit a stale one.

**For agents.** Do not re-add AWS credential variables or files to these units.

**Where.** `nix/services/fleet-provision.nix`

#### Run fleet provisioning as docker-run user units, off by default

**Context.** The homelab is a Home Manager profile on Ubuntu with no NixOS system layer, so `virtualisation.oci-containers` is unavailable. Docker is apt rootful or the user's rootless install. The homelab has no Docker today, and a unit against a missing docker binary only restarts.

**Decision.** Each container starts by `docker run` from a user unit. A `dockerShim` picks a rootless socket in `$XDG_RUNTIME_DIR` when present, else the default socket. The options always exist, and an enable flag (default false, `fleet.services.fleetProvision.enable`) turns units on, so a host without Docker carries no failing units. Gates are separate units (network, postgres, postgres-healthy, temporal-schema, temporal, temporal-ready, then API and worker), so `systemctl --user status` names the stuck step. Container, volume and network names are constants, since docs and backup procedures name them. The container is durable state created once. Schema init is idempotent and runs before the server. Images are pinned by digest, and PostgreSQL is major 16, the one major both PostgreSQL and Temporal's tested matrix claim. The API and worker are separate units so concurrency limits and logs stay separable. The pinned Temporal image has no config directory, so an empty dynamic-config file is mounted, or the container exits 1.

**Where.** `nix/services/fleet-provision.nix`, `nix/modules/control-plane/default.nix`

#### Run Rex on fleet hosts on loopback behind system tailscale serve

**Context.** Rex's embedded Tailscale (`services.rex.tailscale`) would join as a second tailnet device (`<host>-rex`). A managed host should have one identity. Rex's `tailnet://` and `tailnet-serve://` transports identify callers through tailscaled's LocalAPI and need Rex to run as the socket owner. This is a user service, and the operator grant (`tailscale set --operator=$USER`) is what takes the socket away from that account.

**Decision.** The embedded Tailscale stays off and the host's own tailscaled (apt) is used. Rex listens on `127.0.0.1:7297` with `allowAnonymous`, which Rex requires for TCP. `tailscale serve` publishes it on tailnet 443 (`https://<host>.<tailnet>.ts.net`), and the profile never calls `funnel`. On loopback Rex cannot tell callers apart, so the tailnet ACL, not Rex, is the boundary. The Rex CLI, the xterm-rex terminfo and an ssh guard (keeps `TERM=xterm-rex` away from hosts with no entry) are installed; `programs.ssh` is on, so Home Manager owns `~/.ssh/config` there.

**Rejected.** Rex `tailnet://` and `tailnet-serve://` transports (identity check conflicts with the operator grant); embedded Tailscale (second device).

**For agents.** Never add `funnel` or a non-loopback listener; the tailnet ACL is the only boundary.

**Where.** `nix/modules/fleet/default.nix`, `nix/modules/linux/default.nix`

#### Make the tailscale serve unit converge at boot

**Context.** A user unit can start before tailscaled has reconnected, and `tailscale serve` fails then. A newer CLI against an older daemon fails for no visible reason.

**Decision.** The unit runs `tailscale wait` first. It uses `/usr/bin/tailscale` from the apt package, and falls back to the profile's copy. It is idempotent (`--bg` replaces the serve config for that port) and is not `PartOf=rex.service`, so a server stop leaves a mapping with a closed backend. Stop turns off only the 443 mapping, with a leading `-` so a gone tailscaled does not fail it. Without the operator grant, the unit fails and logs why. Lingering is requested at switch (polkit allows it for one's own account) and warns if refused, so Rex starts at boot.

**For agents.** Keep the wait step and the CLI-pairing rule; do not couple the serve unit's lifecycle to rex.

**Where.** `nix/modules/fleet/default.nix`

#### Link the SSH rewrite on live hosts only

**Context.** A fleet host has no GitHub SSH key, so a rewrite of HTTPS URLs to SSH would break its HTTPS clones.

**Decision.** `ssh-rewrite` (the `insteadOf`) is held back from core and linked only in live mode. The tracked git config includes it by a relative path, which git skips when the file is missing. Shared git config carries no OS-specific credential helper (`osxkeychain` exists only on macOS); each host sets its helper in the local `~/.gitconfig`. `[editor] tool` is a silent no-op and must not return.

**For agents.** Do not put the `insteadOf` or a credential helper in the tracked git config.

**Where.** `nix/modules/core/default.nix`, `scripts/test-config-lint.py`, `scripts/test-nix-layers.sh`

### Host layout and Home Manager

Linux hosts are layer stacks plus one host file, each a standalone Home Manager configuration. Policy such as unfree packages and Darwin rendering is set once at a shared point.

#### Manage the Mac with Home Manager only, never nix-darwin

**Context.** A nix-darwin system layer ran as root, inlined `system.defaults` into the activation script, and needed a captured-defaults module kept in step with the live Mac. The owner chose one owner for the whole setup.

**Decision.** Every host, the Mac included, is a Home Manager profile switched as the login user. The flake has no `darwinConfigurations`; fonts and applications are Homebrew casks, per-user agents are `launchd.agents`, and macOS system settings are left to macOS. Nothing captures or emits `system.defaults`.

**Rejected.** nix-darwin and a captured `system.defaults` module (owner decision, 2026-12-09).

**For agents.** Do not add nix-darwin, a system activation or a defaults capture; put Mac config in Home Manager.

**Where.** `flake.nix`, `nix/lib/fleet.nix`, `docs/nix-profiles.md`

#### Build Linux hosts as layer stacks plus one host file

**Context.** Core must be true on Ubuntu and macOS, so host paths, units and secrets cannot live there. The fleet host has no workstation role.

**Decision.** Layers are `core` (every host), `linux`, `workstation`, `control-plane` (homelab only) and `fleet`. No layer imports another; the constructor lists each host's stack. Core carries the union of user-space tools and nothing else: no path under `/home`, `/Users` or `/usr/local`, no systemd unit, launchd agent or sops secret, and no package failing on x86_64-linux or aarch64-darwin. Host files carry only what the host proves different (username, home, checkout, secrets file). Fleet is core + linux + fleet and manages the image's default user `ubuntu`, so a switch needs no user change; it has no CUDA, libvirt, nix/services unit or sops file. Non-Linux hosts use a small explicit table, since a standalone Home Manager configuration has no system layer.

**For agents.** A host path, unit or secret in core, or an import between layers, breaks the layer tests and the stack design.

**Where.** `nix/lib/fleet.nix`, `nix/modules/core/default.nix`, `nix/modules/control-plane/default.nix`, `nix/hosts/devbox.nix`, `nix/hosts/homelab.nix`, `nix/hosts/fleet.nix`

#### Ship workstation unit files with no WantedBy; let the control plane enable them

**Context.** A workstation that is not the control plane (the devbox) has the unit files but none of the runtime state (env files, vault, venvs). Hosts without Docker should carry no failing units.

**Decision.** Units in workstation and `nix/services` have no `WantedBy`. The control-plane layer adds `default.target` through `fleet.controlPlane.piDaemons.enable`, on by default since importing the layer is the decision to be the control plane. A job's `enable.linux` is three-valued: `true` pins a WantedBy, `false` and `"host"` render none, and `"host"` defers to that switch. `dotfiles-auto-sync` stays linked and inactive. Provisioning options always exist and an enable flag turns them on.

**For agents.** A unit in the workstation layer that gains a WantedBy fails the layer test.

**Where.** `nix/modules/workstation/default.nix`, `nix/modules/control-plane/default.nix`, `nix/services/default.nix`, `nix/services/jobs.nix`

#### Evaluate layers alone with a placeholder identity

**Context.** Layer rules (core stays host-free, devbox is homelab minus the control plane, fleet carries nothing extra) must be provable without a build, and a host path leaking into a layer must not be hidden by the identity prefix.

**Decision.** `fleet.layers` evaluates each layer per system for `scripts/test-nix-layers.sh` and is never deployed. `mkLayer` uses a placeholder home under no real home root (`/home`, `/Users`). `base` (Home Manager plus sops-nix with none of this repo's modules) is what each layer is measured against, since Home Manager declares units of its own (`tray.target`). Each layer is built on the stack it needs, and Linux layers are never evaluated for the Mac. The test checks by evaluation that every output evaluates on its own system (including aarch64-darwin), that core declares no unit or secret and no host path, that the fleet carries only Rex's two units and no CUDA, and that Rex is on 127.0.0.1:7297 behind `tailscale serve` on 443 with no funnel. The devbox may carry sops-nix's unit and its one access-file secret, nothing else of the control plane.

**For agents.** Keep `fleet.layers` entries in sync with the stacks in `nix/lib/fleet.nix`.

**Where.** `nix/lib/fleet.nix`, `flake.nix`, `scripts/test-nix-layers.sh`

#### Make every host a standalone Home Manager configuration

**Context.** One mechanism across hosts. There is no system layer to own fonts, defaults or per-user profiles.

**Decision.** There is no NixOS or macOS system module. The Mac runs plain `home-manager switch` as the user. The sops module is a constructor argument, not pulled in by core, because `core/sops.nix` sets `sops.*` options.

**Where.** `flake.nix`, `nix/lib/fleet.nix`

#### Set allowUnfree where pkgs is instantiated

**Context.** Core carries unfree packages (terraform, `_1password-cli`). A standalone Home Manager configuration evaluates one pkgs set.

**Decision.** `config.allowUnfree` is set in the constructors. A module `nixpkgs.config` would be a second, ignored decision.

**Where.** `nix/lib/fleet.nix`

#### Pass in-repo crates and the Rex flake as module arguments

**Context.** They are flake inputs, so they are not reachable as relative paths from a module. The flake must not need to know which outputs want Rex.

**Decision.** `crateArgs` carries the rataflow crate and `rexFlake`, so the fleet layer can import the Rex Home Manager module. Outside the flake (a bare `nix-build`) the crate is null and the package is absent, rather than failing the profile. The rataflow crate is a tracked directory in this flake's tree, so the flake sits at the repo root.

**Where.** `nix/lib/fleet.nix`, `nix/modules/core/default.nix`

#### Keep the headless agent browser out of core and name it with CHROME_PATH

**Context.** The Pi chrome tool and the Playwright MCP server both launch one browser. nixpkgs has no Darwin Chromium, and Chrome keeps the Mac's passkeys and sign-ins.

**Decision.** Core and `playwright-mcp` name no browser; core installs none and sets no `CHROME_PATH`. Linux sets `CHROME_PATH` to nixpkgs chromium (free, builds for every Linux system, needs no vendor apt repo). The Mac points it at the Google Chrome app, kept as a Homebrew cask. The `playwright-mcp` wrapper passes `--executable-path "$CHROME_PATH"`. `cdp.ts` tries `CHROME_PATH` before its fixed path list.

**For agents.** Do not add a browser package to core or hard-code a path in `playwright-mcp`.

**Where.** `nix/modules/core/default.nix`, `nix/modules/linux/default.nix`, `nix/modules/macbook/home.nix`, `nix/pkgs/playwright-mcp.nix`

#### Let the launchd renderer own Darwin platform policy

**Context.** The old stow plists carried a hand-written PATH with no Nix profile, so Mac agents could not see deployed tools. launchd has no journal, and a login shell's `/etc/zprofile` path_helper puts system directories first again.

**Decision.** The agent PATH starts with `~/.nix-profile/bin`, keeps `/etc/profiles/per-user/<user>/bin` behind it as a fallback for hosts mid-migration, then the system directories the plists had. The command re-asserts PATH after path_helper at exec time. Logs go under `~/Library/Logs/`. `Label` is set from the job attribute name, because Home Manager would otherwise use `org.nix-community.home.<name>`.

**Where.** `nix/services/launchd.nix`

#### Declare auto-sync jobs once as plain data

**Context.** Two jobs were declared as both systemd units and launchd plists, and the copies drifted: the Mac plists ran with no Nix profile on PATH.

**Decision.** `jobs.nix` is plain data (no `systemd.*`, `launchd.*` or `config`); both renderers read it. `@home@` becomes `%h` on systemd and the absolute home on launchd. The attribute name is the launchd label, so launchd never runs two copies. The interpreter is explicit on both platforms (avoids 203/EXEC when the exec bit is absent; launchd inherits no login shell). Environment is ordered, so the rendered unit stays byte-identical to the replaced one (a `nix eval` diff of `systemd.user.services` is the safety net). A field a renderer cannot express is the renderer's problem.

**For agents.** Do not leak one platform's vocabulary into `jobs.nix`.

**Where.** `nix/services/jobs.nix`, `nix/services/default.nix`

### Linking and activation

Repository files reach hosts as live links or pinned store copies. Activation merges config that tools also write.

#### Link repository files as live links or pinned store copies

**Context.** Fleet hosts have no checkout and must run exactly the revision they were switched to. Dev hosts want edits to apply without a switch.

**Decision.** `dotLink` is the only way a layer places a repository file under `$HOME`. With `fleet.dotfiles.checkout` set (macbook, devbox, homelab), each link is an out-of-store symlink into the checkout. Without it (fleet), each link is a store copy at the flake revision. Directories link file by file in both modes. The pinned string keeps its store context, so a linked file's real path stays inside its package's tree and relative imports between files (a Pi extension's modules) still resolve. `force` replaces skeleton files such as Ubuntu's `~/.profile`. `pinnedSource` links a built tree whose files must sit beside built artifacts. `fleet.links` records every target so tests prove both modes by evaluation.

**For agents.** Do not use `home.file` directly for repo files; do not link a whole directory as one link.

**Where.** `nix/lib/dot-link.nix`, `nix/modules/core/links.nix`, `nix/modules/core/default.nix`, `nix/hosts/devbox.nix`, `nix/hosts/homelab.nix`, `nix/hosts/fleet.nix`, `nix/modules/macbook/home.nix`

#### Link Pi's read-only files and materialize the files Pi writes

**Context.** A running Pi rewrites `settings.json` and `models.json`. A link would fail that write or carry it into the checkout.

**Decision.** Extensions, prompts, themes, keybindings, `APPEND_SYSTEM.md`, `mcp.json` and skills are dotLinks. `settings.json` and `models.json` are real files copied in an activation step on every output. A stamp holds the base hash, so a switch replaces a live file only when the checked-in base changed. `~/.pi/agent/auth.json`, session and cache files, `~/.pi/agent/npm` and `mcp-adapter.json` are deliberately absent. Pi imports an extension from its real path, so on pinned hosts the web-fetch extension and its `node_modules` link from `nix/packages/web-fetch`; live hosts use the checkout, where `npm ci` provides them. Reads stay relative to `pi.nix`, inside the flake's `pi/` directory.

**For agents.** Do not make the two settings files links, and do not link web-fetch from the flake tree on a pinned host.

**Where.** `nix/modules/core/pi.nix`, `nix/packages/web-fetch/default.nix`

#### Link the Rex lua configs on every Linux output

**Context.** `rex terminfo setup` writes `ssh_config` per machine, naming that account's home, and Rex rewrites it. A pinned store copy cannot take that.

**Decision.** `init.lua` and the Rex modules are dotLinks in the linux layer, so every Linux output links one set. The macbook links the same set minus these. `ssh_config` is left out.

**For agents.** Do not add `ssh_config` to the links.

**Where.** `nix/modules/linux/default.nix`

#### Skip symlinks that leave the checkout when listing source files

**Context.** `listFilesRecursive` returns a symlink as a file, and Home Manager then reads its target. A tracked symlink pointing outside the checkout (for example a Homebrew Caskroom path) is unreadable in pure evaluation, so one such link would fail every output that links the tree.

**Decision.** The lister keeps only symlinks to directories that pure evaluation can read (`builtins.pathExists "<link>/."`), which for a flake means inside its own source. Every other symlink (leaving the checkout, dangling, or naming a single file) is dropped. Nix has no readlink, so resolution decides.

**Where.** `nix/lib/source-files.nix`

#### Merge MCP config into the Claude and Codex files at activation

**Context.** `~/.claude.json` and `~/.codex/config.toml` are rewritten by the CLIs themselves.

**Decision.** `agent-mcp-merge` writes the repository's MCP servers into each file on every switch. Neither file can be a link.

**For agents.** Do not turn these files into dotLinks.

**Where.** `nix/modules/core/default.nix`

### Packages and pins

Tool versions are asserted and pinned through the flake lock or tarballs. Mac-local packages and Homebrew stay narrow.

#### Assert exact versions of terraform, awscli2 and openbao

**Context.** Runbooks and live runs name these binaries. An unnoticed flake update must not change them under a live run.

**Decision.** The provisioning toolchain comes from the flake pin, never Homebrew or an operator PATH. Evaluation assertions fail if a flake update moves terraform (1.17.1), awscli2 (2.36.31) or openbao (2.7.2, the version the homelab node reports). A bump is a reviewed edit in core. The nixpkgs attribute is `openbao` but the executable is `bao`, the name every runbook uses. Both provisioning roots need only `required_version >= 1.5.0`.

**For agents.** A flake update that moves these versions must fail evaluation until the assertions are edited on purpose.

**Where.** `nix/modules/core/default.nix`

#### Pin Rex and the vendor agent CLIs through the flake lock

**Context.** Hosts must resolve the same binary. For the subscription clients, CLI version matters as much as the model list.

**Decision.** `claude-code` and `codex` come from the profile only; no host carries a second copy from Homebrew or npm. Rex arrives through its vendor flake, which packages the release binary (server, CLI, terminfo), with no source build and no apt repo. `flake.lock` pins the release and `nix flake update rex` moves it.

**Rejected.** An apt repository and a source build for Rex.

**Where.** `nix/modules/core/default.nix`, `flake.nix`

#### Build Pi from the pinned npm tarball

**Context.** Pi's own installer (`npm install -g ...@latest`) pins nothing, so versions would differ per host.

**Decision.** `buildNpmPackage` builds the registry tarball with a lock file and `npmDepsHash`. `just pi-bump VERSION` regenerates `package.json`, `package-lock.json`, `version` and `npmDepsHash` together. `node_modules` is copied to keep npm's layout (relative `.bin` links, `cli.js` where imports expect it). The derivation installs only the runtime, node and a wrapper; extensions, skills and settings are repository files wired by `core/pi.nix`. Both Linux and Darwin are listed, since the fleet is Linux and the Mac builds it for a version check.

**Where.** `nix/packages/pi/default.nix`, `flake.nix`

#### Run Pi daemons from uv venv interpreters, with a pi path override

**Context.** System python is PEP 668 managed, so the daemons' third-party dependencies (Telethon, cryptography) live in uv venvs. The WhatsApp daemon hard-codes an nvm path to `pi` that no longer holds a global pi.

**Decision.** The telegram and whatsapp daemons name the venv python explicitly, so a missing venv fails the unit start instead of crashing later. `PI_WHATSAPP_PI_BIN` points at `~/.local/bin/pi` (a symlink into `~/.pi/agent/bin`).

**Where.** `nix/services/default.nix`

#### Ship tasktrace with its own python

**Context.** AeroSpace runs hooks with `PATH=/usr/bin:/bin:/usr/sbin:/sbin`, so `uv` is unreachable and a `uv run` shim dies with 127.

**Decision.** The package is stdlib-only Python and its wrapper carries python3. One derivation carries both `tasktrace` and `tasktrace-hook`, so AeroSpace's `exec-and-forget` line and the CLI arrive together on PATH.

**Where.** `nix/pkgs/tasktrace.nix`, `nix/modules/core/default.nix`

#### Keep some Mac packages local

**Context.** Two node derivations in the profile collide on `bin/node` in buildEnv. `age-plugin-se` mints the Mac's Secure Enclave identity and is Darwin-only.

**Decision.** `go` and `node` come from core only. `bun`, `age` and `age-plugin-se` are local to the macbook module.

**Where.** `nix/modules/macbook/home.nix`

#### Keep Homebrew to apps, casks and fonts

**Context.** A Homebrew copy of a Nix profile tool shadows the profile copy on PATH. A user-level `~/Library/Fonts` symlink is not reliable for every app.

**Decision.** The Brewfile does not list awscli or terraform. Fonts stay Homebrew casks. Google Chrome stays a cask.

**For agents.** Do not re-add awscli or terraform to the Brewfile.

**Where.** `Brewfile`

### Shell, install and build

Home Manager owns the shell files and PATH, and tracked zsh holds text only. install.sh bootstraps Nix, and switching and building run from the checkout.

#### Set PATH in Home Manager's one list, with the Nix profile first

**Context.** An earlier `~/.cargo/bin` entry held cargo-installed duplicates of tools the profile ships (`bob`, `delta`, `rataflow-view`) and kept shadowing the profile copies. A `/usr/bin/nix` left by a distribution package must not win.

**Decision.** `home.sessionPath` prepends the Nix profile first, then pi/rex bin (a login shell needs them for `sh -lc 'command -v rex'`), `~/.local/bin` and the rest. `~/.cargo/bin` is absent; `cargo install` output needs an explicit path. Host paths such as `/usr/local/bin` and `/usr/local/go` are added by platform layers behind core (`mkAfter`). CUDA is last, behind the toolchain, with `mkOrder 1600`; a plain `mkAfter` would not keep the two apart because later modules list first.

**For agents.** Do not add host paths or `~/.cargo/bin` to core.

**Where.** `nix/modules/core/default.nix`, `nix/modules/linux/default.nix`, `nix/modules/workstation/default.nix`

#### Start every systemd user unit with the profile on PATH

**Context.** A unit sees only `/usr/local/bin:/usr/bin:/bin`, so `git` and other profile tools would silently fall back to apt copies.

**Decision.** Unit PATH starts with `~/.nix-profile/bin`. This is what makes retiring apt copies safe.

**Where.** `nix/services/default.nix`, `nix/services/openbao.nix`, `nix/services/fleet-provision.nix`

#### Let Home Manager write the zsh files and read the shell text from the repo

**Context.** The shell scaffolding belongs to the profile; the editable text should stay in one place.

**Decision.** `zsh/.zshrc` and `zsh/.zshenv` are read at evaluation (`builtins.readFile`), so an edit lands on the next switch, and Home Manager writes `~/.zshenv`, `~/.zprofile` and `~/.zshrc`. No dotLink places zsh. `zsh-syntax-highlighting` and `zsh-autosuggestions` are Home Manager modules, since naming them as oh-my-zsh plugins prints "plugin not found" at each shell start. The aliases are written last in `~/.zshrc`, so a shell-text function cannot shadow them. `DISABLE_AUTO_TITLE` is set before oh-my-zsh is sourced, which is when the framework decides about the terminal title. `.zshrc` keeps only text with no declarative form: two functions, the bracketed-paste guard and the TERM pin. `EDITOR`, `VISUAL` and `PAGER` go to `hm-session-vars.sh`, sourced from `~/.zprofile` and `zsh/.zshenv`, so tools that skip the rc still get them.

**Where.** `nix/modules/core/default.nix`, `zsh/.zshrc`, `zsh/.zshenv`, `scripts/test-repo-config.py`, `scripts/test-install-smoke.sh`

#### Do not assign PATH or eval tool init in tracked zsh files

**Context.** Nix owns the environment: `home.sessionPath` and `home.sessionVariables` land in `hm-session-vars.sh`. A tracked PATH assignment silently overrides the profile. Tool init evals would double-init or shadow the Home Manager program modules (starship, zoxide, direnv, fzf).

**Decision.** `test-zsh.sh` fails on a tracked zsh PATH assignment or tool-init eval. Re-sourcing the files adds no duplicate PATH entry. Guards use `if` form, not `[ -f ] &&`, since a failed test as the last command would make an explicit `source` exit non-zero. Pattern checks stay bash 3.2 safe (no quoting inside the pattern), since macOS `/bin/bash` is 3.2.

**For agents.** New PATH entries and exports go in the Home Manager module.

**Where.** `zsh/.zshenv`, `zsh/.zshrc`, `scripts/test-zsh.sh`

#### Set COLORTERM and OSC 52 for Pi, and name the host class FLEET_HOST_CLASS

**Context.** Pi reads `COLORTERM` to emit 24-bit colour under SSH/tmux. A remote attach without SSH variables must still copy. `FLEET_PROFILE` collided with `install.sh`, which reads it as the profile name (macbook, devbox, homelab, fleet), so a Linux login shell handed it "remote".

**Decision.** `COLORTERM=truecolor` is set, and `PI_CLIPBOARD_OSC52` copies over OSC 52 after the local clipboard write. Linux shells export `FLEET_HOST_CLASS=remote`. The profile name lives in `~/.config/fleet/profile`.

**For agents.** Do not set `FLEET_PROFILE` in shells.

**Where.** `nix/modules/core/default.nix`, `nix/modules/linux/default.nix`

#### Make install.sh bootstrap Nix and place nothing

**Context.** Every package, service and dotfile lives in the flake, and every repository file reaches `$HOME` through dotLink. install.sh used to carry installs and a `cargo install` line.

**Decision.** `install.sh` runs `scripts/bootstrap.sh` (installs Nix when absent, writes `~/.config/fleet/profile`, runs the first `home-manager switch`; each step skipped when done, so a rerun is safe). Then it runs two host steps the profile cannot own: the pi-mcp-adapter patch and the `gh dash` extension. The profile name comes from `FLEET_PROFILE`, else the host's profile file, else platform and hostname. It runs no package installer or link tool, no `brew bundle`, npm/cargo/go install, git clone or plugin install; Homebrew keeps apps and casks as a documented separate step. Optional steps stay command-guarded and idempotent. The gh extension install stays behind `command -v gh`, since a host whose switch has not landed has no gh. The rataflow binary is built by the flake, never by install.sh.

**For agents.** Add installs and links to the flake, not to install.sh.

**Where.** `install.sh`, `scripts/test-install-smoke.sh`, `scripts/test-repo-config.py`, `scripts/test-rataflow.py`

#### Patch pi-mcp-adapter from install.sh

**Context.** Pi installs the adapter at runtime under `~/.pi/agent/npm`, outside the profile. A vendored upstream fix must make its OAuth URL reach the TUI.

**Decision.** The patch is a host step in `install.sh`. It reports and skips when the adapter is not installed yet. The guard test requires this step to stay.

**Where.** `install.sh`, `scripts/test-install-smoke.sh`

#### Hold the nvim package root to its config and the markdownlint file

**Context.** Everything tracked at the nvim package root is linked into `$HOME` root.

**Decision.** Only `.config/` and `.markdownlint-cli2.yaml` (the global markdownlint config) belong there. Anything else is a stray, and the smoke test fails on it.

**Where.** `scripts/test-install-smoke.sh`

#### Switch from the checkout path

**Context.** The profile must reflect uncommitted edits.

**Decision.** `scripts/switch` uses the absolute checkout path as the flake reference, with the profile name from `~/.config/fleet/profile` (`FLEET_PROFILE_FILE` overrides). `just switch` and `just switch-build` call it.

**Where.** `scripts/switch`

#### Build only in-repo binaries in just build

**Context.** The repo owns exactly two programs, `mission` and `rataflow-view`. The installed `rataflow-view` comes from the Nix profile.

**Decision.** `just build` compiles from the checkout. It puts `mission` and `quicknote` in `BIN_DIR` and leaves `rataflow-view` in the crate's `target/release`. It runs no `go install`, `cargo install` or `curl | sh`. Registry, release-URL or remote-repo installs belong to `install.sh`, the Brewfile or `dependencies.json`.

**For agents.** A recipe that installs from the network is not a build of this repo and fails the suite.

**Where.** `justfile`, `scripts/test-just-build.py`

### CI and test gating

One workflow gates areas inside it, and tests are found by glob with declared trigger paths. Lanes are evaluation-only, strict and use pinned tools.

#### Fail the suite on a duplicate justfile recipe

**Context.** `just` refuses a file with a duplicate recipe, which kills every recipe. The parser returned a dict, so a duplicate silently overwrote its twin, and the suite passed a justfile no `just` could read (a second `default:` shipped this way).

**Decision.** The suite reports duplicate recipe names as a failure.

**Where.** `scripts/test-just-build.py`

#### Keep the CI workflow free of trigger paths and gate areas inside it

**Context.** A trigger-level `paths:` filter on a workflow that owns a required check stops it reporting on PRs that skip those paths and blocks merges (PR #175). A merge-queue entry checks out a synthetic `gh-readonly-queue/{base}/pr-{n}` commit, and the "CI result" check must report on that ref.

**Decision.** The trigger has no paths filter and includes `merge_group`. The `changes` job diffs against the merge base and gates the area jobs. In a queue entry `base_ref` is empty and `before` is null, so `base_sha` (the target tip under the synthetic commit) is the merge base and the diff stays the PR's own files. The `result` job always reports (`if: !cancelled()`) and fails when any dependency fails or is cancelled; skipped area jobs are fine. Only `result` is the required check. The gate reads `changed_all`; a missing capture silently selects no job. Mergify does not use the queue ref, but the native queue is the fallback. `test-ci-self.mjs` guards this wiring. The runner context is not allowed in job-level `env`, only step-level (a violation failed every run at 0 s with "workflow file issue").

**Rejected.** A trigger-level paths filter.

**For agents.** Never add `paths:` to the trigger, drop `merge_group`, or make an area job the required check.

**Where.** `.github/workflows/ci.yml`, `scripts/test-ci-self.mjs`

#### Discover tests by glob and let each declare its trigger paths

**Context.** Hand-written test lists drift silently (PRs #227, #257, #279: claimed wired but missing, red merges).

**Decision.** `git ls-files` globs find tests, and discovery loops invoke `"$f"`, never a literal test path. A `# Paths:` header (`// Paths:` for `.mjs`, since node rejects `#` comments) declares gate globs, separated by spaces or commas. They are unioned into the job that runs the entry: `test-nvim-*.sh` to nvim-tests, `test-terraform*` to ops-tests, `test-nix-layers*` to nix-tests, everything else to scripts-tests. An undeclared `*.md` change triggers nothing, and a declared path beats that strip (SKILL.md frontmatter and the README package table are guarded this way). Fixed gates in the workflow stay in sync with `test-ci-self.mjs`, which mirrors the logic and proves it with a synthetic diff. Any other header form fails loudly.

**Rejected.** Hand-listed test files.

**Where.** `.github/workflows/ci.yml`, `scripts/test-ci-self.mjs`

#### Exclude live-env tests through one audited list

**Context.** Live-env tests must not run in CI discovery.

**Decision.** Every discovered test runs unless listed in `scripts/ci-tier2-exclusions.txt` (one repo-relative path per line, `#` comments stripped). `test-ci-self.mjs` fails on an entry that does not exist or matches no discovery glob (deletion lockstep).

**Where.** `scripts/ci-tier2-exclusions.txt`, `scripts/test-ci-self.mjs`

#### Run the Nix CI lane as evaluation only

**Context.** The lane must be offline-capable and cheap.

**Decision.** It evaluates only; nothing is built or substituted. Inputs (nixpkgs, home-manager, sops-nix) come from `flake.lock`. The `rex` input falls back to `tests/stubs/rex` when it is not in the store (`FLEET_REX_STUB=1` forces it), by the rule in `scripts/nix-profile-dump` ("Which rex"), applied through its `--rex-args` entry point so both scripts evaluate the same flake. The stub mirrors only what the repo consumes: `homeManagerModules.default` with freeform option submodules for what the fleet layer sets, and the real module's dump shape (a `rex` package, four terminfo files, one `rex` user service). It has no inputs, so it evaluates offline on every fleet system. Nothing in it is built or deployed.

**Where.** `.github/workflows/ci.yml`, `tests/stubs/rex/flake.nix`, `scripts/nix-profile-dump`

#### Run CI with STRICT=1 and the tools tests need

**Context.** Locally a missing tool skips a check. In CI that would hide untested code.

**Decision.** CI sets `STRICT=1` for terraform and the nix layer tests, so a missing nix, jq, uv or zsh fails. The terraform `init` stays opt-in (`TF_VALIDATE`). The runner installs `uv`, because without it `test-tasktrace.py` skips and the package's behaviour goes untested.

**Where.** `.github/workflows/ci.yml`, `scripts/test-zsh.sh`

#### Install a pinned official nvim in the CI nvim lanes

**Context.** The suites are authored against modern nvim. apt on noble ships 0.9.5 (tree-sitter 0.20.8, parser ABI <= 14). The go parser is host-installed on the fleet but absent on fresh runners. nvim alone exits 0 on a failed assertion.

**Decision.** CI installs the pinned official stable tarball (v0.12.6) and builds the pinned go grammar into the runner's site parser dir. Specs run with cwd `nvim/.config/nvim` and `NVIM_TEST_CONFIG_ROOT` set (the shared harness contract of `test-nvim-headless.sh`), and `pcall` plus `cquit` turns a failed assertion into a non-zero exit. Only top-level legacy specs run; `tests/ci/*_spec.lua` belong to `test-nvim-headless.sh` and must not run twice.

**Rejected.** apt nvim 0.9.5.

**Where.** `.github/workflows/ci.yml`, `scripts/test-ci-self.mjs`

#### Account for every manually installed apt package

**Context.** The remote profile owns tools Ubuntu also ships. Everything else installed by hand has to be justified: the flake owns it, or it stays on the host because a user profile cannot own it (kernel, root daemon, driver).

**Decision.** The base bucket is not a catch-all. A package that matches no specific rule and is not in the pinned baseline `scripts/apt-base-packages.txt` fails the run. The baseline holds stock Ubuntu 24.04 names captured on the homelab (2026-11-04). Regenerate it only when the host is rebuilt on purpose.

**Where.** `scripts/apt-accounting.py`, `scripts/apt-base-packages.txt`

### Audits and lint guards

Offline audits and lints enforce static invariants and never emit secret values. Allowlists are vendored and audited.

#### Never emit a secret value from the secrets audit

**Context.** The audit inventories credentials on the Mac and reports duplicates.

**Decision.** It records paths, key names, modes, ages, key types and per-run salted HMAC fingerprints, never a value. The salt stays in memory, so fingerprints are not comparable across runs and cannot be looked up. The script is read-only, refuses an output path inside a git repository (exit 2), and is stdlib only.

**Where.** `scripts/audit-secrets.py`

#### Pass synced posts through one conservative markdown conformance pipeline

**Context.** CommonMark rejects a blank line inside link text, so viewers render such links literally. A heading cannot live inside link text.

**Decision.** New and existing files share the pipeline. Links collapse onto one line. Spaces inside emphasis markers are fixed only for double markers (`** text **`, `__ text __`), because single `*` or `_` pairs are usually math and a paired requirement spares `2 ** 3`. An unmatched `[` counts as a broken link opener only at the start or end of the stripped line, since mid-line ones (table rows like `| [[name](url)`) are converter artifacts and absorbing them would swallow later sections.

**Where.** `scripts/semianalysis_sync.py`

#### Report only what the enqueue helper observed

**Context.** Mergify drops an entry it cannot keep, and its own `queued` label is not the submit. A dropped entry keeps the label.

**Decision.** The helper refuses an unmergeable PR before any label change. It treats the queue label as no proof of a working submit, so it reports the label and claims no success. It resubmits a dropped attempt and removes the stale mark in the same edit. It reports the drop by name.

**Where.** `scripts/test-gh-dash-enqueue-pr.sh`

#### Keep one skill store and fail on the retired claude farm

**Context.** App-managed links to an absolute install path dangle on every other host and flap in auto-commits. Claude Code was uninstalled from every host.

**Decision.** The only skill store is `agents/.agents/skills/`. Each dir keeps `name` equal to its dirname. No tracked symlink lives in the store (ignore it in `.gitignore`), and the `.claude/skills` farm and `skills-lock.json` must not return, tracked or not.

**Where.** `scripts/test-repo-parity.py`

#### Cap the root AGENTS.md at 2048 bytes

**Context.** Root agent instructions load into every session.

**Decision.** They hold only what no check can catch. New rules become tests or lints instead.

**Where.** `scripts/test-repo-parity.py`

#### Keep terraform static invariants checked offline

**Context.** A hardcoded `profile =` broke env-var and OIDC auth in CI (#7). `validate` must not contact the remote S3 backend.

**Decision.** `test-terraform.sh` checks that no tracked `.tf` has a hardcoded `profile`, the GitHub Actions OIDC trust is scoped to this repo (#8), the CI role has no `AdministratorAccess`-style policy (#16), every AWS resource in the devbox root is count-gated on `devbox_enabled` so false gives a zero-instance plan (#10), `name_prefix` exists and is used (#20), and DNS records use the VPS IP attribute, not literals (#6). Validate runs with `-backend=false`.

**Where.** `scripts/test-terraform.sh`

#### Lint captured child processes for inherited stderr

**Context.** `execFileSync` and `execSync` without `stdio` route the child's stderr to the agent's TTY (#291; `agent_not_found` JSON splattered over orchestrator panes). Python captures with `stderr=None` and `os.popen` do the same.

**Decision.** A structural lint (call shape only, not behaviour) flags JS `execFileSync`/`execSync` without `stdio` and Python captures without a stderr redirect. `spawn`, `spawnSync` and async `exec`/`execFile` are exempt. The allowlist is content-anchored (file plus needle) so it survives line drift, and a stale entry fails.

**Where.** `scripts/test-child-stdio.py`

#### Require explicit interpreters and ignore host deprecations in unit lint

**Context.** A missing exec bit gives 203/EXEC (#142). `systemd-analyze verify` also loads the host's own units and exits non-zero on pure deprecation notices. For example ubuntu-24.04 systemd 255 fails on `xfs_scrub_all.service`'s `CPUAccounting=` through no fault of the repo.

**Decision.** `ExecStart` needs an explicit interpreter. Only diagnostics naming our unit fail `verify`.

**Where.** `scripts/test-service-units.py`

#### Vendor config-lint allowlists

**Context.** A typo in a config command should fail without the tool binary.

**Decision.** Aerospace commands (from `aerospace/.aerospace.toml`) and similar names are vendored lists. A new one fails until it joins the list.

**Where.** `scripts/test-config-lint.py`

#### Keep the python.ts guard extension enabled

**Context.** The guard blocks bash-wrapped inline Python and replaced prompt prose, so no prompt states the rule.

**Decision.** The repo-config test enforces the rule only while the extension stays enabled.

**Where.** `scripts/test-repo-config.py`

### Sandboxes and edge tools

EC2 sandboxes terminate themselves and install Nix with a ready marker. The remaining items cover Rex chords and the terminal browser.

#### Terminate EC2 sandboxes on the instance itself

**Context.** A sleeping laptop or a killed agent must not leak a running instance.

**Decision.** The IAM-less `user_data` runs `shutdown -P +N` (30 minutes by default), and the instance launches with `--instance-initiated-shutdown-behavior terminate`, so enforcement does not depend on the client.

**For agents.** Do not move the timer to the client script.

**Where.** `scripts/sandbox`

#### Install multi-user Nix on sandboxes and wait on a ready marker

**Context.** The Determinate installer with `--init none` leaves no daemon, and a switch then dies on `/nix/var/nix/db/big-lock`. The `nix` binary exists long before the daemon does. cloud-init runs `user_data` with HOME unset, and the installer needs it.

**Decision.** The upstream `--daemon` installer is used so the daemon owns the store and an unprivileged user can build, and HOME is set. The client waits on a marker file, not on `nix` being present.

**Where.** `scripts/sandbox`

#### Pick the sandbox region by TLS connect time and drop stale host keys

**Context.** ICMP is often blocked and slow to time out. AWS recycles public addresses, so an old sandbox's host key can sit at the new IP and make ssh refuse with "Host key verification failed".

**Decision.** Region choice times a TLS handshake to the regional EC2 `/ping` endpoint (returns 200 without signing). `up` runs `ssh-keygen -R` on the new IP and lets the next connection trust the fresh host.

**Where.** `scripts/sandbox`

#### Bind Rex note chords to Cmd+Shift+N and Cmd+Shift+E

**Context.** Cmd+Shift+T belongs to Rex's Undo Close. Cmd+Shift+P belongs to the command palette.

**Decision.** Cmd+Shift+N captures a note and Cmd+Shift+E processes notes. Cmd+Shift+P is not bound, so notes never shadow the palette.

**Where.** `scripts/test-quicknote.sh`

#### Drive terminal-browser through a CDP page layer

**Context.** terminal-browser has no Chrome extension support yet.

**Decision.** `tb-vim` installs a small page layer over the browser's CDP port to give vim-style navigation. The wrapper keeps the Node entry point and the page layer together, so it works from any directory.

**Where.** `nix/pkgs/tb-vim.nix`

## Pi agent harness, extensions and skills

This area holds the pi agent harness: extensions that spawn and supervise subagents, drive terminal surfaces, render tool output and run teaching tools. Surrounding pieces bridge messaging, editors and MCP servers, and keep tests and evals reproducible. Three ideas shape most decisions: scope every destructive or stateful action to its exact owner, bound every wait and fail visibly, and keep shared logic in one place.

### Spawn permissions and tools

Controls which agents a parent may spawn and which tools a child receives. Profiles, MCP names and the child's allowlist resolve in shared places and fail loudly on mismatch.

#### Allow a spawn only for an agent in the caller's permitted set

**Context.** Without a guard, a missing or unknown `agent` silently launched an unrestricted,
full-toolset child.

**Decision.** A restricted subagent may spawn only agents pinned in `PI_SUBAGENT_ALLOWED`; a
top-level session may spawn exactly what `subagents_list` shows. The only exception is a
top-level `fork: true` clone, which inherits the caller's own trusted toolset. An unknown agent
name resolves to a missing profile, never to an unrestricted spawn.

**For agents.** Any new spawn path must pass the same whitelist; never default an unknown agent
to full tools.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Grant spawning by a non-empty `subagent_agents` list, not by the `tools` list

**Context.** Spawning children is a privilege that must be explicit and bounded per agent.

**Decision.** Only an agent whose frontmatter has a non-empty `subagent_agents` gets the spawning
toolset and this extension loaded into its child, and it may spawn only the listed agents. The
child enforces that via `PI_SUBAGENT_ALLOWED`; `null` means unrestricted (top level or an
unrestricted child).

**For agents.** Do not grant spawning tools through `tools:` or drop the `PI_SUBAGENT_ALLOWED`
pin.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Fail loudly at spawn when a profile names a tool no source can provide

**Context.** Passing an unknown tool through `--tools` ran the child silently without it (C30).

**Decision.** Before any surface exists, the spawn gate checks each profile tool against pi
built-ins, this extension's spawning and control tools, the live tool registry, runtime-registered
extensions, the conventional agent-extensions map, child extension discovery in both agent dirs,
and pi-mcp-adapter tools. An unresolvable name refuses the spawn. A recorded snapshot naming such
a tool is still replayed exactly on resume, but a profile can no longer produce one.

**For agents.** A new tool source must be added to the gate, or profiles using it will be
refused.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Derive MCP tool names from pi-mcp-adapter's config by one shared rule

**Context.** The adapter registers a namespace proxy only once a server's metadata cache is
valid, so the live registry can miss a configured server at spawn time. MCP server config is
host-local.

**Decision.** `mcp-tool-names.mjs` derives `mcp` plus one `mcp__<server>` proxy per configured
server, the way the adapter does (including its namespace encoding and 64-char limit). The spawn
gate applies it to the host's live config and the bundled-profile test to the repo's
`settings.json` and `mcp.json`. The child loads the adapter itself through settings `packages`.

**For agents.** Keep the gate and the test on the same module, and update it when the adapter's
naming changes.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/mcp-tool-names.mjs`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Keep sibling-extension controls out of the model-facing subagent schema

**Context.** Sibling extensions (tuicr, worktree, mission launch) need to spawn subagents, adopt
panes and probe liveness without a model turn. Those controls must not be reachable by the model.

**Decision.** Siblings use process-global hooks: launch through the same tool implementation, a
worktree session creator, and a liveness probe that lets tuicr refuse a duplicate reviewer. The
internal `pane` override and mission-launch configuration are never in the model schema, and
mission-launch config never accepts credentials.

**For agents.** Never add `pane`, mission-launch fields or credentials to `SubagentParams`.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/mission-launch.mjs`

#### Let `--tools` limit only callable tools and keep extension discovery on

**Context.** Subagents should inherit the user's configured extensions even when their tools are
restricted.

**Decision.** Global, project and package extension discovery stays enabled; `--tools` limits
what the model may call, and explicit `-e` entries cover helpers outside discovery. A null
allowlist means an intentionally unrestricted spawn (e.g. a fork clone) and is replayed as-is.

**For agents.** Do not add `--no-extensions` or similar to restricted spawns.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Always keep the subagent control tools in a child's `--tools` allowlist

**Context.** Pi 0.70+ applies `--tools` to extension tools too, so a profile like
`read,bash,write` would hide `ask_question` from a resumed or user-touched subagent.

**Decision.** The child allowlist builder always adds the control tools from `subagent-done.ts`.

**For agents.** Keep this union when changing the allowlist builder.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Let a mission worker inherit the parent's full tool set

**Context.** A mission worker must not be narrower than the captain that launched it.

**Decision.** The `mission-worker` profile declares no `tools:` list, so no `--tools` flag
reaches the child. Every other bundled profile narrows its tools, and each named tool must
resolve.

**For agents.** Do not add a `tools:` list to `mission-worker`.

**Where.** `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Choose the child's agent dir in one shared place

**Context.** Several spawn sites pick a config dir, and the resume snapshot must match the launch
env.

**Decision.** One selection serves every spawn site: `agent-dir: parent` keeps the captain's
configured root (a concrete directory, never null), else a target-local `.pi/agent` wins, else
the propagated global dir. It is resolved once so launch env and snapshot agree.

**For agents.** Add new spawn sites through this helper.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Push the parent's tool-call renderer as a baseline `-e` for every pi child

**Context.** A repo-local `.pi/agent` redirect would otherwise drop the public tool-call renderer.

**Decision.** Every pi spawn (launch, resume, fork, bare) pushes the parent agent dir's renderer
as an explicit `-e`, outside the allowlist block and before any tool-helper `-e` pair. Pi
canonicalizes and dedupes `-e` against discovery, and an absent renderer skips silently. The
Claude branch never gets it.

**For agents.** Keep the baseline unconditional and first.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Register custom tool extensions at runtime through a process-global map

**Context.** A child's config dir can be redirected, so the parent's agent-dir extensions may not
be discovered there, and jiti gives each extension its own module instance.

**Decision.** Extensions register tool name to file path on a process-global set at module load.
Path lookup prefers the live tool registry, then the conventional agent-dir layout, then runtime
registrations, and falls back to a runtime registration when the built-in path no longer exists.
Unknown and built-in names return undefined.

**For agents.** Keep the registration global and available before `session_start`.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

### Subagent lifecycle and waits

Tracks each subagent from launch to exit: durable marks, orphan adoption, resume, deadlines and auto-exit. Waits are bounded by silence or explicit limits, never by wall clock alone, and errors reach the parent as failures.

#### Never resume a session that is still running; steer it instead

**Context.** Two pi processes writing one `.jsonl` corrupt it. On 2026-10-12 a resumed parent
with an empty running map resumed still-running children by name, so two processes wrote one
session file and the same work files.

**Decision.** `subagent_message` checks the registry's durable running mark before resuming. A
live recorded pane is adopted under a fresh watcher and steered; only a dead pane falls through
to resume, which refreshes the mark with the new pane id and spawn time.

**For agents.** Any resume path must consult the running mark first.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Record a durable running mark at launch and adopt orphans at every session start

**Context.** When a parent died at its wait deadline, its child watchers died too; children
finished into bare shells with nobody to deliver results or close tabs, and five tabs leaked.

**Decision.** At launch, the spawner's name registry records name, session, root pane id and a
`running` mark. At every `session_start` (fire-and-forget, never breaking startup) each marked
pane is probed: alive is adopted under a fresh watcher, dead is finalized (harvest, deliver,
close tab). Delivery writes a completion mark so a later restart neither re-delivers nor
re-closes; a rejection delivers the error and releases the mark. The mark is a hint, not a lease.

**For agents.** Write the mark at launch, not completion, and clear it on every delivery path.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`

#### Skip non-pi runners and interactive subagents in orphan adoption

**Context.** The liveness probe matches the pi process, so a live claude session reads as "no
agent".

**Decision.** Adoption skips non-pi runners, whose tabs keep parking for the user. Interactive
(parking) subagents are steered by the human, not reaped.

**For agents.** Extending adoption to another runner needs a probe that recognizes that runner.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`

#### Replay a resumed subagent's sandbox from its spawn-time loadout snapshot

**Context.** A bare relaunch would keep extension discovery but lose the model, spawn allowlist
and tool restriction. Re-deriving from the agent `.md` breaks if the definition is later edited
or deleted.

**Decision.** At spawn, the fully resolved loadout (model, identity, `--tools`, helper `-e`s,
spawn whitelist, cwd, config dir) is written as `<sessionFile>.loadout.json`. One shared helper
applies it for both launch and resume, so they cannot drift. Resume runs in the original cwd and
replays the env prefix. A missing snapshot makes resume refuse, never launch unrestricted. With
no model pin, the agent's thinking level is kept through `--thinking`.

**Rejected.** Re-deriving the loadout from the agent definition by name.

**For agents.** Put any new sandbox input into the snapshot and the shared helper, never into
only one path.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`

#### Bound durable runs by transcript silence, never by wall clock

**Context.** A durable run (`auto-exit: false`) owns its tab, pane and the CLI attempt its session
picked up. Expiring it or closing its pane would leave the attempt without its writer.

**Decision.** Durable runs get no deadline (Infinity in `pollForExit`, which re-evaluates every
tick) and are never registered with the watchdog. Only no transcript growth for
`PI_SUBAGENT_STALL_MS` ends the watch, as a `stalled` result: not an error, timeout or exit, no
invented exit code. A stall keeps the tab, pane and running mark, so the run stays adoptable and
steerable. Only an explicit `auto-exit: false` is durable; the flag is stored on disk as a
boolean so adoption restores it. Only transcript growth past the seed or pre-resume size counts as
activity.

**For agents.** Never give a durable run a finite deadline or close its surface on stall.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Bound every non-durable subagent wait three ways

**Context.** A pane where pi never started, or a wedged pi, used to make the parent wait forever.

**Decision.** Both surfaces poll the same ladder (sidecar, sentinel file, screen sentinel,
liveness fallback) with three bounds: a hard deadline (`PI_SUBAGENT_MAX_WAIT_MS`, default 30 min)
that does one final harvest then times out; a no-sighting grace (default 60 s) that reports
`no-agent`; and a read-failure threshold (default 3) that probes pane existence and reports
`killed` when gone. A block closed by hand reports killed unless a late sidecar explains it. A
timeout harvests partial session output; a failed launch is its own class. Every death funnels
through one completion.

**For agents.** No new wait may be unbounded; keep both surfaces' ladders identical.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/subagent-liveness.test.mjs`

#### Treat an unreadable process list as alive, and gone only after pi was seen

**Context.** A transient `ps` or pane read failure must not finalize a running subagent, and a
slow-starting pane must not read as finished.

**Decision.** A null process read keeps the current state; a null read on Rex asks the server
instead of guessing. The liveness fallback fires only after pi was seen once. Under tmux the
probe walks the pane's whole process tree, so pi's tool children count.

**For agents.** Never let a null probe result finalize a run.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`

#### Back each watcher's deadline with a module watchdog that reports a timeout once

**Context.** A watcher wedged inside a pane read could outlive its own deadline check.

**Decision.** Every active non-durable watcher registers its surface, deadline and abort
controller; one sweep aborts anything past its deadline. The abort is reported as a timeout,
never a cancellation, and the completion steer fires exactly once. The watchdog is torn down at
session shutdown and cleared on reload through a global key.

**For agents.** Keep the abort-to-timeout conversion so the captain sees why.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Keep an auto-exit subagent open while it has work in flight

**Context.** A subagent that spawns children or hosts a comment watcher would otherwise
auto-exit the moment its "waiting" turn ends, stranding children and dropping results.

**Decision.** `agent_end` parks the session as `waiting` while `awaitingAnswer` is set, while the
running-children count is positive, or while any external-wait count is positive. `index.ts`
publishes the children count and extensions such as tuicr publish waits through process-global
symbols; an absent count reads as zero.

**For agents.** Any extension that will steer future turns in must publish a keep-open count.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/subagent-done.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Park on `ask_question` and clear the wait on `input` as well as `agent_start`

**Context.** Subagents never self-terminate by tool. A pending question must keep the session
open, but a reply steered in mid-run starts no new turn.

**Decision.** `ask_question` writes a `.ask` signal, parks in `waiting` with the activity
recorder still on, and sets `awaitingAnswer`. The flag clears on `input` (mid-run steer) and on
`agent_start` (fresh turn). The parent replies with `subagent_message`.

**For agents.** Clearing only on `agent_start` would park a session whose answer already arrived.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/subagent-done.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/activity.ts`

#### Report error turns to the parent as failures

**Context.** When auto-retry exhausts on an overload, the parent saw exit 0 and a stale earlier
message, and mistook the crash for success.

**Decision.** An error turn still auto-exits so the parent wakes, but writes the error to the
`.exit` sidecar. One decoder serves both poll paths; clean completions write no sidecar and
`ask_question` writes none. Result extraction falls back to `errorMessage` when the last
assistant message has `stopReason: "error"` and no text.

**For agents.** Do not treat a `stopReason: "error"` exit as a clean completion.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/subagent-done.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`

#### Make auto-exit follow profile role: troopers exit, durable and teaching profiles park

**Context.** A child-role profile that parks leaves the waiting captain asleep forever; durable
and teaching profiles wait on the human.

**Decision.** A test pins both role lists, fails on a role list naming a missing profile, and
fails on a shipped profile in no list. Interactive defaults to the inverse of `auto-exit` unless
frontmatter sets it; interactive subagents do not wake the parent on stall or recovery.

**For agents.** Every new profile must join a role list with the matching `auto-exit`.

**Where.** `pi/.pi/agent/extensions/agents-profiles.test.mjs`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Resume finished subagents autonomously with an ordinary deadline

**Context.** The resume path delivers its result as a fire-and-forget steer; an interactive
resume would park waiting for a user.

**Decision.** Resumed runs are auto-exit runs, bounded by the ordinary deadline, never a stall
clock. A durable mission resume is refused rather than downgraded to that disposable surface; it
must resume in its repository workspace with its session and transport paths.

**For agents.** Do not route durable missions through the general resume path.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Keep a persistent, atomic name registry per spawner session

**Context.** `subagent_message({ name })` must address any subagent of a session, running or
finished, even across a pi restart, without scanning the sessions tree.

**Decision.** Each spawner keeps a name to session-file registry in its own artifact dir, written
atomically by temp file and rename. Names default to the agent name and are disambiguated
(`base-2`, ...) against running subagents, names reserved by in-flight parallel spawns, and the
registry. Reservation is synchronous and released on register or launch failure.

**For agents.** Reserve names before any await in the spawn path.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Give each subagent a deterministic session file path

**Context.** Agents launched at the same time raced to find their own session file.

**Decision.** The session file path is generated before launch, so each agent knows its file.

**For agents.** Do not let the child pick its own session file name.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Resolve session ids from file headers through a cached async index

**Context.** pi's `--session <id>` matches the header `id`, not the filename. A naive scan of
2010 session files froze the UI for about 67 s on the extension host's single thread.

**Decision.** Header reads take only the first line. An id-to-file index is built once per root,
cached, and revalidated with a directory listing and mtime stats. The resume path yields to the
event loop before the sync scan, and counts existing entries by non-blank lines without parsing.

**For agents.** Keep session lookups off the hot UI path and never parse whole transcripts
synchronously at resume.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/session.ts`

### Rex and tmux surfaces

Chooses and drives the terminal surface for children: Rex panes, tabs and layers, or tmux splits. Every call is scoped to its owning session, and input is typed literally or pasted after readiness.

#### Select the multiplexer surface per call from the environment

**Context.** A session can gain `REX_SESSION`, `REX_BLOCK` or `rex` on PATH after load; a
load-time or cached answer left sessions unable to spawn children until restart.

**Decision.** `selectSurface()` re-reads the environment on every call; only PATH probes are
cached. Order: tmux when `TERM` names tmux/screen (the innermost mux), then Rex with session,
block and binary, then tmux via `TMUX`, else none with a hint naming the exact missing Rex input.
Rex availability is never inferred from `TERM`. Tests clear Rex variables to stay hermetic.

**For agents.** Never memoize surface selection or Rex identity.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/surface.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Detect a Rex pane by `REX_BLOCK` plus any other Rex marker

**Context.** `REX_SESSION` is lost when the app re-attaches a pane or a wrapper launches it, and
some Rex builds never export it. Requiring it made live panes read as bare shells.

**Decision.** A block beside `REX_SERVER` or `TERM_PROGRAM=rex` identifies Rex, and the owning
session is read from `rex block inspect --json` on demand.

**For agents.** Do not require `REX_SESSION` to detect Rex in the subagent, worktree or nvim-open
paths.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/worktree.ts`, `pi/.pi/agent/extensions/worktree.test.mjs`, `pi/.pi/agent/extensions/nvim-open.ts`, `agents/.agents/skills/nvim/nvim-open.sh`

#### Route children only by `PI_SUBAGENT_REX_SESSION`; otherwise follow the caller

**Context.** `PI_SUBAGENT_SESSION` carries the child's pi session file. Handing it to the label
lookup created unscoped tabs, and a label in it sent troopers to a session the captain could not
see.

**Decision.** `PI_SUBAGENT_REX_SESSION` (a label or id, never a path) is the only routing
variable; `PI_SUBAGENT_SESSION` never routes. Without it a child follows its caller, so a
captain's troopers float in its own window. The launch script carries the variable to a child
only when the caller had it. A lookup miss is never cached.

**For agents.** Never write an empty or path-shaped routing value, and never cache a miss.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`, `pi/.pi/agent/extensions/subagent-session-target.test.mjs`

#### Float Rex children in a layer over an anchored window, falling back to a tab

**Context.** The captain should keep child work in sight without a tab per child. The active
window follows whatever tab the human looks at, which put children in the wrong tab.

**Decision.** A child in the caller's session floats over the caller's block's window; a child
routed elsewhere floats over that session's first window, never `active_window_id`. Layers are
centered at 80% in window fractions with no cascade by default; when cascading, the offset steps
and wraps and counts minimized layers too. `PI_SUBAGENT_LAYER` picks `minimized`, `normal` or
`off`. A missing window or refused layer falls back to a tab, so launch never fails for want of a
layer.

**For agents.** Never anchor a layer to the active window.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/subagent-session-target.test.mjs`

#### Scope every call on a block to the session that owns it

**Context.** Rex resolves a block target inside one session and reports "block target not found"
for another session's block.

**Decision.** Blocks this module creates on another session are remembered and every later call
uses that session's scope; other blocks fall back to `REX_SESSION`.

**For agents.** Pass the owning session for any block-addressed rex call.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`, `pi/.pi/agent/extensions/subagent-session-target.test.mjs`

#### Adopt an existing pane only when it is a safe, intended surface

**Context.** The worktree tool runs its worker in an existing block, and typing into the wrong
pane would hijack it.

**Decision.** Only Rex adopts blocks; tmux has no adoption path. Adoption refuses the parent's
own block, any block hosting an agent, a missing block, and a shell in a different directory than
the spawn's cwd. On launch failure an adopted pane is left open: only created surfaces are closed.

**For agents.** Keep both refusal checks and never close a pane you did not create.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/surface.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Close a finished child's whole tab, but never a window shared with the human

**Context.** Sibling panes such as `nvim_open` splits held a finished subagent's tab open forever.

**Decision.** A clean auto-exit run, or a non-interactive timeout or no-agent run, closes its
whole tab (tmux: whole window, falling back to the pane). Interactive runs park; failed, killed
or errored runs close only the root pane for inspection. On Rex the closer removes the child's
layer or the tab created for it, and never a window shared with the human.

**For agents.** Do not widen closing to surfaces the human shares.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`

#### Pass explicit piped stdio on every captured child call

**Context.** Node's default stdio passes a captured child's stderr to the terminal too, painting
raw rex or tmux errors over the agent's TUI (#291).

**Decision.** Every captured call sets `stdio: ["pipe", "pipe", "pipe"]`; failures surface through
the thrown error. A check script enforces this across tests.

**For agents.** Never drop the explicit stdio from a captured `execFileSync`.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/worktree.test.mjs`

#### Send long commands as a sourced script under interactive bash

**Context.** A long line typed as keystrokes wraps in a narrow pane and breaks.

**Decision.** Long commands are written to a script file (optionally under session artifacts for
debugging) and sourced, which keeps the trailing done sentinel. Under Rex an interactive bash
gives the job the terminal's foreground slot, so Rex shows pi's glyph; a named window would show
its label instead.

**For agents.** Keep the script sourced, or the done sentinel stops running.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`, `pi/.pi/agent/extensions/interactive-subagents.test.mjs`

#### Type commands literally into panes

**Context.** Command text must never be read as flags or key names.

**Decision.** Rex sends use `--` so a leading `-` is not a rex flag; tmux uses `send-keys -l` so
special characters are not keys. Enter submits.

**For agents.** Keep `--` and `-l` on send paths.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`, `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`

#### Submit a child's first prompt by bracketed paste after OSC 7501 readiness

**Context.** Rex has no agent registry; a multi-line brief typed raw submits line by line.

**Decision.** Readiness is the OSC 7501 state pi reports (`app=pi`): idle is ready, blocked
fails the launch, and the done sentinel means the child exited first. The brief then goes in as a
bracketed paste with one Enter. Captures use `--trim --unwrap` so sentinel scans match tmux.

**For agents.** Do not send a brief before readiness or without bracketed paste.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`

#### Collapse newlines when steering a running subagent

**Context.** Each newline submits a turn in the child's editor.

**Decision.** Follow-up text typed into a live surface has newlines collapsed to spaces.

**For agents.** Keep steers single-line.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Reuse one Rex session per worktree without stealing focus

**Context.** Repeated worktree calls piled up empty sessions.

**Decision.** The worktree session is found by label and its first block adopted on repeat calls.
`rex new` does not switch the visible session. The mapping is remembered so the caller's session
can drive that block.

**For agents.** Keep creation idempotent by label.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/rex.ts`

#### Split tmux panes off the parent pi pane and rebalance non-fatally

**Context.** tmux halves the target on each split, and splitting the user's focus would scatter
panes.

**Decision.** All tmux calls are isolated in `tmux.ts` and use pane ids. Splits target
`$TMUX_PANE`, which survives closing child panes. A debounced, non-fatal layout pass rebalances
the parent window.

**For agents.** A cosmetic resize must never fail a spawn or a watch.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/tmux.ts`

#### Send skill prompts after an empty first positional message

**Context.** In artifact-backed launches pi concatenates `@file` content with the first message,
which breaks `/skill:` expansion.

**Decision.** With skill prompts and artifact delivery, an empty first positional message is
prepended so skills arrive as standalone prompts. Only full-context fork mode gets the task as a
direct argument; blank-session modes use the artifact-backed handoff.

**For agents.** Keep the empty first message when skill prompts are present.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

### Worktrees and cleanup

Creates worktrees on owned branches and tears them down with `/cleanup`. Teardown kills only the exact mission session, runs in a fixed order and stays idempotent.

#### Create worktrees only on branches the tool owns

**Context.** The tool must never take over a branch or checkout it did not make.

**Decision.** A fresh branch is marked `branch.<b>.piWorktree` in local git config (the gh-dash
pattern). An owned worktree is reused, an owned branch without a worktree is checked out, an
absent branch is created from base and marked, and anything unowned is refused loudly.

**For agents.** Keep the ownership check before any reuse.

**Where.** `pi/.pi/agent/extensions/worktree.ts`

#### Seed each worktree tab with a required task as pi's positional prompt

**Context.** Editing in the main checkout moves the neutral `main` branch that picker and diff
invariants rely on (ADR-0002). Typing a prompt into a fresh tab races shell startup.

**Decision.** One call adds a git worktree, one unfocused tab keyed by branch slug in the repo's
Rex session, and starts `pi "<prompt>"`. A missing or blank task is refused before any git or Rex
call. `context` mode (default) forbids work and waits for the human; `work` starts the job. A
reused worktree never starts a second pi. No subagent identity is set. Git runs directly because
Rex has no worktree command.

**For agents.** Keep the task guard first and never start pi on a reused tab.

**Where.** `pi/.pi/agent/extensions/worktree.ts`

#### Place worktrees under the neutral Rex root, honouring a legacy root read-only

**Context.** Existing checkouts live under the retired Herdr-era root, and git reports realpaths.

**Decision.** Checkouts go under `~/.local/share/rex/worktrees/<repo>/<type>-<slug>`, bucketed by
the primary checkout's repo name even when called from a linked worktree. An existing legacy
bucket for the repo keeps being used. `$HOME` is resolved through symlinks so create and reuse
agree on one path.

**For agents.** Never place a new repo's checkouts under the legacy root.

**Where.** `pi/.pi/agent/extensions/worktree.ts`, `pi/.pi/agent/extensions/worktree.test.mjs`

#### Destroy only the Rex session whose label is exactly this worktree's mission label

**Context.** `/cleanup` kills a Rex session, and every pane in it dies with it. The human's own
"army" session, or a session shared with another checkout, must never be reachable.

**Decision.** The kill targets only a session whose label is exactly `mission-<slug>` for the
mission handle bound to this worktree, equals the worktree directory name, and whose every block
runs inside the worktree (proved by reading block process directories). No prefix, substring or
fuzzy match; every unclear branch refuses and reports a soft failure. The army session is named
as never a target even though the derivation cannot produce it. Path checks canonicalize the
deepest still-existing ancestor, because the worktree is already gone when the guard runs.

**Rejected.** A `rex session destroy` (Rex has none); guessing a target from partial matches.

**For agents.** Never loosen the exact-label and all-blocks-in-worktree checks, and keep the
explicit army-session rule even if it looks redundant.

**Where.** `pi/.pi/agent/extensions/cleanup.ts`

#### Let `/cleanup` refuse spawned agents by `PI_SUBAGENT_NAME` only, and refuse ownership only on a named other owner

**Context.** A Rex captain started by `mission launch` carries `PI_SUBAGENT_SESSION` only as a
child-target hint. The old guard keyed on that hint and locked every launched captain out of its
own cleanup.

**Decision.** Only `PI_SUBAGENT_NAME` marks a spawned trooper or sergeant, which is refused.
A worktree with no mission record, or a record naming no session, can be cleaned by any durable
session. A record naming a session, file or pane belongs to that session or its claim holder;
ownership is never refused on absence alone, so a resumed or never-attached owner is not stranded.

**Rejected.** Keying the spawn guard on `PI_SUBAGENT_SESSION`.

**For agents.** Do not reintroduce `PI_SUBAGENT_SESSION` as an identity marker in the guard.

**Where.** `pi/.pi/agent/extensions/cleanup.ts`, `pi/.pi/agent/extensions/cleanup.test.mjs`

#### Run `/cleanup` steps in a fixed order and kill Rex last

**Context.** The session runs inside the Rex session it kills, and git cannot delete a branch
still checked out or a worktree from inside itself.

**Decision.** Order: cancel the mission record, delete upstream, remove the worktree (driven from
the main checkout), delete the local branch, then report the Rex kill as pending. The kill runs
from the shutdown callback after the notification shows, once the worktree is gone. It refuses on
main, `main`/`master`, outside a linked worktree, or in a spawned subagent, and confirms the exact
targets first.

**For agents.** Never move the Rex kill before worktree removal or out of the shutdown callback.

**Where.** `pi/.pi/agent/extensions/cleanup.ts`

#### Close the mission record first, through the mission CLI only

**Context.** A record left `running` could revive a deleted checkout on relaunch.

**Decision.** The binding comes from `mission --json steps --record` matched on `runtime.cwd`; the
vault is never parsed. `mission cancel` retires the record even with unfinished steps (the confirm
dialog shows them). No binary, vault or match skips the step silently.

**For agents.** Never read vault mission files directly from cleanup.

**Where.** `pi/.pi/agent/extensions/cleanup.ts`

#### Make `/cleanup` teardown idempotent and always close the session

**Context.** A remotely deleted branch, an already removed worktree, or a missing Rex session
should not block teardown.

**Decision.** Known "not there" git and Rex errors count as done; a pruned upstream ref continues
local teardown; other failures are reported without stopping later steps. The session closes once
pre-flight checks pass, even on unexpected errors.

**For agents.** Keep each step individually guarded.

**Where.** `pi/.pi/agent/extensions/cleanup.ts`

### tuicr review subagents

Runs tuicr code reviews as subagents in their own tabs. Feedback is polled, coalesced and flushed once, and the agent never feeds its own replies back to itself.

#### Honor the requested tuicr review target; never attach to an unrelated session

**Context.** `tuicr_review pr:287` attached to PR 288's session (#289).

**Decision.** An explicit slug attaches to exactly that session; an explicit PR attaches only to
a `/pr/<N>` session (two matches error) else launches; a revset or working tree launches. With no
target the current branch's open PR decides; git/gh failures fall back to working tree. A launch
attaches only to a session that appeared after it. Invalid input fails fast.

**For agents.** Never fall back to "the only active session".

**Where.** `pi/.pi/agent/extensions/tuicr-core.mjs`, `pi/.pi/agent/extensions/tuicr.ts`, `pi/.pi/agent/extensions/tuicr.test.mjs`

#### Let a tuicr-review subagent own each review in its own tab

**Context.** The wrapper scripts block until the TUI exits, and two watchers on one session
double-answer every comment batch.

**Decision.** `tuicr_review` spawns a `tuicr-review` subagent and opens no pane. The subagent
launches the wrapper detached from its own tab (it inherits the subagent's `REX_BLOCK`) or
attaches with `attachOnly`. One reviewer runs per target, checked through the subagent liveness
probe; different targets run concurrently. The scope is always passed explicitly.

**For agents.** Do not start a same-repo watcher in the parent chat while a reviewer runs.

**Where.** `pi/.pi/agent/extensions/tuicr.ts`, `pi/.pi/agent/extensions/tuicr-core.mjs`

#### Poll tuicr comments, coalesce batches, and flush once on exit

**Context.** tuicr has no push channel to the agent.

**Decision.** The watcher polls `tuicr review comments` and steers new batches with
`triggerTurn`, gated by a coalescing window; the final flush ignores the gate. Exit counts only
after the session was seen active. The watcher starts before the slug resolves and keeps
resolving until its deadline. Every watcher death goes through one final steer. Shutdown leaves
the tuicr pane open because a human may be reviewing.

**For agents.** Never close the tuicr pane from the agent side.

**Where.** `pi/.pi/agent/extensions/tuicr-core.mjs`, `pi/.pi/agent/extensions/tuicr.ts`

#### Never steer the agent's own tuicr replies back as feedback

**Context.** tuicr v0.24 omits authors from `review comments`, and an add can persist before its
CLI returns the id.

**Decision.** Returned reply ids are tracked and filtered, and flushing waits until replies are
tracked. Replies carry a visible reference because tuicr has no thread flag.

**For agents.** Keep id tracking until tuicr reports authors.

**Where.** `pi/.pi/agent/extensions/tuicr-core.mjs`, `pi/.pi/agent/extensions/tuicr.ts`

#### Compose the keep-open count through one shared slot module

**Context.** Writers that wrapped the previous owner's function stacked a layer on every reload
and doubled their own count.

**Decision.** `keep-open-slot.mjs` keeps per-owner entries in one null-prototype holder on
`globalThis`; the slot reader sums them, and a broken owner reads 0. Republishing an owner key
replaces its entry. A clobbered or foreign slot starts a fresh composition keeping the foreign
function's count.

**For agents.** Publish keep-open counts only through this module.

**Where.** `pi/.pi/agent/extensions/keep-open-slot.mjs`, `pi/.pi/agent/extensions/tuicr.ts`, `pi/.pi/agent/extensions/tuicr.test.mjs`

#### Keep tuicr wrappers non-blocking on cmux and mux-native elsewhere

**Context.** cmux workspaces are independent and cmux has no `wait-for`; zellij has none either.

**Decision.** The cmux wrapper has no already-running guard (a global `pgrep` blocked legitimate
reviews), `exec`s tuicr so the pane closes with it, and returns immediately. Zellij blocks on a
FIFO and runs under bash because `%q` can emit non-POSIX quoting. tmux sizes panes in lines
(`-l`). The shared parser sets globals because a sourced function cannot shift the caller's args.

**For agents.** Add a FIFO to cmux only if a blocking launch is needed.

**Where.** `agents/.agents/skills/tuicr/tuicr-wrapper-cmux.sh`, `agents/.agents/skills/tuicr/tuicr-wrapper-zellij.sh`, `agents/.agents/skills/tuicr/tuicr-wrapper.sh`, `agents/.agents/skills/tuicr/_tuicr-common.sh`

### Professor quizzes and lessons

Implements the teaching tools: practice problems, graded quizzes, explain answers and the lesson journal. Answers stay hidden until graded, and lesson views map to focus buffers driven through nvim.

#### Keep a practice problem's committed solution hidden until conclude

**Context.** A revealed solution before the learner works the problem defeats retrieval practice.

**Decision.** One problem at a time per session (keyed by session file, cwd, then `anon`); a
repeat call with the same statement is the next attempt and the commitment never changes. The
solution is absent from the panel, the tool result and the streaming render. The journal records
attempts without it; only the conclude entry carries it. Practice entries always go to the
journal, never the probe log.

**For agents.** Never render or journal `modelSolution` before conclude.

**Where.** `pi/.pi/agent/extensions/practice.ts`, `pi/.pi/agent/extensions/practice.test.mjs`, `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/md-log.test.mjs`

#### Grade quiz answers by value and never leak them before the user answers

**Context.** Shuffled options must grade against what the user sees, and answers must not reach
the transcript early.

**Decision.** `correctAnswer` is keyed by option value, so a typo is a hard error; a JSON-string
array is parsed back. Options shuffle before indices resolve. The post-shuffle order is emitted
before the UI blocks, without answers. `renderCall` shows only the call's shape, never answer,
explanation or options.

**For agents.** Keep answer and explanation out of every pre-answer render and update.

**Where.** `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/quiz-result.test.mjs`

#### Treat the quiz Other choice as an ungraded knowledge gap

**Context.** A forced guess manufactures a right or wrong result that says nothing.

**Decision.** Other is always last, exclusive with real options, and ungraded; the agent is told
it is a genuine gap, not a wrong answer.

**For agents.** Do not grade Other.

**Where.** `pi/.pi/agent/extensions/quiz.ts`

#### Give Ctrl+P an escape hatch that ends a question without grading

**Context.** A learner who lacks the prerequisite needs to ask for concepts, not answer.

**Decision.** Ctrl+P ends the quiz without grading or revealing, and tells the agent to teach the
prerequisite. In `ask_user_question` it is checked before number shortcuts.

**For agents.** Keep Ctrl+P checked before selection keys.

**Where.** `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/ask-user-question.ts`

#### Cycle quiz input modes with Tab; only follow-up ends the quiz

**Context.** Steering the agent must never cost the learner the question, and text must not leak
between modes.

**Decision.** Tab cycles answer, steering, note, follow-up, each with its own editor. Steering
sends a confirmed live steer and keeps the quiz; note persists and rides with the answer; only
follow-up ends the quiz. Enter in note returns to options (the editor's own submit would clear
it). The thinking phase has its own editor; empty submit is valid and Esc skips. `o` opens
context files from an empty buffer.

**For agents.** No mode other than follow-up may close the quiz.

**Where.** `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/user-input/input-modes.ts`

#### Grade explain answers with one fast grader call and degrade visibly

**Context.** Explain asks for prose in the learner's own words, so grading needs a model, but the
session model may be a slow reasoning model.

**Decision.** On submit, one `modelRegistry.complete` call with no session or tools grades
against `expected` claims. It prefers `PI_EXPLAIN_GRADER_MODEL`, then a list of fast models, then
`ctx.model`, with brief reasoning so the JSON fits. An empty answer skips the grader. An
unparseable reply says grading is unavailable and tells the agent to grade the prose itself. The
agent still owns the pedagogical response.

**For agents.** Never invent a grade when the grader fails.

**Where.** `pi/.pi/agent/extensions/explain.ts`, `pi/.pi/agent/extensions/user-input/explain-key-routing.test.mjs`

#### Keep lessons in the journal and show them in per-node focus buffers

**Context.** Lesson markdown in the same message as a quiz was collapsed to one row and invisible
(the "missing lesson" bug); an overlay panel composited badly and split the lesson from the record.

**Decision.** `lesson` content is appended to `<session>.md` on `tool_execution_start` and shown
in its own nvim scratch buffer `pi-focus://<key>/<node>`; earlier nodes persist for cycling. With
no editor pane, one is launched and the call retried; only headless runs fall back to the journal
file, and with no journal the agent teaches in chat. The current view and overview are rebuilt
from the journal, never the whole file. Pure focus bails before creating a buffer, and only the
no-editor classes trigger a launch.

**For agents.** Never make the whole journal the fallback view in interactive sessions.

**Where.** `pi/.pi/agent/extensions/lesson.ts`, `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/focus-buffer.ts`, `pi/.pi/agent/extensions/focus-buffer.test.mjs`

#### Drive nvim focus buffers through the env socket and a temp content file

**Context.** Without a pane API there is nothing to scan for a foreground nvim, and markdown
would not survive argv and Lua-string escaping.

**Decision.** The socket comes from `NVIM_LISTEN_ADDRESS`. A Lua file runs remotely and reads the
content from a temp file.

**For agents.** Do not pass lesson text through argv.

**Where.** `pi/.pi/agent/extensions/focus-buffer.ts`

#### Write probe-stage checks to a separate probe log

**Context.** Cold probes must not pollute the teaching record.

**Decision.** The journal `<session>.md` takes lessons and teaching verdicts, append-only;
`stage:"probe"` calls go to `<session>-probes.md`. A non-`.md` override still gets a separate
probe log.

**For agents.** Never route a probe into the journal.

**Where.** `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/md-log.test.mjs`

#### Resolve the journal per event and never break the conversation on a write failure

**Context.** After `/resume`, `/new` or `/fork` events went to the old session's files (L1).

**Decision.** Every event resolves the journal again. Journal writes are an at-most-once
convenience whose failure is swallowed.

**For agents.** Do not cache the journal path across events.

**Where.** `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/md-log.test.mjs`

#### Rebuild the arc from the latest lesson-bearing journal, ties broken by name

**Context.** A fresh session's journal has no lessons; mtime ties at kernel granularity made the
fallback pick a journal by readdir hash order and flaked CI.

**Decision.** Without lessons, the overview reads the most recent lesson-bearing journal in the
same session directory; probe logs never qualify. mtime ties break by name descending (session ids
are time-ordered). View state is keyed by journal path and rebuilt by parsing.

**For agents.** Keep the name tiebreak and parse-based rebuild.

**Where.** `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/md-log.test.mjs`

#### Map lesson views to `h`, `H` and ctrl+h, never Alt

**Context.** The learner's window manager owns Alt, and the explain editor consumes printable
keys while composing.

**Decision.** `h` focuses the current node (overview before any lesson); in explain only while
the answer is empty or at the verdict. `H` opens the journal at every phase. Global ctrl+h works
on Kitty-protocol terminals; legacy 0x08 stays backspace. Both key encodings route the same.
Opens are fire-and-forget and never throw. Explain's editor has submit disabled so the host owns
Enter; Ctrl+J inserts a newline.

**For agents.** Do not claim bare `h` once the learner is typing.

**Where.** `pi/.pi/agent/extensions/explain.ts`, `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/md-log.ts`, `pi/.pi/agent/extensions/user-input/context-files.ts`, `pi/.pi/agent/extensions/user-input/explain-key-routing.test.mjs`

### Pop-up UI and rendering

Provides pop-up panels, tool-call rows, highlighting and Mermaid diagrams. One public renderer owns each row, output is shown faithfully, and process-wide state and timers survive `/reload`.

#### Survive `/reload` by clearing old timers through global keys

**Context.** `/reload` re-imports the module but closures from the old load keep running; pi also
runs several sessions per process, and a prior shutdown aborts the shared poll controller.

**Decision.** Timers and poll loops from the previous load are cleared via global keys, and each
session start installs a fresh poll-abort controller.

**For agents.** Any new interval or loop must be registered for reload cleanup.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Let the tree chip own subagent results

**Context.** The chip renders a running state only if progress is seeded before the ack, and a
second visible result renderer duplicated the record.

**Decision.** The chip is seeded before the ack returns. The `subagent_result` renderer returns
nothing but stays registered, so the harness knows the type and the `triggerTurn` steer still
wakes the parent.

**For agents.** Do not unregister `subagent_result` or drop `triggerTurn` from the steer.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Register no ctrl+s shortcut for the subagent widget

**Context.** pi 1.2.0 records a startup conflict for extension shortcuts on built-in keys, and
ctrl+s is built in.

**Decision.** The minimized-widget render stays; the keybinding is gone.

**For agents.** Check pi's built-in keys before adding a shortcut.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/index.ts`

#### Count only string-content user entries as human messages in the Claude stop hook

**Context.** Claude transcripts store tool results as `user` entries with array content.

**Decision.** The hook counts only entries whose `content` is a string.

**For agents.** Do not count array-content user entries.

**Where.** `pi/.pi/agent/extensions/interactive-subagents/pi-extension/subagents/plugin/hooks/on-stop.sh`

#### Serialize all pop-up tools on one global UI mutex

**Context.** `ctx.ui.custom()` and the editor handle one call at a time, and extensions cannot
import each other.

**Decision.** `ask_user_question`, quiz, explain and practice share one mutex stashed on
`globalThis`.

**For agents.** A new pop-up tool must take the same mutex.

**Where.** `pi/.pi/agent/extensions/ask-user-question.ts`, `pi/.pi/agent/extensions/explain.ts`, `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/practice.ts`

#### Key render caches on width and keep every row inside the terminal

**Context.** pi-tui calls `requestRender()` but not `invalidate()` on resize; stale wider lines
trip the width guard and crash pi. `usage.ts` hard-exited pi twice this way.

**Decision.** Panel render caches are keyed on width, and a width sweep test covers usage rows.

**For agents.** Any cached render must include width in its key.

**Where.** `pi/.pi/agent/extensions/ask-user-question.ts`, `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/usage.test.mjs`

#### Draw pop-up panels as two merged rounded boxes

**Context.** Prompt content must never touch the frame (#222).

**Decision.** Top content lays out at width-8, bottom at width-4, joined by a tee row. Prompt rows
keep one column of padding each side, the prompt box always has a row, and below 24 columns the
frame becomes borderless padded rows.

**For agents.** Keep the width offsets in sync with the border math.

**Where.** `pi/.pi/agent/extensions/quiz.ts`, `pi/.pi/agent/extensions/practice.ts`, `pi/.pi/agent/extensions/user-input/prompt-frame.test.mjs`

#### Hold process-wide flags on `globalThis` in plain `.mjs` modules

**Context.** The loader builds jiti with `moduleCache: false`, so each extension or reload gets
its own copy and module-level flags diverge; the `/fast` toggle never moved the payload hook or
the prompt bolt.

**Decision.** `fast-mode-slot.mjs` keeps the flag in one null-prototype holder under a well-known
symbol; a later copy adopts the existing holder, and a broken value is replaced. Shared modules
are plain `.mjs` with no imports, so the loader never treats them as extensions. The footer label
reads the slot and is measured with `visibleWidth`.

**For agents.** Share state through `globalThis` holders, never through module imports.

**Where.** `pi/.pi/agent/extensions/fast-mode-slot.mjs`, `pi/.pi/agent/extensions/rounded-bar-footer.ts`, `pi/.pi/agent/extensions/rounded-bar-footer.test.mjs`

#### Emit Mermaid from structured data and validate it locally

**Context.** Inline fences shipped diagrams that did not parse, warned or overflowed; a nested
writer/checker loop took 8.5 min per call with 67% failure.

**Decision.** The agent passes nodes and edges; the tool emits canonical Mermaid and runs three
local gates: strict mmdflux parse, an exact MMDS structure diff, and a grok-mermaid render that
must not crash, warn or overflow the pane (trimmed width). LR overflow re-emits TD once. An
emitter parse failure is a bug, never retried; a `freeform` parse error gets one model retry;
environment failures are never retried. Quotes are rejected in labels. Flowchart edges must match
direction; only class relations may match reversed.

**Rejected.** Inline fence generation; the nested gpt-6.1-sol writer/checker loop.

**For agents.** Keep all gates local and the emitter limited to what validators accept.

**Where.** `pi/.pi/agent/extensions/mermaid.ts`, `pi/.pi/agent/extensions/mermaid.test.mjs`

#### Load grok-mermaid from explicit candidates, falling back to trimmed mmdflux art

**Context.** A bare `import("grok-mermaid")` does not resolve from a jiti-loaded extension and
silently demoted sessions to mmdflux, about 40% larger.

**Decision.** Try `PI_MERMAID_GROK`, then the managed pi install's bundled copies, then the bare
specifier. A broken override falls through. Without grok, the trimmed mmdflux width is the proxy,
and the tool says so.

**For agents.** Keep the managed-install candidates ahead of the bare import.

**Where.** `pi/.pi/agent/extensions/mermaid.ts`, `pi/.pi/agent/extensions/mermaid.test.mjs`

#### Show Mermaid diagrams as a persisted custom message row

**Context.** A diagram locked in the tool-result row is hidden until expanded.

**Decision.** The diagram goes out with `sendMessage(triggerTurn: false)`, which pi defers to
`turn_end`, and a renderer registered at load re-renders it on resume. The fence stays in the
result.

**For agents.** Keep the renderer registered at load.

**Where.** `pi/.pi/agent/extensions/mermaid.ts`

#### Recover in place from a multiplexer pty swap

**Context.** A mux can close and reopen a pane's pty mid-turn; pi got SIGHUP and stdin EOF and
became input-dead ("mermaid stuck input").

**Decision.** Arming only on a real tty, the extension drops SIGHUP listeners, reopens the
pane's tty path (captured at start; macOS derives it from `fstat`), feeds pi's `StdinBuffer`,
redirects stdout/stderr, re-sends mode queries and repaints. Sizes are re-read from the live fd
per access with an accepting setter, `resize` is emitted on the original stdout, and Node's own
stale SIGWINCH handler is removed. A failed size read keeps the last size. If no pty appears, pi
exits 129.

**For agents.** Never let a recovered stream fall back to `COLUMNS || 80` or run pi's graceful
shutdown on this SIGHUP.

**Where.** `pi/.pi/agent/extensions/stdin-reattach.ts`

#### Run inline Python through the python tool and block bash heredoc Python

**Context.** About 3,100 `python3 - <<` heredocs rendered unhighlighted because the bash scanner
cannot know a heredoc's language.

**Decision.** The `python` tool runs `code` via `uv run python -` with capped, separate stdout
and stderr and a timeout. The child is a process-group leader and kills hit the group, escalating
to SIGKILL even after a soft kill; EPIPE on stdin is ignored. A `tool_call` guard blocks bash
lines that only run inline Python (`<<HEREDOC` or `-c`) with a corrective reason; chained lines
and script files stay in bash.

**For agents.** Never gate the SIGKILL escalation on the soft-kill flag.

**Where.** `pi/.pi/agent/extensions/python.ts`, `pi/.pi/agent/extensions/shell-classify.mjs`

#### Parse shell text with one shared classifier

**Context.** Three parsers drifted and a one-character regex change shipped broken while other
suites stayed green (#242, `786c2d3`).

**Decision.** `shell-classify.mjs` owns heredoc openers (strict tag charset, `<<<` never opens,
not paren-gated, tag quotes belong to the opener), an escape-aware quote machine, quote-aware
chain detection, top-level `&&`/`||`/`|` events, and line continuations. It has no pi imports.
Consumers keep only their rendering or guard policy.

**For agents.** Change shell grammar only in this module and its tests.

**Where.** `pi/.pi/agent/extensions/shell-classify.mjs`, `pi/.pi/agent/extensions/shell-classify.test.mjs`

#### Let the public renderer own every tool's call row and summary

**Context.** Built-ins ship their own renderers in pi 1.0.4, so `next() ?? mine` never applies;
native renders showed stale "started" lines, near-uncolored files and unframed output.

**Decision.** The renderer owns rows and summaries for all tools; connected, file, shell,
inspection, pedagogy, receipt and MCP tools keep their own bodies, others delegate. The last done
update is retained and recomputed on render. Ctrl+Q (freeing ctrl+e) toggles command bodies; the
state is process-wide and starts hidden.

**For agents.** Do not delegate connected tools to the subagent extension's render.

**Where.** `pi/.pi/agent/extensions/tool-call-renderer-public.ts`

#### Sync the highlighter theme and style Markdown prose locally

**Context.** Our `highlightCode` import is a different module instance than pi's and returns
plain lines until initialized; pi's highlight theme maps no Markdown scopes.

**Decision.** The instance is synced from the renderer Theme once per theme name. Prose is styled
line by line on the live Theme; fenced code highlights by info-string language. web-fetch does the
same initialization.

**For agents.** Initialize the theme before any `highlightCode` call from an extension.

**Where.** `pi/.pi/agent/extensions/tool-call-renderer-public.ts`, `pi/.pi/agent/extensions/tool-call-renderer-public.test.mjs`, `pi/.pi/agent/extensions/web-fetch/index.ts`

#### Split command rows on shared scanner events and highlight only real commands

**Context.** Highlighting quoted prose or heredoc bodies as bash would be false.

**Decision.** Rows split at top-level `&&`, `||`, `|` from the shared scanner; `;` is not split
mid-line. Continuations render dim on a `│` spine; a line completing an operator continuation is
executable. A leading comment lifts into the row title, and a lifted title never shares a row
with the command. Python and mcpScript highlight in one call. Rows cache per call id and theme.

**For agents.** Keep grammar state in shell-classify and only row policy here.

**Where.** `pi/.pi/agent/extensions/tool-call-renderer-public.ts`

#### Render tool output faithfully without inventing data

**Context.** Native tools expose limited data, and rail glyphs pollute terminal selections.

**Decision.** grep prefers pi's separator; matches highlight literal text, not a JS rewrite of
ripgrep regex. ls shows no invented metadata. Blank file lines keep their number. Command output
uses a head-and-tail fold with plain indentation. Pedagogy rows keep quiz display order and
never derive claim scores from similarity.

**For agents.** Never fabricate fields the tool did not return.

**Where.** `pi/.pi/agent/extensions/tool-call-renderer-public.ts`

#### Send side calls to a cheap pinned router

**Context.** A title-less call would otherwise cost one session-model request each.

**Decision.** Backfilled intent titles and Telegram labels go to the pinned router (session model
only when absent), only for live rows with complete args, fire-and-forget. Titles persist as
`intentTitle` so reloads need no request. Telegram labels fit a 28-unit budget.

**For agents.** Never route side calls to the session model by default.

**Where.** `pi/.pi/agent/extensions/tool-call-renderer-public.ts`

#### Render thinking titles through a Markdown transformer with an empty hidden label

**Context.** A bundle patch was dropped by `pi update`. The hidden path shares one global label,
and a visible label leaves a bare bullet row.

**Decision.** The extension owns thinking rows via `registerMarkdownTransformer` with
`hideThinkingBlock` off; titles come from a pinned cheap model, cached, with a heuristic fallback,
never awaited. Hidden runs use an empty label, which pi 1.5.0+ renders as nothing; the extension
requires 1.5.0. Guards check wiring, patch residue, and PTY-rendered rows.

**Rejected.** The bundle patch; `hideThinkingBlock` on.

**For agents.** Keep `hideThinkingBlock` off and the hidden label empty.

**Where.** `pi/.pi/agent/extensions/thinking-title.ts`, `pi/.pi/agent/extensions/thinking-title.test.mjs`, `scripts/test-pi-hidden-thinking.mjs`, `scripts/test-pi-hidden-thinking-render.py`

#### Report program status over OSC 7501 only under Rex

**Context.** Rex shows working, waiting and badges from this record; the record belongs to the
terminal.

**Decision.** Each report repeats `app` and replaces the root record; identical reports are not
rewritten. Reporting runs on a real tty under Rex unless `PI_PROGRAM_STATUS` forces it. Only the
settled event marks idle, because runs retry and compact.

**For agents.** Do not mark idle on `agent_end`.

**Where.** `pi/.pi/agent/extensions/program-status.ts`

### Editors, providers and MCP config

Wires pi to outside tools: nvim, Chrome, Tavily, OpenGateway, vendor CLI configs, MCP wrappers and settings. Each integration resolves its target by an explicit, ordered lookup.

#### Use the priority tier on OpenAI and Fast router ids on Fireworks

**Context.** On Fireworks `service_tier` is a reliability path, not speed.

**Decision.** OpenAI `gpt-*` requests get `service_tier: "priority"` unless already set.
Fireworks never gets a tier; `/fast` swaps to or from the registered Fast sibling id, and ids
without a sibling stay. Fast mode defaults on; `PI_FAST_MODE` off-values disable it at load and
`/fast` overrides per session.

**For agents.** Never send `service_tier` to Fireworks.

**Where.** `pi/.pi/agent/extensions/fast-mode.ts`

#### Register OpenGateway with an env key, auth header on and list prices

**Context.** `registerProvider` defaults `authHeader` to false and `openai-completions` adds no
Authorization header. Promo prices change daily and cache retention is unpublished.

**Decision.** The key is the `$OPENGATEWAY_API_KEY` interpolation, kept in `~/.env`. One model,
list prices, standard effort levels only (unmapped levels would pass through), no prompt cache.

**For agents.** Never commit a literal key or turn `authHeader` off.

**Where.** `pi/.pi/agent/extensions/opengateway.ts`, `pi/.pi/agent/extensions/opengateway.test.mjs`

#### Open nvim beside the caller only on surfaces the script can drive

**Context.** Guessing at an unknown multiplexer is wrong; Rex runs the `--` remainder as argv.

**Decision.** Rex splits beside the caller in one `rex split` call through `sh -c`, so nothing
races the new block's shell; tmux splits right; other terminals get the command printed. The
editor always starts with `--listen`. All mux calls go through one injectable sync exec for tests.

**For agents.** Keep the single-call split and the exec seam.

**Where.** `pi/.pi/agent/extensions/nvim-open.ts`, `pi/.pi/agent/extensions/nvim-open.test.mjs`, `agents/.agents/skills/nvim/nvim-open.sh`

#### Log every editor launch, best effort

**Context.** Two nvim panes ran the wrong worktree's config with no trace of their launcher.

**Decision.** Every launch appends one key=value line to `~/.cache/pi/nvim-open-launches.log`
(`PI_NVIM_LAUNCH_LOG` overrides); failures never fail or delay the launch.

**For agents.** Keep extension and script log lines in the same format.

**Where.** `pi/.pi/agent/extensions/nvim-open.ts`, `agents/.agents/skills/nvim/nvim-open.sh`

#### Use a dotfiles worktree's own nvim config when opening inside it

**Context.** Worktrees should test their own config.

**Decision.** A parent `nvim/.config/nvim/init.lua` replaces `~/.config/nvim`.

**For agents.** Keep the detection signal file stable.

**Where.** `agents/.agents/skills/nvim/nvim-open.sh`

#### Find nvim sockets from the listen address, process cmdline, then glob

**Context.** nvim does not export `$NVIM` in its own environ.

**Decision.** `NVIM_LISTEN_ADDRESS` first, then a live nvim's `--listen` or default run path, then
the newest `${TMPDIR}nvim.<user>/*/nvim.*.0` glob, which nvim-open's socket matches.

**For agents.** Keep nvim-open's socket path inside nvimr's glob.

**Where.** `agents/.agents/skills/nvimr/nvimr`, `agents/.agents/skills/nvim/nvim-open.sh`

#### Resolve the Chrome binary by explicit override, then existing CHROME_PATH

**Context.** The Nix profile sets `CHROME_PATH` on every host, but a stale value must not hide an
installed browser.

**Decision.** `CHROME_BIN` as given, then `CHROME_PATH` if the file exists, then fixed paths.
Resolution is pure for tests; `chrome/package.json` names the test as `main` so
`node --test <dir>` works. Chrome runs with no sandbox as root.

**For agents.** Keep a missing `CHROME_PATH` falling through.

**Where.** `pi/.pi/agent/extensions/chrome/cdp.ts`, `pi/.pi/agent/extensions/chrome/cdp.test.mjs`

#### Pass a lone typed slash through image-drop

**Context.** Buffering a single `/` made the editor paste it back with a stray space.

**Decision.** Only a write holding more than the slash starts the raw-path buffer.

**For agents.** Treat single-character writes as typing.

**Where.** `pi/.pi/agent/extensions/image-drop.ts`

#### Send Tavily a plain query with domain params

**Context.** Tavily has dedicated include and exclude domain fields.

**Decision.** `site:` and domain excludes move to params; the display keeps the operator form.

**For agents.** Keep the display string separate from the request.

**Where.** `pi/.pi/agent/extensions/web-search/index.ts`

#### Merge MCP servers into the vendor CLI configs on every switch

**Context.** Claude Code rewrites `~/.claude.json` on every run and Codex writes project trust
into `~/.codex/config.toml`, so neither file can be a link owned by dotfiles.

**Decision.** Home Manager activation runs `agent-mcp-merge`: Claude servers replace same-named
keys in `.mcpServers`; Codex servers live between two marker lines. Invalid JSON, or a same-named
Codex table outside the markers, is left alone with a warning. Files are written atomically and
only on change; warnings never fail activation.

**For agents.** Never turn either vendor config into a symlink.

**Where.** `scripts/agent-mcp-merge`

#### Let the playwright-mcp wrapper own the browser path and headless choice

**Context.** A config file cannot pick the host's browser or decide whether a display exists.

**Decision.** The wrapper passes `--executable-path "$CHROME_PATH"` and exits 1 when it is unset
or not executable, never downloading Playwright's browser. `PLAYWRIGHT_MCP_HEADLESS` forces the
mode; otherwise Linux is headless without a display and macOS is headed. Every server gets
`--isolated` so sessions never fight over a profile lock. The server version is pinned and
fetched by npx on first start, hence Codex's 60 s startup timeout.

**For agents.** Keep `--isolated` and the no-download rule.

**Where.** `scripts/playwright-mcp`, `agent-mcp/codex.toml`

#### Re-apply the vendored pi-mcp-adapter OAuth patch by exact anchors

**Context.** Upstream `console.log`s the OAuth URL, which lands mid-frame in an interactive pi
session and corrupts the footer.

**Decision.** `pi-mcp-adapter-patch` edits `proxy-modes.ts` by three exact anchors proven against
a committed upstream excerpt. It is idempotent via a marker, aborts with the file untouched when
an anchor is missing, and `install.sh` re-applies it without failing the bootstrap.

**For agents.** Refresh the fixture excerpt whenever the adapter version changes.

**Where.** `scripts/pi-mcp-adapter-patch`, `scripts/fixtures/pi-mcp-adapter/proxy-modes.excerpt.ts`, `scripts/test-pi-mcp-adapter-patch.mjs`, `scripts/test-install-smoke.sh`

#### Materialize pi settings from the shared base plus local preferences

**Context.** Pi has no user-local settings overlay, and writing through a folded agent dir would
write into dotfiles.

**Decision.** The sync refuses to follow a folded agent directory, backs up by copying contents,
and writes by atomic rename.

**For agents.** Never write settings through a symlinked agent directory.

**Where.** `scripts/pi-settings-sync`

### Telegram and WhatsApp daemon

Runs the messaging daemon that bridges Telegram and WhatsApp to a headless pi session. It guards secrets and access, never double-sends, and settles each prompt on its own event.

#### Deliver daemon secrets from OpenBao through bao-exec

**Context.** Tokens should not sit in files on the homelab.

**Decision.** Each unit reads its KV entry through bao-exec; STT tokens come from `PI_STT_TOKENS`
when set and the file is then not opened. Validation is the same, and errors name the variable
and line, never the token. STT runs on loopback by default.

**For agents.** Never print a token in errors or logs.

**Where.** `pi/bin/pi-stt-worker.py`, `scripts/test-pi-stt.py`, `pi/.config/pi-stt-client.env.example`, `pi/.config/pi-stt-worker.env.example`, `pi/.config/pi-telegram.env.example`, `pi/.config/pi-whatsapp.env.example`

#### Keep the Telethon session file owner-only and the listener opt-in

**Context.** The session file holds the account auth key, and `~/.pi/agent` is not private on the
homelab. A bot cannot read Saved Messages.

**Decision.** The session file is chmod 0600. The listener starts only with both api id and hash;
a half pair is an error. Telethon is imported lazily. Each note is answered in a worker thread and
replies go through the user session; notes the session uploaded are not answered twice. Voice
notes are transcoded to OGG/Opus where possible.

**For agents.** Keep the 0600 chmod after Telethon creates the file.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/.config/pi-telegram.env.example`

#### Accept iPhone shortcut posts only with a token, over Tailscale, and retry the bind

**Context.** The Tailscale address may not exist when the unit starts, and a one-shot bind left
the phone posting into nothing.

**Decision.** The endpoint is enabled only with a token and port, accepts urlencoded and
multipart, and retries its bind. Logs name fields and sizes, never values.

**For agents.** Never log posted field values.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/.config/pi-telegram.env.example`

#### Reply in groups only when mentioned, and never to bots

**Context.** Two bots in one group double-answered and looped (#126).

**Decision.** Group chats need a mention or reply (default on); DMs are never gated. A
mention-only message strips to empty and maps to status. Bot messages are never handled.

**For agents.** Never return the raw mention text from stripping.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/test_pi_telegram_daemon.py`, `pi/.config/pi-telegram.env.example`

#### Never resend a Telegram reply after a timeout

**Context.** A send that times out may still have been delivered, so a resend can duplicate the
reply.

**Decision.** On a timeout the daemon logs that delivery is unknown and sends nothing more. Only
a definite 400 or 404 rejection is retried, in a simpler format (Rich or HTML to standard or
plain), because Telegram can reject nested entities. Rich replies are capped at 32,000 characters
to stay below Telegram's 32,768 limit.

**For agents.** Never add a retry on timeout or on an ambiguous failure.

**Where.** `pi/bin/pi-telegram-daemon.py`

#### End a Telegram prompt only on its own settled event

**Context.** Events queued from an older prompt, and the extra `agent_start`/`agent_end` pairs a
retry or auto-continue emits, would otherwise end or pollute the current prompt.

**Decision.** Events before the prompt's preflight response belong to an older prompt and are
ignored. Only the settled event ends the prompt.

**For agents.** Do not treat `agent_end` as the end of a prompt.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/test_pi_telegram_daemon.py`

#### Show only model-written titles in the Telegram trace

**Context.** The chat should show what the agent is doing without raw commands, arguments, result
bodies or buttons.

**Decision.** One live message lists intent titles and optional result summaries in call order,
with the TUI's status glyphs. It is built from `tool_execution_start` (authoritative id, name and
args) plus the end event's `intentTitle`, survives retries within a prompt, is edited in place,
and is deleted when the reply is ready. Titles come from a leading comment (never a shebang) or a
stored or generated title; untitled calls stay hidden. Overflow drops whole lines, measured in
UTF-16 units, so no HTML entity is cut.

**For agents.** Never render raw arguments or bodies in the trace.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/test_pi_telegram_daemon.py`

#### Type notes into a Rex pane as one sanitized line

**Context.** `rex send` writes bytes into the pty: a newline submits a second line, and a raw ESC
or Ctrl-C acts as a real key.

**Decision.** The daemon strips C0/C1 control characters (except tab and newline), then collapses
the note to one line before `rex send` and Return.

**For agents.** Keep both the control strip and the one-line collapse before any `rex send`.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/test_pi_telegram_daemon.py`

#### Auto-cancel blocking dialogs in headless pi bridges

**Context.** No human answers dialogs in the Telegram and WhatsApp daemons, so a pending dialog
would hang them.

**Decision.** Confirm, select, input and editor requests from pi are cancelled automatically.

**For agents.** Any new headless bridge must auto-cancel dialogs the same way.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/pi-whatsapp-daemon.py`

#### Delete a Telegram temp image only after `pi.ask` returns

**Context.** pi must read the base64 payload before the file goes away.

**Decision.** The temp image is deleted in a `finally` after `pi.ask` returns, on success and on
exception.

**For agents.** Never move the delete before the ask completes.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/bin/test_pi_telegram_daemon.py`

#### Pin the Telegram daemon's pi session file

**Context.** Without a pinned session, each daemon restart starts a fresh conversation.

**Decision.** `PI_TELEGRAM_SESSION` names the session file, so restarts continue the same
conversation.

**For agents.** Keep restarts resuming the pinned session when it is set.

**Where.** `pi/bin/pi-telegram-daemon.py`, `pi/.config/pi-telegram.env.example`

#### Accept a spoken prefix for voice notes

**Context.** Voice transcripts rarely include symbols like `!`.

**Decision.** When the text prefix is `!pi`, a transcript starting with spoken `pi ...` counts
as the same prefix.

**For agents.** Keep the spoken form when changing the prefix rule.

**Where.** `pi/bin/pi-telegram-daemon.py`

#### Launch the Telegram daemon through a bash venv launcher

**Context.** The Telethon venv is host state, so a clean machine has no interpreter there, and
`systemd-analyze verify` refuses a unit that names a missing file.

**Decision.** The unit stays on `/bin/bash` running `pi-telegram-run`, which activates the venv
and fails early with a provisioning hint.

**For agents.** Do not put the venv interpreter path in the systemd unit.

**Where.** `pi/bin/pi-telegram-run`

#### Consume faster-whisper segments inside the error handler

**Context.** faster-whisper runs most inference while the segment generator is consumed, so CUDA
failures appear there, not at model init.

**Decision.** The transcribe script consumes the generator inside its error handling.

**For agents.** Do not move segment iteration outside the try block.

**Where.** `pi/bin/pi-telegram-transcribe.py`

#### Decrypt WhatsApp media locally when `/download` returns 403

**Context.** whatsmeow's `/download` sometimes gets a 403, and WhatsApp media URLs are encrypted.

**Decision.** The fallback reads the media key and hashes from the local message DB, fetches the
encrypted blob, and decrypts it locally.

**For agents.** Keep this as a fallback behind `/download`, not the primary path.

**Where.** `pi/bin/pi-whatsapp-daemon.py`

### Tests, evals and builds

Keeps extensions loadable and linked, and moves pi's package and Nix hash together. Evals grade public behaviour on reproducible, hermetic runs with per-format cost accounting.

#### Smoke-load every extension file as a default-export factory

**Context.** A non-factory or unimportable `.ts` under the extensions dir broke every pi session
machine-wide (PR #230), and unit tests cannot see it.

**Decision.** The loader smoke checks that every `settings.json` extension entry exists,
jiti-imports every `.ts` with stubbed externals, requires each top-level file to default-export a
factory, and never descends into `node_modules`. Library `.ts` files such as `focus-buffer.ts`
register nothing but keep a valid factory.

**For agents.** Every new top-level `.ts` in the extensions dir must default-export a factory.

**Where.** `scripts/test-extension-loader.mjs`, `pi/.pi/agent/extensions/focus-buffer.ts`

#### Resolve jiti for tests by one validated order

**Context.** Tests hand-rolled jiti lookups with hardcoded host paths and failed on other
machines, masking real reds.

**Decision.** `test-lib/jiti.mjs` tries an explicit `JITI_PATH` (validated, failing loudly when
stale), then `NODE_PATH`, then caller-supplied host extras, then pi's managed install, and
otherwise throws with the CI bootstrap command. The loader smoke may bootstrap a temp prefix when
nothing resolves. Tests re-derive `NODE_PATH` from the jiti root so typebox resolves.

**For agents.** New extension tests must use the shared resolver, not hardcoded paths.

**Where.** `pi/.pi/agent/extensions/test-lib/jiti.mjs`, `scripts/test-extension-loader.mjs`, `pi/.pi/agent/extensions/tuicr.test.mjs`

#### Check extension links file by file with explicit ownership

**Context.** A copied extension directory can silently hide new repository files.

**Decision.** The read-only drift check treats a real directory as a container and checks each
tracked child; a folded directory link is accepted for its children. Host and runtime ownership
is an explicit list, with reasons in `docs/pi-live-config.md`.

**For agents.** Add host-owned paths to the ownership list with a documented reason.

**Where.** `scripts/pi-extensions-drift-check`

#### Run unmerged extensions with pi-dev on a worktree config dir

**Context.** Extensions load from the agent dir, which points at the main checkout, so unmerged
changes are invisible to a live session.

**Decision.** `pi-dev` sets `PI_CODING_AGENT_DIR` to the worktree's `pi/.pi/agent`, links the auth
file in, and excludes it through the shared git `info/exclude`, which covers every linked
worktree.

**For agents.** Never commit the linked auth file.

**Where.** `scripts/pi-dev`

#### Move pi's package.json, lock and Nix hash together

**Context.** The npm version, lockfile and `npmDepsHash` must change in lockstep, and a lock
written by a different npm moves transitive pins.

**Decision.** `pi-bump` generates all three in a temp copy with the flake's own npm and
prefetch-npm-deps, and writes the package dir only when all are ready. A rerun at the current
version is byte-identical.

**For agents.** Bump pi only through `pi-bump`.

**Where.** `scripts/pi-bump`

#### Grade coding evals on public behaviour, never helper names

**Context.** Any internal design that behaves correctly should pass a task.

**Decision.** `verify.sh` and checks drive the public surface (registered tool, command, hook,
CLI flag, config file, wire traffic) through a stub of pi's public API, import no helper names
from the reference implementation, and do not pin exact command text. Tasks with no test get
property checks strict enough that a stub cannot pass, and use private fixtures for determinism.

**Rejected.** Importing reference helper names (kept only in `verify-strict.sh`, which is not the
score).

**For agents.** Keep checks free of reference-implementation names.

**Where.** `evals/coding/lib/pi-harness.mjs`, `evals/coding/tasks/*/check.*`, `evals/coding/tasks/*/verify.sh`

#### Restore base tests and take gold tests from the final commit

**Context.** Deleting or weakening tests must not raise a score.

**Decision.** Checks restore the repository's test files from the base commit, except files the
task must legitimately update. Gold-test graders check out test files from the task's final
commit, so the base is red and a correct solution is green.

**For agents.** Restore tests before running any grader.

**Where.** `evals/coding/tasks/*/check.sh`, `evals/coding/tasks/*/verify.sh`, `evals/coding/tasks/*/verify-strict.sh`

#### Account eval tokens and cost per harness transcript format

**Context.** Codex counts cached tokens inside `input_tokens`; pi and Claude do not. Claude Code
logs one record per content block, and a shared config dir holds every session.

**Decision.** pi cost is read from pi's own messages; codex and Claude cost is computed from a
local rate table (cache writes at the input rate unless stated). Claude sessions are matched by
recorded cwd and each message id counted once. No transcript yields zeroed usage, not failure.
Costs are estimates; `reprice.py` recomputes after a rate fix.

**For agents.** Match Claude runs by worktree, or totals double-count.

**Where.** `evals/coding/lib/usage.py`, `evals/coding/compare.py`, `evals/coding/costs.py`, `evals/coding/lib/reprice.py`

#### Run professor evals hermetic, interleaved and reproducible

**Context.** Provider drift, the real vault, and early parking would skew comparisons.

**Decision.** Variants run interleaved. Each run gets an empty lessons tree and a private vault,
and the skill copy points at itself. `meta.json` records model, skill hash and commit. Six
"continue" follow-ups carry a headless run past the skill's parks.

**For agents.** Keep the reproducibility header and the hermetic dirs.

**Where.** `evals/professor/run.sh`, `evals/professor/compare.sh`

#### Simulate the learner by keyword facts and count verifies only on the target

**Context.** Short keywords such as MTU, BGP and NPV are dropped by tokenizers, and a wrong answer
on an unrelated node must not fail the check.

**Decision.** Facts are known or unlock when a lesson carries their keywords, matched by
substring across all option fields. A verify counts only on a question about the target fact.
Visible text next to a question stays connective; teaching goes to the lesson tool. A resume
skips the goal grill and probe by design.

**For agents.** Keep substring matching in the simulator.

**Where.** `evals/professor/stubs.ts`, `evals/professor/score.mjs`

#### Give rack-bench worktrees a reference venv

**Context.** rack-bench briefs quote `.venv/bin/python`.

**Decision.** `rollout.sh` creates `.venv` in rack-bench worktrees.

**For agents.** Keep the venv step while briefs reference it.

**Where.** `evals/coding/rollout.sh`

#### Check research reports without a Markdown parser

**Context.** The report contract is small enough to check without a dependency.

**Decision.** `check-report.mjs` checks the contract by hand.

**For agents.** Do not add a Markdown parser dependency.

**Where.** `agents/.agents/skills/research/scripts/check-report.mjs`

## Missions

Missions lets an owner run work as ledgered missions, each bound to an isolated worktree and seated in a Rex window under a captain. A Go CLI owns the ledger in state.md, runs checks, and exposes a chat bus and a desk UI. Three ideas shape most decisions: state.md is the single guarded commit point, every outside effect goes through a port, and every launch, write and report is idempotent and replayable.

### Architecture and ports

The mission CLI owns all ledger facts and reaches storage, Git, checks and the host only through ports. Build, planning and version details keep behavior deterministic.

#### Reach storage, Git, checks and the host only through ports

**Context.** Tests must answer for a second host or fake Git and checks without real ones.

**Decision.** `App` holds the Repo, Checks, Catalog and Worktrees ports and takes no lock. The adapters (`vaultfs`, `gitworktree`, `checks`, `pisession`) own facts and commands: layout, bytes, lock, revision CAS, journal, Git facts, ownership marker, process verdicts. The core owns every policy, refusal code and refusal text, including which branch a mission owns, where its checkout lives and which missions may share a worktree. Ports name domain types only. `load` and `list` check each record against domain policy, so a corrupt record fails a listing, and `update` runs the same check before a policy may change a record. The host name a binding records comes from the catalog.

**For agents.** Add policy to the core and facts to an adapter, never the reverse.

**Where.** `go/mission/cmd/mission/app.go`, `go/mission/cmd/mission/catalog_test.go`, `go/mission/cmd/mission/checks.go`, `go/mission/cmd/mission/main.go`, `go/mission/cmd/mission/missions.go`, `go/mission/internal/adapters/gitworktree/gitworktree.go`, `go/mission/internal/adapters/vaultfs/store.go`, `go/mission/internal/domain/mission/catalog.go`, `go/mission/internal/domain/mission/repository.go`

#### Render ledger facts only through the mission CLI

**Context.** Driver status read from ledger fields must not drift from the record.

**Decision.** Only the CLI reads the ledger. The extension shows the context the CLI rendered for this claim (step brief, attempt line, driver lines) and never assembles ledger facts or an attempt id itself. The plain-language driver status reads only the ledger's existing fields, so it matches `mission steps --record`.

**For agents.** Do not build ledger text in the extension.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`

#### Keep `plan` read-only and deterministic

**Context.** The ack must be stable so `mission launch --ack` can consume it, and a plan describes a deployment without performing any of it.

**Decision.** `plan` creates no worktree, attempt or launch record, and reports a missing worktree instead of creating one. The ack token is derived from vault, handle and branch, names no step, is not a credential, and so is the same for one mission across steps. A busy or fully reviewed mission still has a captain to focus, so a step that cannot start is no reason to refuse the plan.

**Where.** `go/mission/cmd/mission/plan.go`

#### Stamp the build with explicit `-X` values and never guess

**Context.** A linked worktree keeps `.git` as a file, so `go build` records no `vcs.revision` and `mission --version` would read `unknown`.

**Decision.** `scripts/install-missions` passes this checkout's git HEAD and time as ldflags, optional so an export without git still builds. The stamps win over build info. A field no source recorded reads `unknown`, so a record that quotes the version line can be checked against the binary that ran.

**Where.** `go/mission/cmd/mission/version.go`, `scripts/install-missions`

#### Build only the CLI in `install-missions`

**Context.** Building and linking belong to different owners.

**Decision.** `scripts/install-missions` builds the CLI only. The Pi extension and skill reach `$HOME` through the profile's pi/agents dotLinks.

**Where.** `scripts/install-missions`

#### Record one version event per attempt; make the Rex read best effort

**Context.** A later reader should not infer the build or the Rex from timing. A wedged binary must never hold a launch.

**Decision.** Claim appends one version event with this build's stamp and the Rex version. The Rex read has a 2 s timeout, and every failure (no rex, refused command, deadline, unreadable output) reads `unknown` and is swallowed, so a launch starts without Rex.

**Where.** `go/mission/cmd/mission/claims.go`, `go/mission/cmd/mission/deploy.go`, `go/mission/cmd/mission/version.go`

### Ledger integrity

state.md is the single commit point, guarded by revisions. Writes go through journals and atomic renames. The common thread is that stale or concurrent actors must never lose recorded work.

#### Guard the ledger with a revision compare-and-swap; state.md is the one commit point

**Context.** A stale snapshot, or two actors whose lock directories differ, once dropped an attempt that a claim had already saved. Git sync is not a distributed mutex.

**Decision.** `state.md` is the single commit point. Save refuses to replace a ledger that moved after the record was read, and Update runs under one local lock per real vault path. When Update returns `ErrNoWrite`, neither ledger nor journal is touched and the revision does not move. The save journal records which command wrote which revision but never fails a save. Repair re-admits attempt projections the ledger lost, restores a passed step, and gives the mission back to the newest open attempt only.

**For agents.** Never save a record from a snapshot older than the claim, and never make the journal a gate for a save.

**Where.** `go/mission/cmd/mission/ledger_test.go`, `go/mission/cmd/mission/steps.go`, `go/mission/internal/adapters/vaultfs/store.go`, `go/mission/internal/domain/mission/repository.go`

#### Name only the attempt the ledger lists right now

**Context.** On 2026-11-05 an attempt wedged after its owner session died. Injected context and driver lines carried the attempt id a claim had captured, so a fresh seat could not attach while the ledger still listed that attempt. A resumed session kept reporting under an id the ledger had stopped listing.

**Decision.** The active attempt is a ledger fact, never a captured value. Every renderer (context, driver lines, brief, claim) reads the attempt from the record it is handed, and says so when the ledger lists none. An `active_attempt` that the attempts list does not hold is a phantom: `emitClaim` refuses it with `stale_attempt`. The extension does the same: every emitted line and every queued report uses the attempt from the last ledger read, never `hint.attempt`.

**Rejected.** Injecting an attempt id captured at claim time. It outlives its claim.

**For agents.** Do not store or cache an attempt id in text a seat reads; render it from the record at read time.

**Where.** `go/mission/cmd/mission/claims.go`, `go/mission/cmd/mission/context.go`, `go/mission/cmd/mission/context_test.go`, `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

#### Record step edits through a write-ahead journal and repair

**Context.** A crash between writing `mission.md` and `state.md` must be recoverable.

**Decision.** The pending edit carries the exact state it commits, one revision on. The brief is written before the state, and the journal is removed only after the state is committed. Reads refuse until repair replays the journal. Replay runs inside a write transaction against the state on disk: a transaction that meets neither its base nor its own result is a conflict, and one that meets its own new revision only removes the journal. A retired mission never replays an edit.

**For agents.** Keep the order brief, then state, then journal removal.

**Where.** `go/mission/cmd/mission/steps.go`, `go/mission/internal/adapters/vaultfs/store.go`

#### Guard mission edits with a revision

**Context.** A write that landed between the read and the edit must not be overwritten.

**Decision.** The edit names the revision the driver's answer was built from, and a stale write is refused. A fresh read is the default, never a blind write. Reset stays CLI-only because it needs a user decision.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`

#### Write records, requests and asks by temp file then rename

**Context.** The desk, the extension and the CLI read these files at any moment.

**Decision.** Replace a file by writing a temporary file beside it, then renaming it over the target. This applies to `AtomicWrite`, launch requests, state files and ask delivery stamps, so a reader sees either the old or the new file, never a fragment.

**For agents.** Never write these files in place.

**Where.** `go/mission/internal/platform/files.go`, `pi/.pi/agent/extensions/missions/core.mjs`

#### Keep old missions that share a workspace attachable

**Context.** Workspace identity is now per mission worktree, because the Pi extension registers each checkout as its own seat. Missions bound earlier still share the repository's primary workspace.

**Decision.** The CLI accepts both shapes. The pane cwd is the real binding, and `checkBinding` already refuses a worktree two missions would share.

**Where.** `go/mission/cmd/mission/claims_test.go`, `go/mission/cmd/mission/runtime.go`

### Paths, files and secrets

Mission code treats vault paths, file reads and credentials as untrusted. It refuses escapes, bounds reads, and keeps secrets out of prompts and argv.

#### Refuse vault paths that escape the collection or cross a symlink

**Context.** Reads and writes both resolve paths inside the mission collection.

**Decision.** `vaultfs` Path refuses a path that escapes the collection or crosses a symlink, instead of following it. Reads and writes share this one check.

**For agents.** Resolve every vault path through `Path`; a direct join bypasses the check.

**Where.** `go/mission/internal/adapters/vaultfs/store.go`

#### Bound every file read from an uncontrolled path

**Context.** The vault artifact read and the checkout snapshot read files from paths the CLI does not control.

**Decision.** `BoundedFile` reads one whole regular file and refuses anything that is not a regular file or exceeds the limit. It reads one byte past the limit, so a file that grew after the size check is still refused.

**For agents.** Use `BoundedFile` for any such read; do not add an unbounded read.

**Where.** `go/mission/internal/platform/bounded.go`

#### Keep credentials in env and local state, never in prompts, argv or child env

**Context.** Credentials must stay out of anything a model or a child process reads.

**Decision.** Credentials and the unacknowledged hook outbox are local transport state. Hook argv holds bounded metadata only, and credentials travel in env. No credential goes into a prompt, a tool result or a child's environment. The extension uses the CLI's canonical vault location before it persists session credentials, because the CLI may have created the vault under a symlinked parent (`/tmp` on macOS). Test fixtures must not inherit an ambient subagent identity or parent tokens.

**For agents.** Do not add a token to argv, prompt text or a spawned child's env.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

#### Read only the first line of a Pi session file

**Context.** The core decides what the header proves: a session type, the attached session's id, and the mission worktree as directory.

**Decision.** `pisession` reads only the header, bounded by `HeaderLimit` (64 KiB), because a longer first line is not a header. Failures are reported in `HeaderErr` (`io.EOF` for no first line, the decode error otherwise), so the core keeps each refusal. Only a file that cannot be opened reports an error instead of a header.

**Where.** `go/mission/internal/adapters/pisession/pisession.go`, `go/mission/internal/domain/mission/catalog.go`

### Worktrees and lifecycle

Each mission binds to an isolated worktree and branch, or adopts an existing checkout safely. Tool gates and retirement follow mission status.

#### Bind a mission only to an isolated linked worktree on its own branch

**Context.** Two writers in one checkout corrupt work.

**Decision.** `checkBinding` accepts an attempt only inside a checkout of the registered repository, at the root of its own linked worktree, on a non-mainline branch, with no other mission or attempt writing there. It asks in that order: repository, then checkout shape, then writers. A step recorded in a checkout that is gone does not block the next claim, because that step's checks decided when it completed.

**For agents.** Keep the check order and keep the policy in the core; the catalog only answers facts.

**Where.** `go/mission/cmd/mission/catalog_test.go`, `go/mission/cmd/mission/record_test.go`, `go/mission/cmd/mission/runtime.go`

#### Adopt an existing checkout in place and never touch foreign work

**Context.** A second checkout means a second writer, and a checkout may hold someone else's work. A removed or deleted checkout stays registered in Git until a prune, so a plain add fails with "missing but already registered worktree". Git words the in-use error two ways ("already checked out", "is already used by worktree").

**Decision.** A mission keeps one worktree across steps, retries and checkpoint revisions. The first claim of an implementation mission makes or adopts it, so no one prepares it by hand. A checkout already on the branch, or a clean detached HEAD at its tip, is adopted; a dirty detached HEAD or a checkout on another branch is refused. An unmarked `mission/<slug>` branch made by hand is adopted and gets the marker. Only an empty leftover directory is replaced. A deleted checkout or closed mux session revives on the recorded branch after a prune. A branch has at most one worktree; both Git messages count as "has an owner".

**For agents.** Never switch, delete or recreate a checkout that carries work of its own, and never create a second branch or checkout.

**Where.** `go/mission/cmd/mission/runtime.go`, `go/mission/cmd/mission/claims.go`, `go/mission/internal/adapters/gitworktree/gitworktree.go`, `go/mission/internal/domain/mission/catalog.go`

#### Name mission branches `mission/<slug>` and keep the owner marker in git config

**Context.** The branch name is a durable, user-visible identity that other tooling matches on.

**Decision.** `MissionBranch` is `mission/<slug>`, and the catalog confirms it with Git. `MarkOwner` stores the owner under `branch.<branch>.missionOwner` in git config. The marker travels with the branch, so a pruned branch leaves no owner for a later mission to inherit. An unreadable marker means no marker and never a failed binding.

**Rejected.** A second ownership registry, which can drift from the branch.

**For agents.** Do not rename the branch scheme or move the owner marker out of git config.

**Where.** `go/mission/internal/adapters/gitworktree/gitworktree.go`, `go/mission/internal/domain/mission/catalog.go`, `go/mission/internal/domain/mission/policy.go`

#### Gate tools by mission status; inspection tools always pass

**Context.** A closed mission has no attempt left, and blocking its tools would stop the worker cleaning up or reporting. A delayed hook for an attempt the ledger lost made every call report `not_found`, and bash was blocked with it. A corrupted local cache must not turn an owned session into an untracked writer.

**Decision.** The gate decides by mission status, never by the active attempt. Inspection tools (including `mission`) always pass, and so does bash, because a worker needs it to read its own ledger. Repository edits stay blocked while tracking has failed or no step is active, and an open mission authorizes changes only while an attempt is active. A closed mission passes every tool. A pending review blocks only mission finish.

**For agents.** Do not block bash or inspection tools on a tracking failure, and do not read "closed" as an open mission.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

#### Retire a closed mission: keep history, stop work

**Context.** `/cleanup` closes a record, and retired work must not be revived.

**Decision.** A closed mission keeps its record, attempts and runtime binding as history. `requireOpen` gates every mutating command, so a closed mission never offers ready work, claims an attempt, revives its checkout or accepts an ask. Closing refuses live work unless forced, and a repeat close reports the first close.

**For agents.** Route any new mutating command through `requireOpen`.

**Where.** `go/mission/cmd/mission/claims.go`, `go/mission/cmd/mission/close.go`, `go/mission/cmd/mission/ask.go`

### Seats, launch and attach

Missions run as Rex seats under one captain window. Deploy, launch intents, attach and restart are idempotent and replayable. Decisions share a theme of safe, repeatable startup.

#### Seat missions in Rex only, through one CLI-owned path

**Context.** Seating has one owner, so every launch takes the same path.

**Decision.** `deploy` defaults to `--mux rex`, the only seat. The seat interface holds only mux vocabulary and names no policy; deploy decides and the adapter only seats. `plan` accepts `--mux` but stays read-only and mux-neutral. The extension owns no mux command for a launch: it calls `mission workspace` (which prepares or revives the checkout), then `mission deploy --mux`, and reads the runtime back from `mission steps --record`. Liveness uses the same matcher as the Pi extension: name `pi`, or argv0 file name `pi`, so pi under node still matches.

**For agents.** Do not run a mux command from the extension or put policy in a seat adapter.

**Where.** `go/mission/cmd/mission/cmd_deploy.go`, `go/mission/cmd/mission/cmd_plan.go`, `go/mission/cmd/mission/seat.go`, `pi/.pi/agent/extensions/missions/core.mjs`

#### Seat all missions in one army session; troopers float in the captain's window

**Context.** A child should always sit beside the rank that sent it.

**Decision.** One mux session, `army`, holds the commander window and one captain window per mission. A mission owns no session, and a captain's troopers float in the captain's own window. Adapters read the rank names from the plan and never spell them. Rex windows carry no cwd of their own, so the army session's cwd is unused.

**Where.** `go/mission/cmd/mission/plan.go`, `go/mission/cmd/mission/seat_rex.go`

#### Start, stop, resume and reopen through one CLI-owned captain seat

**Context.** The general starts and recovers missions; no daemon and no model decides a restart. A plan/deploy seat needed a launch handshake and its own army session.

**Decision.** `start`, `stop`, `resume` and `reopen` are general-only and go through the domain transition table. Every captain is pi with the captain loadout and `captain_model`, started by the `mission captain` wrapper on a session file chosen up front, with `@captain-brief.md` and no handshake. Inside Rex it gets a `captain <slug>` tab in the general's session (or the previous sortie's); outside Rex it runs headless and detached. `mission run STEP` without `--harness` takes harness and model from the step labels and names the run `trooper-<slug>-<seq>`; inside Rex the trooper is a minimized float in the captain's window, recorded with its block and layer. Attempts count at claim. `stop` marks the active run stopped and keeps its claim and session; each wrapper's tick ends its own harness and never releases a stopped run. `resume` restarts the captain and stopped runs with each harness's resume argv in the same sortie, and prints the command for a captain or run recorded on another machine instead of starting it here. The `fail` that spends a step's last attempt moves the mission to retrying and seats the next sortie's captain through the same path; the old captain's wrapper ends when the sortie number changes. A scratch reopen cuts `mission/<slug>-sortie-N` from the recorded base in the same worktree and refuses a dirty tree.

**For agents.** Do not kill a harness from another machine, release a stopped run, or restart a captain anywhere but `seatCaptain`.

**Where.** `go/mission/cmd/mission/sortie.go`, `go/mission/cmd/mission/runner.go`, `go/mission/cmd/mission/attempts.go`, `go/mission/cmd/mission/crew_test.go`

#### Derive bounded, deterministic seat labels

**Context.** Agent names and the Pi extension keep to 32 characters of `[a-z0-9_-]`, but slugs reach 54, so two missions in one repository can share their first characters.

**Decision.** A label is the rank prefix plus the slug cut to the room left, trailing dashes stripped, within 32 characters. A slug that does not fit loses its tail to six hex characters of the full slug's digest. Plan and deploy derive labels from this one function, so a repeat deploy finds the first window. The full slug stays in `Plan.Slug`.

**For agents.** Do not shorten labels anywhere else.

**Where.** `go/mission/cmd/mission/plan.go`, `go/mission/cmd/mission/plan_test.go`

#### Bind the seat on the cwd the Rex block reports

**Context.** The captain runs behind a login wrapper, and Rex reports only two process levels, so both are the wrapper and carry no cwd. Foreign seat variables are undefined in a Rex seat, which once made the CLI refuse every event with `workspace_mismatch`.

**Decision.** Ask the block for `pwd` first. A block that cannot answer (dead seat, older Rex) falls to a process probe that walks down the wrapper shallowest first, so a deeper helper running elsewhere cannot hide the seat's cwd. Compare real paths, so a symlinked block path never reads as a third directory. Hook events that fire before attach use the Rex env seat, which must not report an empty workspace.

**For agents.** Do not rely on process environment or an env-only seat when the block can report its cwd.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

#### Start the captain as the window's own command under a login shell

**Context.** The seat used to open a bare login shell and type the exec line into it. Rex answers `block.method "pwd"` with an empty object about 0.02 s after the window exists, before the shell has a cwd, so the line landed in a `zsh -l` still sourcing its profile and was dropped or truncated. That race lost four captains. A Rex window command also resolves against Rex's minimal PATH (app directory plus `/usr/bin`, `/bin`, `/usr/sbin`, `/sbin`): a bare `pi` failed with `executable "pi" not found in PATH`, and a captain seated that way lost `mission` and `rex`.

**Decision.** The captain window's command is the account's login shell, named by absolute path (`$SHELL` when it is absolute and exists, else `/bin/sh`), with `-c` and one exec line that starts pi. Command is an argv, so quotes and apostrophes reach the shell intact, and nothing is ever typed into a shell. The exec line sets no PATH, because the login shell carries the human's PATH. `pi` is resolved to an absolute path at plan time (`LookPath`, else `os.Executable`, else the bare name as last resort). The shell is named rather than `"none"`, because `"none"` runs the command behind `/usr/bin/login`, whose process reports no cwd and defeats seat binding.

**Rejected.** Typing the exec line into a bare login shell (race). A hand-rolled PATH list (dropped `mission`, `rex` and `pi`, and drifts from the human's profile). Shell `"none"` (no cwd).

**For agents.** Never write into a starting shell, never build a PATH list in the seat, and keep `argv[0]` of the captain absolute.

**Where.** `go/mission/cmd/mission/plan.go`, `go/mission/cmd/mission/plan_test.go`, `go/mission/cmd/mission/seat.go`, `go/mission/cmd/mission/seat_rex.go`, `go/mission/cmd/mission/deploy_test.go`

#### Keep PI_SUBAGENT_SESSION and REX_BLOCK out of the captain's exec line

**Context.** `PI_SUBAGENT_SESSION` names a child's own pi session file. A captain that inherited a label in it was treated as a trooper by the editor extension and by Rex routing, and the editor extension would close the human's panes when the captain exited. Rex assigns the block id while it creates the window and sets `REX_BLOCK` itself, so the seat cannot know that id beforehand.

**Decision.** The exec line carries the session label (a mission identity is a label, not the Rex session id), `PI_SUBAGENT_CWD` (the mission worktree every trooper starts in), the plan argv and the brief. It carries no `PI_SUBAGENT_SESSION` and no `REX_BLOCK`.

**For agents.** Do not add either variable; a captain with `PI_SUBAGENT_SESSION` is misread as a trooper.

**Where.** `go/mission/cmd/mission/seat.go`, `go/mission/cmd/mission/seat_rex.go`, `go/mission/cmd/mission/deploy_test.go`

#### Make deploy idempotent: focus a live captain, clear a dead window, ack last

**Context.** One key press must never seat two captains, and a label must never name two windows. Rex accepting a window says only that the window exists, not that pi came up.

**Decision.** Deploy reads the plan first, reserves the launch intent, then creates only what is missing, and writes the ack last. A live captain window is focused and nothing is created. A window with the captain's label but no pi in the block is dead: close it, then seat a fresh captain. Liveness is the block's own `process` answer: pi in the foreground or, because the login shell can still be the reported foreground on some hosts, in its ancestors. `not_found` means a dead seat. Any other read failure stops deploy with nothing acked, so a second captain is never seated on a guess. After creating the window the seat waits, bounded, for the block to report pi, retries that wait once, then fails naming block, window and what the block still runs, and never opens a second window. A failure part way leaves the record unacknowledged and the intent reserved, so a later press finishes the same deployment. The seat's own session file is recorded on the intent, so a later deploy or attach adopts it.

**For agents.** Keep the ack last and never treat an unreadable liveness answer as a dead seat.

**Where.** `go/mission/cmd/mission/deploy.go`, `go/mission/cmd/mission/deploy_test.go`, `go/mission/cmd/mission/seat.go`, `go/mission/cmd/mission/seat_rex.go`

#### Reserve launch intents once and release them only by their owner

**Context.** The captain attaches with the id the record holds, and a live owner must never be taken over.

**Decision.** A reserved intent stays until the captain attaches. `release` never frees a recorded session or session file, and never an intent the call did not reserve. The ack token is derived from the plan, marks the seats as created, and is never written as the intent. A second ack writes nothing and says so.

**For agents.** Do not write the ack token as the launch intent.

**Where.** `go/mission/cmd/mission/runtime.go`, `go/mission/internal/domain/mission/model.go`

#### Request a desk launch through one file per handle that a Pi session claims

**Context.** The desk cannot start a mission. A mission starts inside Pi through the extension's start action, which reserves the launch, opens the worktree and spawns the worker. One press must never start two workers.

**Decision.** The desk writes one `pending` file per handle. One Pi session claims it by rewriting it `claimed`, then `started` or `failed`, so a second claim reads `claimed` and loses. A live request is never rewritten, so a second press launches nothing. Owner fields address the seat: the addressed Rex session claims first, an unaddressed request next, and a dead address inside the same checkout family last. A desk without Rex identity records only its checkout family, so another repository's session cannot adopt it. Only repo and checkout-family sessions claim; workers never launch, and a busy turn waits. A captain that owns a mission still serves its workspace's requests. A torn file is not a request. The JSON field names are a wire format, and the state dir mirrors the extension cache dir.

**For agents.** Keep `start()` the only launch path and keep the JSON names stable.

**Where.** `go/mission/cmd/mission/launch.go`, `go/mission/cmd/mission/ui.go`, `pi/.pi/agent/extensions/missions/core.mjs`

#### Make attach replayable

**Context.** A crash can interrupt attach.

**Decision.** The extension persists the attach hint before it claims. Replaying an attach then returns the existing attempt and never a second writer.

**For agents.** Save the hint first, then claim.

**Where.** `go/mission/cmd/mission/runtime.go`, `pi/.pi/agent/extensions/missions/core.mjs`

#### Identify the commander by its window label

**Context.** Role detection gates the ask drain and nothing else. A captain window beside the commander must not be mistaken for it.

**Decision.** A session is the commander when its own Rex block sits in the window labeled `commander` of its own Rex session. The answer is cached and re-resolved about once a minute. A session with no block, or a Rex that cannot answer, is not the commander, and that is never an error.

**For agents.** Nothing else may depend on the role answer.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`

#### Focus a seat by block id and ask Rex for its session

**Context.** Rex moves blocks between windows and windows between sessions while they run, and sets only `REX_BLOCK` in a pane.

**Decision.** `open` focuses the block, not the recorded window, and resolves its session through Rex `target.resolve`. A recorded or `REX_SESSION` session is the fallback only for a seat whose block is gone.

**Where.** `go/mission/cmd/mission/open.go`

#### Restart with the full brief when no session file was written

**Context.** A harness writes its session file only after its first reply, so a run stopped earlier has nothing to resume.

**Decision.** `sessionWritten` is false for such a run, and the next run starts fresh with the full brief. A run without a known file is taken at its word.

**Where.** `go/mission/cmd/mission/runner.go`

#### Squash checked step branches in the mission worktree

**Decision.** An implementation step cuts its own branch from the current mission tip in the existing worktree. Completion without a checkpoint, or acceptance after one, squashes the checked commit onto that tip. The CLI stores the briefing and generated check results in the vault and binds the complete briefing and step commit to the check evidence. Retry resets only the unmerged step branch to its recorded base and gives a fresh attempt the retry note without editing the mission brief.

**Where.** `go/mission/cmd/mission/step_branch.go`, `go/mission/cmd/mission/briefing.go`, `go/mission/cmd/mission/retry.go`

#### Restart stuck troopers from the captain's wrapper tick

**Context.** A trooper can stop beating (stale, two minutes, `liveWindow`) or beat without ledger progress (quiet, three times `update_every`). Retry refuses a live claim, a quiet trooper's wrapper keeps the heartbeat fresh, and the bus can be down or not yet know the commander.

**Decision.** Only the captain's wrapper watches, once per heartbeat tick, and only runs on its own machine; troopers' wrappers never watch and nothing watches the captain (#700). A pure `stuckRuns` reads the record, local beats, the time and the posted keys. It returns actions for stuck runs and the posts still owed for outcomes the ledger already holds. The watcher acts first through S04: retry with attempts left, otherwise fail with a generated briefing, which ends the sortie. Under the ledger lock, retry and fail re-check that the same attempt is still stuck, and retry validates before it ends anything. The watcher never signals a process: a live trooper gets a `run-stop-for-retry` event, its own wrapper ends the child it started, and the retry continues on a later tick once the PID and its group are gone; a process that cannot be inspected counts as alive. A retried attempt starts its harness through a gate: under the lock the wrapper reserves the PID, and only one wrapper may reserve or start an attempt. The `process-start` event is written after the exec succeeds, and only then is `retried` owed. A reset or launch failure keeps the claim, and a retried attempt that has not started is launched again after two minutes on the same attempt. Quiet counts every progress, hook and update time. Posts follow from the ledger on every tick: `stuck`, `retried` and `stuck-exhausted` mentioning `@commander`, as the CLI's bus identity (`$USER/captain-<slug>`) with fixed idempotency keys, and one failing post does not block the others. A relieved captain's wrapper ends its captain at once, then keeps retrying owed posts for at most two minutes; whatever is left is posted by the captain of the next sortie or reopen. The bus is the incident record, and an unknown commander leaves the escalation owed, not sent.

**For agents.** Keep channel, labels and keys identical to ledger-to-bus. Only the wrapper that started a process signals it.

**Where.** `go/mission/cmd/mission/watcher.go`, `go/mission/cmd/mission/sortie.go`, `go/mission/cmd/mission/retry.go`, `go/mission/cmd/mission/retry_process.go`, `go/mission/cmd/mission/runner.go`

### Roles, briefs and reports

#### Keep general decisions at mission scope and bind acceptance to checked evidence

**Decision.** `list` shows unfinished missions before recent results; `steps` stays the crew board. `define` freezes merged and running steps. `accept` records a general decision against the checked evidence without running checks. `cancel` preserves succeeded missions. Every CLI entry resolves `--as`, then `MISSION_ACTOR`, against the lifecycle roles; unknown profiles fail before storage or host effects. The Go desk is removed; demo and temporary plan/deploy/launch remain.

**Where.** `go/mission/cmd/mission/general.go`, `go/mission/cmd/mission/steps.go`, `go/mission/cmd/mission/review.go`

The driver steers, workers and judges do step work, and the captain gets one brief. Questions, owner decisions and trooper reports flow through durable files and attestations.

#### Keep one copy of the captain brief and a fixed tool allowlist

**Context.** A captain holds the claim and never edits files. The profile is the contract, and the allowlist makes a launched captain obey it instead of inheriting every default tool. Two copies of a list drift on the first edit.

**Decision.** `captainBrief` is the only copy of the launch prompt, and the duties are edited there or nowhere. It names the attach token first (the plan's ack, or the reserved intent, so the id the captain reads is the id the record holds), and `captainPrompt` renders it for one launch id. It splits work: the captain keeps the claim and keeps its hands off files, a trooper does each step and another judges it, and the captain answers the commander. The captain runs its mandate without asking, sends its whole briefing in one ask when blocked, and writes no mission definition except a step and its checks. Troopers are dispatched through the shared subagent launcher with no session override. `captainLoadout` is `mission,subagent,subagent_message,read,tool_search,ask_user_question`, with no edit, write or bash. `ask_user_question` stays because a question nobody answers is still safe once written to the record. A test keeps the `mission-captain` profile and the loadout equal.

**For agents.** Edit the brief and the tool list only in `plan.go`, and update the profile with it.

**Where.** `go/mission/cmd/mission/plan.go`, `go/mission/cmd/mission/plan_test.go`

#### Let the driver steer; workers and judges do step work; ownership arms autonomy

**Context.** A compacted history must still read as a driver. A refused attach must never arm continuation.

**Decision.** A launched seat, which sends the captain brief and runs the captain allowlist, is a captain/driver that attaches first. A session that attaches without a launch intent is a trooper. The driver holds the claim and performs no step work: one work subagent executes each step, one judge decides it, and the driver is the single place the human visits for status. Autonomy (continuing eligible steps) follows owning the binding, not how the session arrived; a read-only attach, where another session owns the binding, never arms. Starting a mission authorizes its eligible steps, attaching an existing session does not start extra ones, and a finished or human-held mission never asks for another step. The whole driver contract rides the attach once per attempt, and later turns keep the attempt line, the step brief and one line of driver stance.

**For agents.** Arm continuation only after a successful attach that this session owns.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

#### Keep the judge subagent independent and read-only

**Context.** Verification must be independent of the work subagent.

**Decision.** The judge works on the artifact, not on code. It reads the result, runs the CLI check itself and records the verdict with reasons in the attempt's existing progress fields.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`

#### Send captain questions as durable ask files drained by the commander

**Context.** A captain holds no credential and a pane is not durable. A question must survive an absent commander or a restart, and a busy commander must not hide one.

**Decision.** `mission ask` writes one JSON file per question under the mission's asks dir, needing no token and no lock. The name starts with a fixed-width UTC stamp (and the sort stays explicit), so questions arrive oldest first. A closed mission refuses asks. The commander's own session drains them only when idle, delivers consecutive asks from one handle as one message, and records delivery in each ask's file, so a restart delivers once. A send that throws leaves the asks undelivered and retries. The pending count reads the dir alone, and the panel row shows how many wait. The captain brief teaches the durable ask first, then the menu. Files stay on disk when no commander session exists.

**Rejected.** Asking only through a pane menu.

**For agents.** Do not make delivery depend on the commander being present, and do not drain from a captain or trooper pane.

**Where.** `go/mission/cmd/mission/ask.go`, `go/mission/cmd/mission/ask_test.go`, `go/mission/cmd/mission/cmd_ask.go`, `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`, `pi/.pi/agent/extensions/missions/missions.test.mjs`, `pi/.pi/agent/extensions/missions/panel.mjs`

#### Treat owner decisions as human attestations pinned by review id and evidence hash

**Context.** A checkpoint decision is a human attestation.

**Decision.** `pendingReview` exposes exactly three keys and keeps the evidence hash internal. The review id and evidence hash pin the reviewed work; revision is only a legacy conflict check. `decide` is idempotent on a repeat. `reopen` rebinds a pending review to the current artifact and reruns the required checks before the owner decides. The actor is Git's configured user, then the login name; an empty result is a decision requirement, never a silent default. In the panel, one key makes one CLI call with no revision, and the CLI resolves the target from the pending review and the actor from git.

**For agents.** Do not default the actor or send a revision from the panel.

**Where.** `go/mission/cmd/mission/review.go`, `pi/.pi/agent/extensions/missions/index.ts`, `pi/.pi/agent/extensions/missions/panel.mjs`

#### File one idempotent report per finished trooper; judges carry their session

**Context.** The operator records reports, so a trooper never holds a vault token. A resumed trooper must leave its final state, not the one it left behind. The CLI refuses judge progress with no session and refuses a reused ID with different content.

**Decision.** A progress call with an actor records one report per trooper, replaced by that trooper's later report. A judge (an actor whose trimmed, lowercased name starts with "judge", matched in the extension as in `isJudge`) must name its session, or the call is refused before any mutation. A judge also appends one judge event beside the verdict row; the verdict stays in that row only. The judge session is not compared with the attempt's own session. The actor joins the fingerprint only when present, so old calls keep their digest and a replay under a different judge session conflicts. Replays add nothing, and old records load unchanged. The extension turns each `subagent_result` into one report: a per-completion ID (a replay reuses it, a resumed run ending differently gets a new one), named from `details.name` (an unnamed completion reports nothing), with status `ready` only for clean completion, `needs-input` for a stall and `blocked` for every death. It strips the presentation paragraphs so the trooper's own line is recorded. A judge report with no session never enters the outbox and is surfaced once.

**For agents.** Keep the judge test identical in Go and the extension, or a refusal wedges the captain.

**Where.** `go/mission/cmd/mission/attempt.go`, `go/mission/cmd/mission/runtime_test.go`, `go/mission/internal/domain/mission/model.go`, `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`

#### Pick the newest report by stamp, with unparseable stamps oldest

**Context.** Reports are keyed by trooper name and replaced in place, so list order is insertion order, not time order.

**Decision.** `newestReport` reads the same attempt as the Troopers tab (active first, else newest with reports) and picks the report with the latest `At`. A stamp that will not parse sorts oldest, so a broken clock never promotes itself. An exact tie goes to the later list slot.

**Where.** `go/mission/cmd/mission/ui.go`

#### Drop permanent CLI refusals from the outbox and set aside repeat failures

**Context.** On 2026-11-05 one undeliverable hook wedged a live outbox. Every tool call flushes the queue, so an item at the head that can never land blocks every later event. The CLI's `usage` refusal wedged a live captain.

**Decision.** An item the CLI refuses with a permanent code is dropped: a different aspect already held for that ID, the attempt gone, ended or no longer the owner, or the handle vanished. Match on the CLI's own error codes, never on a substring. Any other failure retries `OUTBOX_FAILURE_LIMIT` times, then the item is set aside and the next tool result carries one line about it. The flushing tool call still succeeds.

**For agents.** Keep the permanent-code list in step with the CLI's `Problem("code"` calls, and never let one item block the queue.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/missions.test.mjs`

### Checks and evidence

The core runs checks and the checker owns machine facts. Checks run outside the vault lock under shared limits, and uncertain inputs yield inconclusive results.

#### Let the core own the check run and the checker own machine facts

**Context.** Verdicts about a process are facts about this host, while policy belongs to the core. Tests install a fake checker.

**Decision.** The core freezes one snapshot, runs checks in declared order, records each verdict and freezes again, so a passed check whose input moved becomes inconclusive. A required check that did not pass stops every check after it. Pure presets are judged in the core; `go-test` and `cmd:` go to the adapter, and `CmdCheckPrefix` marks a name that is data. The definition hash and the evidence hashes gate reuse: an edited step invalidates a run, and the last run still proves its step only if it passed everything the step declares and the input and each evidence file still hash to the recorded digests.

**For agents.** Keep verdict policy in the core and process facts in the adapter.

**Where.** `go/mission/internal/domain/mission/checker.go`, `go/mission/internal/domain/mission/policy.go`, `go/mission/cmd/mission/checks.go`

#### Make an unfingerprintable input inconclusive, not a failed run

**Context.** A failed fingerprint should stop only the check that needs the checkout.

**Decision.** The checker reports an input it cannot fingerprint on the snapshot (`RepoErr`, or `ArtifactErr`), and only the check that needs it turns inconclusive.

**For agents.** Never return an error from Fingerprint for an unreadable checkout.

**Where.** `go/mission/cmd/mission/checks.go`, `go/mission/internal/adapters/checks/checks.go`

#### Run check processes without the vault lock

**Context.** Other missions must keep progressing while checks run.

**Decision.** Worker verification and review `reopen` run their check processes without holding the vault lock.

**For agents.** Do not wrap a check run in a vault transaction.

**Where.** `go/mission/cmd/mission/verify.go`, `go/mission/cmd/mission/review.go`

#### Run `go-test` and `cmd:` checks under shared limits

**Context.** A stow symlink outside the module must not block a check. `io.Copy` prefers a `ReaderFrom` destination over `Write`, so an embedded `bytes.Buffer` would bypass the output cap.

**Decision.** Both presets run through one `runGrouped` path: two-minute deadline, a 1 MiB output tail and process-group kill. The capped output keeps its buffer as a field, not an embedded `bytes.Buffer`. `go-test` fingerprints and runs scoped to the one Go module root. A `cmd:` check binds to the same repository fingerprint, so a checkout change invalidates its evidence, but only `go-test` owns `RepoErr`.

**For agents.** Do not embed `bytes.Buffer` in the capped writer or route a preset around `runGrouped`.

**Where.** `go/mission/internal/adapters/checks/checks.go`

#### Derive a safe, unique evidence log name for each check

**Context.** A `cmd:` name is free text and can hold spaces or slashes.

**Decision.** The name is sanitized into one safe log file name and never becomes a path or a missing directory. A name that sanitization changed carries a digest tail, so two commands never share a log.

**Where.** `go/mission/cmd/mission/verify.go`

### Chat message bus

The bus is a local SQLite store behind a port with a conformance suite. Messages use rising ids, threads, cursors and one inbox entry each.

#### Keep the chat bus in its own local SQLite file via pure-Go modernc sqlite

**Context.** The CLI must still build with `CGO_ENABLED=0`. A lock upgrade mid-transaction can fail with `SQLITE_BUSY`. `data_version` is comparable only on one connection.

**Decision.** The bus lives in one local SQLite file (`$MISSION_BUS`, else `~/.local/state/mission/bus.db`) and never in the vault; chat never opens the mission vault. Open uses WAL mode and a busy timeout, and writers take the lock at BEGIN (immediate txlock). Several handles and processes may share the file. Migrations are forward-only: never edit a shipped entry, append one. A store from a newer build is refused, not downgraded. `Wait` polls `data_version` on a reserved connection, which also puts writes on another connection, and samples the version before the head so a concurrent commit cannot be lost. Times use a fixed-width layout so they sort as text, and the idempotency tuple uses separators because a valid channel cannot hold NUL.

**Rejected.** A CGO SQLite driver. Storing chat in the mission vault.

**Where.** `go/mission/cmd/mission/main.go`, `go/mission/internal/adapters/sqlitebus/schema.go`, `go/mission/internal/adapters/sqlitebus/store.go`, `go/mission/internal/adapters/sqlitebus/store_test.go`

#### Define the message bus as a port with a conformance suite

**Context.** The shape follows Vercel board, so an external board adapter should be another `Store`, not a rewrite. There is no actor registration step; actors appear by posting.

**Decision.** `bus.Store` names domain types only, and storage stays inside the adapter. Every adapter runs `bustest`, so a later adapter proves itself against the same contract. Bus options are scoped to their verbs and do not change the options existing mission commands accept. Channels list in path order, and an unknown channel is created by a post.

**Where.** `go/mission/internal/ports/bus/bus.go`, `go/mission/internal/ports/bus/bustest/bustest.go`, `go/mission/internal/platform/args.go`

#### Address messages by rising ids, one-level threads and exclusive cursors

**Context.** Cursors must stay valid when ids have gaps.

**Decision.** Message ids only increase and may gap: advance a cursor with `>`, never expect `ID+1`. Threads are one level deep (`Re` is the root id, 0 for a root), and a post in a thread inherits the root's channel. `ReplyTo` only quotes and never selects a thread or channel. `After` and `Before` are exclusive; with `Before` and no `After` the newest `Limit` before the cursor return, else the oldest `Limit` after `After`, always ascending. A repeated (author, idempotency key) returns the original post if channel, root and text match, else `IdempotencyConflict`; keys are per author.

**Where.** `go/mission/internal/ports/bus/bus.go`

#### Resolve mentions in the caller; the store never parses text

**Context.** Callers should reject an unresolvable mention before the post reaches the store.

**Decision.** `Store.Post` takes resolved actor ids only. `ResolveMentions` returns distinct, seen actor ids in order of first mention, ignores markdown code spans and fenced blocks, and for an unknown token reports the closest seen ids. `@name` means the author's own profile `user/name` when that actor is known, else the bare user, so `@ana` reaches the human ana. `@user/profile` is already qualified. Trailing punctuation ends a sentence, not a name (`@alpha-` is alpha).

**Where.** `go/mission/internal/ports/bus/bus.go`, `go/mission/internal/ports/bus/mentions.go`

#### Fan out one inbox entry per message with the strongest reason

**Context.** An actor holds at most one inbox entry per message.

**Decision.** Fan-out goes strongest reason first and a weaker reason never replaces it. Posting in a thread follows it, so replies reach every participant.

**Where.** `go/mission/internal/ports/bus/bus.go`, `go/mission/internal/adapters/sqlitebus/store.go`

#### Treat reserved labels and private channels as conventions, not access control

**Context.** The bus has no authorization layer.

**Decision.** `mission.*` labels are reserved to the CLI: a post may carry them only when `PostInput.Reserved` is set, which only the mission CLI sets. `Reserved` is not stored and authorizes nothing. `Private` only hides a channel from default listings, applies only when a post creates the channel, and anyone can read or post to a known path.

**For agents.** Do not rely on `Private` or `Reserved` as a security boundary.

**Where.** `go/mission/internal/ports/bus/bus.go`

#### Advance `read --mark` only through messages actually shown

**Context.** Thread reads were marking newer roots of the same channel (found in review).

**Decision.** `markShown` advances each channel's position only through the messages the read showed, stopping before the first message of that channel it did not show. Filtered, paged and threaded reads therefore never mark hidden messages.

**Where.** `go/mission/cmd/mission/bus_cli_test.go`, `go/mission/cmd/mission/cmd_bus.go`

#### Keep bus help, README and skill docs in step with the CLI

**Context.** Three documents describe the same bus commands.

**Decision.** A test requires every documented `mission CMD ... --flag` to pass the CLI's per-command option check, and the README to name every option and command form the help names.

**Where.** `go/mission/cmd/mission/bus_docs_test.go`

### Mission desk UI

The desk runs in its own Rex block as a Pi panel. Decisions cover completion events, list filters, rendering and preview state.

#### Run the mission desk in its own Rex block

**Context.** The Go desk owns its terminal.

**Decision.** `/missions` opens the desk in a pane of its own. Outside Rex there is no block to host it, so the command reports that and draws no picker.

**Where.** `pi/.pi/agent/extensions/missions/core.mjs`, `pi/.pi/agent/extensions/missions/index.ts`

#### Read completion at `agent_settled`, not `agent_end`

**Context.** `agent_end` can be followed by automatic retry, compaction or steered input.

**Decision.** Pi 1.5's final settlement boundary is the completion authority.

**Where.** `pi/.pi/agent/extensions/missions/index.ts`

#### Carry `structuredContent` along when patching a tool result

**Context.** Content and structured content must stay in step.

**Decision.** A notice is appended to the content, and the structured content is carried over.

**Where.** `pi/.pi/agent/extensions/missions/index.ts`

#### Import `pi-tui` only when a panel opens

**Context.** The extension factory must load where Pi's own modules are absent. The CI suite resolves only `jiti` and `typebox`.

**Decision.** `pi-tui` is imported dynamically inside the panel.

**Where.** `pi/.pi/agent/extensions/missions/index.ts`

#### Limit the desk list to five state filters with no ALL tab

**Context.** No caller may widen the list by accident.

**Decision.** The lane is ACTIVE, YOURS, READY, FAILED, DONE, in the order the desk opens and cycles. The first entry is the opening filter, so a desk left alone shows moving work. Every entry narrows the list and DONE is one key away at the end of the cycle. An out-of-range index falls back to the first entry.

**Where.** `go/mission/cmd/mission/ui.go`

#### Join desk rows and resize huh forms on every resize

**Context.** A trim eats the leading indent of an unselected first row, so the title jumps a column left. Huh keeps its first window size, and the snapshot path does not run Bubble Tea's event loop.

**Decision.** Rows are joined, never trimmed, and the selection marker is two columns wide. The form gets the current panel width and height on every resize, and `WindowSize` gives Huh's viewport a height.

**Where.** `go/mission/cmd/mission/ui.go`

#### Keep Pi mission preview state outside the checkout

**Context.** Pi writes auth and session files into its agent directory.

**Decision.** `scripts/pi-missions` keeps them in a per-checkout directory under XDG state. The Git checkout and the user's normal credentials and configuration stay untouched.

**Where.** `scripts/pi-missions`

## Editor, terminal and shell

This area configures Neovim (LazyVim), tmux, Ghostty and the Rex terminal workspace, plus the helpers that submit PRs and push notifications. Terminal layers share one clipboard and TERM contract. Neovim config patches or replaces upstream defaults in one place, per language and per plugin. Rex keeps tools as floating layers and blocks that stay in place. Many decisions fail closed or refuse silent state changes.

### Terminal and clipboard

Terminal type, tmux prefix, OSC 52 clipboard and bracketed paste work together across Ghostty, tmux, zsh and Neovim. Each decision keeps one layer from swallowing or rewriting what another layer sends.

#### Keep TERM coherent across Ghostty, tmux and zsh

**Context.** `xterm-ghostty` leaked into tmux panes and SSH and broke RGB and clipboard (the #21 class).

**Decision.** tmux uses `tmux-256color` for programs inside it, with `terminal-overrides` carrying RGB for each outer TERM, including the exact name the shipped terminfo defines. Ghostty's TERM is the default `xterm-ghostty` or that value set explicitly. zsh never forces `xterm-ghostty`. It pins a safe TERM outside tmux and rex, and leaves TERM alone inside panes, where tmux sets `tmux-256color` and rex sets `xterm-rex`.

**For agents.** Never export TERM from `.zshrc` when `$TMUX` or a rex pane is set, and never set Ghostty's TERM to anything but the terminfo name.

**Where.** `tmux/.tmux.conf`, `zsh/.zshrc`, `scripts/test-tmux.sh`, `scripts/test-zsh.sh`

#### Leave C-b unbound in tmux and pin its OSC 52 and environment settings

**Context.** Deleting `unbind C-b` re-captures C-b as a second prefix and swallows it from pane programs. tmux 3.4 ships a builtin `xterm*:clipboard` composite entry, so a substring check cannot see a deleted line of ours.

**Decision.** `.tmux.conf` keeps `unbind C-b` so C-b reaches programs in the pane. It keeps the exact bare `xterm*:clipboard` entry in `terminal-features`, which covers Ghostty, Blink and plain ssh. `update-environment` keeps the SSH and TERM variables so OSC 52 and agent forwarding stay correct after reattach.

**For agents.** Keep all three settings. The tests check C-b is unbound in the parsed prefix table and match the clipboard entry exactly.

**Where.** `tmux/.tmux.conf`, `scripts/test-tmux.sh`

#### Allow OSC 52 clipboard end to end

**Context.** If any hop blocks it, tmux's OSC 52 clipboard path is dead on arrival. A remote attach can also reach pi without SSH variables.

**Decision.** Ghostty allows clipboard read and write. zsh provides an `osc52-copy` function. Pi copies the same way after its local clipboard write, enabled by `PI_CLIPBOARD_OSC52` from the profile.

**For agents.** Do not restrict Ghostty's clipboard read or write, and keep the `PI_CLIPBOARD_OSC52` variable.

**Where.** `zsh/.zshrc`, `scripts/test-ghostty.sh`

#### Copy from Neovim with OSC 52 when remote, in tmux, or tool-less

**Context.** Terminals such as Blink (ssh or mosh from iPad, iPhone or Mac) need device-clipboard yanks. A long-lived pane's environment goes stale after a mosh attach, and `wl-copy` on a desktop host then loses the provider race. OSC 52 paste causes response timeouts.

**Decision.** Copy uses OSC 52 in this order: always inside tmux, since tmux forwards to the attached client; then when `SSH_TTY` or `SSH_CONNECTION` is set; then when the host has no local clipboard tool. Paste reads the local unnamed register.

**For agents.** Keep tmux first in the gate and do not make paste use OSC 52.

**Where.** `nvim/.config/nvim/lua/config/options.lua`

#### Wrap pastes into Neovim terminals only when the program enabled bracketed paste

**Context.** Without markers, a nested vim reads pasted newlines as `j`. Unsolicited markers echo as a literal `~` because the PTY echoes the escape byte. Inside `:term`, Neovim throttles PTY writes, and a torn marker can leak a `~` into zsh when the gap exceeds ZLE's KEYTIMEOUT.

**Decision.** The paste override tracks `\27[?2004h` and `\27[?2004l` in job output and wraps a paste only while the inner program has enabled bracketed paste. `.zshrc` turns off ZLE bracketed paste when `$NVIM` is set, so the override sends pastes raw to the shell. The trade-off is that multi-line pastes into that shell run line by line.

**For agents.** Do not wrap pastes unconditionally, and keep the `zle_bracketed_paste` unset tied to `$NVIM`.

**Where.** `nvim/.config/nvim/lua/config/options.lua`, `zsh/.zshrc`

### Neovim core setup

Startup, plugin-spec and editing defaults for Neovim on top of LazyVim. Decisions replace or dedupe LazyVim defaults in one place so config fragments do not conflict.

#### Declare indent per filetype in one file

**Context.** A LazyVim upgrade or a dropped `.clang-format` could silently break editor and formatter agreement.

**Decision.** `config/indent.lua` sets each language's community-canonical indent. Filetypes not listed keep LazyVim's default. `smartindent`, `autoindent` and `shiftround` stay with LazyVim. No global `.clang-format` is imposed.

**For agents.** Add a filetype only when a stance is named, and do not re-set LazyVim's global indent options.

**Where.** `nvim/.config/nvim/lua/config/autocmds.lua`, `nvim/.config/nvim/lua/config/indent.lua`

#### Stop project roots at init.lua, build.gradle and .git

**Context.** Rooting rules_go sub-packages at BUILD.bazel fought the monorepo git root that gopls and ripgrep work better from.

**Decision.** There is no `BUILD.bazel` anchor, and detection stops at these roots only.

**For agents.** Do not re-add the BUILD.bazel pattern.

**Where.** `nvim/.config/nvim/lua/plugins/project.lua`

#### Put Mason's bin on PATH at startup

**Context.** Mason is lazy-loaded, so its own PATH prepend happens only after a file opens. Before that `:checkhealth` cannot find tools such as tree-sitter and clang-format.

**Decision.** `options.lua` prepends Mason's bin to `vim.env.PATH`.

**For agents.** Keep it in options, not in a lazy-loaded plugin.

**Where.** `nvim/.config/nvim/lua/config/options.lua`

#### Disable luarocks in lazy.nvim

**Context.** No plugin uses luarocks, and `checkhealth lazy` would try to install hererocks (Lua 5.1) on every machine.

**Decision.** `rocks.enabled = false`, pinned by the shape sweep.

**For agents.** Re-enable only if a plugin needs rocks.

**Where.** `nvim/.config/nvim/lua/config/lazy.lua`

#### Reload Neovim buffers on outside changes with explicit checks

**Context.** `autoread` alone never fires, so a pane left open keeps stale text. Reloading during some states corrupts the user's work.

**Decision.** The config compares file mtimes in nanoseconds (whole seconds miss two writes in one second) on FocusGained, BufEnter, CursorHoldI, TermLeave and after a write. A buffer with local edits is never reloaded. Cmdwin, a running insert and a replayed macro are left alone, because a reload would hide the cmdwin, split the undo block or run the macro on the wrong buffer. Idle insert refreshes only other windows. A deleted or moved file keeps its text and stops being watched until a write recreates it. A reload keeps cursor, view, alternate file and jumplist, and drops undo history and folds.

**For agents.** Never reload the buffer being inserted into, and never reload over local edits.

**Where.** `nvim/.config/nvim/lua/config/autocmds.lua`

#### Dedupe treesitter ensure_installed across spec fragments

**Context.** Table opts deep-extend and overwrite lists, then function opts extend them, so listing tsx or typescript in both places duplicated them.

**Decision.** The table fragment omits tsx and typescript, since the function opts add them. Other plugins that add parsers, such as `c.lua`, use the function form.

**For agents.** Do not list those parsers in the table.

**Where.** `nvim/.config/nvim/lua/plugins/treesitter.lua`, `nvim/.config/nvim/tests/ci/ui_shape_spec.lua`

#### Give blink.cmp the only signature help and no git source

**Context.** noice and blink.cmp both auto-trigger on LSP trigger characters and would stack duplicate floats. `blink.cmp.sources.git` is not a module, and a phantom source broke `:checkhealth blink.cmp`. Markdown is prose.

**Decision.** noice's signature help is disabled (and its `<C-b>` map deleted, for the scroll conflict), so blink.cmp provides the sole signature popup. blink shows no suggestion popup in markdown (cmdline completion still works) and has no `git` provider.

**For agents.** Do not re-enable noice signature help or add a `git` source.

**Where.** `nvim/.config/nvim/lua/plugins/noice.lua`, `nvim/.config/nvim/lua/plugins/blink-cmp.lua`

#### Keep format_on_save out of our conform opts

**Context.** LazyVim's handler owns format-on-save, and a stray key silently changes its behaviour.

**Decision.** Our conform opts never set `format_on_save`.

**For agents.** Do not add the key.

**Where.** `nvim/.config/nvim/lua/plugins/conform.lua`, `nvim/.config/nvim/tests/ci/plugin_configs_spec.lua`

#### Keep Copilot disabled

**Context.** Copilot is unwanted here, and a stray Mason package must not bring it back.

**Decision.** `opts.servers.copilot.enabled = false`.

**For agents.** Leave it disabled even if Mason installs the package.

**Where.** `nvim/.config/nvim/lua/plugins/lsp.lua`

#### Replace LazyVim's yank highlight on Neovim 0.13 dev

**Context.** On 0.13.0-dev builds `vim.hl` exists without `hl_op`, so each yank raised "attempt to call field 'hl_op' (a nil value)". `vim.hl.on_yank` is present.

**Decision.** The config deletes the `lazyvim_highlight_yank` augroup, under `pcall` so it stays inert if that default is gone, and registers a handler chosen by API detection.

**For agents.** Remove this once LazyVim handles the build.

**Where.** `nvim/.config/nvim/lua/config/autocmds.lua`

#### Hook workspace snapshots on PersistenceSavePre

**Context.** persistence.nvim (>= b20b2a7) no longer calls `opts.pre_save`.

**Decision.** The snapshot runs from an autocmd on `User PersistenceSavePre`.

**For agents.** Do not use `opts.pre_save`.

**Where.** `nvim/.config/nvim/lua/plugins/persistence.lua`

#### Run Neovim headless specs against the worktree config and require a PASS marker

**Context.** nvim exits 0 even when a `luafile` chunk errors. A linked `~/.config/nvim` can mask regressions (the #238 false-green class). `after/` is not on the runtimepath under `-u NONE`, and `os.date` cannot switch time zones within a process.

**Decision.** Every spec runs `nvim --headless -u NONE` with `NVIM_TEST_CONFIG_ROOT` pointing at the worktree. Scripts use neutral temp XDG dirs, pin `stdpath("config")` where a query file is read, and stub external processes. The harness puts `<config>/after` on the runtimepath and fakes an installed lazy.nvim so the bootstrap clone never runs. Failures call `os.exit(1)`, and scripts require the PASS marker (squeezing whitespace) and treat any FAIL line as failure. `obsidian_spec` runs twice (DST and UTC). The shape sweep also pins `rocks.enabled == false`, one insert-mode map, markdown `tw=99`, colorcolumn 100 and no soft wrap.

**For agents.** Never accept exit code 0 as a pass, and never resolve the config through a link.

**Where.** `nvim/.config/nvim/tests/ci/harness.lua`, `nvim/.config/nvim/tests/ci/ui_shape_spec.lua`, `scripts/test-nvim-ask.sh`, `scripts/test-nvim-autoread.sh`, `scripts/test-nvim-dap.sh`, `scripts/test-nvim-headless.sh`, `scripts/test-nvim-markdown.sh`, `scripts/test-nvim-octo.sh`, `scripts/test-nvim-plugin-configs.sh`, `scripts/test-nvim-ui-shape.sh`

### Language servers and tests

Per-language LSP, lint and test-runner setup for Go, Python, Java, Groovy and C/C++. Each language gets one root, one test path and one diagnostics source.

#### Root gopls at the nearest go.mod and keep GOPACKAGESDRIVER off by default

**Context.** nvim-lspconfig prefers `go.work`, and Modal's `go.work` sits at `~/modal` while the module is in `~/modal/go`, so gopls misses sibling files. Plain `go list` is much faster than the Bazel driver, and manual proto regeneration is accepted as the cost. Lazy reloads, LspRestart and LazyVim merges can wipe `vim.lsp.config`, and `tbl_deep_extend` replaces lists.

**Decision.** The nearest `go.mod` wins over `go.work`. `GOPACKAGESDRIVER` unset, empty or `off` injects nothing, `auto` discovers the Bazel driver, and an explicit path is mirrored into `settings.gopls.env`. An existing non-empty setting is never overwritten. A guarded post-merge hook re-applies the `before_init` wrapper and the rules_go `directoryFilters` after any wipe, and a second call is a no-op. The launcher script is a second guardrail: it refuses workspaces not named `modal` and goes through `bazelisk`, because `tools/bazel` called directly fails on an unbound `BAZEL_REAL`.

**Rejected.** Always using the Bazel driver, for speed.

**For agents.** Keep the wrapper idempotent and the directory filters duplicated by hand. Neotest does not inherit `auto` set for gopls, by design.

**Where.** `nvim/.config/nvim/lua/plugins/go.lua`, `nvim/.config/nvim/scripts/modal/gopackagesdriver.sh`

#### Tune neotest-golang for the Modal monorepo

**Context.** The adapter default `-race` is 2-10x slower and `-count=1` disables Go's PASS cache. The default root caches the first `go.work` or `go.mod` hit globally, so one Go file outside `~/modal/go/` scopes the summary and run-all to the whole workspace. In the Modal monorepo, `go list ./...` dominated single runs at 5-18 s (May 2026 profile). The default summary fans out across the Go, Python and Java adapters over the whole repo.

**Decision.** The inner loop drops `-race`, and `<leader>tR` runs a race pass. The adapter root is pinned to the nearest `go.mod`, applied from a `User LazyLoad` autocmd because a `config` callback hit "loop or previous error loading module". Single-file and single-test runs rewrite `./...` to `.` in `go list`, while directory runs keep `./...`. `<leader>tT` and the summary resolve from the buffer's nearest module root.

**For agents.** Keep the root override in the post-load event, and keep the scope-flag patch guarded against double load.

**Where.** `nvim/.config/nvim/lua/plugins/go.lua`

#### Keep golangci-lint out of live diagnostics

**Context.** Its `typecheck` prerequisite gives false "undefined" cascades on multi-module `go.work` workspaces, because it runs from one module root and cannot see siblings.

**Decision.** nvim-lint drops go. gopls covers in-editor type diagnostics, and golangci-lint stays installed through Mason for CLI and pre-commit use.

**For agents.** Do not re-add golangci-lint as a live diagnostic source.

**Where.** `nvim/.config/nvim/lua/plugins/go.lua`

#### Share the project's uv venv across Python tools

**Context.** Workspace `.pth` editable installs only resolve with the uv interpreter. `on_new_config` mutation did not reliably set `cmd` or `settings.python.pythonPath`. `vim.g.root_spec` is cwd.

**Decision.** The plugin searches upward from cwd at load time for `.venv/bin/{python,ruff}` and bakes the result into static `settings` and `cmd` for basedpyright and ruff LSP. dap-python is re-pointed on the first Python BufEnter, and conform uses the venv ruff and falls back to Mason ruff, so behaviour tracks the `pyproject` config. Switching projects needs a relaunch or `:LspRestart` after `:cd`.

**For agents.** Do not hardcode paths, and do not move the venv binding back into `on_new_config`.

**Where.** `nvim/.config/nvim/lua/plugins/python.lua`, `nvim/.config/nvim/lua/plugins/conform.lua`

#### Use basedpyright and suppress its own diagnostics

**Context.** Diagnostics come from other tools, and Mason must carry basedpyright, not pyright.

**Decision.** `vim.g.lazyvim_python_lsp` is `basedpyright`. Push diagnostics are suppressed, and pull diagnostics are disabled by clearing `diagnosticProvider` on init. Mason ensures basedpyright and not pyright.

**For agents.** Do not add pyright back to Mason or re-enable basedpyright diagnostics.

**Where.** `nvim/.config/nvim/lua/config/options.lua`, `nvim/.config/nvim/lua/plugins/python.lua`

#### Pin neotest-python to the workspace root

**Context.** The adapter's `build_spec` sets no cwd, so pytest inherits nvim's cwd and breaks cwd-relative fixture paths such as `alembic.ini`. The DAP strategy bakes `getcwd()` in the same way.

**Decision.** The live adapter's `build_spec` is wrapped from `init` once neotest has loaded, setting `spec.cwd` for the integrated runner and `spec.strategy.cwd` for DAP. This bypasses the fragile opts/config merge pipeline.

**For agents.** Set both cwd fields, and keep the wrap out of the opts merge.

**Where.** `nvim/.config/nvim/lua/plugins/python.lua`

#### Patch neotest-java's Path for the upstream Gradle bug

**Context.** In neotest-java v0.37.1, `gradle.get_build_dirname` returns a `Path` table where a string is annotated. `Path.new` then crashes on `raw_path:sub`, and `Path:append` crashes on table concatenation. Every Gradle test run aborts. Maven is unaffected.

**Decision.** `Path.new` and `Path:append` coerce table-shaped arguments to strings with `:to_string()`. A marker makes the patch idempotent, since `:Lazy reload` would otherwise stack wrappers. Drop the patch when upstream fixes it.

**For agents.** Both call sites need the patch, and a second config run must not add another wrapper layer.

**Where.** `nvim/.config/nvim/lua/plugins/java.lua`

#### Make neotest the only Java test path in jdtls

**Context.** LazyVim's `lang.java` registers an ungrouped `LspAttach` that binds `<leader>tT` and related keys to jdtls test functions. It would clobber ours by buffer-local last-write-wins. Reloads stack duplicate callbacks, and the oldest keymaps win. jdtls docs disagree on config key casing.

**Decision.** The `java-test` bundles are not loaded, only `java-debug-adapter` and the Spring Boot extensions. LazyVim's buffer-local jdtls test maps are unmapped after a `vim.schedule` defer, and tg/tT are re-set to neotest equivalents. The augroup uses `clear = true`. Both casings of the inlay-hint and code-lens keys are sent, because jdtls ignores unknown keys.

**For agents.** Keep the deferred unmap, or LazyVim's maps win.

**Where.** `nvim/.config/nvim/lua/plugins/jdtls.lua`

#### Ask clangd for CUDA support only where a toolkit can exist

**Context.** NVIDIA ships no CUDA toolkit for Apple Silicon, so CUDA-API symbols cannot resolve on the Mac, and clangd reports them as errors. Those errors are real signals.

**Decision.** The helper counts as full CUDA LSP only on Linux with a detected toolkit, and macOS is excluded even if a toolkit is present. It notifies once per session and points to the homelab toolkit. It does not silence diagnostics.

**For agents.** Do not hide the Mac CUDA errors.

**Where.** `nvim/.config/nvim/lua/helpers/cuda_lsp.lua`

#### Layer C/C++ config on LazyVim's clangd extra

**Context.** Lazy keeps only one `init` per merged plugin, so a C `init` would be clobbered by LazyVim, `go.lua` and `python.lua` (which is why the old CUDA `LspAttach` never fired). `<leader>c` is LazyVim's code prefix.

**Decision.** `c.lua` owns the clangd extra import and registers its autocmds at file scope, in an idempotent `c_lang` augroup. Buffer keymaps live under the free `<leader>C`. clang-format on save uses the nearest project `.clang-format` and falls back to LLVM, matching `clangd --fallback-style=llvm`. No global `.clang-format` is shipped, since a house style is left to each project. `ensure_installed` for the `c` parser uses the function form to extend and not replace. There is no second clang-tidy source, because clangd's `--clang-tidy` already runs and a second would double-report.

**For agents.** Do not move the autocmds into `init`, and do not add a global `.clang-format`.

**Where.** `nvim/.config/nvim/lua/plugins/c.lua`

#### Split Groovy and Gradle language servers

**Context.** Two servers on one buffer overlap.

**Decision.** `gradle_ls` owns Gradle projects, and `groovyls` declines (nil root) there. `groovyls` takes plain Groovy and Jenkinsfile contexts. It is registered only when its Mason jar exists on the host.

**For agents.** Do not let `groovyls` attach in Gradle projects.

**Where.** `nvim/.config/nvim/lua/plugins/build-files.lua`

### Debugging

DAP UI and debuggee setup. Decisions keep logs, environment and UI config out of the plugin defaults.

#### Configure dap-ui only through opts merging

**Context.** LazyVim's `extras.dap.core` already calls `dapui.setup`. A second call from our `config` trips E565, because dap-ui's cleanup runs `nvim_buf_delete` under textlock during Lazy's config phase.

**Decision.** We contribute dap-ui icons through `opts`, so `dapui.setup` runs once with our overrides folded in.

**For agents.** Never add a `config` function that calls `dapui.setup`.

**Where.** `nvim/.config/nvim/lua/plugins/dap.lua`

#### Tail Delve output from log files

**Context.** nvim-dap pipes the adapter's stdout and stderr to `~/.cache/nvim/dap-<type>-stdout.log` and `-stderr.log`. Delve forks the debuggee under those fds, so output is not sent as DAP `output` events and dap-ui's console stays empty.

**Decision.** `<leader>dl` tails those log files in a terminal. It works for binary launches and DAP test keymaps.

**For agents.** Do not rely on the dap-ui console for Delve sessions.

**Where.** `nvim/.config/nvim/lua/plugins/dap.lua`

#### Run Python debuggees under the dev-cluster environment without baking it in

**Context.** The debuggee needs the dev-cluster `MODAL_*` environment (S3 credentials, blobnet origin) but Neovim's own process must not hold it. `inv` changes directory to the repo root.

**Decision.** The DAP `python` field is a wrapper that re-execs the launcher under `inv cloud dev-cluster`. It pre-cds back to the cwd debugpy passed.

**For agents.** Do not export the dev-cluster variables into Neovim's environment.

**Where.** `nvim/.config/nvim/scripts/modal/dap-python-dev-cluster.sh`

### Markdown editing and viewing

Markdown width, concealment, list handling and diagram rendering. One in-process wrap owns width, and rendering aids work on concealed text.

#### Hard-wrap Markdown at 99 on save and turn soft wrap off

**Context.** A soft wrap only hides the tail of a table or diagram. LazyVim turns `wrap` and `spell` on for markdown. Link destinations take no visible columns, so counting them leaves blank space in wrapped lines.

**Decision.** A save hook reflows prose by rendered width (a link counts as a 2-cell icon plus its title, destination excluded), with `tw=99` and colorcolumn 100. It leaves frontmatter, headings, tables, HTML and fenced code alone and keeps hard breaks. Thematic breaks, setext underlines and empty list markers pass through unchanged, because folding a rule into prose or dropping `- ` deletes content. An autocmd registered after LazyVim's turns `wrap` off and leaves `spell` on. The markdown ftplugin owns wrap, width and the guide column, and vim-pencil stays out of the config.

**For agents.** The reflow must not touch rules, setext underlines or empty items, and the wrap-off autocmd must register after LazyVim's.

**Where.** `nvim/.config/nvim/after/ftplugin/markdown.lua`, `nvim/.config/nvim/lua/config/autocmds.lua`, `nvim/.config/nvim/lua/helpers/markdown_text.lua`, `nvim/.config/nvim/lua/helpers/markdown_wrap.lua`

#### Let only the in-process wrap own Markdown width

**Context.** Two tools would fight over line breaks, and a long link destination should never draw a lint warning.

**Decision.** Markdown leaves conform, and the buffer reflows in-process on save. Prettier runs with prose wrap preserve and formats everything else it can parse. markdownlint checks structure only, with MD013 off. A repository-level `.markdownlint.json` replaces the global block entirely, so vault notes mirror these rules in the vault's own `.markdownlint.json`.

**For agents.** Do not enable MD013 or a prettier prose wrap, and keep the vault markdownlint file in step with the global one.

**Where.** `nvim/.config/nvim/lua/plugins/conform.lua`, `nvim/.config/nvim/lua/plugins/mason.lua`, `nvim/.markdownlint-cli2.yaml`

#### Draw list and checkbox markers the Markdown grammar cannot see

**Context.** tree-sitter-markdown reads a dash-only line as a setext h2 underline (issue #202), so a fresh bullet shows its raw dash and an empty `- ` under text would render as an h2 bar. An empty checkbox has no task node, so the plugin would draw the bullet instead. An error inside the handler aborts the plugin's whole markdown render.

**Decision.** A handler inside render-markdown's markdown handler draws the bullet glyph for dash-only lines and hides spaces after a parsed empty marker, so the `trail` listchar draws no dot. It skips rows the grammar covers and checkbox rows. Setext headings stay raw (atx keeps its look). The `[ ]`, `[x]` and `[X]` custom tokens send empty boxes through the plugin's checkbox renderer, with `checkbox.bullet` left at its default. The handler's extra glyphs are best effort, with errors swallowed.

**For agents.** The handler must never draw a second marker on checkbox rows or raise an error.

**Where.** `nvim/.config/nvim/lua/helpers/markdown_markers.lua`, `nvim/.config/nvim/lua/plugins/markdown.lua`

#### Step h/l/w/b/e over concealed cells in Markdown

**Context.** With `conceallevel` 2 or more, concealed bytes draw zero-width cells, so a native motion can leave the cursor on an invisible cell. Only an empty replacement is zero-width. A conceal with an icon still takes a cell.

**Decision.** The motions run natively, then keep stepping in the same direction while the landing byte is concealed. They read the highlighter's conceal query only while the highlighter runs, plus conceal extmarks, with a full parse for injected trees (the first time). They are normal mode only and stay out of the redo buffer. With conceal off, every motion is native.

**For agents.** Do not add a second Markdown parser, and keep operator-pending and visual motions native.

**Where.** `nvim/.config/nvim/lua/helpers/markdown_motions.lua`

#### Keep links concealed under the cursor in render-markdown

**Context.** A link must not expand while the cursor moves through its hidden destination.

**Decision.** `concealcursor` is `nvic` and `anti_conceal` is off, which pairs with `helpers/markdown_links.lua` setting `conceallevel=3`.

**For agents.** Do not restore the plugin's default `concealcursor` of empty.

**Where.** `nvim/.config/nvim/lua/plugins/markdown.lua`

#### Keep autolist's Tab maps buffer-local

**Context.** The plugin config runs once, so a global map set there would follow every filetype after the first markdown buffer loads.

**Decision.** Insert-mode Tab and Shift-Tab are set in the markdown ftplugin as buffer-local `<cmd>` maps.

**For agents.** Do not move them into the plugin config.

**Where.** `nvim/.config/nvim/after/ftplugin/markdown.lua`, `nvim/.config/nvim/lua/plugins/markdown.lua`

#### Replace the markdown-preview CSS with dark gruvbox-material

**Context.** The preview should match the colorscheme (gruvbox-material, medium, mix, dark).

**Decision.** Custom CSS replaces the plugin's `/_static/markdown.css` and `/_static/highlight.css` (`g:mkdp_markdown_css`, `g:mkdp_highlight_css`). The setup is dark-only (`g:mkdp_theme = 'dark'`), the light root block stays github-stock, and the `pre` background comes from `markdown.css`.

**For agents.** Do not add a background in `.hljs`, and keep the palette in step with the colorscheme.

**Where.** `nvim/.config/nvim/markdown-preview/gruvbox-highlight.css`, `nvim/.config/nvim/markdown-preview/gruvbox-material.css`

#### Render Mermaid with mmdflux in a terminal float and inline with grok-mermaid

**Context.** mmdflux emits ANSI colour (SGR, 256 and truecolor) and has no width flag. It ignores `COLUMNS` and the tty size when stdin is a pipe. `virt_lines` on a folded line are hidden. Neovim remembers window options per displayed buffer, so re-entry can return our own values as prior ones. snacks.image ships its own `images.scm` with `; extends`, so a shadow file is merged and not replaced.

**Decision.** The `<leader>mm` float is a `:terminal` fed through `cat`, so the terminal driver renders ANSI natively. It is sized to the output, with `wrap = false`. Every mermaid fence folds to one line and auto-renders as `virt_lines` anchored to the line above the fence (below, or inside, as fallbacks). All `styled` spans are kept, including blank filler. Window fold options are saved once and never while our `foldexpr` already runs. The snacks mermaid PNG pipeline is disabled by registering `images.scm` through `query.set` text with no `; extends` header (math is kept).

**Rejected.** Snacks Image with mmdc and ImageMagick (prototyped and rejected). Parsing ANSI into highlights, which would couple to `markdown_ansi`'s mark shape for a one-off float.

**For agents.** Keep the explicit `query.set` shadow. A file in `queries/` alone does not disable the PNG path. Do not drop "none" spans, which keep boxes aligned.

**Where.** `nvim/.config/nvim/lua/helpers/mermaid_render.lua`

#### Use plain text for editable terminal snapshots

**Context.** Concealed SGR bytes still affect Neovim's soft-wrap layout, so editable snapshots need real text columns.

**Decision.** `decode` reuses the SGR parser but removes the escape bytes and maps its highlights onto the plain text.

**For agents.** Do not leave concealed SGR bytes in editable snapshot text.

**Where.** `nvim/.config/nvim/lua/helpers/markdown_ansi.lua`

#### Centre reader mode with two filler windows

**Context.** A single float was measured and rejected, because the window below shows through the margins and the markdown text appears twice. A later FileType callback (the markdown wrap reset) or a global option write can undo the reader's window options.

**Decision.** Two filler windows flank a normal split, so editing, LSP and `:w` keep working. `wrap` stays off because the save hook keeps lines inside the column, and `linebreak` is set but inert. Entry values come back on exit, and every sync reapplies the reader options.

**Rejected.** A single float over the margins.

**For agents.** Keep reapplying the window options on every sync.

**Where.** `nvim/.config/nvim/lua/helpers/reader.lua`

### Octo GitHub review

Patches and view changes that make Octo usable for PR review. Decisions fix upstream gaps and drop features and keys the workflow does not use.

#### Patch Octo's create_pr mutation to return headRepository

**Context.** The stock mutation returns `baseRepository` but not `headRepository`. The new PR buffer then has a nil `headRepository`, and `OctoBuffer:get_pr` crashes at `octo-buffer.lua:1045`, for example when starting a review. A `gsub` that misses returns the original string silently.

**Decision.** The mutation text is extended to request `headRepository`. The stock text is pinned to the commit in `lazy-lock.json` (re-extract it when the pin moves), and tests assert the string changed.

**For agents.** If the patch pattern stops matching after an Octo bump, the failure is silent, so re-extract the stock text and keep the changed-string assertion.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`, `nvim/.config/nvim/tests/ci/octo_spec.lua`

#### Treat a branch-name match as in-PR-branch for same-repo PRs

**Context.** Octo's stock `in_pr_branch` needs an upstream tracking ref and a remote that resolves to `pr.head_repo`. That is brittle and caused a spurious checkout prompt right after `gh pr checkout`. The prompt also kept `use_local_fs` from swapping in the working-tree file, so path-based LSPs such as gopls could not attach.

**Decision.** The wrapper returns true if the stock check passes or the current branch equals `head_ref_name`. The branch match counts only for same-repo PRs, and a cross-repo PR still needs the stock check. The repo compare is case-insensitive, as on GitHub, and missing repo info is taken as same-repo.

**For agents.** Never let a branch-name match alone approve a cross-repo PR.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`, `nvim/.config/nvim/tests/ci/octo_spec.lua`

#### Open the working-tree file on the right side of Octo reviews

**Context.** LSP, treesitter, format-on-save and tests must attach to the review file. Octo sets `modifiable=false` on both diff buffers, even when `use_local_fs` makes the right one a real file.

**Decision.** `use_local_fs = true`, and `modifiable` is re-enabled on right-side buffers backed by a real file path.

**For agents.** Keep `use_local_fs` on and the modifiable restore for real-file buffers.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`

#### Turn off Octo Projects v2 fields

**Context.** The `gh` token lacks `read:project`, and the failures cascade into empty PR buffers.

**Decision.** `default_to_projects_v2 = false`.

**For agents.** Re-enable only with a token that has `read:project`.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`

#### Build Octo's unified review view by hand

**Context.** Octo hard-codes `belowright vsp` and has no unified mode. Gitsigns' `change_base` is async. `nvim_buf_call` restores the prior buffer synchronously before the coroutine resumes, so `change_base` silently no-ops.

**Decision.** The toggle closes the left window, drops diff mode and points gitsigns at the PR base SHA. Restore uses `leftabove vsp` plus `layout:set_current_file`. Gitsigns is driven by `:Gitsigns` subcommands (`attach`, `change_base`, `refresh`) after `set_current_win`, and never wrapped in `nvim_buf_call`.

**For agents.** Do not wrap the gitsigns calls in `nvim_buf_call`.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`

#### Chain next-unviewed-file after toggle_viewed exactly once

**Context.** Reviewing a file should flow to the next with one key. `select_next_unviewed_file` skips the current index, so the async mutation does not race the jump. Re-running `config()` on a reload wrapped the already-wrapped function, so one key jumped twice.

**Decision.** `toggle_viewed` is wrapped once, guarded by a flag on the module table, which lives as long as the wrap.

**For agents.** Keep the flag guard when editing the wrap.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`

#### Strip HTML tags before decoding entities in Octo's html_to_markdown

**Context.** A decoded `&lt;...&gt;` pair is literal text, and a later tag strip would eat it. The fast path passes any body without `<` straight through, so entities decode only when tags are present.

**Decision.** The tag-strip pass runs before entity decoding.

**For agents.** Do not reorder the two passes.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`, `nvim/.config/nvim/tests/ci/octo_spec.lua`

#### Delete LazyVim's Octo keys, do not shadow them

**Context.** One malformed `group=` entry once killed the whole `<leader>O` namespace, and `false` deletions vanished silently.

**Decision.** LazyVim's octo-extra keys are deleted from the spec.

**For agents.** Delete unwanted keys explicitly. Shadowing does not remove them.

**Where.** `nvim/.config/nvim/lua/plugins/octo.lua`, `nvim/.config/nvim/tests/ci/plugin_specs_spec.lua`

#### Keep Octo buffers unwrapped

**Context.** Conceal and wrap interact badly: a long URL leaves phantom whitespace.

**Decision.** Octo buffers set `wrap` off with `textwidth` 120.

**For agents.** Do not turn wrap on for Octo review threads and diffs.

**Where.** `nvim/.config/nvim/after/ftplugin/octo.lua`

### Sidekick agent sessions

How sidekick asks, edits, renders and closes its agent sessions inside Neovim. Edits are gated and fail closed, and visuals follow the editor theme.

#### Gate sidekick ask edits on a one-hunk diff applied by extmark span

**Context.** The model must not be able to misplace edits, and indentation must not be confused with the line-number gutter.

**Decision.** The scope renders with right-aligned line numbers and a `│` separator, which is not whitespace. Content starts at the byte right after `│`. The model returns one `@@` hunk (every original line as `-`, new content as `+`) or `NOOP`. Only the `+` lines replace the scope range. The `@@` numbers are sanity-only, and application uses the live extmark span.

**For agents.** Never apply a diff by the model's coordinates.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/ask/context.lua`, `nvim/.config/nvim/lua/plugins/sidekick/ask/diff.lua`

#### Make sidekick ask completion fail closed and ignore late callbacks

**Context.** Duplicate, late or stale callbacks could downgrade or remove a finished entry. Edits above the block between submit and apply shift lines.

**Decision.** An ok result with no data (EOF, `data=nil`) or an unparseable reply becomes an error, never an empty done entry. Only a `pending` entry may transition, so late failures, duplicate replies and stale removed entries are no-ops. The edit span is read from live extmarks.

**For agents.** Every terminal result must leave no `pending` entry, and a completed entry must not change.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/ask/init.lua`

#### Remove sidekick NES at runtime

**Context.** `opts.nes.enabled = false` only stops setup from wiring triggers. `:Sidekick nes enable|toggle` and `:Sidekick debug nes` call `nes.enable(true)` and flip the live flag back on.

**Decision.** The config also strips the live NES flag and drops the NES command groups, so no runtime path re-arms it.

**For agents.** Disabling the opt is not enough. Keep the command groups removed.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/nes_off.lua`, `nvim/.config/nvim/tests/ci/plugin_configs_spec.lua`

#### Distinguish named sidekick sessions from base tools by an environment variable

**Context.** Named and default sessions of one tool must not collide in the CLI picker.

**Decision.** Named agents get `SIDEKICK_NAMED_SESSION` set to their slug. A named tool's `is_proc` matches the slug, and a base tool's `is_proc` matches its command pattern and rejects any process carrying the variable. The last-session record tracks only created or picker-selected named sessions, and direct toggles do not update it.

**For agents.** Base-tool matching must keep rejecting processes that carry the variable.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/internal.lua`, `nvim/.config/nvim/lua/plugins/sidekick/last_session.lua`

#### Convert sidekick float to split with a deferred close and redraw

**Context.** `nvim_win_set_config` raises "Cannot split a floating window". Closing the float in the same tick as the new split mangles or freezes the terminal grid. A leftover split winbar shows as a stray row in the float. `terminal.win` is unassigned when the split config callback runs.

**Decision.** The toggle opens a new split on the same terminal buffer, then closes the float on the next tick and forces a redraw. It clears the split-only winbar and `WinSeparator` override before a window becomes a float, and defers split-layout setup past the config callback.

**For agents.** Do not close the float in the same tick as the split.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/float_toggle.lua`, `nvim/.config/nvim/lua/plugins/sidekick/branding.lua`

#### Render the sidekick winbar from the first non-empty starship line

**Context.** Starship prefixes a leading newline, and wraps output in zsh prompt escapes (`%{...%}`) when `STARSHIP_SHELL` is zsh. It reads `PWD` for its directory and git modules even if the subprocess cwd is set.

**Decision.** The renderer takes the first non-empty output line, and overrides `STARSHIP_SHELL` and `PWD` for the subprocess.

**For agents.** Keep both environment overrides.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/starship.lua`

#### Keep sidekick colours in step with signs and starship

**Context.** Border colours must read as the same thing as the gutter signs and the shell prompt.

**Decision.** Ask and edit borders match the gutter-sign colours in `signs.lua` (blue for ask, deep dark purple for edit), kept in sync by hand. The branch colour matches starship's `bold purple`, which resolves to `#d3869b` in this Ghostty palette.

**For agents.** Change `branding.lua` and `signs.lua` together.

**Where.** `nvim/.config/nvim/lua/plugins/sidekick/branding.lua`

### Rex layers and workspace

Rex blocks, floating layers, keybindings and worktrees. Layers keep their place, one shows at a time, and tools open in the focused block's directory.

#### Send agent text to a pi block in the same Rex session

**Context.** A re-attached pane loses the session id but keeps `$REX_BLOCK`. Typing into another repository's agent would be wrong. Line-by-line delivery submits a multi-line payload early.

**Decision.** `$REX_BLOCK` identifies the surface, inside `$REX_SESSION`. A target is a pi block (foreground argv0 `pi`) in this window, else the first pi block in the session, so sends never leave the session. The adapter delivers with bracketed paste and `rex send-key enter`. `send.lua` owns the payload (header, 64 KiB cap, Markdown quote). With no agent, the caller's Sidekick fallback runs.

**For agents.** Do not target blocks outside the session, and keep delivery as bracketed paste.

**Where.** `nvim/.config/nvim/lua/plugins/agent/mux.lua`, `nvim/.config/nvim/lua/plugins/agent/rex.lua`, `nvim/.config/nvim/lua/plugins/agent/send.lua`

#### Keep the tuicr review as one floating layer that is minimized, never closed

**Context.** A human halfway through a review must keep the same session, and the server keeps the layer's bounds. The key must not collide with other chords.

**Decision.** `cmd+shift+r` opens, hides and restores the review layer, bound once. The layer is found by a block label in the active window only, and another window's layer is named and never touched. Hide only minimizes. Restore passes no rect and takes focus. Scope is always the working tree. The directory comes from the block-directory reader that `init.lua` passes in.

**For agents.** The toggle must change state and focus only: never close the layer or write a rect. No other file may bind `cmd+shift+r`.

**Where.** `rex/.config/rex/review.lua`, `scripts/test-rex-review.sh`

#### Toggle lazygit and gh-dash as floating layers that keep their place

**Context.** A layer is server state, so a toggle should bring back the same layer in the same place.

**Decision.** The first press opens the tool, the second minimizes it, and the third restores the same layer, passing no bounds. A restore takes focus and a minimize leaves focus where the human put it. `C-a g` and `C-a G` are free chords and cannot be taken by a global shortcut.

**For agents.** Do not pass bounds on restore.

**Where.** `rex/.config/rex/tools.lua`

#### Hide, restore or open floating layers with one key without making a second layer

**Context.** Layers belong to one window, and the server keeps them. A second copy would split state.

**Decision.** `C-a m` hides a float in view and remembers it. With nothing in view, it restores the last used float, looked up across the whole session. If none was used, it opens the first of `FLOATS` through its own action, which finds an existing layer before building one. A hide returns focus to the block that had it before the float, read from the server focus history before the hide, skipping float blocks. `float_last` is config state and starts empty after a reload.

**For agents.** Read the focus history before hiding, and open floats only through their own actions.

**Where.** `rex/.config/rex/init.lua`

#### Cycle floating layers within the active window and show one at a time

**Context.** A layer belongs to one window. A floating subagent can open minimized.

**Decision.** `Cmd+Shift+j/k` (and `C-a N`/`P`) cycle only the active window's layers. Each step restores a minimized layer before focusing it and hides the others, so the stack the human sees is the layer they asked for. `h/l` stay free because they mean focus direction. Nothing is bound when a window has no float.

**For agents.** Restore before focus, and hide the rest.

**Where.** `rex/.config/rex/init.lua`

#### Resize blocks in 10 percent steps without closing the sibling

**Context.** Resizing must not remove the neighbouring pane.

**Decision.** A tiled block moves its shared border and the sibling keeps at least 10 percent. Moving toward the sibling grows the focused block on either side. A floating layer keeps its centre and scales 10 percent per press, capped at 95 percent of the window.

**For agents.** Keep the 10 percent minimum for the sibling.

**Where.** `rex/.config/rex/init.lua`

#### Open tools in the focused block's directory

**Context.** A shell that changed directory should open the editor, review and tools there.

**Decision.** The directory is the block's OSC 7 report, else the process cwd, else home. `init.lua` passes the same reader to review and tools, so the rule has one definition.

**For agents.** Pass the shared reader to new tools, not a second implementation.

**Where.** `rex/.config/rex/init.lua`

#### Align Rex keybindings with tmux and keep chords collision-free

**Context.** Muscle memory should carry over from tmux, and chords must not collide with global shortcuts or each other.

**Decision.** Rex uses the `C-a` prefix, hjkl navigation and `|` and `-` splits. Where `.tmux.conf` is silent, tmux defaults apply. Cmd+Shift chords avoid Rex's palette (`P`) and Undo Close (`T`): `N` notes, `E` extract, `R` review, `j/k` cycle, `=`/`-` resize, tabs on `[ ]`.

**For agents.** Check existing chords before binding a new one.

**Where.** `rex/.config/rex/init.lua`, `rex/.config/rex/notes.lua`, `rex/.config/rex/review.lua`, `rex/.config/rex/tools.lua`

#### Toggle the Rex activity page with one key

**Context.** Rex has no query for whether the page is open.

**Decision.** `C-a o` opens the activity page with its filter focused, and the next press closes it.

**For agents.** Keep it a toggle, since open state cannot be read.

**Where.** `rex/.config/rex/init.lua`

#### Run leaf as a local Rex plugin that drives panes on the session's host

**Context.** Rex runs actions on this machine even for remote sessions, while pane and block calls go to the host. Closing a reader or switching a setting reloads Rex's config, which would stop an attached command. The palette has no checkbox, and Rex cannot hide an action per pane.

**Decision.** Pickers ask in Rex's palette (Rex 17+) and fall back to leaf's popover when no app can show it, the Rex is older, or the session is remote. Commands reach a reader by typing into its pane. Reader-closing and switching actions run detached. Actions exist only while leaf shows a document or diff, by asking leaf for its state. Titles show the on/off state of the browser bar and dither UI.

**For agents.** Keep detached for any action that triggers a config reload.

**Where.** `rex/.config/rex/plugins/leaf/init.lua`

#### Read mission state live and bind no keys in missions.lua

**Context.** Rank labels would drift if copied. Unbound actions cannot collide with `init.lua` keys.

**Decision.** `mission plan` holds the only copy of the rank labels, and each action reads live state and keeps none. `plan` is read-only, and a missing captain seat is reported and never created. No keys are bound, so actions run by name (`rex do mission_sitrep`, `mission_focus`, `mission_standdown`, `mission_deploy_pick`).

**For agents.** Do not spell rank labels in Lua or create seats from here.

**Where.** `rex/.config/rex/missions.lua`

#### Size the notes layer from the card footprint with slack

**Context.** Rex rounds a layer rect outward and edges it, so a short layer loses up to two columns and one row (66x12 asked for arrives 64x11). A block reports only its last rendered size, and a window with no client answers 80x24.

**Decision.** Rex supplies only the chord and the layer, and the `quicknote` binary is the card. The layer size is the card footprint plus slack, centred on a window measured from plausible block sizes. Samples outside the plausible band are rejected and the window is assumed. `go/quicknote`'s `ui_test.go` holds the same footprint. The card helpers are the one copy of where a small layer sits, and `review.lua` and `tools.lua` read them.

**For agents.** Change the card footprint and `ui_test.go` together, and ask for extra cells.

**Where.** `rex/.config/rex/notes.lua`

#### Put new worktrees under the neutral Rex root and still honour the retired herdr bucket

**Context.** Missions created before the move must keep resolving.

**Decision.** New checkouts go in `~/.local/share/rex/worktrees/<repo>`. An existing `~/.herdr/worktrees/<repo>` bucket still resolves, in both `gh-dash-open-pr` and the mission runtime.

**For agents.** Do not drop the legacy bucket lookup.

**Where.** `gh-dash/.local/bin/gh-dash-open-pr`, `go/mission/cmd/mission/runtime.go`

#### Open one review tab per PR branch and only warn if refused

**Context.** A worktree without a Rex session is still usable.

**Decision.** `gh-dash-open-pr` opens one tuicr tab per PR branch in the repository's Rex session, and a refused tab only warns.

**For agents.** Do not make a refused tab fatal.

**Where.** `gh-dash/.local/bin/gh-dash-open-pr`

#### Re-inject tb-vim's layer after each page load

**Context.** Chromium drops script registrations when the CDP client disconnects.

**Decision.** `tb-vim` stays alive and re-evaluates the layer after each page load (`--watch`, the default).

**For agents.** Do not make it install once and exit by default.

**Where.** `scripts/tb-vim/tb-vim.mjs`

### Merge queue and notifications

Delivery plumbing around the editor: the label-only merge-queue submit and the secret ntfy topic.

#### Submit to the merge queue only through the `queue` label

**Context.** An approval must never merge code by itself. Mergify also leaves `queue` on a PR it dropped and adds `dequeued`, so the label alone does not show a working submit. A conflicting PR would only look submitted.

**Decision.** `.mergify.yml` queues a PR when the `queue` label appears, and `auto_merge_conditions` stays unset. A guard on `label != dequeued` stops a red entry from requeueing itself, and the removal rule drops both `queue` and `dequeued` so the rule cannot loop. `gh-dash-enqueue-pr` clears `dequeued` in the same edit that re-adds `queue`, refuses to change a conflicting PR, and reports what it reads back from the queue, not what the edit meant to do.

**Rejected.** Mergify auto-merge: approval alone would submit.

**For agents.** Never set `auto_merge_conditions`, never treat the label as proof of a queued PR, and keep the `dequeued` clear in the same edit as the label add, or the PR stays out of the queue for good.

**Where.** `.mergify.yml`, `gh-dash/.local/bin/gh-dash-enqueue-pr`

#### Keep the ntfy topic secret and out of the repo

**Context.** Anyone who knows the ntfy topic can publish to it.

**Decision.** The topic is read from `$REX_NTFY_TOPIC` or from `~/.local/state/rex-ntfy/topic` (mode 600, outside every repository), never from a tracked file. Only `blocked` and `error` states push, and only when a block's report changes.

**For agents.** Never write the topic into a tracked file.

**Where.** `rex/.config/rex/notify-ntfy.lua`

## Rataflow, tasktrace and quicknote

This area holds three small tools. Rataflow draws architecture diagrams in the terminal with layered layout, planned edge routes and animated flow. Tasktrace turns window and block events into task traces. Quicknote captures fleeting notes into the vault. Decisions favour geometry measured from what is drawn, deterministic ordering, and soft failure over blocking or guessing.

### Specs and canvases

A spec describes one graph or a canvas of named diagrams. Ambiguous specs are rejected, and sections, containers, hues, theme and handles are drawn from measured geometry.

#### Treat a spec as one graph or a canvas of named diagrams

**Context.** A spec that declares both leaves the renderer guessing which graph the reader asked about. A complex case is easier to navigate by panning one canvas than by reading several panes.

**Decision.** `edges` and `diagrams` are mutually exclusive. A canvas diagram owns its nodes and edges, plus `id`, `title` and `description`. It may override the canvas `direction`. Canvas theme and direction resolve once. Diagram ids are their own namespace, so two diagrams may both declare `api`. Each diagram keeps its own layout and routing and is stacked as a section: title row, description row, one blank row, then the drawing. Sections are separated by a blank row and a rule, so no route reads as joining two diagrams. Headings are painted in world rows so panning brings a title along.

**For agents.** Reject mixed specs by name and keep headings in world rows.

**Where.** `rataflow/src/lib.rs`

#### Reject ambiguous specs with a message that names the problem

**Context.** Contradictory or undeclared inputs make the renderer guess.

**Decision.** Parsing rejects unknown fields, unknown `direction`, `theme` or edge `style`, duplicate or empty node ids, empty edge lists, non-positive `flow`, bad `duration_ms`, `dots` other than 0 or 1, and every trunk fault. A branch host no edge touches still needs its own `nodes` entry.

**For agents.** Keep the rejection message naming the field.

**Where.** `rataflow/src/lib.rs`

#### Size sections and the canvas from drawn bounds, headings and gutters

**Context.** A section must never clip its own drawing, and a long title counts as overflow like a node does.

**Decision.** A section band uses the node boxes plus every drawn route cell (line points, dot cells, label anchors), the router's own extent, and its heading rows. The extent also covers a gutter the layout reserved, even when the router gave that band back, because node placement already spent the space. The canvas extent is the widest band and the bottom of the last.

**For agents.** Dropping a band must not shrink the drawing under its label.

**Where.** `rataflow/src/lib.rs`, `rataflow/src/router.rs`

#### Draw containment with container boxes whose border stays solid

**Context.** Container boxes replaced a drawn group region. The dotted outline was dropped when its world-to-screen mapping could not track the library's node transform.

**Decision.** A container is a double-bordered rectangle around named members with its label set into the top edge. It is drawn where the member nodes actually landed on screen. It is painted last, so a crossing arrowhead on the border row cannot split the label. The border is continuous: where a route crosses it, the cell becomes a crossing glyph and leaves a gap in the box. Elsewhere it is solid. The label sits on the longest top-edge stretch no route crosses. Crossed cells are recorded before the border is painted.

**For agents.** Paint containers after the flow and keep the border continuous.

**Where.** `rataflow/src/lib.rs`, `rataflow/tests/canvas.rs`

#### Measure enclosures as report geometry that routes may enter but not run along

**Context.** The diagram is the contents of a zoomed-in component, so routes need clearance around it. Nothing is painted from these rects.

**Decision.** There is one enclosure rect per declared group or contiguous group of nested cells, taken from live node positions, with clearance around the contents. An enclosure wraps only the named members. With no member list it wraps the whole band. A route may sit inside or outside the rect and may enter it perpendicularly, touching the boundary for one cell. It may not run along it, which is two consecutive cells on the same boundary row or column. Frames resolve in the same pass that translates nodes, so rect and drawing share one coordinate space. `--check` reports the group, its members and the rect.

**For agents.** Do not paint enclosure rects.

**Where.** `rataflow/src/lib.rs`

#### Derive group hues from a per-canvas wheel, independent of declaration order

**Context.** Name-derived buckets collided: `compute` and `control` shared one RGB, and four tags read as three families. A group tag must keep one hue in every diagram and view.

**Decision.** The wheel has eight hue families, 45 degrees apart, at one saturation and lightness, starting in the warm mid-tones (yellow first, away from the error red). Names are visited in sorted order. A name keeps its hashed family unless an earlier name took it, then it takes the free family farthest in hue, with ties going to its own family and then the lower index. The hash uses a SplitMix64 finalizer so names differing in a late byte do not land in neighbouring buckets. The wheel is resolved once per canvas over the union of all group names. Members take lightness shades of the family. Ungrouped nodes use a separate per-layer family table, and adjacent layers never share a family.

**For agents.** The result must depend only on the set of names.

**Where.** `rataflow/src/lib.rs`

#### Render a plain canvas in the gruvbox-material theme

**Context.** ghostty, tmux and nvim all run gruvbox-material, so a matching pane looks like its neighbours. Flush surfaces keep rounded borders from reading as filled blocks.

**Decision.** There is no dot grid. Node borders are neutral, every edge uses one muted stroke, and the accent marks selection. The palette is gruvbox-material (medium). Node `surface` equals `canvas_bg`, and the canvas is a flat fill of the theme background.

**For agents.** Do not give nodes a different fill from the canvas.

**Where.** `rataflow/src/lib.rs`

#### Draw node handles as the border glyph they replace

**Context.** Handles are drag targets, not decoration. The library paints a ring of `●` by default.

**Decision.** The handle style is a directional border glyph with a default char style. This keeps boxes unbroken, removes the dot ring, suppresses the handle's accent fallback and keeps the border's own foreground, including selection styling.

**For agents.** Keep the default style so selection colour survives.

**Where.** `rataflow/src/lib.rs`

### Layout engine

A five-pass layered layout places nodes and groups on ranks and sizes them for their ports. Only structural specs enter it, and pinned ranks act as walls.

#### Lay out with a five-pass Sugiyama pipeline where bends cost more than crossings

**Context.** A path nobody can follow is worse than a tidy diagram with intersections.

**Decision.** The passes are break cycles, rank, order, coordinates and reserve. Cycle reversal reverses only true back edges and is a ranking device, so the renderer still draws the arrow as written. A reversed edge's `minlen` follows the reversal. Bend penalties are 0, 0, 5, 12, 30, then doubling. Across positions are set per rank before along positions, because a rank gap is sized from the real across distance each crossing edge travels.

**For agents.** Keep bends priced above crossings and across before along.

**Where.** `rataflow/src/layout.rs`

#### Keep each group a contiguous block in one global order

**Context.** Sibling groups must never swap sides between ranks.

**Decision.** A group is a logical tag that costs no cells and draws no box. It keeps its members contiguous in every rank and gives them one name-derived colour family. The block order is decided once from the members' mean positions across all ranks. Each rank's barycentre pass keeps only an anchor per block, and the block sequence always comes from the global order.

**For agents.** Never let a per-rank sweep reorder sibling groups.

**Where.** `rataflow/src/layout.rs`, `rataflow/src/lib.rs`

#### Treat pinned ranks as walls and report conflicts

**Context.** A spec's declared tier is not the engine's to move.

**Decision.** The ranking never moves a pinned node, and unpinned nodes rank around it. A node the spec does not name stays free. A `minlen` the pins cannot give is reported as a conflict, shown in `--check`, and never repaired by moving a pin.

**For agents.** Do not silently rearrange pinned tiers to satisfy a gap.

**Where.** `rataflow/src/layout.rs`, `rataflow/src/lib.rs`, `rataflow/src/main.rs`

#### Size rank gaps by interval-graph colouring of sideways runs

**Context.** Two sideways runs that overlap cannot share a row without one bridging the other.

**Decision.** A gap is two free port rows plus one lane per deepest overlap of sideways runs. A straight-through edge needs no lane, and an unused gap stays at `ALONG_GAP_MIN`. A span that ends where another begins still needs its own row, because that lane cell is the other edge's port column.

**For agents.** Treat touching spans as overlapping.

**Where.** `rataflow/src/layout.rs`

#### Size nodes for port degree and at least four cells

**Context.** Fan-out ports stack in one column if the box is small. A fractional fit or pan can round a 3-cell box's centre handle onto its far corner.

**Decision.** A node gets one border cell per route on its busiest side plus the corners, and at least four cells. Same-layer, return and self edges can use the other pair of sides, so those borders are sized too. A trunk branch is sized on all four sides so a spur always has a port cell. Nodes are then placed again so enlarged boxes never overlap.

**For agents.** Re-place after sizing.

**Where.** `rataflow/src/lib.rs`

#### Compute node rectangles from `bounds()`, not `position`

**Context.** `Node::position` is the node's centre, not its top-left. Treating it as a corner shifted boxes up and left by half their size, and hand-rolled `position - size/2` drifted half a box from the drawn border.

**Decision.** Callers get border cells for rects, enclosures and double borders from `node.bounds()`.

**For agents.** Do not derive rects from `position`.

**Where.** `rataflow/src/lib.rs`

#### Keep the control palette corner free of node boxes

**Context.** The legend sits at the bottom-left and must never paint over a border.

**Decision.** Layout reserves `PALETTE_W` x `PALETTE_H`, including a one-cell margin, and shifts the whole graph right by the palette width.

**For agents.** Keep the reservation in layout, not in the canvas.

**Where.** `rataflow/src/layout.rs`

#### Send only structural specs through the layout engine

**Context.** A spec that pins every node and asks for nothing structural declared a grid. A `label_slot` gutter band is chosen from the engine's own label placement.

**Decision.** Groups, `minlen` gaps, partial pins and `label_slot` go through the engine. A fully pinned grid with none of those keeps its declared grid, where each inner `layers` array is one layer and `""` reserves a slot.

**For agents.** A fully pinned spec must keep its declared grid.

**Where.** `rataflow/src/lib.rs`

### Edge routing

Routes pick sides from the flow direction, give each edge its own centred port, and pay heavily for crossings. Fans and trunks get lanes and corridors, and a library router is the fallback.

#### Choose edge sides from the flow direction

**Context.** A sideways entry in a top-to-bottom chart reads as a different relationship. An inside lane for a long return would cross the ranks in between.

**Decision.** A forward edge leaves the far side in the flow direction however far apart the boxes sit. Only same-layer and back edges fall back to geometry. A back-edge spanning one rank gap leaves its inward side and enters the target's inward side. A longer return leaves the side facing away from the flow and comes back on the same side, so it runs around the diagram.

**For agents.** Do not choose sides by dominant axis for forward edges.

**Where.** `rataflow/src/router.rs`

#### Give each edge its own port and route in a deterministic order

**Context.** The library step router gives every edge the same centre handles and draws each independently. Parallel edges merge into one corridor and crossings become fake junctions.

**Decision.** rataflow-view owns an orthogonal A* router over the character grid. Every edge gets its own port on each side it uses. Routing order is upper layers first, then left to right, then spec order, and the order decides who gets the clean corridor. Routes arrive against the target side, never U-turn on a stem, and may only cross straight and perpendicular. The cost prefers a longer, cleaner path over a short one that runs beside or through another edge.

**Rejected.** The library's step router with shared centre handles.

**For agents.** Keep routing deterministic and per-edge ports, or edges merge again.

**Where.** `rataflow/src/router.rs`

#### Centre ports, order them by the far end, and reserve stems before routing

**Context.** Ordering ports by outside slot pushed a long forward edge to the outside of a side, and its neighbour then had to cross it, which forced a bridge. An early route could also steal a later edge's departure or head.

**Decision.** A lone port sits on the middle cell, and a fan spreads symmetrically about it. On an even side the run centres on the left of the two middle cells. Ports skip corners and leave one blank cell between stems. Ports are ordered by the far end's position, so a fan leaves nearest-first. A trunk spur appended later continues the run outward. Every endpoint and its outward stem are reserved after the label slots and before any route runs. Boxes are sized for the port count, and an undersized box fails routing instead of getting an invented port. The route leaves the port straight for two cells so the dot's first cell is a stem. If the corridor is too tight, it bends after one cell and `--check` reports the origin.

**For agents.** Never invent detached ports; size the box instead.

**Where.** `rataflow/src/router.rs`

#### Price crossings far above detours

**Context.** Some crossings are unavoidable, so they are allowed. When a free corridor exists, A* should walk around.

**Decision.** `CROSSING_COST` is 150, against about 36 for a two-cell detour (two steps, two bends). A step against the flow costs more than a turn and less than a crossing, so a forward edge does not jog backward and return edges do not do the mirror image. A step against the flow is penalised but allowed. Parallel runs pay to keep one blank cell between them, and cells touching a node border pay. Lane drift costs a small amount per cell, enough to end the tie that let a fan bridge itself.

**For agents.** Keep crossing above a four-cell detour and below nothing else, or A* crosses where it could walk around.

**Where.** `rataflow/src/router.rs`

#### Give each member of a fan of three or more its own lane

**Context.** Under spec order a fan stacks its lanes in the wrong order and can bridge against itself.

**Decision.** A fan is three or more plain edges from one node side to one rank. Two edges are not a fan. Each member gets its own lane in the first rank gap, and the widest-spread member takes the lane nearest the source. If the gap has fewer lanes than members, the shortest members share the last lane. A member needing no sideways run keeps the plain shortest path. Only a fan toward the flow's far side is laned. Leftward and rightward runs may share a lane. The router runs the plain and the laned pass and keeps the one with fewer unrouted edges, then fewer bridges.

**For agents.** Neither pass is assumed to win; keep comparing both.

**Where.** `rataflow/src/router.rs`

#### Route a trunk as one corridor plus spurs so it reads as one bus

**Context.** Branches of a trunk must not become parallel independent routes.

**Decision.** Corridors route first, in trunk order, and spurs route last. Each spur claims its cells exclusively, and a finished route's cells are reserved so two spurs never share a run. A trunk with up to two branches gets one split point near the middle of its branches, on a straight run, never a bend. Trunks with more branches keep a tap per branch. A spur never taps a bend, and shorter taps are tried first so a short spur reads as part of the bus. Primary taps are held for their spur before plain edges route. The hold is a loan, returned if the spur leaves from another tap. No plain edge may bridge the first cell of an arm. A trunk may name only declared nodes.

**Rejected.** Keeping a hold after the spur used another tap: one stale hold once made the bus wrap around the whole rank.

**For agents.** Return unused tap holds and keep corridors before plain edges.

**Where.** `rataflow/src/router.rs`, `rataflow/src/lib.rs`

#### Draw crossings as bridges and merge glyphs through one explicit table

**Context.** Independent routes must never read as joined. A generic text merge could turn a crossing into a tee.

**Decision.** Each cell holds direction bits merged through one explicit box-drawing table. A perpendicular crossing draws a bridge `⌒`, which means no connection whatever the draw order. Only trunk spur junction cells connect, and they draw a junction glyph. Corners combine only within one route. The router allows only straight perpendicular crossings and never shared runs. Edge drawing never paints over text. An endpoint stem keeps its arrowhead and is never detached from the target.

**For agents.** A change must keep bridge cells distinct from junction cells and keep dots off both.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`, `rataflow/src/router.rs`

#### Keep routes out of the margin of nodes they do not serve

**Context.** A route running in the margin of an unrelated node reads as a connection to it, a false relation the renderer would draw.

**Decision.** Cells within `NEAR_NODE_MARGIN` (2) of an unrelated box are priced above every other step penalty, so A* detours whenever it can. Only runs along the box edge pay, since a perpendicular pass only crosses the margin. The price is a preference: if a route cannot be drawn with it, the plan is redone with it off, and the plan that draws more routes wins. A trunk corridor is exempt, but its arms are priced like any route. A fan member's lane band also turns the price off. `--check` reports every offending (route, node) pair and the total, and zero is the contract.

**Rejected.** Pricing the trunk corridor cell by cell: it moves a bend, re-picks the taps, and the bus stops reading as one bus.

**For agents.** A readability price must never cost a route; keep the redo-with-price-off fallback.

**Where.** `rataflow/src/router.rs`, `rataflow/src/lib.rs`, `rataflow/src/main.rs`

#### Fall back to the library router when a planned route no longer matches its nodes

**Context.** A dragged node changes its bounds.

**Decision.** `route_points_apply` checks the plan against node bounds. If it no longer matches, the edge uses the library router so it keeps following its node.

**For agents.** Keep the bounds check.

**Where.** `rataflow/src/flow_edge.rs`

### Labels and gutters

Every label is owned by reserved geometry and judged as a whole word. Gutter bands are reservations that routes and labels share.

#### Give every label an owner through reserved geometry, judged on the whole word

**Context.** Ownership by guess failed. The old measure looked only at the label's centre and missed foreign routes touching either end of the word.

**Decision.** A label's cells belong to no route, and the one-cell ring around it belongs to its own route only. Each candidate is judged on the whole word, by Chebyshev distance from its text span. Every character must be within 2 cells of its own run, and no foreign route may come as close as that run or closer than one blank cell. A label with no certain owner gets a gutter band synthesised for it, and the drawing is re-planned around it, at most a fixed number of rounds. Plans are compared by unrouted routes, then unowned labels, then leader ticks. If no band is affordable, a straight leader tick (at most 3 cells) ties the label to its route. If no candidate is owned outright, the first one is taken with a leader, never dropped. Label slots are reserved before port stems, so a stem cannot squat on a label's row.

**Rejected.** A bent leader tick: it reads as another route.

**For agents.** Keep ownership judged on the whole word and slots reserved before stems.

**Where.** `rataflow/src/router.rs`, `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`

#### Treat a gutter band as a reservation, not a wall

**Context.** A band that walls in a port, a fan or another route's only lane makes routing fail outright with "no obstacle-safe route".

**Decision.** When a band blocks a route, the planner drops the bands in the area that route had to cross and re-plans. The label falls back to in-gap placement. An edge is reported unrouted only when no band is left to drop. A `label_slot` label gets a horizontal gutter band beside the run, and the router reserves those cells so no other route crosses the text.

**For agents.** Never let a band cost a route.

**Where.** `rataflow/src/router.rs`, `rataflow/src/lib.rs`, `rataflow/tests/render.rs`

### Flow animation

Dots run along cleared route cells at a constant rate. Start cells, spacing, colour and static fallbacks keep the motion readable and measurable.

#### Put flow dots only on cells the router cleared

**Context.** A dot on a corner or junction reads as a schematic connection dot. A dot must never overwrite a bridge, a junction or the arrowhead.

**Decision.** Dot cells are straight, unshared route cells in travel order. They exclude corners, junctions, bridges, spur taps and ports. The arrowhead cell is the arrival cell. The head glyph is painted last, so a dot that reaches it is absorbed. `--check` counts a dot on a forbidden cell as a violation.

**For agents.** Paint the head after the dot and keep the exclusions.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`, `rataflow/src/router.rs`

#### Start every dot on the route's first drawn cell, measured by one helper

**Context.** A dot that starts one cell downstream skips its own stem.

**Decision.** `origin_cell` is the cell immediately outside the source border. The renderer, the dot span, the dot train and the `--check` `origins:` line all use it, so the check and the pixels agree. A trunk spur starts on its junction, so its origin is the next cell. The origin stays a dot cell even when it is a corner glyph.

**For agents.** Use `origin_cell` for any origin measure.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`, `rataflow/src/router.rs`

#### Draw routes with too few dot cells static and report them

**Context.** A span that short cannot show motion.

**Decision.** `dot_index` returns `None` below `MIN_DOT_CELLS`. Such a route is drawn static, counted neither as single-dot nor as periodic, and `--check` names it.

**For agents.** Never animate a span below the minimum.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`

#### Keep dot spacing above dot speed

**Context.** Otherwise each step lands on the previous dot set and the train looks frozen.

**Decision.** Nominal spacing is shortened on a short edge so it still shows a dot, but it stays above `speed`.

**For agents.** Do not shorten spacing below speed.

**Where.** `rataflow/src/flow_edge.rs`

#### Run flow at a constant rate by default; same-arrival is opt-in

**Context.** A long route finishing later than a short one is correct. Same-arrival owns the pace.

**Decision.** `flow: true` moves dots at `DEFAULT_FLOW_RATE` cells per `ANIMATION_STEP_MS`, and a positive numeric `flow` sets the rate. `timing: "same-arrival"` with `flow: true` makes every route start at phase 0 and reach its arrowhead after `duration_ms` (default `DEFAULT_DURATION_MS`). Its dot walks the span by progress, with index 0 on step 0 and the arrowhead cell on the final step. A constant route wraps before the arrowhead cell so its head stays visible. `duration_ms` is valid only in that mode, and a numeric `flow` is rejected with it.

**For agents.** Never speed routes up to finish together unasked.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`

#### Colour a dot with the hue of one end of its route

**Context.** The reader should bind a moving dot to a node instead of reading one accent colour everywhere.

**Decision.** Per graph (one diagram or a single-graph spec), score both whole-graph policies, every route by source and every route by destination, and start from the cheaper (ties keep the source). Then flip any route whose hue another route already uses, when its other end is free. Fan-outs end up coloured by destination and convergences by source. The result is deterministic. The theme accent is the fallback when an end has no hue, and stays the selection colour.

**For agents.** Keep the choice per graph and deterministic.

**Where.** `rataflow/src/flow_edge.rs`, `rataflow/src/lib.rs`

#### Draw headless dot measurements without the legend

**Context.** The legend sits over the bottom-left and can hide the dot being counted.

**Decision.** `draw_frame` omits the controls legend when counting dots.

**For agents.** Never count dots on a frame that includes the legend.

**Where.** `rataflow/src/lib.rs`

### Viewer and checks

The viewer owns the animation clock, fits at 100% zoom and pans when needed. The check mode reports readability budgets and fixed line shapes without failing.

#### Fit at exactly 100% zoom and pan when the drawing overflows

**Context.** Zooming below 1 shrinks a box under its label width and truncates text, which is worse than letting the human pan.

**Decision.** Fit is capped at 1.0 in both directions, and captures prove that zoom. A pane too small for the canvas reports its extent and keeps pan and zoom. The minimap and the hint badge appear only when the drawing overflows. A multi-diagram canvas gets no badge, since it would cover the first description and the header already reports the extent.

**For agents.** Never fit below 100%.

**Where.** `rataflow/src/lib.rs`, `rataflow/src/main.rs`

#### Open an oversized canvas at its first cell

**Context.** A canvas too large for the pane would open at its centre, where no heading is visible.

**Decision.** After a draw, `anchor_origin` pans so world (0,0), the first section's title, is at the top-left, only when the drawing does not fit. It needs the mapping the draw applied, so it runs after a draw. The viewer does one anchored redraw.

**For agents.** Call it only after a draw and only on overflow.

**Where.** `rataflow/src/lib.rs`, `rataflow/src/main.rs`

#### Let the viewer own the animation clock and drain input every frame

**Context.** rataflow's own animation clock is crate-private, and its `Edge::animated` runs marching ants at one global speed. Raw mouse streams reach 1000 Hz and lag visibly if the queue is not drained.

**Decision.** Each frame drains every pending input event. The app advances an unbounded phase counter every `ANIMATION_STEP_MS` and pushes it into every edge, so dots move without input. The counter is unbounded to avoid wrap seams and aliasing at every speed.

**For agents.** Keep draining before each frame.

**Where.** `rataflow/src/main.rs`, `rataflow/src/flow_edge.rs`

#### Put the viewport and zoom proof in the header line

**Context.** The alternate screen erases the startup `viewport:` line, so a capture would not prove it.

**Decision.** `header_line` carries the measured viewport and the fixed zoom.

**For agents.** Keep both in the header.

**Where.** `rataflow/src/main.rs`

#### Make `--check` readability budgets warn, never fail

**Context.** A large canvas is the point, but a crowded section is not.

**Decision.** Budgets name the exact change that makes a diagram readable and do not fail the check. On a canvas the budget is judged per diagram.

**For agents.** Do not turn budgets into errors, and do not judge them per canvas.

**Where.** `rataflow/src/main.rs`

#### Keep `--check` line shapes fixed

**Context.** The evidence harness parses these lines.

**Decision.** A `near-miss:` line per offending (route, node) pair, a `near-misses:` total, a `passes-near-unrelated-node:` total and the labels line with the leader-ticked count keep their documented shape.

**For agents.** Changing a line shape breaks the harness.

**Where.** `rataflow/src/router.rs`, `rataflow/tests/render.rs`

### Packaging and validation

The rataflow crate lives in the flake's own tree. The eval validator and a vendored-skill check guard the diagram workflow.

#### Keep the rataflow crate in the flake's own tree

**Context.** A module cannot reach outside the flake. A `path:` input was rejected because Nix rewrote its lock entry on every evaluation, so `flake.lock` was not stable.

**Decision.** The crate is a tracked directory in the flake tree and reaches the derivation as `rataflowSrc`.

**Rejected.** A `path:` flake input.

**For agents.** Do not add a `path:` input for the crate.

**Where.** `scripts/test-rataflow.py`

#### Require a description on every canvas diagram in the eval validator

**Context.** The Rust schema makes it optional. A reader navigates a large canvas by those headings.

**Decision.** The eval validator requires `description` per diagram, so the described canvas is the documented form.

**For agents.** Keep the validator stricter than the Rust schema.

**Where.** `scripts/test-rataflow.py`

#### Check that the vendored artifact skill keeps its local customizations

**Context.** A plain re-vendor from upstream silently drops them.

**Decision.** A check requires the visualize/rataflow default routing and the terminal-browser open step to survive.

**For agents.** Re-vendoring must keep both customizations.

**Where.** `scripts/test-rataflow.py`

### Quicknote capture

Quicknote captures fleeting notes non-interactively, never overwriting or duplicating one. It names, tags and warns on notes, and fits its colours and layout to the Rex pane.

#### Keep quicknote capture non-interactive and the box human-only

**Context.** One binary serves agents and pipes as well as a human at a terminal.

**Decision.** `cmdCapture` never draws, so agents and pipes can use it. A pipe supplies the note, and a bare terminal opens the Charm UI box. The terminal check is "is a character device", so the box never opens into a pipe.

**For agents.** Never draw UI on the capture path.

**Where.** `go/quicknote/cmd/quicknote/main.go`, `go/quicknote/cmd/quicknote/note.go`

#### Never overwrite or duplicate a captured note

**Context.** Two captures of the same thought could produce two copies. Two captures that slug to the same filename could clobber each other, and a race could replace a note that appeared meanwhile.

**Decision.** Capturing the same thought twice returns the first note. The same callout means the same thought, and new detail is appended to that note. A different thought that slugs the same way gets a numbered sibling. Files are created with O_EXCL.

**For agents.** Keep the same-callout check and O_EXCL creation, or a capture can duplicate a note or overwrite one.

**Where.** `go/quicknote/cmd/quicknote/note.go`

#### Store a fleeting note with one tag and the thought in a callout

**Context.** The system keeps four tags and no folders. A later rewrite into an atomic note, or a snooze rewrite, must not lose or re-date the thought.

**Decision.** A capture claims only the `fleeting` tag, in frontmatter. The thought sits in a callout in the words it was captured with. The capture time is the note's own.

**For agents.** Keep the original words and capture time in the callout.

**Where.** `go/quicknote/cmd/quicknote/note.go`

#### Name a note by a readable slug of the thought

**Context.** The filename is the note's identity.

**Decision.** The slug is the first words of the thought, kebab-cased.

**For agents.** Keep names human readable.

**Where.** `go/quicknote/cmd/quicknote/note.go`

#### Warn once when a promoted title is a topic, not a claim

**Context.** A title without a verb or join is a topic, a folder name wearing a heading. It reads badly a year later and links to nothing worth linking.

**Decision.** `claimWarning` reports a topic-like title once, and a second Enter lets it through. The check teaches without blocking a fast pass.

**For agents.** Never make the warning blocking.

**Where.** `go/quicknote/cmd/quicknote/links.go`

#### Lift quicknote colours itself when the Rex pane is blurred

**Context.** Rex dims an unfocused block. If elements dimmed separately, some would lose contrast before others.

**Decision.** Every colour passes through `light`, so the whole frame dims and lifts as one. The frame paints no background and clips to the terminal, so nothing sits at a different value than the pane around it. Focus reporting is requested so a blurred pane knows to lift.

**For agents.** Route every new colour through `light`.

**Where.** `go/quicknote/cmd/quicknote/ui.go`

#### Fit quicknote's card and picker to the Rex floating layer

**Context.** `rex/notes.lua` cuts a floating layer to the card's footprint. A wider or taller card is clipped, and the frame loses its border.

**Decision.** `cardWidth` takes the pane's width less the chrome (two columns of padding, a border, and a column of padding inside it), so the frame reaches both edges. The card and the link picker must not grow past the layer. The border reaches the layer's own rows, with no slack outside. The numbers in `rex/notes.lua` and the UI test change together.

**For agents.** Change layer size and test numbers together.

**Where.** `go/quicknote/cmd/quicknote/ui.go`, `go/quicknote/cmd/quicknote/ui_test.go`, `go/quicknote/cmd/quicknote/links_test.go`

### Tasktrace and system probes

Tasktrace stitches spans into tasks on wall-clock time and draws a waterfall of dwells. Small collectors and hooks read the machine with tools already installed and fail soft.

#### Measure task gaps on wall-clock `ts`, never on `mono`

**Context.** `mono` restarts at boot, so a reboot would look like a gap. A task also has to keep its identity across days and reboots.

**Decision.** A task is a (workspace, project root) pair, and `task_id` is a hash of that pair. Gaps use `ts` (the server's wall clock): under 120 s (`MERGE_GAP_S`) merges into the open trace, and 120 s or more splits it. A title that names no project records `None`, never a guess. A span with no workspace takes the open trace's workspace. A value that goes from unknown to known adopts the open trace instead of splitting it.

**For agents.** Compute gaps only from the ISO `ts` stamp; using `mono` creates bogus splits after a reboot.

**Where.** `tasktrace/src/tasktrace/stitch.py`

#### Draw the waterfall as dwells with events marked inside them

**Context.** A notification must not cut an app's attention in two, and gaps between runs are not attention.

**Decision.** A span is one dwell, from its row to the next dwell row of the same trace. The last dwell of a trace is open, with zero length, drawn as a dot. `notify` and `agent_done` are span events drawn as `◆` rows inside the dwell they happened in. They still count as spans. Wall time is attention time, first span to last span of each run summed, the same number `tasktrace traces` prints.

**For agents.** Keep the waterfall and `traces` wall time equal.

**Where.** `tasktrace/src/tasktrace/waterfall.py`

#### Keep only block lifecycle events from the rex bridge

**Context.** Client connect and disconnect events would swamp the trace.

**Decision.** The bridge keeps block lifecycle changes (appearing, closing, changing hands or state) and drops the client noise. It also works as a replay filter (`tasktrace rex --stdin`).

**For agents.** Do not pass client connect or disconnect events through.

**Where.** `tasktrace/src/tasktrace/rex.py`

#### Compile the NSWorkspace agent with clang

**Context.** The CommandLineTools Swift compiler on this host is older than the installed macOS SDK and cannot build any Swift program.

**Decision.** The agent is Objective-C (`agent/AppFocus.m`), compiled once with clang into the collector home.

**Rejected.** swiftc, for the reason above.

**For agents.** Do not port the agent to Swift on this host.

**Where.** `tasktrace/src/tasktrace/agent.py`

#### Probe with tools the machine already has and fail soft

**Context.** The hook path should need no Objective-C bridge, no extra dependency and no permissions prompt.

**Decision.** Every probe is a subprocess call to `aerospace`, `lsappinfo` or `ioreg`. A missing value is recorded as null, never invented.

**For agents.** Do not add a dependency or invent a value.

**Where.** `tasktrace/src/tasktrace/probe.py`

#### Run AeroSpace hooks from a profile program that needs no `uv` and never blocks

**Context.** AeroSpace runs hooks with `PATH=/usr/bin:/bin:/usr/sbin:/sbin` and documents only four env vars: WINDOW_ID, WORKSPACE, FOCUSED_WORKSPACE, PREV_WORKSPACE. exec-and-forget discards the process, so a slow hook would block the UI.

**Decision.** The linked config names only `tasktrace-hook`, the program the nix profile installs. That wrapper is stdlib only and never shells out to `uv`. The dev shim finds `uv` the way the collector finds `aerospace`, and with no argument it uses `focus`. Env vars outside the four documented ones never enter the row as context.

**For agents.** A config line must not name a repo path or `uv`, and nothing in the hook may block.

**Where.** `tasktrace/bin/tasktrace-hook`, `tasktrace/tests/test_config.py`, `tasktrace/tests/test_hooks.py`, `tasktrace/tests/test_nix_packaging.py`

#### Read collector lines with a plain recv loop

**Context.** socketserver's buffered rfile can sit on a small line until the peer closes. That turned every hook into a two-second stall.

**Decision.** The collector uses a plain recv/send loop. `recv` returns as soon as a line is complete, so lines are handled immediately.

**For agents.** Do not switch back to a buffered `rfile`; hooks would stall again.

**Where.** `tasktrace/src/tasktrace/server.py`
