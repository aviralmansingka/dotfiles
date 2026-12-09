# "fleet-host" entry of nix/services/openbao-host-shared.json, the same exact,
path "secret/data/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*" {
  capabilities = ["read"]
}

path "secret/metadata/hosts/{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}/*" {
  capabilities = ["read"]
}

path "auth/token/lookup-self" {
  capabilities = ["read"]
}
