# S02 — One access file per host

Mission: `dotfiles/openbao-secret-delivery`. Status: offline half done.

- The roles, the policies, `just bao-rotate`, the per-file key rules, and a dev-mode OpenBao
  suite are in this PR.
- These are **pending owner**:
  - the real sops values: `secrets/devbox.yaml`, `secrets/macbook.yaml`, and homelab's
    `openbao-approle.json`;
  - the `.sops.yaml` rules for devbox and macbook;
  - live items (2)–(5).
- They need host age recipients and live SecretIDs. None of the host recipients are in the
  repo, and no fake file or placeholder recipient was committed.

## Changes

| File | Change |
|---|---|
| `nix/services/openbao.nix` | Adds `hosts = [ devbox homelab macbook ]`, which renders `~/.config/openbao/policies/host-<name>.hcl`, and the `openbao-hosts` operator script. **Security fix:** the fleet provisioning service policy now grants `auth/approle/role/fleet-host-*` instead of `auth/approle/role/*`. Before, the fleet token could mint a SecretID for `host-homelab`, rebind its CIDRs, and do the same to the pi-* agent roles. |
| `nix/services/openbao-host-policy.hcl` (new) | Read on `secret/data/host/<name>/*` and `secret/metadata/host/<name>/*`, plus `auth/token/lookup-self`, which acceptance (2) needs because the role sets `token_no_default_policy`. Nothing else. |
| `nix/services/openbao-hosts.sh` (new) | Operator commands: `converge`, `mint`, `prune`, `rotate`, `status`. |
| `scripts/bao-rotate.py`, `justfile` (`bao-rotate host`) | Mints over ssh, then `sops set --value-stdin`, reads the value back and verifies it, and only then prunes the old SecretIDs. Prints only the path, byte count and a sha256 prefix. Refuses fleet hosts and any host with no `.sops.yaml` rule before it mints anything. |
| `scripts/test-sops-secrets.py` | New check 5, driven by a `HOST_FILES` table; see "Per-file key rules" below. The selftest goes from 4 to 11 cases. |
| `scripts/test-bao-hosts.sh` (new), `docs/ci-tests/bao-hosts.md` | 68 checks against a throwaway `bao server -dev` on loopback. The test SKIPs without `bao` and fails under `STRICT=1`. |
| `ops/provision/internal/adapters/openbao/policy_declaration_test.go` | Requires the `fleet-host-*` rule, and fails on any other `auth/approle/role/…` rule. |
| `scripts/test-provision.sh` | `nix/services/openbao.nix` is added to `# Paths:`. Its Go test reads that file, so before this a policy-only change would not have re-run the suite in CI. |
| Docs | `docs/secrets.md` ("One access file per host", with a rotate runbook), `docs/provisioning.md`, `docs/ci-tests/README.md`, `docs/ci-tests/sops-secrets.md`. |

### Role settings

`converge` writes:

| Setting | Value |
|---|---|
| `token_ttl`, `token_max_ttl` | `15m` |
| `token_no_default_policy` | true |
| `token_type` | service |
| `secret_id_ttl` | 0 (no expiry) |
| `secret_id_num_uses` | 0 |
| `bind_secret_id` | true |
| `token_bound_cidrs`, `secret_id_bound_cidrs` | the host's /32 |

`mint` also binds the SecretID itself to the /32.

### KV prefix: `secret/data/host/<name>/*` (singular)

The fleet provisioner owns `secret/data/hosts/` (`HostKVPathPrefix`), and OpenBao's `*` is a
prefix glob, so `hosts/*` never matches `host/…`. The test proves the separation: a devbox
token gets 403 on `secret/data/hosts/devbox/canary`.

### How the /32 is resolved

It is resolved on the lab at run time:

1. `OPENBAO_HOST_CIDR_<HOST>` wins.
2. Otherwise `tailscale ip -4 <name>` (the name can be overridden with `OPENBAO_TAILNET_NAME_<HOST>`).
3. The result must be exactly one IPv4 in 100.64.0.0/10. Anything else is refused, and there is no default.

`converge` resolves every host before it changes anything.

### Per-file key rules (`test-sops-secrets.py`)

- `devbox.yaml` and `macbook.yaml` must hold exactly `{openbao-approle.json}`.
- `homelab.yaml` may hold `{openbao-approle.json, openbao-init.json, openbao-snapshot-token}` plus
  `HOMELAB_NOT_YET_MIGRATED`, which lists the seven env keys S04 removes.
- Any other `secrets/*.yaml` fails, apart from `probe.yaml`; that blocks fleet-host files.
- The table is cross-checked against the `hosts` list in `openbao.nix`.
- An absent devbox or macbook file is tolerated until the owner creates it, and enforced from then
  on. The commander accepted this.

## Checks

All commands were run from the repo root, after merging main.

| Command | Exit | Tail |
|---|---|---|
| `just secrets-check && python3 scripts/test-sops-secrets.py` (**mission check**) | 0 | `sops-secrets: 5 check(s) passed, 0 skipped` |
| `python3 scripts/test-sops-secrets.py --selftest` | 0 | `11/11 case(s) as expected` |
| `STRICT=1 bash scripts/test-bao-hosts.sh` (OpenBao 2.7.3, dev mode) | 0 | `bao-hosts: 68 passed, 0 failed (7s)` |
| `cd ops/provision && go test -count=1 ./...` | 0 | every package `ok` |
| `bash scripts/test-provision.sh` | 0 | `7 pass, 0 fail of 7 steps` |
| `STRICT=1 python3 scripts/test-openbao-listeners.py`, with local flake inputs (S01 suite) | 0 | `passed 18, failed 0` |

### What the dev-mode suite proves

- A login's token has `{"policies":["host-devbox"],"ttl":899,"creation_ttl":900,"bound_cidrs":["127.0.0.1"]}`.
- A login from a non-matching CIDR gets 400: `source address "127.0.0.1" unauthorized through CIDR restrictions on the secret ID`.
- A devbox token reading homelab's path gets 403.
- After a rotate, the old SecretID gets 400 `invalid role or secret ID` and the new one logs in.
- A token holding the fleet service policy gets 403 on `host-homelab/secret-id`, `host-homelab` (rebind) and `host-homelab/role-id`. It can still create, read, mint for and delete `fleet-host-test01`.

### Deliberate-break proofs

Each was reverted afterwards, and the suites were green again.

| Break | Result |
|---|---|
| `token_max_ttl=1h` | bao-hosts exit 1, 3 role checks fail |
| CIDR bindings dropped from `converge` | bao-hosts exit 1, 32 fail, and `mint` refuses the unbound role |
| host policy widened to `secret/data/host/*` with `list` | exit 1, `names only devbox's tree` and the 403 check fail |
| `pi-opengateway.env` removed from `HOMELAB_NOT_YET_MIGRATED` | sops-secrets exit 1, `key(s) not allowed: pi-opengateway.env` |
| fleet policy restored to `auth/approle/role/*` | Go exit 1 (`no rule for path "auth/approle/role/fleet-host-*"`), bao-hosts exit 1 (6 fail) |
| `auth/approle/role/*` added beside `fleet-host-*` | Go exit 1, bao-hosts exit 1 (5 fail) |

## Open for the commander: the fleet service's remaining trust

Narrowing the AppRole grant closes the direct route, but the fleet management token still has
two indirect ways to read any KV path. Both were proven against dev-mode OpenBao:

1. It can create `fleet-host-x` with `token_policies=host-homelab`, mint a SecretID for it, log in, and read `secret/host/homelab/*`.
2. It can write a `fleet-policy-x` policy granting read on any path, attach it to a `fleet-host-*` role, and read that path.

Neither route is new. Before this step the service could already reach the pi-* agent secrets the
same way. In effect the provisioner is trusted to author policies.

A path-only ACL can't close these routes: `allowed_parameters` globs are bypassable with
comma-joined values, and route 2 doesn't touch parameters at all. Closing them needs a design
change, such as fixed policies the service can attach but not author, or a broker that checks
policy content. That fits S05, which changes the provisioner's policy anyway, or a follow-up
mission.

## Drafted `.sops.yaml` rules (owner applies with the first `bao-rotate` output)

```yaml
  - path_regex: (^|/)secrets/devbox\.yaml$
    age: >-
      age1pnuqwh5esr7cfz6q7re5xf8rjch47twtrmfpgxtgsgclf9h50edshlf3hg,
      <DEVBOX_RECIPIENT>   # `age-keygen -y ~/.config/sops/age/keys.txt` on the devbox

  - path_regex: (^|/)secrets/macbook\.yaml$
    age: >-
      age1pnuqwh5esr7cfz6q7re5xf8rjch47twtrmfpgxtgsgclf9h50edshlf3hg
```

- **macbook.** The Mac's sops identity is the admin key (docs/secrets.md), so "admin plus that host" is the admin key alone. The owner should confirm this rather than mint a second key.
- **Commit timing.** `scripts/sops-check.py` fails both a rule without a file and a file without a rule, so commit each rule together with its file.

## Live verification — pending owner

Prerequisite: the S01 runbook is done, so Serve is up and the C01 grant is applied.

### Setup

1. Switch the lab, then converge the roles on the lab:
   ```sh
   ssh homelab 'cd ~/dotfiles && git pull --ff-only && just switch'
   ssh homelab 'OPENBAO_TAILNET_NAME_MACBOOK=<mac tailnet name> openbao-hosts converge'
   ```
2. `ssh homelab openbao-hosts status` should show three roles at 900s/900s/0s, each with its own /32.
3. `just bao-rotate homelab` adds `openbao-approle.json` to `secrets/homelab.yaml`.
4. Create devbox's file:
   - Give the devbox an age key if it has none (Runbook 1).
   - Add the devbox rule.
   - Run `just bao-rotate devbox`, then `just secrets-check`.
   - Commit the rule and the file together.
5. Create the Mac's file the same way: add the macbook rule, run `just bao-rotate macbook` and `just secrets-check`, and commit.

### Commands for items (2)–(5)

Common setup on any host:

```sh
export BAO_ADDR=https://homelab.tail1b3b66.ts.net:8200
F=$(mktemp)
sops decrypt --extract '["openbao-approle.json"]' secrets/<host>.yaml > "$F"
```

Every login, the homelab's included, goes through Serve, because the binding is checked against
the forwarded tailnet address.

**(2) A login on each host.**

```sh
T=$(jq -c '{role_id,secret_id}' "$F" | bao write -field=token auth/approle/login -)
BAO_TOKEN=$T bao token lookup -format=json | jq -c '.data|{policies,ttl,bound_cidrs}'
```

Expected: `policies == ["host-<host>"]`, ttl ≤ 900, and `bound_cidrs` holding the host's tailnet IP.

**(3) Devbox's token on homelab's path.** Seed a probe value on the lab first:

```sh
ssh homelab 'BAO_TOKEN=$(jq -r .root_token ~/.config/sops-nix/secrets/openbao-init.json) bao kv put secret/host/homelab/probe v=1'
```

Then on the devbox:

```sh
BAO_TOKEN=$T bao read secret/data/host/homelab/probe; echo exit=$?
```

Expected: 403 `permission denied`, exit 2.

**(4) Devbox's credential used from homelab.** Copy the file to the homelab (mode 0600) and log
in through `https://homelab.tail1b3b66.ts.net:8200`. Expected: 400 `source address "<homelab
tailnet ip>" unauthorized through CIDR restrictions`. Delete the copy afterwards.

**(5) Rotation.**

1. On the devbox, keep the old credential: `cp "$F" /tmp/old.json`.
2. On the workstation: `just bao-rotate devbox`. Expected output: `ok … verified` and `pruned: …`.
3. On the devbox, decrypt the new file into `$F` again, then:
   - the old credential's login → 400 `invalid role or secret ID`;
   - the new credential's login → a token.
4. `ssh homelab openbao-hosts status` → `secret_ids=1` for host-devbox.

### Unverified assumption

When the homelab calls its own Serve name, I assume the forwarded address is its own tailnet IP.
If it turns out to be 127.0.0.1, `host-homelab` also needs 127.0.0.1/32. That would be a decision
for the commander.

## Notes

- **Key-name overlap.** `openbao-agents.sh` defaults `OPENBAO_APPROLE_KEY` to `openbao-approle.json` for its agent bundle. That key now means homelab's host credential. Nothing breaks today, because the bundle was never stored. S04 should retire the agent bundle or rename its key.
- **Provisioner rotate path.** `HostIdentityClient.RotateSecretID` runs with the host's token, and the host policy denies `auth/approle/role/*`, so it would get 403 on a real host. `SessionService.Rotate` has no non-test caller. This is pre-existing and was not changed here.
