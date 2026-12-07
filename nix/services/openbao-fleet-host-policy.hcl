# Policy fleet-host: the one ACL policy every fleet host's AppRole carries
# (mission openbao-secret-delivery, S05). Rendered by nix/services/openbao.nix to
# ~/.config/openbao/policies/fleet-host.hcl and loaded by
# `openbao-hosts converge`, which replaces @APPROLE_ACCESSOR@ with the accessor
# of the `approle/` auth mount (only known on the running cluster, e.g.
# auth_approle_e10670a4). scripts/test-bao-fleet.sh loads this same text into a
# dev-mode server, and ops/provision's fleet_host_policy_test.go reads it.
#
# One fixed document for every fleet host, so the provisioning service never
# writes a policy: its own policy has no `sys/policies/acl` grant, and it may
# attach exactly `fleet-host` to a `fleet-host-*` role and nothing else.
#
# What scopes it to one host is ACL templating on the login's entity alias.
# AppRole login stamps `role_name` into the alias metadata itself, after any
# SecretID metadata, so a SecretID cannot spoof it, and the role name is
# `fleet-host-<host id>`. A token of role fleet-host-host-0001 therefore reads
# secret/data/hosts/fleet-host-host-0001/* and no other host's tree. A token
# whose alias has no role_name (it did not come from this mount) gets no grant
# from the templated paths at all. AppRole role names cannot contain `/`, so the
# segment cannot climb out of hosts/.
#
# Read only, on data and metadata. No list, no write, no `default` policy (the
# role sets token_no_default_policy). Shared paths are appended from the
# "fleet-host" entry of nix/services/openbao-host-shared.json, the same exact,
# read-only form the workstation hosts get.
path "secret/data/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*" {
  capabilities = ["read"]
}

path "secret/metadata/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*" {
  capabilities = ["read"]
}

# The token's own metadata, so `bao token lookup` works on the host (the same
# one self-service line the workstation host policies keep).
path "auth/token/lookup-self" {
  capabilities = ["read"]
}
