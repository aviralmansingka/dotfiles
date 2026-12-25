package openbao_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/application"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/testsupport/fakes"
)

func TestIdentityAdminRevokesIssuedTokensByAccessor(t *testing.T) {
	t.Parallel()
	server := newFakeBao(t)
	admin := server.admin(t)
	ctx := context.Background()

	req := authorizeRequestFor("host-0001", "canary-01")
	identity, err := domain.NewHostIdentity(req.HostID, req.Name)
	if err != nil {
		t.Fatalf("NewHostIdentity: %v", err)
	}
	foreign, err := domain.NewHostIdentity("host-0002", "canary-02")
	if err != nil {
		t.Fatalf("NewHostIdentity: %v", err)
	}

	shared := domain.FleetHostPolicyName
	server.accessors["accessor-own-1"] = fakeAccessor{Policies: []string{"default", shared}, RoleName: identity.RoleName}
	server.accessors["accessor-own-2"] = fakeAccessor{Policies: []string{shared}, RoleName: identity.RoleName}
	server.accessors["accessor-foreign"] = fakeAccessor{Policies: []string{"default", shared}, RoleName: foreign.RoleName}

	accessors, err := admin.ListTokenAccessors(ctx)
	if err != nil {
		t.Fatalf("ListTokenAccessors: %v", err)
	}
	if len(accessors) != 3 {
		t.Fatalf("accessors = %v, want three", accessors)
	}

	info, found, err := admin.LookupTokenAccessor(ctx, "accessor-own-2")
	if err != nil {
		t.Fatalf("LookupTokenAccessor: %v", err)
	}
	if !found || info.Accessor != "accessor-own-2" {
		t.Fatalf("lookup = %+v, %v; want the accessor", info, found)
	}
	if info.RoleName != identity.RoleName {
		t.Fatalf("role name = %q, want %q from the token's meta", info.RoleName, identity.RoleName)
	}

	if _, found, err := admin.LookupTokenAccessor(ctx, "accessor-missing"); err != nil || found {
		t.Fatalf("lookup of a missing accessor = %v, %v; want not found", found, err)
	}

	if err := admin.RevokeTokenAccessor(ctx, "accessor-own-1"); err != nil {
		t.Fatalf("RevokeTokenAccessor: %v", err)
	}
	if err := admin.RevokeTokenAccessor(ctx, "accessor-own-2"); err != nil {
		t.Fatalf("RevokeTokenAccessor: %v", err)
	}

	remaining, err := admin.ListTokenAccessors(ctx)
	if err != nil {
		t.Fatalf("ListTokenAccessors: %v", err)
	}
	if len(remaining) != 1 || remaining[0] != "accessor-foreign" {
		t.Fatalf("accessors after revocation = %v, want only the foreign host's token", remaining)
	}
	if got := server.revokedAccessors; len(got) != 2 {
		t.Fatalf("server-side revocations = %v, want two", got)
	}
}

func TestIdentityAdminRefusesATokenAccessorThatWouldWidenThePath(t *testing.T) {
	t.Parallel()
	server := newFakeBao(t)
	admin := server.admin(t)
	ctx := context.Background()

	for _, accessor := range []string{"", "   "} {
		if err := admin.RevokeTokenAccessor(ctx, accessor); err == nil {
			t.Fatalf("accessor %q was accepted for revocation", accessor)
		}
		if _, _, err := admin.LookupTokenAccessor(ctx, accessor); err == nil {
			t.Fatalf("accessor %q was accepted for lookup", accessor)
		}
	}
	if len(server.revokedAccessors) != 0 {
		t.Fatalf("server-side revocations = %v, want none", server.revokedAccessors)
	}
}

func TestRevocationEndToEndInvalidatesIssuedTokensAndBlocksNewLogins(t *testing.T) {
	t.Parallel()
	server := newFakeBao(t)
	admin := server.admin(t)
	ctx := context.Background()

	req := authorizeRequestFor("host-0001", "canary-01")
	identity, err := domain.NewHostIdentity(req.HostID, req.Name)
	if err != nil {
		t.Fatalf("NewHostIdentity: %v", err)
	}
	service, err := application.NewIdentityService(application.IdentityDeps{
		Backend:  admin,
		Delivery: fakes.NewBootstrap(),
		Logger:   &fakes.Logger{},
	})
	if err != nil {
		t.Fatalf("NewIdentityService: %v", err)
	}
	if err := service.AuthorizeHost(ctx, req); err != nil {
		t.Fatalf("AuthorizeHost: %v", err)
	}

	server.accessors["accessor-issued"] = fakeAccessor{Policies: []string{"default", domain.FleetHostPolicyName}, RoleName: identity.RoleName}
	server.accessors["accessor-other"] = fakeAccessor{Policies: []string{"default", domain.FleetHostPolicyName}, RoleName: "fleet-host-host-0002"}

	report, err := service.RevokeTokens(ctx, req)
	if err != nil {
		t.Fatalf("RevokeTokens: %v", err)
	}
	if report.Revoked != 1 {
		t.Fatalf("revoked = %d, want the one issued token", report.Revoked)
	}
	if report.Remaining != 0 {
		t.Fatalf("remaining = %d, want none", report.Remaining)
	}
	if _, found, err := admin.LookupTokenAccessor(ctx, "accessor-issued"); err != nil || found {
		t.Fatalf("the issued token survived revocation (found=%v err=%v)", found, err)
	}
	if _, found, err := admin.LookupTokenAccessor(ctx, "accessor-other"); err != nil || !found {
		t.Fatalf("another host's token was revoked (found=%v err=%v)", found, err)
	}

	credentials, err := service.RevokeCredentials(ctx, req)
	if err != nil {
		t.Fatalf("RevokeCredentials: %v", err)
	}
	if !credentials.RoleDeleted {
		t.Fatalf("credential revocation = %+v, want the role deleted", credentials)
	}
	if _, ok := server.roles[identity.RoleName]; ok {
		t.Fatal("the AppRole survived credential revocation")
	}
}

func TestRevokeTokensErrorIsSanitized(t *testing.T) {
	t.Parallel()
	server := newFakeBao(t)
	admin := server.admin(t)
	ctx := context.Background()

	service, err := application.NewIdentityService(application.IdentityDeps{
		Backend:  admin,
		Delivery: fakes.NewBootstrap(),
		Logger:   &fakes.Logger{},
	})
	if err != nil {
		t.Fatalf("NewIdentityService: %v", err)
	}
	server.failNext = 10

	_, err = service.RevokeTokens(ctx, authorizeRequestFor("host-0001", "canary-01"))
	if err == nil {
		t.Fatal("a failing accessor listing must be reported")
	}
	var identityErr *domain.IdentityError
	if !errors.As(err, &identityErr) {
		t.Fatalf("error = %T (%v), want a domain identity error", err, err)
	}
	if strings.Contains(err.Error(), "management-token-value") {
		t.Fatalf("the error carried the management token: %v", err)
	}
}

func authorizeRequestFor(hostID, name string) ports.AuthorizeRequest {
	return ports.AuthorizeRequest{
		HostID:        hostID,
		Name:          name,
		Profile:       "rex",
		SecretBundles: []string{"bao:secret/data/hosts/" + domain.HostRolePrefix + hostID + "/canary"},
	}
}

func TestLookupOfADanglingAccessorIsUnreadableNotMissing(t *testing.T) {
	t.Parallel()
	server := newFakeBao(t)
	admin := server.admin(t)
	server.accessors["accessor-dangling"] = fakeAccessor{Dangling: true}
	if _, found, err := admin.LookupTokenAccessor(context.Background(), "accessor-dangling"); found || !errors.Is(err, ports.ErrTokenUnreadable) {
		t.Fatalf("lookup of a dangling accessor = %v, %v; want ErrTokenUnreadable", found, err)
	}
}
