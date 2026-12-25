package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestRevokeTokensInvalidatesAlreadyIssuedTokens(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	foreign := authorizeRequest("host-0002", "canary-02")
	if err := h.Service.AuthorizeHost(ctx, foreign); err != nil {
		t.Fatalf("AuthorizeHost(host-0002): %v", err)
	}

	own1 := h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")
	own2 := h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")
	theirs := h.Backend.IssueAppRoleToken("fleet-host-host-0002", "default")

	report, err := h.Service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}
	if report.Revoked != 2 {
		t.Fatalf("revoked = %d, want the two tokens issued to this host", report.Revoked)
	}
	if report.Remaining != 0 {
		t.Fatalf("remaining = %d, want none still carrying the host policy", report.Remaining)
	}

	remaining := h.Backend.Tokens()
	if len(remaining) != 1 || remaining[0] != theirs {
		t.Fatalf("tokens after revocation = %v, want only the foreign host's", remaining)
	}
	for _, revoked := range []string{own1, own2} {
		if contains(h.Backend.Tokens(), revoked) {
			t.Fatalf("token %q survived revocation", revoked)
		}
	}
	if revoked := h.Backend.Revoked(); len(revoked) != 2 {
		t.Fatalf("revoked accessors = %v, want two", revoked)
	}
}

func TestRevokeCredentialsDoesNotInvalidateIssuedTokens(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	issued := h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")

	report, err := h.Service.RevokeCredentials(ctx, req)
	if err != nil {
		t.Fatalf("RevokeCredentials: %v", err)
	}
	if !report.RoleDeleted {
		t.Fatalf("report = %+v, want the role deleted", report)
	}
	if names := h.Backend.RoleNames(); len(names) != 0 {
		t.Fatalf("roles survived: %v", names)
	}
	if tokens := h.Backend.Tokens(); len(tokens) != 1 || tokens[0] != issued {
		t.Fatalf("issued tokens after RevokeCredentials = %v, want the token to survive; deleting an AppRole does not invalidate it", tokens)
	}
	if revocations := h.Backend.Revoked(); len(revocations) != 0 {
		t.Fatalf("RevokeCredentials revoked %v; it must not touch issued tokens", revocations)
	}
}

func TestRevokeTokensIsIdempotent(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")

	first, err := h.Service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("first RevokeTokens: %v", err)
	}
	second, err := h.Service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("second RevokeTokens must not fail: %v", err)
	}
	if first.Revoked != 1 || second.Revoked != 0 {
		t.Fatalf("revocations = %d then %d, want 1 then 0", first.Revoked, second.Revoked)
	}
	if second.Remaining != 0 {
		t.Fatalf("remaining after the second pass = %d, want 0", second.Remaining)
	}
}

func TestRevokeTokensReportsWhatStayedWhenTheServerRefuses(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")
	h.Backend.FailRevokes(errors.New("permission denied on auth/token/revoke-accessor"))

	report, err := h.Service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("a refused accessor revocation is reported in the result, not as an error: %v", err)
	}
	if report.Revoked != 0 {
		t.Fatalf("revoked = %d, want none", report.Revoked)
	}
	if report.Remaining != 1 {
		t.Fatalf("remaining = %d, want the token that could not be revoked", report.Remaining)
	}
}

func TestRevokeTokensRefusesWhenAccessorsCannotBeListed(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	h.Backend.FailListTokenAccessors(errors.New("permission denied on auth/token/accessors"))

	if _, err := h.Service.RevokeTokens(ctx, req); err == nil {
		t.Fatal("revocation must fail when the issued tokens cannot be enumerated")
	}
}

func TestRevokeCredentialsRefusesAnotherHostsRole(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	foreign := authorizeRequest("host-0002", "canary-02")
	if err := h.Service.AuthorizeHost(ctx, foreign); err != nil {
		t.Fatalf("AuthorizeHost(host-0002): %v", err)
	}
	own := authorizeRequest("host-0001", "canary-01")
	if _, err := h.Service.RevokeCredentials(ctx, own); err != nil {
		t.Fatalf("RevokeCredentials for a host that was never authorized: %v", err)
	}
	if names := h.Backend.RoleNames(); len(names) != 1 || names[0] != "fleet-host-host-0002" {
		t.Fatalf("roles after revoking host-0001 = %v, want host-0002's role untouched", names)
	}
}

func TestRevocationLogCarriesNoAccessorValue(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	accessor := h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")
	if _, err := h.Service.RevokeTokens(ctx, req); err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}

	joined := strings.Join(h.Logger.Lines(), "\n")
	if strings.Contains(joined, accessor) {
		t.Fatalf("a log line carried the accessor value: %s", joined)
	}
	if !strings.Contains(joined, "accessors_revoked") {
		t.Fatalf("the log does not report the count that makes revocation auditable: %s", joined)
	}
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestRevokeTokensContinuesPastAnUnreadableAccessor(t *testing.T) {
	t.Parallel()
	h := newIdentityHarness(t)
	ctx := context.Background()

	req := authorizeRequest("host-0001", "canary-01")
	if err := h.Service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}
	h.Backend.MakeUnreadable(h.Backend.IssueToken(""))
	if _, err := h.Service.RevokeTokens(ctx, req); err == nil {
		t.Fatal("revocation must fail when no accessor can be looked up")
	}

	own := h.Backend.IssueAppRoleToken("fleet-host-host-0001", "default")
	report, err := h.Service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}
	if revoked := h.Backend.Revoked(); report.Revoked != 1 || report.Remaining != 0 || len(revoked) != 1 || revoked[0] != own {
		t.Fatalf("report = %+v, revoked = %v; want only the host's own token %q", report, revoked, own)
	}
}
