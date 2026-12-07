package openbao_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

// This file is the regression test for the defect that made every live teardown
// fail with `403 permission denied` (artifacts/006/step-04.md §10.2): the
// management token this adapter reads did not carry the capabilities its own
// revocation path calls, and nothing in the repository said which capabilities it
// should carry, so a policy defect and a code defect looked identical from the
// outside.
//
// The policy now lives in `nix/services/openbao.nix` (`fleetProvisionServicePolicy`)
// and names the token's whole policy set (`fleetProvisionTokenPolicies`). This
// test reads that declaration — the file, not a copy of it — and asserts:
//
//  1. every endpoint the adapter calls has its capability in the declaration, so
//     the two cannot drift silently;
//  2. no `sys/` path wider than the two narrow ones the service needs is granted,
//     because "add sudo on sys/* until it works" is exactly the shortcut the
//     policy exists to prevent, and no AppRole path but `fleet-host-*`, so the
//     token cannot reach the workstation (`host-*`) or agent (`pi-*`) roles;
//  3. the policy name is in the token's declared set, so the token a re-mint
//     produces actually carries the document.
//
// It reads text only: no OpenBao, no cluster, no network. An offline test cannot
// prove the cluster agrees; the live capability proof does that (docs/provisioning.md
// §13.5).
func TestDeclaredServicePolicyGrantsAdapterEndpoints(t *testing.T) {
	source := readOpenBaoModule(t)
	policy := extractNixString(t, source, "fleetProvisionServicePolicy")
	rules := parsePolicyRules(t, policy)

	// The adapter's own endpoints, expressed with the domain constants so a
	// renamed path fails here as well as at the live cluster.
	required := []struct {
		path string
		caps []string
		// why is the call site that needs this grant.
		why string
	}{
		{domain.TokenAccessorsPath, []string{"sudo", "list"}, "ListTokenAccessors (identity.go)"},
		{domain.TokenLookupAccessorPath, []string{"sudo", "update"}, "LookupTokenAccessor (identity.go)"},
		{domain.TokenRevokeAccessorPath, []string{"sudo", "update"}, "RevokeTokenAccessor (identity.go)"},
		{domain.AppRolePathPrefix + domain.HostRolePrefix + "*", []string{"create", "read", "update", "delete", "list"}, "EnsureAppRole, ReadAppRole, DeleteAppRole, MintSecretID"},
		{"sys/policies/acl/" + domain.HostPolicyPrefix + "*", []string{"create", "read", "update", "delete"}, "EnsurePolicy, DeletePolicy"},
		{"secret/data/fleet/*", []string{"read"}, "tailscale-oauth reference"},
		{"secret/metadata/fleet/*", []string{"read", "list"}, "role claim metadata"},
		{domain.RoleClaimPathPrefix + "*", []string{"create", "read", "update", "delete"}, "AppRole ownership claim"},
		{domain.HostKVPathPrefix + "*", []string{"create", "read", "update", "delete", "list"}, "host canaries"},
		{domain.HostMetadataPathPrefix + "*", []string{"read", "list", "delete"}, "host canary metadata"},
	}

	for _, want := range required {
		got, ok := rules[want.path]
		if !ok {
			t.Errorf("nix/services/openbao.nix: the declared service policy has no rule for path %q, which %s calls", want.path, want.why)
			continue
		}
		have := map[string]bool{}
		for _, c := range got {
			have[c] = true
		}
		for _, c := range want.caps {
			if !have[c] {
				t.Errorf("nix/services/openbao.nix: path %q lacks capability %q (needed by %s); declared: %v", want.path, c, want.why, got)
			}
		}
	}

	for _, path := range sortedKeys(rules) {
		if !strings.HasPrefix(path, "sys/") {
			continue
		}
		if path != "sys/policies/acl/"+domain.HostPolicyPrefix+"*" {
			t.Errorf("nix/services/openbao.nix: the declared service policy grants sys/ path %q; the service needs only sys/policies/acl/%s* and no wider sys/* access", path, domain.HostPolicyPrefix)
		}
	}

	// The AppRole grant stays on the provisioner's own `fleet-host-` roles. Any
	// other `auth/approle/role/...` rule (above all the bare `*`) would let the
	// management token mint a SecretID for, or rebind, a workstation role
	// (`host-homelab`) or an agent role (`pi-*`) and read that identity's secrets.
	for _, path := range sortedKeys(rules) {
		if !strings.HasPrefix(path, domain.AppRolePathPrefix) {
			continue
		}
		if path != domain.AppRolePathPrefix+domain.HostRolePrefix+"*" {
			t.Errorf("nix/services/openbao.nix: the declared service policy grants AppRole path %q; the service needs only %s%s* and must not reach the workstation or agent roles", path, domain.AppRolePathPrefix, domain.HostRolePrefix)
		}
	}

	set := extractNixList(t, source, "fleetProvisionTokenPolicies")
	if !contains(set, "fleet-provision-service") {
		t.Errorf("nix/services/openbao.nix: fleetProvisionTokenPolicies %v does not name fleet-provision-service, so a re-minted management token would not carry the policy", set)
	}
}

// readOpenBaoModule returns the text of the module that declares the policy. The
// test runs with the package directory as its working directory, so the module is
// five levels up. A missing file is a failure, not a skip: the declaration is the
// thing under test.
func readOpenBaoModule(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "..", "nix", "services", "openbao.nix")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// nixIndentedString pulls the body of `name = ” … ”;` out of a Nix file. The
// policies in that module are all Nix indented strings, so the body is the policy
// document verbatim.
func extractNixString(t *testing.T, source, name string) string {
	t.Helper()
	marker := name + " = ''"
	start := strings.Index(source, marker)
	if start < 0 {
		t.Fatalf("nix/services/openbao.nix: no %q declaration", name)
	}
	body := source[start+len(marker):]
	end := strings.Index(body, "'';")
	if end < 0 {
		t.Fatalf("nix/services/openbao.nix: %q is not an indented string closed by '';", name)
	}
	return body[:end]
}

// extractNixList pulls the string entries out of `name = [ "a" "b" ];`.
func extractNixList(t *testing.T, source, name string) []string {
	t.Helper()
	start := strings.Index(source, name+" = [")
	if start < 0 {
		t.Fatalf("nix/services/openbao.nix: no %q declaration", name)
	}
	body := source[start:]
	end := strings.Index(body, "];")
	if end < 0 {
		t.Fatalf("nix/services/openbao.nix: %q is not a list closed by ];", name)
	}
	var entries []string
	for _, match := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(body[:end], -1) {
		entries = append(entries, match[1])
	}
	return entries
}

var policyRuleRE = regexp.MustCompile(`(?s)path\s+"([^"]+)"\s*\{([^}]*)\}`)
var capabilityRE = regexp.MustCompile(`"([a-z]+)"`)

// parsePolicyRules reads the HCL rules into path → capabilities.
func parsePolicyRules(t *testing.T, document string) map[string][]string {
	t.Helper()
	rules := map[string][]string{}
	for _, match := range policyRuleRE.FindAllStringSubmatch(document, -1) {
		rule := match[2]
		capsStart := strings.Index(rule, "capabilities")
		if capsStart < 0 {
			t.Fatalf("policy rule for %q has no capabilities", match[1])
		}
		var caps []string
		for _, cap := range capabilityRE.FindAllStringSubmatch(rule[capsStart:], -1) {
			caps = append(caps, cap[1])
		}
		rules[match[1]] = caps
	}
	if len(rules) == 0 {
		t.Fatalf("the declared policy parsed to no rules; the parser and the module have drifted apart")
	}
	return rules
}

func sortedKeys(rules map[string][]string) []string {
	keys := make([]string, 0, len(rules))
	for key := range rules {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
