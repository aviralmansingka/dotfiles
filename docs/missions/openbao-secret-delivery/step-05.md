# S05 — Devbox, Mac and fleet read their secrets from OpenBao

Mission: `dotfiles/openbao-secret-delivery`.

**Status.** The offline half is done. Live items (2)–(3) are **pending owner**. Item (4), closing PR #604, is done by the commander after this PR merges; the comment is drafted below.

This step also carries the escalation fix the commander made required at S02. Before it, the fleet provisioning service's management token could read any KV path, by two routes. Both routes are now closed, and dev-mode attack proofs record the before and after.

## Changes

### One fixed `fleet-host` policy, templated per host

The policy lives in `nix/services/openbao-fleet-host-policy.hcl`:

```hcl
path "secret/data/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*"     { capabilities = ["read"] }
path "secret/metadata/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*" { capabilities = ["read"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
# plus, from the "fleet-host" key of openbao-host-shared.json:
#   secret/data/shared/opengateway, secret/metadata/shared/opengateway: read
```

- **Loading it.** `openbao-hosts converge` loads it, and so does a new `openbao-hosts fleet-policy` command. Each fills in the AppRole mount accessor from `bao auth list` (it must match `^auth_approle_[0-9a-f]+$`), and refuses a file without the placeholder.
- **KV layout.** The template resolves to the role name, so a fleet host's tree is now `secret/data/hosts/fleet-host-<id>/…`. `domain.HostKVDir` is the one source for that path. The service's existing `secret/data/hosts/*` grant covers it.
- **Dev-mode evidence.**
  - A `fleet-host-t1` token reads its own tree (200), `shared/opengateway` (200), another host's tree (403) and `shared/other` (403).
  - A SecretID minted with spoofed metadata `{"role_name":"fleet-host-q"}` still logs in as `role_name=fleet-host-t1`, and its read of q's tree stays 403. AppRole sets `role_name` after the SecretID metadata.

### The provisioner no longer authors policies

The fleet service policy is in `nix/services/openbao.nix`.

- `sys/policies/acl/fleet-policy-*` is removed; the policy has no `sys/` path at all.
- Role writes on `auth/approle/role/fleet-host-*` are pinned with exact-value `allowed_parameters`:

  ```hcl
  "token_policies"          = ["fleet-host"]
  "token_no_default_policy" = [true]
  "bind_secret_id"          = [true]
  "token_ttl" = []  "token_max_ttl" = []  "token_explicit_max_ttl" = []
  "secret_id_ttl" = []  "secret_id_num_uses" = []  "secret_id_accessor" = []
  ```

- That one rule covers the whole role subtree: `/secret-id`, `/role-id` and `/policies`. `/role-id` is readable only.
- The Go side:
  - removes `EnsurePolicy`, `DeletePolicy`, `HostPolicyDocument` and the related names;
  - makes `EnsureAppRole` send the single string `"fleet-host"` and refuse an existing role whose policies are not exactly `[fleet-host]`;
  - makes `RevokeTokens` match on `meta.role_name`.

### Fleet credential file

The commander's design:

1. The provisioner (`AuthorizeHost`) writes the role with exactly `fleet-host`. It reads the real `role_id` from `…/role-id`, then mints a wrapped SecretID.
2. `BootstrapWriter` writes `approle-role-id`, then `approle-wrap-token`, both mode 0600 in a 0700 directory.
3. On the host, `scripts/bootstrap.sh approle ROLE_ID [--force] < approle-wrap-token` unwraps the SecretID once. The token never appears in argv. It writes `{role_id, secret_id}` with mode 0600, via a temp file and `mv`, to the path bao-exec reads by default, creating the directory with mode 0700 if needed.
4. The step is idempotent. If the file already exists, the token is never read; a different RoleID needs `--force`, and a replay gets HTTP 400 with the file kept.
5. Carrying the token to the host is still an operator `ssh` step, within the token's 10-minute TTL (`docs/provisioning.md` §2). Automating that hop is follow-up work.

### Devbox, Mac and fleet: Pi reads the key through bao-exec

- `nix/services/openbao-host-shared.json` grants read on `shared/opengateway` to devbox, macbook and fleet-host. Homelab already had it from S03.
- Devbox: `fleet.pi.openGatewayKvPath = "shared/opengateway"` in `nix/hosts/devbox.nix`.
- Fleet hosts: the same line in `nix/modules/fleet/default.nix`, which already pulls in the linux layer's `pi.nix`.
- Mac: `nix/modules/macbook/home.nix` sets `fleet.pi.package` to the Pi build with `baoExecPaths = [ "shared/opengateway" ]`. The Mac does not import the linux layer's `pi.nix`.
- No Open Gateway sops secret is declared on devbox, the Mac or fleet. The fleet output declares no sops secret at all; `test-nix-layers.sh fleet` (F3) checks this.
- On the Mac, core's `home.sessionPath` puts `~/.nix-profile/bin` first. In a Home Manager shell, the Nix wrapper therefore wins over an `npm install -g` pi.

### Tests and docs

- New: `ops/provision/internal/adapters/openbao/fleet_host_policy_test.go`, the acceptance test (1). It reads the rendered `fleet-host` policy and asserts that it grants read on the Open Gateway path and nothing outside the host's own paths.
- `policy_declaration_test.go` asserts that the service policy has no `sys/policies/acl` write and has the `allowed_parameters` pin. It names the glob and comma-join failure modes.
- New suite `scripts/test-bao-fleet.sh` (+ `docs/ci-tests/bao-fleet.md`) holds the attack matrix below.
- Extended: `scripts/test-bootstrap.sh` (unwrap) and `scripts/test-bao-hosts.sh` (devbox and macbook read `shared/opengateway`).
- Docs: `docs/provisioning.md` (§1–3, a new §3.2 migration section, §14.3, §16) and `docs/secrets.md`.

## Attack matrix

Every row uses a token holding only the fleet service policy. After each role write, the test tries role-id, SecretID, login, then a read of `secret/data/host/homelab/probe`.

| Attack | Request | BEFORE (policy at f638efbf) | AFTER (this PR) |
|---|---|---|---|
| A | POST `…/fleet-host-xa` `{"token_policies":"host-homelab"}` | write 204, read 200 | 403 `permission denied` |
| A' | `{"token_policies":"fleet-host,host-homelab"}` (comma-joined) | 204 / 200 | 403 |
| A'' | `{"token_policies":["fleet-host","host-homelab"]}` | 204 / 200 | 403 |
| A''' | `{"policies":"host-homelab"}` (alias) | 204 / 200 | 403 |
| A4 | POST `…/fleet-host-xe/policies` `{"token_policies":"host-homelab"}` | 204 / 200 | 403 |
| B | PUT `sys/policies/acl/fleet-policy-x` (read `secret/data/host/homelab/*`) | 204 | 403 |
| B+ | a role with `{"token_policies":"fleet-policy-x"}` | 204 / 200 | 403 |

### Other refusals (AFTER only)

All of these get 403:
- the JSON list `["fleet-host"]`;
- `token_no_default_policy=false` and `bind_secret_id=false`;
- `token_type`;
- a custom role-id or SecretID;
- SecretID `metadata` or `cidr_list`;
- any write to `host-homelab`;
- reading any policy.

Further probes were also refused or had no effect: query-string parameters, form-encoded bodies, duplicate JSON keys, a leading space, uppercase key names, and PUT/PATCH. No bypass was found, so the escalation trigger (stop and report before building a broker) did not fire.

### What the legitimate flow still does

- `fleet-host-test01` is created with exactly `"fleet-host"`. Its role-id is read, a wrapped SecretID is minted and then unwrapped on the host.
- The login carries `["fleet-host"]`. It reads its own tree and `shared/opengateway` (200).
- It gets 403 on test02's tree, `host/homelab/*`, `shared/other`, lists of `shared/` and `hosts/`, writes to its own tree, and `secret/data/fleet/*`.
- `bao-exec shared/opengateway` with the default credential file gives the child `OPENGATEWAY_API_KEY`. It exits 72 on another host's tree.

**Residual, not a widening.** The service can still create a `fleet-host-*` role with no `token_policies`. Its token gets nothing, because `token_no_default_policy` can only be `true`.

## Checks

Run on the final tree after merging main, which includes #640 and #641. Every command exited 0.

| Command | Tail |
|---|---|
| `cd ops/provision && go test ./... && go test -race ./...` (**mission check**) | all packages `ok`; also re-run with `-count=1` |
| `bash scripts/test-provision.sh` | `7 pass, 0 fail of 7 steps` |
| `STRICT=1 bash scripts/test-bao-fleet.sh` (AFTER) | `bao-fleet: 56 passed, 0 failed` |
| `SERVICE_POLICY_REV=f638efbf STRICT=1 bash scripts/test-bao-fleet.sh` (BEFORE) | `7 passed`, every attack accepted, e.g. `before: writing sys/policies/acl/fleet-policy-x is accepted (204)` |
| `STRICT=1 bash scripts/test-bao-hosts.sh` | `107 passed, 0 failed` |
| `STRICT=1 scripts/test-bao-exec.sh` | `75 passed, 0 failed` |
| `bash scripts/test-bootstrap.sh` | `28 passed, 0 failed` |
| `FLEET_REX_STUB=1 STRICT=1 python3 scripts/test-bao-units.py` | `64 passed, 0 failed` |
| `python3 scripts/test-sops-secrets.py`, `--selftest` | `5 check(s) passed`; `16/16` |
| `python3 scripts/test-repo-parity.py` | `3/3` |
| `python3 scripts/test-tasktrace.py` | `6/6` |
| `FLEET_REX_STUB=1 scripts/nix-profile-dump --check tests/nix-baseline` | `OK (devbox, fleet, homelab, macbook)` |
| `bash scripts/test-nix-layers.sh layers` / `core` / `fleet` | `15/15`, `16/16`, `15/15` |
| `STRICT=1 python3 scripts/test-openbao-listeners.py` (local flake inputs) | `passed 18, failed 0` |
| `test-just-build.py`, `test-just-switch.sh`, `test-rataflow.py` (their `# Paths:` cover touched files) | `9/9`, `13 passed`, `9/9` |

**Baseline delta.** One line, added by hand: `tests/nix-baseline/remote.json` (the homelab's baseline) `homeFiles + .config/openbao/policies/fleet-host.hcl`. `approved-deltas.json` is identical to main. `fleet.json`, `remote-devbox.json` and `macbook.json` are unchanged: the dump records package names, and the bao-exec-wrapped Pi keeps the same name.

### Deliberate-break proofs

Each was reverted afterwards, and all suites went green again.

- **Re-adding `sys/policies/acl/fleet-policy-*`:**
  - bao-fleet exits 1, because attack B writes 204.
  - Go exits 1 (`grants sys/ path "sys/policies/acl/fleet-policy-*"`).
  - B+ was still blocked by the `token_policies` pin, so the two defences are independent.
- **`token_policies = ["fleet-host*"]`:**
  - bao-fleet exits 1: A' (`"fleet-host,host-homelab"`) writes 204 and reads 200, which is the comma-join bypass on a glob.
  - Go exits 1 (`admits exactly ["fleet-host"]`).

## PR #604 closing comment (for the commander)

```
Closing in favour of mission openbao-secret-delivery (S05).

Each fleet host now holds one AppRole credential, delivered by the provisioner: the host unwraps a single-use wrapped SecretID once (`scripts/bootstrap.sh approle`) into a 0600 `{role_id, secret_id}` file. Its role carries one fixed `fleet-host` policy that reads only the host's own KV tree plus `shared/opengateway`, and Pi reads the Open Gateway key from OpenBao through bao-exec. No secret reaches a fleet host through sops any more, so a fleet sops age key is no longer needed.

---
_Generated by [Claude Code](https://claude.ai/code)_
```

## Live verification — pending owner

**Pi on devbox and the Mac fails closed (exit 65) as soon as this generation is switched in, until each host has its OpenBao access file. Do step (d) before switching either host.**

### Prerequisites

- **(a)** `shared/opengateway` is written to KV (S03/S04 seed).
- **(b)** On the lab:
  ```sh
  ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch'
  ssh homelab openbao-hosts converge
  ```
  Converge reloads `host-devbox` and `host-macbook` with the new grant, and loads `fleet-host`.
- **(c)** Legacy cleanup with the root token, per `docs/provisioning.md` §3.2:
  - rewrite each `fleet-host-*` role to `token_policies=fleet-host`;
  - move `hosts/<id>/*` to `hosts/fleet-host-<id>/*`;
  - delete every `fleet-policy-*`.

  Then re-mint the service token: `ssh homelab openbao-fleet-token`.
- **(d)** Give devbox and the Mac their access files.
  1. Create the devbox and Mac sops files with `just bao-rotate devbox` and `just bao-rotate macbook`, with their `.sops.yaml` rules as drafted in step-02.md.
  2. Declare the file in each host's module: `sops.defaultSopsFile = <that host's sops file>; sops.secrets."openbao-approle.json".mode = "0400";`.

  This was not committed, because sops-nix fails activation when a declared file is missing.
- **(e)** Switch each host. For devbox: `ssh devbox 'cd ~/dotfiles && git pull --ff-only && just switch'`. On the Mac, the owner runs `cd ~/dotfiles && git pull --ff-only && just switch`.
- **(f)** Fleet hosts: at enrollment, after `AuthorizeHost`, run this from the lab within the 10-minute TTL:
  ```sh
  ssh <host> "sh <bootstrap.sh> approle $(cat $D/approle-role-id)" < $D/approle-wrap-token
  ```

### (2) Devbox

```sh
ssh devbox 'pi -p "Reply with the single word: pong" --model <fireworks model id>; echo exit=$?'   # a reply, exit=0
ssh devbox 'grep -c bao-exec "$(readlink -f "$(command -v pi)")"'                                   # ≥1: the Nix wrapper
ssh devbox 'ls ~/.config/sops-nix/secrets/ | grep -ci opengateway'                                  # 0: no Open Gateway file
ssh homelab 'jq -r "select(.request.path==\"secret/data/shared/opengateway\") | .auth.policies" ~/.local/state/openbao/audit.log | tail -1'   # ["host-devbox"]
```

### (3) Mac

The owner runs the same commands locally. Also check that `command -v pi` resolves to `~/.nix-profile/bin/pi`. The audit log shows `["host-macbook"]`.
