package config_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/config"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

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

const pinnedFlakeRef = "git+https://github.com/aviralmansingka/dotfiles?rev=" + pinnedRevision

const pinnedRevision = "704777b201e001fa6883426bd1205f1f18494f75"

var shippedFlakeRefPattern = regexp.MustCompile(`^(git\+https://[A-Za-z0-9.-]+/[A-Za-z0-9._/-]+)\?rev=([0-9a-f]{40})$`)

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
	if err := domain.ValidateRemoteFlakeRef(profile.FlakeRef); err != nil {
		t.Fatalf("the shipped flake_ref is not deployable: %v", err)
	}
}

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
