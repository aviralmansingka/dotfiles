package workflows

import (
	"testing"
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

func TestActivityOptionsBoundEveryStep(t *testing.T) {
	t.Parallel()
	options := activityOptions()

	if got, want := options.ScheduleToStartTimeout, 2*time.Minute; got != want {
		t.Fatalf("ScheduleToStartTimeout = %s, want %s", got, want)
	}
	if got, want := options.StartToCloseTimeout, 5*time.Minute; got != want {
		t.Fatalf("StartToCloseTimeout = %s, want %s", got, want)
	}
	if options.RetryPolicy == nil {
		t.Fatal("no retry policy: a failed step would either never retry or retry without limit")
	}
	if got, want := options.RetryPolicy.MaximumAttempts, int32(3); got != want {
		t.Fatalf("MaximumAttempts = %d, want %d", got, want)
	}
	nonRetryable := map[string]bool{}
	for _, name := range options.RetryPolicy.NonRetryableErrorTypes {
		nonRetryable[name] = true
	}
	for _, name := range []string{ports.CodeNotImplemented, FailureTypePermanent} {
		if !nonRetryable[name] {
			t.Fatalf("%q is retryable: a permanent refusal would burn every attempt", name)
		}
	}
	if got, want := milestoneTimeout, 30*time.Second; got != want {
		t.Fatalf("milestoneTimeout = %s, want %s", got, want)
	}
}

func TestDeployAndReadbackHaveTheirOwnBounds(t *testing.T) {
	t.Parallel()

	deploy := deployActivityOptions()
	if got, want := deploy.StartToCloseTimeout, 45*time.Minute; got != want {
		t.Fatalf("deploy StartToCloseTimeout = %s, want %s", got, want)
	}
	if got := deploy.StartToCloseTimeout; got <= activityOptions().StartToCloseTimeout {
		t.Fatalf("deploy bound %s does not exceed the generic step bound %s: the measured deploy is 22 minutes",
			got, activityOptions().StartToCloseTimeout)
	}
	if deploy.RetryPolicy == nil {
		t.Fatal("deploy has no retry policy")
	}
	if got, want := deploy.RetryPolicy.MaximumAttempts, int32(2); got != want {
		t.Fatalf("deploy MaximumAttempts = %d, want %d: a second attempt adopts the record a first one wrote, and a third costs another build", got, want)
	}
	assertPermanentIsNonRetryable(t, deploy)

	readback := readbackActivityOptions()
	if got, want := readback.StartToCloseTimeout, 10*time.Minute; got != want {
		t.Fatalf("readback StartToCloseTimeout = %s, want %s", got, want)
	}
	if got, want := readback.RetryPolicy.MaximumAttempts, int32(3); got != want {
		t.Fatalf("readback MaximumAttempts = %d, want %d: a control-plane query that timed out is worth re-asking", got, want)
	}
	assertPermanentIsNonRetryable(t, readback)
}

func assertPermanentIsNonRetryable(t *testing.T, options workflow.ActivityOptions) {
	t.Helper()
	nonRetryable := map[string]bool{}
	for _, name := range options.RetryPolicy.NonRetryableErrorTypes {
		nonRetryable[name] = true
	}
	for _, name := range []string{ports.CodeNotImplemented, FailureTypePermanent} {
		if !nonRetryable[name] {
			t.Fatalf("%q is retryable in %v", name, options.RetryPolicy.NonRetryableErrorTypes)
		}
	}
}

func TestEnrollStepOutlivesTheBootstrapGate(t *testing.T) {
	t.Parallel()
	options := enrollActivityOptions()

	const work = 25 * time.Minute
	if options.StartToCloseTimeout < work {
		t.Fatalf("enroll StartToCloseTimeout = %s, want at least %s so one attempt can wait for the bootstrap and retry the delivery",
			options.StartToCloseTimeout, work)
	}
	if options.StartToCloseTimeout > 45*time.Minute {
		t.Fatalf("enroll StartToCloseTimeout = %s, want a bound a human would still accept", options.StartToCloseTimeout)
	}
	if options.RetryPolicy == nil {
		t.Fatal("the enroll step has no retry policy")
	}
	if got := options.RetryPolicy.InitialInterval; got < 15*time.Second {
		t.Fatalf("enroll retry initial interval = %s, want at least 15s: a retry seconds later is what failed", got)
	}
	nonRetryable := map[string]bool{}
	for _, name := range options.RetryPolicy.NonRetryableErrorTypes {
		nonRetryable[name] = true
	}
	for _, name := range []string{ports.CodeNotImplemented, FailureTypePermanent} {
		if !nonRetryable[name] {
			t.Fatalf("the enroll retry policy would retry %q", name)
		}
	}
}
