package config_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/config"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

// TestShippedProfilesNameNoOutput: activation is always scripts/bootstrap.sh
// with the fleet profile, which appends its own `#fleet`, so a profile's
// flake_ref names a flake and a revision and never an output. A fragment here
// would claim an output the deploy never activates, and the remote validator
// refuses it, so the catalog is asserted fragment-free offline, at load.
func TestShippedProfilesNameNoOutput(t *testing.T) {
	t.Parallel()
	catalog, err := config.LoadProfiles(shippedProfiles)
	if err != nil {
		t.Fatalf("LoadProfiles(%s): %v", shippedProfiles, err)
	}
	for _, profile := range catalog.Profiles() {
		if strings.Contains(profile.FlakeRef, "#") {
			t.Fatalf("profile %q flake_ref %q carries a fragment; the deploy activates the fleet profile through bootstrap.sh, so the reference names the flake alone", profile.Name, profile.FlakeRef)
		}
		if err := domain.ValidateRemoteFlakeRef(profile.FlakeRef); err != nil {
			t.Fatalf("profile %q flake_ref is not deployable: %v", profile.Name, err)
		}
	}
}

// TestRexProfileMapsToTheManagedHostOutput pins the one reference the
// provisioning mission names: the logical profile `rex` is served by the pinned
// repository revision, stated as a contract so a change has to be deliberate.
func TestRexProfileMapsToTheManagedHostOutput(t *testing.T) {
	t.Parallel()
	catalog, err := config.LoadProfiles(shippedProfiles)
	if err != nil {
		t.Fatalf("LoadProfiles(%s): %v", shippedProfiles, err)
	}
	profile, ok := catalog.Profile("rex")
	if !ok {
		t.Fatalf("the shipped profile file has no %q profile", "rex")
	}
	if profile.FlakeRef != pinnedFlakeRef {
		t.Fatalf("profile %q flake_ref = %q, want %q", profile.Name, profile.FlakeRef, pinnedFlakeRef)
	}
}

// pinnedFlakeRef is the approved reference the catalog ships. It is fully
// qualified so a host with no checkout can fetch it, and it is pinned to one
// commit, so the revision the host records is the revision this review approved.
const pinnedFlakeRef = "git+https://github.com/aviralmansingka/dotfiles?rev=" + pinnedRevision

// pinnedRevision is the deploy-adapter commit in full. A commit cannot pin
// itself, so the catalog names the commit that carries the deploy path it runs.
const pinnedRevision = "704777b201e001fa6883426bd1205f1f18494f75"

// shippedFlakeRefPattern splits the shipped reference into the two parts a
// deploy needs: the git URL it fetches and the exact revision. Nothing may
// follow the revision: bootstrap.sh appends its own fragment. A part that does
// not match is a reference the host cannot use.
var shippedFlakeRefPattern = regexp.MustCompile(`^(git\+https://[A-Za-z0-9.-]+/[A-Za-z0-9._/-]+)\?rev=([0-9a-f]{40})$`)

// TestShippedProfileFlakeRefIsFullyQualifiedAndPinned is the blocker this change
// closes, asserted on the file the API actually loads: the ref must be a git URL
// (a host has no checkout to resolve a relative one against), must carry the full
// 40-character commit (a branch can move), and must name no attribute (the
// deploy activates the fleet profile). The repo is public, so the URL is the fetchable HTTPS form rather
// than a path on the provisioning host.
func TestShippedProfileFlakeRefIsFullyQualifiedAndPinned(t *testing.T) {
	t.Parallel()
	catalog, err := config.LoadProfiles(shippedProfiles)
	if err != nil {
		t.Fatalf("LoadProfiles(%s): %v", shippedProfiles, err)
	}
	profile, ok := catalog.Profile("rex")
	if !ok {
		t.Fatalf("the shipped profile file has no %q profile", "rex")
	}
	parts := shippedFlakeRefPattern.FindStringSubmatch(profile.FlakeRef)
	if parts == nil {
		t.Fatalf("profile %q flake_ref %q is not git+https://<host>/<path>?rev=<40 hex> with no fragment",
			profile.Name, profile.FlakeRef)
	}
	url, rev := parts[1], parts[2]
	if url != "git+https://github.com/aviralmansingka/dotfiles" {
		t.Fatalf("flake_ref git URL = %q, want the public repository", url)
	}
	if len(rev) != 40 {
		t.Fatalf("flake_ref revision = %q (%d characters), want a full 40-character commit id", rev, len(rev))
	}
	if rev != pinnedRevision {
		t.Fatalf("flake_ref revision = %q, want the deploy-adapter commit %q", rev, pinnedRevision)
	}
	// The refusal that blocks a live deploy is the remote validator's, not the
	// catalog loader's: assert the same value passes it.
	if err := domain.ValidateRemoteFlakeRef(profile.FlakeRef); err != nil {
		t.Fatalf("the shipped flake_ref is not deployable: %v", err)
	}
}

// TestUnknownProfileIsRejected proves a request cannot reach a provider with a
// profile name the catalog does not ship. The profile field is the only place a
// client could try to choose a flake target, so the refusal is the guarantee.
func TestUnknownProfileIsRejected(t *testing.T) {
	t.Parallel()
	catalog, err := config.LoadProfiles(shippedProfiles)
	if err != nil {
		t.Fatalf("LoadProfiles(%s): %v", shippedProfiles, err)
	}
	approved := catalog.Profiles()
	if len(approved) == 0 {
		t.Fatal("the shipped profile file has no profiles")
	}
	for _, name := range []string{"unknown", "REX", "rex-01", ""} {
		name := name
		t.Run("profile="+name, func(t *testing.T) {
			t.Parallel()
			_, err := catalog.Resolve(domain.CreateHostRequest{
				Provider: string(domain.ProviderAWS),
				Name:     "canary-01",
				Profile:  name,
				Region:   approved[0].Regions[0],
				Size:     "standard",
			})
			if err == nil {
				t.Fatalf("Resolve accepted unknown profile %q", name)
			}
			var invalid *domain.ValidationError
			if !errors.As(err, &invalid) {
				t.Fatalf("Resolve error for profile %q = %T (%v), want a *domain.ValidationError", name, err, err)
			}
			if invalid.Field != "profile" {
				t.Fatalf("Resolve error field for profile %q = %q, want %q", name, invalid.Field, "profile")
			}
		})
	}
}
