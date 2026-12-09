package ssm_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/ssm"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

func retryFixture(t *testing.T, window time.Duration, host *fakeHost) (*fixture, *fakeClock) {
	t.Helper()
	f := newFixture(t)
	f.host = host
	clock := newFakeClock()
	f.enrollClock = clock
	f.retryWindow = window
	return f, clock
}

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
