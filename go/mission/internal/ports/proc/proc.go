package proc

import (
	"context"
	"io"
	"syscall"
	"time"
)

type Spec struct {
	Path       string
	Argv       []string
	Dir        string
	Env        []string
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	OwnGroup   bool
	OwnSession bool
	WaitDelay  time.Duration
}

type Process interface {
	Pid() int
	Wait() error
	Signal(syscall.Signal) error
}

type Starter interface {
	Start(ctx context.Context, s Spec) (Process, error)
	LookPath(file string) (string, error)
}

func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	if x, ok := err.(interface{ ExitCode() int }); ok {
		return x.ExitCode()
	}
	return 1
}
