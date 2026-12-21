package rex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type CLI struct{}

func (CLI) Call(method string, args map[string]any) (map[string]any, error) {
	b, e := json.Marshal(args)
	if e != nil {
		return nil, e
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command("rex", "api", "call", method, string(b))
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if e := cmd.Run(); e != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = e.Error()
		}
		return nil, errors.New(msg)
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil {
		return nil, fmt.Errorf("rex answered %s with something that is not one JSON object: %w", method, e)
	}
	return v, nil
}

func (CLI) Run(args ...string) ([]byte, error) {
	var out, errOut bytes.Buffer
	cmd := exec.Command("rex", args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if e := cmd.Run(); e != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = e.Error()
		}
		return nil, fmt.Errorf("rex %s: %s", strings.Join(args[:min(2, len(args))], " "), msg)
	}
	return out.Bytes(), nil
}

func (CLI) Version(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "rex", "version").CombinedOutput()
}
