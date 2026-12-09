package terraform

import (
	"bytes"
	"context"
	"os"
	"os/exec"
)

type Command struct {
	Dir  string
	Name string
	Args []string
	Env  []string
}

type Result struct {
	Stdout string
	Stderr string
}

type CommandRunner interface {
	Run(ctx context.Context, cmd Command) (Result, error)
}

type ExecRunner struct{}

var _ CommandRunner = ExecRunner{}

func (ExecRunner) Run(ctx context.Context, cmd Command) (Result, error) {
	process := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	process.Dir = cmd.Dir
	process.Env = append(os.Environ(), cmd.Env...)
	var stdout, stderr bytes.Buffer
	process.Stdout = &stdout
	process.Stderr = &stderr
	err := process.Run()
	return Result{Stdout: stdout.String(), Stderr: stderr.String()}, err
}
