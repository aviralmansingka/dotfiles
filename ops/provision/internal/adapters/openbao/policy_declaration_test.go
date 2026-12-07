package openbao_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/openbao"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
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
//  2. no `sys/` path is granted at all (since S05 of openbao-secret-delivery the
//     service authors no policy; before, `sys/policies/acl/fleet-policy-*` let
//     it write a policy for any path and attach it to a role it created), and
//     no AppRole path but `fleet-host-*`, so the token cannot reach the
//     workstation (`host-*`) or agent (`pi-*`) roles;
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
		{domain.AppRolePathPrefix + domain.HostRolePrefix + "*", []string{"create", "read", "update", "delete", "list"}, "EnsureAppRole, ReadRoleID, DeleteAppRole, MintSecretID"},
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
		if strings.HasPrefix(path, "sys/") {
			t.Errorf("nix/services/openbao.nix: the declared service policy grants sys/ path %q; the service writes no policy and needs no sys/ access (a policy grant lets it read any KV path through a role it creates)", path)
		}
	}
	if strings.Contains(policy, domain.LegacyHostPolicyPrefix) {
		t.Errorf("nix/services/openbao.nix: the declared service policy still names %s*; the per-host policies are retired", domain.LegacyHostPolicyPrefix)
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

// TestDeclaredServicePolicyPinsTheFleetHostRole is the S05 half of the
// declaration test: the AppRole rule carries `allowed_parameters`, its
// `token_policies` admits exactly the string "fleet-host" (no glob, no second
// value), the deprecated `policies` alias and every key that would widen a role
// are absent, and every key the adapter sends is listed with a value the adapter
// actually sends. OpenBao refuses an unlisted key or value with 403, so a drift
// either way fails here first. scripts/test-bao-fleet.sh proves the same
// stanza against a real dev-mode server.
func TestDeclaredServicePolicyPinsTheFleetHostRole(t *testing.T) {
	source := readOpenBaoModule(t)
	policy := extractNixString(t, source, "fleetProvisionServicePolicy")
	rolePath := domain.AppRolePathPrefix + domain.HostRolePrefix + "*"
	body := ruleBody(t, policy, rolePath)
	allowed := allowedParameters(t, body)
	if allowed == nil {
		t.Fatalf("nix/services/openbao.nix: %q has no allowed_parameters; without it the service can attach any policy to a role it creates", rolePath)
	}

	if got := allowed["token_policies"]; len(got) != 1 || got[0] != `"`+domain.FleetHostPolicyName+`"` {
		t.Errorf("token_policies admits %v; it must admit exactly [\"%s\"]", got, domain.FleetHostPolicyName)
	}
	for key, values := range allowed {
		for _, value := range values {
			if strings.ContainsAny(value, "*+,") {
				t.Errorf("allowed_parameters %q admits %s; a glob or a comma-joined value reopens the policy route", key, value)
			}
		}
	}
	for _, key := range []string{"*", "policies", "token_type", "token_period", "period", "token_bound_cidrs", "secret_id_bound_cidrs", "bound_cidr_list", "role_id", "secret_id", "metadata", "cidr_list", "token_num_uses", "local_secret_ids"} {
		if _, ok := allowed[key]; ok {
			t.Errorf("allowed_parameters lists %q; it widens a fleet host role or bypasses the token_policies pin", key)
		}
	}
	for key, want := range map[string]string{"token_no_default_policy": "true", "bind_secret_id": "true"} {
		if got := allowed[key]; len(got) != 1 || got[0] != want {
			t.Errorf("allowed_parameters %q = %v, want exactly [%s]", key, got, want)
		}
	}

	// Every key the adapter sends, with the value it sends, must pass.
	sent := openbao.RoleWriteBody(ports.IdentityRole{
		TokenTTL: domain.AuthorizationTokenTTL, TokenMax: domain.MaxAuthorizationTokenTTL,
		SecretIDTTL: domain.LoginSecretIDTTL, SecretIDUses: domain.LoginSecretIDUses,
	})
	for key, value := range sent {
		values, ok := allowed[key]
		if !ok {
			t.Errorf("the adapter sends %q, which allowed_parameters does not list: every role write would be a 403", key)
			continue
		}
		if len(values) == 0 {
			continue
		}
		rendered := fmt.Sprintf("%v", value)
		if text, isString := value.(string); isString {
			rendered = `"` + text + `"`
		}
		if !contains(values, rendered) {
			t.Errorf("the adapter sends %s = %s, which allowed_parameters (%v) refuses", key, rendered, values)
		}
	}
	// The SecretID destroy body is the other write under this rule.
	if _, ok := allowed["secret_id_accessor"]; !ok {
		t.Error("allowed_parameters does not list secret_id_accessor, so retiring a SecretID by accessor would be a 403")
	}
}

// ruleBody returns the text between the braces of `path "<path>" { … }`,
// matching nested braces, so a rule with an allowed_parameters block is read
// whole.
func ruleBody(t *testing.T, document, path string) string {
	t.Helper()
	marker := fmt.Sprintf("path %q", path)
	start := strings.Index(document, marker)
	if start < 0 {
		t.Fatalf("the policy has no rule for %q", path)
	}
	open := strings.Index(document[start:], "{")
	if open < 0 {
		t.Fatalf("the rule for %q has no body", path)
	}
	depth := 0
	for i := start + open; i < len(document); i++ {
		switch document[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return document[start+open+1 : i]
			}
		}
	}
	t.Fatalf("the rule for %q is not closed", path)
	return ""
}

var allowedEntryRE = regexp.MustCompile(`"([^"]+)"\s*=\s*\[([^\]]*)\]`)
var allowedValueRE = regexp.MustCompile(`"[^"]*"|[^\s,]+`)

// allowedParameters parses `allowed_parameters = { "k" = [v, …] … }` into key ->
// the raw HCL values (strings keep their quotes, so "true" and true differ).
// It returns nil when the rule has no such block.
func allowedParameters(t *testing.T, body string) map[string][]string {
	t.Helper()
	start := strings.Index(body, "allowed_parameters")
	if start < 0 {
		return nil
	}
	open := strings.Index(body[start:], "{")
	end := strings.Index(body[start:], "}")
	if open < 0 || end < open {
		t.Fatalf("allowed_parameters is not a block: %s", body[start:])
	}
	block := body[start+open+1 : start+end]
	out := map[string][]string{}
	for _, match := range allowedEntryRE.FindAllStringSubmatch(block, -1) {
		out[match[1]] = append([]string{}, allowedValueRE.FindAllString(match[2], -1)...)
	}
	if len(out) == 0 {
		t.Fatalf("allowed_parameters parsed to no entries; the parser and the module have drifted apart:\n%s", block)
	}
	return out
}
