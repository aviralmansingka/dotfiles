package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
)

func postedEvidence(a mission.Attempt) ([]string, error) {
	var refs []string
	for _, ev := range a.Evidence {
		data, err := platform.BoundedFile(ev.Path, 16<<20)
		if err != nil || mission.Digest(data) != ev.Hash {
			return nil, mission.Problem("evidence_changed", "posted evidence changed or is unavailable: %s", ev.Path)
		}
		refs = append(refs, ev.Path+" sha256="+ev.Hash)
	}
	return refs, nil
}

func cliMissionPost(ctx context.Context, b bus.Store, args platform.Args, in bus.PostInput) (bus.PostResult, error) {
	var zero bus.PostResult
	verdict, hasVerdict := in.Labels["verdict"]
	if in.Labels["kind"] == "verdict" || hasVerdict {
		if in.Labels["kind"] != "verdict" || verdict != "pass" && verdict != "fail" {
			return zero, mission.Problem("usage", "verdict posts need kind=verdict and verdict=pass|fail")
		}
	}
	handle := strings.TrimPrefix(in.Channel, "m/")
	if handle == in.Channel || strings.Count(handle, "/") != 1 {
		return zero, mission.Problem("usage", "evidence and verdict posts need a mission step thread")
	}
	if h := os.Getenv("MISSION_HANDLE"); h != "" && h != handle {
		return zero, mission.Problem("run_mismatch", "post channel does not match MISSION_HANDLE")
	}
	paths := args.Flags["evidence"]
	if len(paths) > 16 {
		return zero, mission.Problem("usage", "post accepts at most 16 evidence files")
	}
	for key := range in.Labels {
		if strings.HasPrefix(key, "evidence.") {
			return zero, mission.Problem("usage", "evidence labels are supplied by --evidence")
		}
	}
	var evidence []mission.Evidence
	for i, path := range paths {
		if strings.TrimSpace(path) == "" {
			return zero, mission.Problem("invalid_evidence", "evidence needs a file path")
		}
		path, err := filepath.Abs(path)
		if err != nil {
			return zero, err
		}
		data, err := platform.BoundedFile(path, 16<<20)
		if err != nil {
			return zero, mission.Problem("invalid_evidence", "%s: %v", path, err)
		}
		ev := mission.Evidence{Path: path, Hash: mission.Digest(data)}
		evidence = append(evidence, ev)
		in.Labels[fmt.Sprintf("evidence.%d.path", i+1)] = ev.Path
		in.Labels[fmt.Sprintf("evidence.%d.sha256", i+1)] = ev.Hash
	}
	vault := platform.Fallback(os.Getenv("MISSION_VAULT"), "~/vault")
	store, err := vaultfs.Open(vault)
	if err != nil {
		return zero, err
	}
	s := newApp(store, checks.New(), hostCatalog{}, gitworktree.Workspace{}, "mission "+args.At(0))
	r, err := s.load(handle)
	if err != nil {
		return zero, err
	}
	envRun := platform.Fallback(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT"))
	if run := in.Labels["run"]; run != "" && envRun != "" && run != envRun {
		return zero, mission.Problem("run_mismatch", "post run does not match MISSION_RUN")
	}
	run := platform.Fallback(in.Labels["run"], envRun)
	if run == "" {
		step := platform.Fallback(in.Labels["step"], os.Getenv("MISSION_STEP"))
		if a := r.State.Claim(step); a != nil {
			run = a.ID
		}
	}
	a, err := mission.FindAttempt(&r.State, run)
	if err != nil {
		return zero, err
	}
	if step := in.Labels["step"]; step != "" && step != a.Step {
		return zero, mission.Problem("run_mismatch", "post step does not match run %s", run)
	}
	if step := os.Getenv("MISSION_STEP"); step != "" && step != a.Step {
		return zero, mission.Problem("run_mismatch", "post run does not match MISSION_STEP")
	}
	root := r.State.Steps[a.Step].ThreadID
	if root == 0 || in.Re != 0 && in.Re != root {
		return zero, mission.Problem("run_mismatch", "post must use the thread for %s run %s", a.Step, run)
	}
	thread, err := b.Read(ctx, bus.ReadFilter{Thread: root, Limit: 1})
	if err != nil {
		return zero, err
	}
	if len(thread) == 0 || thread[0].Channel != in.Channel || thread[0].Re != 0 || thread[0].Labels["step"] != a.Step {
		return zero, mission.Problem("run_mismatch", "stored step thread does not match the bus")
	}
	in.Re = root
	in.Labels["step"], in.Labels["run"] = a.Step, run
	if err := bus.ValidLabels(in.Labels, false); err != nil {
		return zero, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return zero, mission.Problem("usage", "post text must not be empty")
	}
	if in.IdempotencyKey != "" {
		for after := int64(0); ; {
			messages, err := b.Read(ctx, bus.ReadFilter{Author: in.Author, After: after, Limit: 1000})
			if err != nil {
				return zero, err
			}
			for _, old := range messages {
				if old.IdempotencyKey == in.IdempotencyKey {
					if old.Channel != in.Channel || old.Re != in.Re || old.Text != in.Text || !reflect.DeepEqual(old.Labels, in.Labels) {
						return zero, &bus.IdempotencyConflict{OriginalID: old.ID}
					}
				}
			}
			if len(messages) < 1000 {
				break
			}
			after = messages[len(messages)-1].ID
		}
	} else {
		in.IdempotencyKey = mission.UID("post-")
	}
	request := in
	request.Mentions = nil
	data, _ := json.Marshal(request)
	finger := mission.Digest(data)
	id := "post-" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey))
	_, err = s.update(handle, func(r *mission.Record) error {
		for _, attempt := range r.State.Attempts {
			for _, old := range attempt.Events {
				if old.ID == id {
					if attempt.ID != run || old.Fingerprint != finger {
						return mission.Problem("event_conflict", "post idempotency key reused with different content")
					}
					return mission.ErrNoWrite
				}
			}
		}
		if err := requireOpen(*r); err != nil {
			return err
		}
		a, err := runFor(r, run)
		if err != nil {
			return err
		}
		if r.State.Steps[a.Step].ThreadID != in.Re {
			return mission.Problem("run_mismatch", "step thread changed while posting")
		}
		count := len(evidence)
		if verdict != "" {
			count++
		}
		if len(a.Events)+count > 4096 {
			return mission.Problem("event_limit", "attempt event limit reached")
		}
		now := mission.Now()
		appendEvent := func(kind, summary, verdict string) {
			eventID := id
			if count > 0 {
				eventID += "/" + strconv.Itoa(count)
			}
			a.Events = append(a.Events, mission.Event{ID: eventID, Type: kind, At: now, Tool: "mission", Actor: in.Author, Summary: summary, Verdict: verdict, Fingerprint: finger})
			count++
		}
		count = 0
		for _, ev := range evidence {
			found := false
			for i, old := range a.Evidence {
				if old.Path == ev.Path {
					a.Evidence[i], found = ev, true
					break
				}
			}
			if !found {
				a.Evidence = append(a.Evidence, ev)
			}
			appendEvent("evidence", ev.Path+" sha256="+ev.Hash, "")
		}
		if verdict != "" {
			appendEvent("verdict", in.Text, verdict)
		}
		a.Updated = now
		return nil
	})
	if err != nil {
		return zero, err
	}
	result, err := b.Post(ctx, in)
	if err != nil {
		result.Message.IdempotencyKey = in.IdempotencyKey
	}
	return result, err
}
