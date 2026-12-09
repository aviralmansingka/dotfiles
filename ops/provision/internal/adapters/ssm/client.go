package ssm

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/aviralmansingka/dotfiles/ops/provision/internal/domain"
)

const maxCapturedOutput = 64 << 10

type Command struct {
	Name string
	Args []string
	Env  []string
}

type Result struct {
	Stdout string
	Stderr string
}

type Executor interface {
	Exec(ctx context.Context, cmd Command) (Result, error)
}

type CLIExecutor struct{}

var _ Executor = CLIExecutor{}

func (CLIExecutor) Exec(ctx context.Context, cmd Command) (Result, error) {
	process := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	process.Env = append(os.Environ(), cmd.Env...)
	stdout := &limitedBuffer{limit: maxCapturedOutput}
	stderr := &limitedBuffer{limit: maxCapturedOutput}
	process.Stdout = stdout
	process.Stderr = stderr
	err := process.Run()
	return Result{Stdout: stdout.String(), Stderr: stderr.String()}, err
}

type limitedBuffer struct {
	limit int
	buf   bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

type ClientConfig struct {
	Binary   string
	Region   string
	Executor Executor
}

type Client struct {
	binary   string
	region   string
	executor Executor
}

func NewClient(cfg ClientConfig) (*Client, error) {
	binary := cfg.Binary
	if binary == "" {
		binary = DefaultBinary
	}
	if strings.ContainsAny(binary, `/\ `) {
		return nil, fmt.Errorf("ssm: binary %q must be a bare executable name", binary)
	}
	region := cfg.Region
	if region == "" {
		region = DefaultRegion
	}
	if err := domain.ValidateAWSRegion(region); err != nil {
		return nil, fmt.Errorf("ssm: region: %w", err)
	}
	executor := cfg.Executor
	if executor == nil {
		executor = CLIExecutor{}
	}
	return &Client{binary: binary, region: region, executor: executor}, nil
}

func (c *Client) Region() string { return c.region }

func (c *Client) env() []string {
	return []string{
		"AWS_DEFAULT_REGION=" + c.region,
		"AWS_PAGER=",
	}
}

func (c *Client) run(ctx context.Context, args ...string) (Result, error) {
	result, err := c.executor.Exec(ctx, Command{Name: c.binary, Args: args, Env: c.env()})
	if err != nil {
		step := "aws"
		if len(args) > 1 {
			step = "aws " + args[0] + " " + args[1]
		}
		detail := domain.SanitizeMessage(result.Stderr)
		if detail == "operation failed" {
			detail = domain.SanitizeMessage(err.Error())
		}
		return result, fmt.Errorf("%s: %w: %s", step, err, detail)
	}
	return result, nil
}

func notFound(err error, needles ...string) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}
