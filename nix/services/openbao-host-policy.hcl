path "secret/data/host/@HOST@/*" {
  capabilities = ["read"]
}

path "secret/metadata/host/@HOST@/*" {
  capabilities = ["read"]
}

path "auth/token/lookup-self" {
  capabilities = ["read"]
}
