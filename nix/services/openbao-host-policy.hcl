# Host policy host-@HOST@. Rendered by nix/services/openbao.nix, one file per
# entry in its `hosts` list (`@HOST@` is replaced at evaluation time), and
# loaded into the cluster by `openbao-hosts converge`. The flake owns the
# document; scripts/test-bao-hosts.sh loads this same template into a dev-mode
# server, so the offline proof and the cluster see one text.
#
# The prefix is `secret/data/host/<name>/`, singular, on purpose: the fleet
# provisioner owns `secret/data/hosts/` (ops/provision HostKVPathPrefix; its
# service policy can create and delete anything under it), so a workstation's
# paths live in a tree that service cannot write. OpenBao's `*` is a prefix
# glob on the whole path, so `hosts/*` never matches `host/…`.
#
# Read only, and only this host's tree: no list, no write, no other host's path.
# Paths shared between hosts are appended per host from
# nix/services/openbao-host-shared.json (exact paths, read only). The role
# sets token_no_default_policy, so this document is the token's whole grant.
path "secret/data/host/@HOST@/*" {
  capabilities = ["read"]
}

# Version numbers and timestamps of the same tree, so a consumer can tell a
# rotated value from a stale one.
path "secret/metadata/host/@HOST@/*" {
  capabilities = ["read"]
}

# The token's own metadata, so `bao token lookup` works on the host itself (the
# S02 acceptance reads policies and TTL that way). It is the one self-service
# line of OpenBao's `default` policy this token keeps; it reveals nothing but
# this token.
path "auth/token/lookup-self" {
  capabilities = ["read"]
}
