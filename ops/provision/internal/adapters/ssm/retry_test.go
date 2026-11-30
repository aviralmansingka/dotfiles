package ssm_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

// These tests cover the defence in depth behind the bootstrap gate: a delivery
// that fails for a reason another attempt could fix is retried inside a
// configured window, and every attempt mints its own single-use key.
//
// The window exists because the live run of 2026-11-30 did the opposite: three
// attempts inside a few seconds, all against the same host that was still
// installing its packages. A slow apt could alone fail a create. Reusing one key
// across attempts would be worse in the other direction — a host that consumed the
// key mid-join would answer "key already used" and a joined host would be reported
// broken — so each attempt mints a fresh key.

// retryFixture is the happy-path fixture with a fake clock and a configurable
// window, so a ten-minute retry window is asserted in microseconds.
func retryFixture(t *testing.T, window time.Duration, host *fakeHost) (*fixture, *fakeClock) {
	t.Helper()
	f := newFixture(t)
	f.host = host
	clock := newFakeClock()
	f.enrollClock = clock
	f.retryWindow = window
	return f, clock
}

// TestDeliveryRetriesInsideItsWindowWithAFreshKeyEveryTime proves the window: a
// delivery that keeps failing is attempted again after a growing backoff, each
// attempt mints its own key and cleans up its own parameter, and the wait stops at
// the window instead of running forever.
func TestDeliveryRetriesInsideItsWindowWithAFreshKeyEveryTime(t *testing.T) {
	t.Parallel()
	host := newFakeHost(t)
	host.mutate = func(result *ports.SSMRunResult) {
		result.Status = "Failed"
		result.ExitCode = 1
		result.Stderr = "dpkg was interrupted"
	}
	f, clock := retryFixture(t, 5*time.Minute, host)

	_, err := f.enroller(t).Enroll(context.Background(), f.request)
	if err == nil {
		t.Fatal("Enroll must fail when every delivery attempt fails")
	}
	if !strings.Contains(err.Error(), "did not succeed") {
		t.Fatalf("error does not report the delivery failure: %v", err)
	}

	attempts := len(f.host.requests)
	if attempts < 2 {
		t.Fatalf("delivery attempts = %d, want more than one: a transient failure must be retried", attempts)
	}
	// The window is the ceiling, and the backoff is exponential from 15 s.
	elapsed := clock.elapsed()
	if elapsed > 5*time.Minute {
		t.Fatalf("retrying lasted %s, past the %s window", elapsed, 5*time.Minute)
	}
	if len(clock.sleeps) == 0 {
		t.Fatal("the retry did not back off at all")
	}
	if clock.sleeps[0] != ssm.DefaultDeliveryRetryInterval {
		t.Fatalf("first backoff = %s, want %s", clock.sleeps[0], ssm.DefaultDeliveryRetryInterval)
	}
	for i := 1; i < len(clock.sleeps); i++ {
		if clock.sleeps[i] < clock.sleeps[i-1] && clock.sleeps[i] != ssm.DefaultDeliveryRetryMaxInterval {
			t.Fatalf("backoff is not exponential: %v", clock.sleeps)
		}
		if clock.sleeps[i] > ssm.DefaultDeliveryRetryMaxInterval {
			t.Fatalf("backoff %d = %s, over the %s cap", i+1, clock.sleeps[i], ssm.DefaultDeliveryRetryMaxInterval)
		}
	}

	// One fresh key per attempt, one parameter per attempt, one deletion per
	// attempt: nothing is reused and nothing is left behind.
	if f.minter.MintCount() != attempts {
		t.Fatalf("mints = %d for %d attempts, want one fresh key per attempt", f.minter.MintCount(), attempts)
	}
	if len(f.params.puts) != attempts {
		t.Fatalf("parameter writes = %d for %d attempts", len(f.params.puts), attempts)
	}
	if len(f.params.deletes) != attempts {
		t.Fatalf("parameter deletions = %d for %d attempts: every attempt cleans up after itself", len(f.params.deletes), attempts)
	}
	for _, delete := range f.params.deletes {
		if delete != parameterPath {
			t.Fatalf("an attempt deleted %q, want %q", delete, parameterPath)
		}
	}
}

// TestDeliveryRetryStopsOnSuccess proves the retry does not double a successful
// delivery: the first attempt fails on the transport, the second joins, and the
// result is the one the host reported.
func TestDeliveryRetryStopsOnSuccess(t *testing.T) {
	t.Parallel()
	host := newFakeHost(t)
	var attempts int
	host.mutate = func(result *ports.SSMRunResult) {
		attempts++
		if attempts == 1 {
			result.Status = "Failed"
			result.ExitCode = 1
			result.Stderr = "aws: not found"
		}
	}
	f, _ := retryFixture(t, 5*time.Minute, host)

	result, err := f.enroller(t).Enroll(context.Background(), f.request)
	if err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if result.DeviceID != "nABCDEF123" {
		t.Fatalf("device id = %q, want the id the host reported", result.DeviceID)
	}
	if len(f.host.requests) != 2 {
		t.Fatalf("delivery attempts = %d, want 2", len(f.host.requests))
	}
	if f.minter.MintCount() != 2 {
		t.Fatalf("mints = %d, want 2: the failed attempt's key is not reused", f.minter.MintCount())
	}
	if len(f.params.deletes) != 2 {
		t.Fatalf("parameter deletions = %d, want 2", len(f.params.deletes))
	}
}

// TestDeliveryDoesNotRetryAnIdentityRefusal keeps the window from spending keys on
// a refusal no retry can change: a node that joined with another tag is reported
// once, and the window does not re-mint.
func TestDeliveryDoesNotRetryAnIdentityRefusal(t *testing.T) {
	t.Parallel()
	host := newFakeHost(t)
	host.mutate = func(result *ports.SSMRunResult) {
		result.Stdout = `{"Self":{"ID":"nABCDEF123","HostName":"` + hostName + `","Tags":["tag:wrong"]}}`
	}
	f, clock := retryFixture(t, 5*time.Minute, host)

	_, err := f.enroller(t).Enroll(context.Background(), f.request)
	if err == nil {
		t.Fatal("Enroll must fail when the node joined with another tag")
	}
	if !strings.Contains(err.Error(), "approved tag") {
		t.Fatalf("error does not report the tag refusal: %v", err)
	}
	if len(f.host.requests) != 1 {
		t.Fatalf("delivery attempts = %d, want 1: a tag refusal is permanent", len(f.host.requests))
	}
	if f.minter.MintCount() != 1 {
		t.Fatalf("mints = %d, want 1", f.minter.MintCount())
	}
	if len(clock.sleeps) != 0 {
		t.Fatalf("the window slept %v for a permanent refusal", clock.sleeps)
	}
}
