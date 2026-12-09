package application_test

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

type deleteHarness struct {
	*fakes.Harness
	HostID string
}

func newDeleteHarness(t *testing.T) *deleteHarness {
	t.Helper()
	harness := fakes.NewHarness(t)
	ctx := context.Background()
	principal := ports.Principal{ClientID: "test-client"}

	accepted, err := harness.Service.CreateHost(ctx, principal, "idem-key-0001", createRequest)
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if _, err := harness.Store.UpdateHost(ctx, accepted.HostID, func(h *domain.Host) error {
		h.MarkResource("i-0123456789abcdef0", "10.99.1.10", harness.Clock.Now())
		h.MarkDevice("n1234CNTRL", harness.Clock.Now())
		h.MarkReady("sha256:revision-1", "10.99.1.10", "https://canary-01.fleet.example", harness.Clock.Now())
		return nil
	}); err != nil {
		t.Fatalf("seed resource and device: %v", err)
	}
	return &deleteHarness{Harness: harness, HostID: accepted.HostID}
}

func (d *deleteHarness) startDelete(t *testing.T) application.AcceptedIDs {
	t.Helper()
	accepted, err := d.Service.DeleteHost(context.Background(), ports.Principal{ClientID: "test-client"}, d.HostID)
	if err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	return accepted
}

func (d *deleteHarness) tombstone(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if _, err := d.Store.UpdateHost(ctx, d.HostID, func(h *domain.Host) error {
		return h.CompleteTeardown(domain.NewTombstone(
			d.Clock.Now(),
			domain.CleanupSteps,
			nil,
			2,
		))
	}); err != nil {
		t.Fatalf("tombstone host: %v", err)
	}
}

func TestDeleteStartsOneTeardownAndCarriesTheResolvedShape(t *testing.T) {
	t.Parallel()
	d := newDeleteHarness(t)

	accepted := d.startDelete(t)
	if accepted.HostID != d.HostID {
		t.Fatalf("host id = %q, want %q", accepted.HostID, d.HostID)
	}
	if accepted.JobID != "delete-"+d.HostID {
		t.Fatalf("job id = %q, want delete-%s", accepted.JobID, d.HostID)
	}
	if teardowns := len(d.Orchestrator.DeleteSpecs()); teardowns != 1 {
		t.Fatalf("teardown operations started = %d, want exactly one", teardowns)
	}

	host := d.host(t)
	if host.State != domain.HostStateDeleting {
		t.Fatalf("host state = %q, want deleting", host.State)
	}
	if host.DeleteJobID != accepted.JobID {
		t.Fatalf("recorded delete job = %q, want %q", host.DeleteJobID, accepted.JobID)
	}
	if host.DeleteAttempts != 1 {
		t.Fatalf("delete attempts = %d, want 1", host.DeleteAttempts)
	}

	spec := d.deleteSpec(t, accepted.JobID)
	if spec.ResourceID != host.ResourceID {
		t.Fatalf("spec resource id = %q, want the recorded %q", spec.ResourceID, host.ResourceID)
	}
	if spec.DeviceID != host.DeviceID {
		t.Fatalf("spec device id = %q, want the recorded %q", spec.DeviceID, host.DeviceID)
	}
	if spec.Profile != host.Profile || spec.Size != host.Size || spec.Region != host.Region {
		t.Fatalf("spec shape = %s/%s/%s, want %s/%s/%s", spec.Profile, spec.Size, spec.Region, host.Profile, host.Size, host.Region)
	}
	if spec.Attempt != 1 {
		t.Fatalf("spec attempt = %d, want 1", spec.Attempt)
	}
}

func TestRepeatDeleteOfATombstonedHostStartsNoNewOperation(t *testing.T) {
	t.Parallel()
	d := newDeleteHarness(t)

	first := d.startDelete(t)
	d.tombstone(t)
	teardownsBefore := len(d.Orchestrator.DeleteSpecs())

	second := d.startDelete(t)
	if second.JobID != first.JobID {
		t.Fatalf("repeat delete answered with job %q, want the original %q", second.JobID, first.JobID)
	}
	if teardowns := len(d.Orchestrator.DeleteSpecs()); teardowns != teardownsBefore {
		t.Fatalf("repeat delete started %d teardown(s), want none", teardowns-teardownsBefore)
	}
	if attempts := d.host(t).DeleteAttempts; attempts != 1 {
		t.Fatalf("delete attempts = %d after a repeat, want 1", attempts)
	}

	d.Restart(false)
	third := d.startDelete(t)
	if third.JobID != first.JobID {
		t.Fatalf("repeat delete after restart answered with %q, want %q", third.JobID, first.JobID)
	}
	if teardowns := len(d.Orchestrator.DeleteSpecs()); teardowns != teardownsBefore {
		t.Fatalf("repeat delete after restart started %d teardown(s), want none", teardowns-teardownsBefore)
	}
}

func TestDeleteRetriesAPartialTeardownWithANewJob(t *testing.T) {
	t.Parallel()
	d := newDeleteHarness(t)

	first := d.startDelete(t)
	if _, err := d.Store.UpdateHost(context.Background(), d.HostID, func(h *domain.Host) error {
		h.MarkCleanupIncomplete([]domain.CleanupStep{domain.CleanupRemoveDevice}, d.Clock.Now())
		return nil
	}); err != nil {
		t.Fatalf("record partial teardown: %v", err)
	}
	d.Orchestrator.SetJob(ports.JobView{
		JobID:  first.JobID,
		HostID: d.HostID,
		Kind:   domain.JobKindDelete,
		State:  domain.JobFailed,
		Stage:  domain.StageDestroying,
		Error:  &domain.JobError{Code: ports.CodeTeardownIncomplete, Message: "incomplete", Retryable: true},
	})

	second := d.startDelete(t)
	if second.JobID == first.JobID {
		t.Fatalf("the retry reused the failed job id %q; Temporal would refuse to run it", second.JobID)
	}
	if !strings.HasPrefix(second.JobID, "delete-"+d.HostID) {
		t.Fatalf("retry job id = %q, want it derived from the host", second.JobID)
	}
	if starts := d.Orchestrator.StartCount(second.JobID); starts != 1 {
		t.Fatalf("the retry started %d time(s), want exactly one new operation", starts)
	}
	host := d.host(t)
	if host.DeleteAttempts != 2 {
		t.Fatalf("delete attempts = %d, want 2", host.DeleteAttempts)
	}
	if host.DeleteJobID != second.JobID {
		t.Fatalf("recorded delete job = %q, want the retry %q", host.DeleteJobID, second.JobID)
	}
}

func TestDeleteDoesNotStackASecondTeardownWhileOneIsRunning(t *testing.T) {
	t.Parallel()
	d := newDeleteHarness(t)

	first := d.startDelete(t)
	second := d.startDelete(t)
	if second.JobID != first.JobID {
		t.Fatalf("a second DELETE while the teardown runs answered with %q, want %q", second.JobID, first.JobID)
	}
	if teardowns := len(d.Orchestrator.DeleteSpecs()); teardowns != 1 {
		t.Fatalf("teardown operations started = %d, want exactly one", teardowns)
	}
}

func TestDeleteRefusesAForeignHost(t *testing.T) {
	t.Parallel()
	d := newDeleteHarness(t)

	_, err := d.Service.DeleteHost(context.Background(), ports.Principal{ClientID: "another-client"}, d.HostID)
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("error = %v, want not found for a host owned by another client", err)
	}
	if teardowns := len(d.Orchestrator.DeleteSpecs()); teardowns != 0 {
		t.Fatalf("teardown operations started = %d, want none", teardowns)
	}
	if host := d.host(t); host.State == domain.HostStateDeleting {
		t.Fatal("a refused delete marked the host deleting")
	}
}

func (d *deleteHarness) deleteSpec(t *testing.T, jobID string) ports.DeleteHostSpec {
	t.Helper()
	specs := d.Orchestrator.DeleteSpecs()
	for _, spec := range specs {
		if spec.JobID == jobID {
			return spec
		}
	}
	t.Fatalf("no teardown spec was recorded for job %q (recorded: %d)", jobID, len(specs))
	return ports.DeleteHostSpec{}
}

func (d *deleteHarness) host(t *testing.T) domain.Host {
	t.Helper()
	host, err := d.Store.GetHost(context.Background(), d.HostID)
	if err != nil {
		t.Fatalf("GetHost: %v", err)
	}
	return host
}
