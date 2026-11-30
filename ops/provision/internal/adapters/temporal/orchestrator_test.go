package temporaladapter_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"go.temporal.io/sdk/client"

	temporaladapter "github.com/aviralmansingka/dotfiles/ops/provision/internal/adapters/temporal"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/testsupport/fakes"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/workflows"
)

const testDeleteDeviceID = "device-7f3c9a"

// captureRun is a client.WorkflowRun that never reaches a server.
type captureRun struct{ id, runID string }

func (r captureRun) GetID() string                      { return r.id }
func (r captureRun) GetRunID() string                   { return r.runID }
func (r captureRun) GetFirstExecutionRunID() string     { return r.runID }
func (r captureRun) Get(_ context.Context, _ any) error { return errors.New("capture: no result") }
func (r captureRun) GetWithOptions(context.Context, any, client.WorkflowRunGetOptions) error {
	return errors.New("capture: no result")
}

// captureClient records what a start sends. It embeds the client interface and
// overrides the single method the orchestrator calls, so a test observes the
// exact payload without a live Temporal server.
type captureClient struct {
	client.Client
	workflowType string
	options      client.StartWorkflowOptions
	args         []any
}

func (c *captureClient) ExecuteWorkflow(_ context.Context, options client.StartWorkflowOptions, workflow any, args ...any) (client.WorkflowRun, error) {
	c.options = options
	c.workflowType, _ = workflow.(string)
	c.args = args
	return captureRun{id: options.ID, runID: "run-" + options.ID}, nil
}

// TestStartDeleteHostForwardsTheWholeDeleteSpec: every field the use case fills
// on ports.DeleteHostSpec has to reach the workflow input. A teardown that
// arrives without Profile, Size, DeviceID, or Attempt cannot re-derive the
// Terraform variables, cannot remove the tailnet device, and cannot tell a retry
// from the run it retries, so the live provider refuses the destroy.
func TestStartDeleteHostForwardsTheWholeDeleteSpec(t *testing.T) {
	t.Parallel()

	cli := &captureClient{}
	orch, err := temporaladapter.NewOrchestrator(cli, "provision", "provision-tasks", &fakes.Logger{})
	if err != nil {
		t.Fatalf("NewOrchestrator: %v", err)
	}

	spec := ports.DeleteHostSpec{
		JobID:         "delete-host-01J8Z-2",
		HostID:        "host-01J8Z",
		Name:          "atlas-gpu-1",
		Provider:      domain.ProviderAWS,
		Profile:       "gpu-l4",
		Region:        "us-east-1",
		Size:          "g5.xlarge",
		ResourceID:    testInstanceID,
		DeviceID:      testDeleteDeviceID,
		SecretBundles: []string{"secret/data/provision/aws"},
		Attempt:       2,
	}

	if _, err := orch.StartDeleteHost(context.Background(), spec); err != nil {
		t.Fatalf("StartDeleteHost: %v", err)
	}
	if cli.workflowType != workflows.DeleteHostWorkflowName {
		t.Fatalf("started workflow %q, want %q", cli.workflowType, workflows.DeleteHostWorkflowName)
	}
	if len(cli.args) != 1 {
		t.Fatalf("start carried %d args, want 1", len(cli.args))
	}
	got, ok := cli.args[0].(workflows.DeleteHostInput)
	if !ok {
		t.Fatalf("start arg has type %T, want workflows.DeleteHostInput", cli.args[0])
	}

	want := workflows.DeleteHostInput{
		Spec: workflows.HostSpec{
			HostID:        spec.HostID,
			Name:          spec.Name,
			Provider:      string(spec.Provider),
			Profile:       spec.Profile,
			Region:        spec.Region,
			Size:          spec.Size,
			SecretBundles: spec.SecretBundles,
		},
		JobID:      spec.JobID,
		ResourceID: spec.ResourceID,
		DeviceID:   spec.DeviceID,
		Attempt:    spec.Attempt,
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("delete workflow input dropped fields:\n want %#v\n  got %#v", want, got)
	}
}
