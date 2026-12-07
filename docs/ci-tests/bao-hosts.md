# bao-hosts — CI test suite

## Purpose

This suite guards the per-host OpenBao identities (mission
openbao-secret-delivery, S02). It answers one question against a real
OpenBao: does each workstation's AppRole give a 15 minute token that reads
only its own tree, from only its own /32, and does a rotation kill the old
SecretID?

## Overview

`nix/services/openbao-hosts.sh` (rendered as `openbao-hosts` on the lab)
converges one AppRole per entry in the `hosts` list of
`nix/services/openbao.nix`, from the policy template
`nix/services/openbao-host-policy.hcl`. `scripts/bao-rotate.py`
(`just bao-rotate HOST`) mints a new SecretID, stores it in
`secrets/HOST.yaml`, then prunes the old ones. A role field typed wrong, a
dropped CIDR or a widened policy builds and deploys cleanly, so only a server
catches it. The suite starts a throwaway `bao server -dev` on a random
loopback port, runs the script and the template against it, and kills it.

## What the suite covers

- **CIDR refusals.** 10/8, 100.64.0.0/10, 0.0.0.0/0, a tailnet /24, loopback
  without the test flag, an unresolvable name and an ambiguous lookup are each
  refused, and leave no role behind. A fleet host name is refused.
- **Role shape.** For each host: token_ttl and token_max_ttl 900,
  secret_id_ttl 0, unlimited uses, `token_policies == [host-<name>]`, no
  default policy, and token and SecretID CIDRs equal to the /32 given. The Mac's
  /32 comes through the `tailscale ip -4` path, from a stand-in CLI.
- **Policy.** `host-devbox` names `secret/{data,metadata}/host/devbox/*`,
  `auth/token/lookup-self` and the `shared/opengateway` pair, nothing else.
- **Login.** The minted file holds exactly `role_id` and `secret_id` at mode
  0600, and its SecretID repeats the /32 and never expires. Login from the /32
  gives 200. `bao token lookup` shows `policies == [host-devbox]`, ttl ≤ 900
  and the bound CIDR. The token reads its own path (200), but gets 403 on
  homelab's path, the fleet's `secret/data/hosts/devbox`, a list of its own
  tree, and minting a SecretID.
- **Shared paths (S03).** The suite renders each policy as `openbao.nix` does:
  the template, plus the exact paths `nix/services/openbao-host-shared.json`
  grants that host. Since S05 devbox, homelab and macbook each read
  `shared/opengateway`: a devbox login reads data and metadata (200) and still
  gets 403 on homelab's tree; tokens with exactly `host-homelab` or
  `host-macbook` read it (200), and every one of the three gets 403 on another
  shared path (homelab also on a list of `shared/`). `host-homelab` and
  `host-macbook` name exactly that one extra pair. Every grant in the JSON is
  an exact path.
- **CIDR binding.** homelab's credential, bound to a tailnet /32, is refused
  from 127.0.0.1 (400, "source address … unauthorized").
- **Fleet service token.** The `fleetProvisionServicePolicy` text of
  `nix/services/openbao.nix` is rendered as Nix would and loaded. It has no
  `auth/approle/role/*` rule and has `auth/approle/role/fleet-host-*`. A token
  carrying it gets 403 when it mints a SecretID for `host-homelab`, rebinds
  that role's CIDRs, or reads its role-id, and the CIDRs stay as they were. The
  same token creates (with `token_policies` the string `fleet-host`), reads,
  mints a SecretID for, and deletes `fleet-host-test01`. The attacks on that
  policy are docs/ci-tests/bao-fleet.md.
- **No terminal leak.** `mint` refuses a tty stdout (`script`) and works into a
  pipe.
- **Rotate.** A second converge keeps the role_id and the existing SecretIDs.
  `prune` refuses an unknown `--keep`. After `rotate`, the old SecretID fails,
  the new one gives 200, one SecretID remains, and nothing secret was printed.
- **`bao-rotate` end to end.** This runs in a scratch repo with a throwaway age
  key and `BAO_ROTATE_SSH=""`. The first run creates `secrets/devbox.yaml`
  holding only `openbao-approle.json` and prints path, bytes and sha256 only.
  The stored credential logs in. The second run uses `sops set`, and after it
  the old SecretID fails and the new one works. A fleet host is refused, and so
  is a host with no `.sops.yaml` rule, before anything is minted.
- **`seed`, `put-env`, `put-value` (S04).** A scratch sops file (throwaway age
  key, throwaway values with comments, `export` and quotes) holds homelab's
  seven env keys plus one key outside the map. `openbao-hosts seed homelab`
  writes seven entries, each at its mapped path (`pi-opengateway.env` to
  `shared/opengateway`, the rest under `host/homelab/`), with exactly the
  parsed fields; the key outside the map is never written; nothing printed
  holds a value; a `host-homelab` token reads what was written. `seed homelab
  pi-whatsapp.env` writes only that path. A key outside the map, a host with no
  env keys, and an entry with a reserved field (`LD_PRELOAD`) are refused, the
  last before any write. `put-env` writes an env file from stdin; `put-value`
  stores a multi-line token list byte for byte; a reserved field name, an empty
  stdin and a bad KV path are refused.

## How to run

    scripts/test-bao-hosts.sh
    STRICT=1 scripts/test-bao-hosts.sh   # a missing bao/jq/curl fails

`bao` comes from PATH or `~/.nix-profile/bin` (`nix profile install
nixpkgs#openbao`). The `bao-rotate` and `seed` sections also need `sops`
and `age-keygen`.

## Runtime and SLA

About 12 s. Loopback only, temp dirs only (HOME is pointed at one, so no token
helper file lands in the real one), no real host, no sops file in the repo.
Budget is 60 s.

## Coverage result

107/107 pass with OpenBao 2.7.3 (nixpkgs pins 2.7.2). Each of these breaks
fails it with named checks: token_max_ttl set to 1h, the CIDR bindings dropped
(converge passes, and `mint` refuses the unbound role), the policy widened
to `secret/data/host/*` with `list`, and the fleet service grant widened back
to `auth/approle/role/*`.

## Known gaps

- CI has no `bao`, so in CI the suite SKIPs. It is a local pre-merge gate.
- Dev mode logs in from 127.0.0.1. The happy path is bound to 127.0.0.1/32
  through `OPENBAO_HOSTS_TEST_LOOPBACK=1`, which the script allows only for
  that one address. The real tailnet path (Serve sets X-Forwarded-For, and the
  /32 is matched against it) is a live check: docs/secrets.md, "One access
  file per host".
- The ssh hop of `just bao-rotate` is replaced by a local run.
