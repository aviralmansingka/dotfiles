package openbao_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

const accessorTemplate = "{{identity.entity.aliases.@APPROLE_ACCESSOR@.metadata.role_name}}"

const openGatewayPath = "shared/opengateway"

func TestFleetHostPolicyGrantsOpenGatewayAndNothingBeyondTheHostTree(t *testing.T) {
	rendered := renderFleetHostPolicy(t)
	rules := parsePolicyRules(t, rendered)

	ownData := domain.HostKVPathPrefix + accessorTemplate + "/*"
	ownMetadata := domain.HostMetadataPathPrefix + accessorTemplate + "/*"
	allowed := map[string]string{
		ownData:                              "the host's own KV tree",
		ownMetadata:                          "the host's own KV metadata",
		"secret/data/" + openGatewayPath:     "the shared Open Gateway key",
		"secret/metadata/" + openGatewayPath: "the shared Open Gateway key's metadata",
		"auth/token/lookup-self":             "the token's own metadata",
	}

	if caps := rules["secret/data/"+openGatewayPath]; !equalCaps(caps, "read") {
		t.Errorf("fleet-host policy: secret/data/%s has capabilities %v, want exactly [read]", openGatewayPath, caps)
	}
	if caps := rules[ownData]; !equalCaps(caps, "read") {
		t.Errorf("fleet-host policy: %s has capabilities %v, want exactly [read]", ownData, caps)
	}
	for _, path := range sortedKeys(rules) {
		why, ok := allowed[path]
		if !ok {
			t.Errorf("fleet-host policy grants %q %v, which is outside the host's own paths and the Open Gateway key", path, rules[path])
			continue
		}
		if !equalCaps(rules[path], "read") {
			t.Errorf("fleet-host policy: %s (%s) has capabilities %v, want exactly [read]", path, why, rules[path])
		}
	}
	if strings.Contains(rendered, "allowed_parameters") || strings.Contains(rendered, "deny") {
		t.Errorf("fleet-host policy carries parameter or deny rules; it is a pure read grant:\n%s", rendered)
	}
}

func TestFleetHostPolicyTemplateResolvesToTheProvisionersLayout(t *testing.T) {
	rules := parsePolicyRules(t, renderFleetHostPolicy(t))
	identity, err := domain.NewHostIdentity("host-0001", "canary-01")
	if err != nil {
		t.Fatalf("NewHostIdentity: %v", err)
	}
	foreign, err := domain.NewHostIdentity("host-0002", "canary-02")
	if err != nil {
		t.Fatalf("NewHostIdentity: %v", err)
	}
	resolved := map[string][]string{}
	for path, caps := range rules {
		resolved[strings.ReplaceAll(path, accessorTemplate, identity.RoleName)] = caps
	}
	reads := func(path string) bool {
		for pattern, caps := range resolved {
			if !equalCaps(caps, "read") {
				continue
			}
			if pattern == path || (strings.HasSuffix(pattern, "*") && strings.HasPrefix(path, strings.TrimSuffix(pattern, "*"))) {
				return true
			}
		}
		return false
	}
	if domain.HostKVDir(identity.RoleName) != identity.KVPath {
		t.Fatalf("HostKVDir(%s) = %q, KVPath = %q", identity.RoleName, domain.HostKVDir(identity.RoleName), identity.KVPath)
	}
	if !reads(identity.CanaryPath()) {
		t.Errorf("a token of %s cannot read its own canary %s under the rendered policy", identity.RoleName, identity.CanaryPath())
	}
	if !reads("secret/data/" + openGatewayPath) {
		t.Errorf("a token of %s cannot read secret/data/%s", identity.RoleName, openGatewayPath)
	}
	for _, path := range []string{
		foreign.CanaryPath(),
		identity.KVPath + "-other/canary",
		"secret/data/hosts/host-0001/canary",
		"secret/data/host/homelab/pi-telegram",
		"secret/data/shared/other",
		"secret/data/fleet/tailscale-oauth",
		"secret/data/fleet/identity/roles/" + identity.RoleName,
	} {
		if reads(path) {
			t.Errorf("a token of %s can read %s", identity.RoleName, path)
		}
	}
}

func renderFleetHostPolicy(t *testing.T) string {
	t.Helper()
	module := readOpenBaoModule(t)
	for _, want := range []string{
		`fleetHostPolicy = builtins.readFile ./openbao-fleet-host-policy.hcl + sharedReadRules "fleet-host";`,
		`"openbao/policies/fleet-host.hcl".text = fleetHostPolicy;`,
	} {
		if !strings.Contains(module, want) {
			t.Fatalf("nix/services/openbao.nix no longer contains %s; update this test with the rendering", want)
		}
	}
	services := filepath.Join("..", "..", "..", "..", "..", "nix", "services")
	template, err := os.ReadFile(filepath.Join(services, "openbao-fleet-host-policy.hcl"))
	if err != nil {
		t.Fatalf("read the fleet-host policy template: %v", err)
	}
	if !strings.Contains(string(template), accessorTemplate) {
		t.Fatalf("the fleet-host template no longer keys on %s", accessorTemplate)
	}
	raw, err := os.ReadFile(filepath.Join(services, "openbao-host-shared.json"))
	if err != nil {
		t.Fatalf("read openbao-host-shared.json: %v", err)
	}
	var shared map[string][]string
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatalf("parse openbao-host-shared.json: %v", err)
	}
	paths, ok := shared["fleet-host"]
	if !ok {
		t.Fatal(`openbao-host-shared.json has no "fleet-host" entry`)
	}
	var out strings.Builder
	out.Write(template)
	for _, path := range paths {
		fmt.Fprintf(&out, "\npath %q {\n  capabilities = [\"read\"]\n}\npath %q {\n  capabilities = [\"read\"]\n}\n",
			"secret/data/"+path, "secret/metadata/"+path)
	}
	return out.String()
}

func equalCaps(caps []string, want ...string) bool {
	got := append([]string(nil), caps...)
	sort.Strings(got)
	sort.Strings(want)
	return strings.Join(got, ",") == strings.Join(want, ",")
}
