package ssm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
	"github.com/aviralmansingka/dotfiles/ops/provision/internal/ports"
)

const (
	DefaultAgentTimeout = 4 * time.Minute

	DefaultAgentPollInterval = 5 * time.Second

	agentStatusOnline = "Online"
)

type AgentProbeConfig struct {
	Client       ClientConfig
	Timeout      time.Duration
	PollInterval time.Duration
}

type AgentProbe struct {
	client       *Client
	timeout      time.Duration
	pollInterval time.Duration
}

var _ ports.SSMAgentProbe = (*AgentProbe)(nil)

func NewAgentProbe(cfg AgentProbeConfig) (*AgentProbe, error) {
	client, err := NewClient(cfg.Client)
	if err != nil {
		return nil, err
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultAgentTimeout
	}
	interval := cfg.PollInterval
	if interval <= 0 {
		interval = DefaultAgentPollInterval
	}
	if interval > timeout {
		return nil, errors.New("ssm: agent poll interval must not exceed the agent timeout")
	}
	return &AgentProbe{client: client, timeout: timeout, pollInterval: interval}, nil
}

type describeInstanceInformation struct {
	InstanceInformationList []struct {
		InstanceID   string `json:"InstanceId"`
		PingStatus   string `json:"PingStatus"`
		LastPingTime string `json:"LastPingDateTime"`
	} `json:"InstanceInformationList"`
}

func (p *AgentProbe) AwaitRegistration(ctx context.Context, instanceID string) (ports.SSMAgentStatus, error) {
	if err := domain.ValidateInstanceID(instanceID); err != nil {
		return ports.SSMAgentStatus{}, err
	}
	deadline := time.Now().Add(p.timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	var last ports.SSMAgentStatus
	for {
		status, err := p.query(ctx, instanceID)
		if err != nil {
			return ports.SSMAgentStatus{}, err
		}
		last = status
		if status.Online {
			return status, nil
		}
		if !time.Now().Add(p.pollInterval).Before(deadline) {
			break
		}
		if waitErr := waitFor(ctx, p.pollInterval); waitErr != nil {
			return ports.SSMAgentStatus{}, waitErr
		}
	}
	return last, fmt.Errorf("wait for the ssm agent on %s: %w", instanceID, &domain.AgentNotRegisteredError{
		InstanceID: instanceID,
		Waited:     p.timeout,
		PingStatus: last.PingStatus,
	})
}

func (p *AgentProbe) query(ctx context.Context, instanceID string) (ports.SSMAgentStatus, error) {
	result, err := p.client.run(ctx,
		"ssm", "describe-instance-information",
		"--filters", "Key=InstanceIds,Values="+instanceID,
		"--output", "json",
	)
	if err != nil {
		return ports.SSMAgentStatus{}, fmt.Errorf("ssm: describe instance information for %s: %w", instanceID, err)
	}
	var decoded describeInstanceInformation
	if err := json.Unmarshal([]byte(result.Stdout), &decoded); err != nil {
		return ports.SSMAgentStatus{}, fmt.Errorf("ssm: describe-instance-information reply is not JSON: %w", err)
	}
	for _, info := range decoded.InstanceInformationList {
		if info.InstanceID != instanceID {
			continue
		}
		status := ports.SSMAgentStatus{
			InstanceID: info.InstanceID,
			PingStatus: info.PingStatus,
			Online:     info.PingStatus == agentStatusOnline,
		}
		if parsed, err := time.Parse(time.RFC3339, info.LastPingTime); err == nil {
			status.LastPing = parsed
		}
		return status, nil
	}
	return ports.SSMAgentStatus{InstanceID: instanceID}, nil
}

func waitFor(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("ssm: wait: %w", ctx.Err())
	case <-timer.C:
		return nil
	}
}
