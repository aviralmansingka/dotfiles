# bao-fleet — CI test suite

## Purpose

This suite guards the fleet hosts' OpenBao identity after mission
openbao-secret-delivery, S05. It answers two questions against a real
OpenBao. Can a token that holds only the fleet provisioning service's policy
still turn a role it writes into a read of a path outside the fleet hosts'
trees? And does a fleet host, given the provisioner's wrapped SecretID, end up
with a credential that reads its own tree and the shared Open Gateway key and
nothing else?

## Overview

Before S05 the service token could do both of these:

- write a `fleet-host-*` role carrying any existing policy (`host-homelab`);
- write `sys/policies/acl/fleet-policy-*` for any path and attach it.

Either way it could mint a SecretID, log in and read, for example,
`secret/data/host/homelab/*`. Now the service authors no policy. Every fleet
host role carries the one fixed `fleet-host` policy,
`nix/services/openbao-fleet-host-policy.hcl`, which ACL-templates each
host's tree on the AppRole role name. `allowed_parameters` on
`auth/approle/role/fleet-host-*` in `fleetProvisionServicePolicy` pins
`token_policies` to exactly the string `fleet-host`.

The suite starts a throwaway `bao server -dev` on a random loopback port. It
loads the service policy lifted out of `nix/services/openbao.nix`, and it
loads `fleet-host` through `openbao-hosts fleet-policy`, which converge also
calls. It kills the server at the end.

Entry: `scripts/test-bao-fleet.sh`. Its `# Paths:` header names the module,
the template, the shared-path JSON, the host policy, `openbao-hosts.sh`,
bao-exec and `scripts/bootstrap.sh`.

## What the suite covers

- **Attacks (each must be 403 and reach no read).** Every attack runs with a
  token that holds only the service policy, and each then tries role-id,
  SecretID, login and a read of `secret/data/host/homelab/probe`:
  - A: `token_policies="host-homelab"`;
  - A': the comma-joined `"fleet-host,host-homelab"`;
  - A'': the list `["fleet-host","host-homelab"]`;
  - A''': the `policies` alias;
  - A4: the per-field `…/policies` endpoint;
  - B: `PUT sys/policies/acl/fleet-policy-x`, then a role naming it.

  Refused roles are not created, and the existing role keeps exactly
  `[fleet-host]`.
- **Other widenings (403).** These are refused:
  - a JSON list `["fleet-host"]`;
  - `token_no_default_policy=false`;
  - `bind_secret_id=false`;
  - `token_type`;
  - a custom RoleID or SecretID;
  - SecretID `metadata` or `cidr_list`;
  - any write to `host-homelab`;
  - reading any policy.
- **Fixed policy.** `openbao-hosts fleet-policy` loads `fleet-host` with the
  live approle accessor in the template and no placeholder left.
- **Legitimate flow.** The service creates `fleet-host-test01` with the
  provisioner's exact body, reads its role-id and mints a response-wrapped
  SecretID. `scripts/bootstrap.sh approle <role_id>` then unwraps it into the
  default bao-exec file:
  - the file is 0600 and holds exactly `role_id` and `secret_id`;
  - its directory is created 0700;
  - nothing secret is printed;
  - a rerun is a no-op;
  - another RoleID is refused;
  - `--force` with the spent token gets HTTP 400 and keeps the file;
  - the role name is refused as a RoleID.

  The login carries exactly `[fleet-host]`. It reads its own tree, data and
  metadata, and `shared/opengateway`. It gets 403 on:
  - another fleet host's tree;
  - `host/homelab/*`;
  - another shared path;
  - lists of `shared/` and `hosts/`;
  - writes to its own tree;
  - `secret/data/fleet/*`.

  The service's `lookup-accessor` reports `meta.role_name`, which revocation
  attributes by. bao-exec with the default credential file hands the child
  `OPENGATEWAY_API_KEY`, and exits 72 on another host's tree.
- **Before.** `SERVICE_POLICY_REV=<rev>` loads that revision's policy instead
  and requires every attack to succeed. This is the before/after record.

## How to run

    scripts/test-bao-fleet.sh
    STRICT=1 scripts/test-bao-fleet.sh                        # missing bao fails
    SERVICE_POLICY_REV=<pre-S05 rev> STRICT=1 scripts/test-bao-fleet.sh

## Runtime and SLA

About 3 s. Loopback only, temp dirs only. Budget is 30 s.

## Coverage result

56/56 pass with OpenBao 2.7.3. The before run against the pre-S05 policy
passes 7/7: every attack writes 204 and reads the homelab probe with 200. Each
of these breaks fails it:

- `sys/policies/acl/fleet-policy-*` write restored: B writes 204;
- `token_policies` loosened to the glob `["fleet-host*"]`: A' writes 204 and
  reads 200, because a comma-joined string matches a glob.

## Known gaps

- CI has no `bao`, so in CI the suite SKIPs. It is a local pre-merge gate.
- Dev mode is not the lab: Serve, the tailnet and a fleet host's real network
  path are live checks (docs/provisioning.md).
