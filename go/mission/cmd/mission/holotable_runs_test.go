package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/holotable"
	"mission.local/prototype/internal/ui/runrail"
)

type railRex struct {
	layouts []map[string]any
}

func (f *railRex) Call(method string, a map[string]any) (map[string]any, error) {
	switch method {
	case "target.resolve":
		return map[string]any{"results": []any{map[string]any{"target": map[string]any{"session_id": "session:1"}}}}, nil
	case "session.view":
		return map[string]any{"windows": []any{map[string]any{"window_id": "window:1", "layers": []any{
			map[string]any{"kind": "tiled", "blocks": []any{map[string]any{"block_id": "block:holo"}}}}}}}, nil
	case "session.new_layer":
		f.layouts = append(f.layouts, a)
		return map[string]any{"layer_id": "layer:9", "block_ids": []any{"block:9"}}, nil
	}
	return nil, fmt.Errorf("unexpected %s", method)
}

func (f *railRex) Run(args ...string) ([]byte, error) {
	return nil, errors.New("no shell in this test")
}

func TestHolotableRunsWorkInTheMissionsWorktree(t *testing.T) {
	tree := t.TempDir()
	r := holotableRuns{attempt: func(handle string) (string, string, string, error) {
		switch handle {
		case "dotfiles/run-commands":
			return tree, "laptop", "laptop", nil
		case "dotfiles/elsewhere":
			return tree, "ec2-a", "laptop", nil
		case "dotfiles/gone":
			return filepath.Join(tree, "gone"), "laptop", "laptop", nil
		}
		return "", "", "", errors.New("no such mission")
	}}
	cases := []struct {
		msg      bus.Message
		dir, err string
	}{
		{bus.Message{Channel: "general"}, "", ""},
		{bus.Message{Channel: "general", Labels: map[string]string{"mission.handle": "dotfiles/run-commands"}}, tree, ""},
		{bus.Message{Channel: "m/dotfiles/run-commands"}, tree, ""},
		{bus.Message{Channel: "m/dotfiles/elsewhere"}, "", "dotfiles/elsewhere runs on ec2-a; this is laptop, so commands run here"},
		{bus.Message{Channel: "m/dotfiles/gone"}, "", "dotfiles/gone's worktree " + filepath.Join(tree, "gone") + " is gone, so commands run here"},
		{bus.Message{Channel: "m/dotfiles/unknown"}, "", ""},
	}
	for _, c := range cases {
		dir, err := r.Workdir(c.msg)
		got := ""
		if err != nil {
			got = err.Error()
		}
		if dir != c.dir || got != c.err {
			t.Errorf("%s %v: %q %q, want %q %q", c.msg.Channel, c.msg.Labels, dir, got, c.dir, c.err)
		}
	}
}

func TestHolotableRunsOpenTheRailInRex(t *testing.T) {
	state := t.TempDir()
	env := map[string]string{"REX_BLOCK": "block:holo", "XDG_STATE_HOME": state}
	fake := &railRex{}
	r := holotableRuns{vault: "/vault", profile: "commander", rex: fake, exe: "/bin/mission", env: func(k string) string { return env[k] }}
	t.Setenv("SHELL", "/bin/sh")
	got, err := r.Run(holotable.RunRequest{Message: 12, Thread: 10, Channel: "general", Cwd: "/work", Scripts: []string{"make", "make test"}})
	if err != nil || got != "run #12: 2 commands in a float" {
		t.Fatalf("Run: %q %v", got, err)
	}
	block := fake.layouts[0]["layout"].(map[string]any)["block"].(map[string]any)
	command := block["options"].(map[string]any)["command"].([]any)
	line := command[3].(string)
	spec := strings.Trim(line[strings.LastIndex(line, " ")+1:], "'")
	if block["label"] != "run #12 rail" || command[0] != "/bin/sh" || command[1] != "-l" ||
		!strings.HasPrefix(line, "exec env 'MISSION_STATE=/vault' ") || !strings.Contains(line, "'MISSION_ACTOR=commander' '/bin/mission' holotable rail '") {
		t.Fatalf("rail float: %v %q", block["label"], command)
	}
	s, err := runrail.ReadSpec(spec)
	if err != nil || s.Message != 12 || s.Thread != 10 || s.Cwd != "/work" || s.Place.Window != "window:1" || filepath.Dir(spec) != filepath.Join(state, "mission", "runs") {
		t.Fatalf("spec %s: %+v %v", spec, s, err)
	}
	env["REX_BLOCK"] = ""
	if _, err := r.Run(holotable.RunRequest{Scripts: []string{"ls"}}); err == nil || !strings.Contains(err.Error(), "REX_BLOCK is unset") {
		t.Fatalf("outside Rex: %v", err)
	}
}
