package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
)

type Ask struct {
	ID          string `json:"id"`
	Handle      string `json:"handle"`
	Step        string `json:"step,omitempty"`
	Attempt     string `json:"attempt,omitempty"`
	Kind        string `json:"kind"`
	Text        string `json:"text"`
	At          string `json:"at"`
	DeliveredAt string `json:"delivered_at,omitempty"`
	DeliveredTo string `json:"delivered_to,omitempty"`
}

type askListing struct {
	Handle    string        `json:"handle"`
	Pending   []bus.Message `json:"pending"`
	Delivered []bus.Message `json:"delivered"`
}

type askReceipt struct {
	Message bus.Message `json:"message"`
	Next    string      `json:"next"`
}

type askInput struct {
	Text, Step, Attempt, Kind, Author, To, Recommend, IdempotencyKey string
	Options                                                          []string
	Legacy                                                           *Ask
}

func (s *App) ask(h string, in askInput) (askReceipt, error) {
	var zero askReceipt
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		return zero, mission.Problem("usage", "mission ask needs one question: mission ask %s STEP --text QUESTION", h)
	}
	if in.Kind != "" && in.Kind != "blocked" && in.Kind != "question" && in.Kind != "decision" {
		return zero, mission.Problem("usage", "ask kind must be blocked, question, or decision")
	}
	if in.To != "" && in.To != "captain" && in.To != "commander" && in.To != "general" {
		return zero, mission.Problem("usage", "ask --to must be captain, commander, or general")
	}
	r, err := s.load(h)
	if err != nil {
		return zero, err
	}
	if err := requireOpen(r); err != nil {
		return zero, mission.Problem("closed_mission", "%s", err)
	}
	if env := os.Getenv("MISSION_HANDLE"); env != "" && env != h {
		return zero, mission.Problem("run_mismatch", "ask does not match MISSION_HANDLE")
	}
	envRun := platform.Fallback(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT"))
	if in.Attempt != "" && envRun != "" && in.Attempt != envRun {
		return zero, mission.Problem("run_mismatch", "ask does not match MISSION_RUN")
	}
	run := platform.Fallback(in.Attempt, envRun)
	if run == "" {
		if a := r.State.Claim(platform.Fallback(in.Step, os.Getenv("MISSION_STEP"))); a != nil {
			run = a.ID
		} else {
			run = r.State.Active
		}
	}
	a, err := runFor(&r, run)
	if err != nil {
		return zero, err
	}
	if in.Step != "" && in.Step != a.Step || os.Getenv("MISSION_STEP") != "" && os.Getenv("MISSION_STEP") != a.Step {
		return zero, mission.Problem("run_mismatch", "ask step does not match run %s", run)
	}
	in.Step, in.Attempt = a.Step, a.ID
	b, err := s.Bus()
	if err != nil {
		return zero, err
	}
	if err := s.importAsks(context.Background(), b, &r); err != nil {
		return zero, err
	}
	post, err := s.postAsk(context.Background(), b, &r, in)
	if err != nil {
		return zero, busCLIError(err)
	}
	root := post.Message.Labels["mission.thread"]
	profile := strings.TrimPrefix(in.Author, os.Getenv("USER")+"/")
	if in.Author == os.Getenv("USER") {
		profile = ""
	}
	next := "mission --as " + shellQuote(profile) + " wait --re " + root + " --after " + strconv.FormatInt(post.Message.ID, 10) + " --label " + shellQuote("step="+in.Step) + " --label kind=answer --label " + shellQuote("run="+in.Attempt) + " --label " + shellQuote("mission.decision="+post.Message.Labels["mission.decision"])
	return askReceipt{Message: post.Message, Next: next}, nil
}

func askDecisionChain(ctx context.Context, b bus.Store, handle string, in askInput) (string, error) {
	if in.Legacy != nil {
		return "decision-" + mission.Digest([]byte(in.IdempotencyKey)), nil
	}
	old, err := decisionPostByKey(ctx, b, in.Author, in.IdempotencyKey)
	if err != nil {
		return "", err
	}
	if old != nil && old.Labels["mission.decision"] != "" {
		return old.Labels["mission.decision"], nil
	}
	if in.To == "commander" || in.To == "general" {
		list, err := listAsks(ctx, b, handle)
		if err != nil {
			return "", err
		}
		chain := ""
		for _, message := range list.Pending {
			candidate := message.Labels["mission.decision"]
			if message.Labels["step"] != in.Step || message.Labels["run"] != in.Attempt || candidate == "" {
				continue
			}
			if chain != "" && chain != candidate {
				return "", mission.Problem("ambiguous_decision", "more than one decision waits for %s; answer one before escalation", in.Step)
			}
			chain = candidate
		}
		if chain != "" {
			return chain, nil
		}
	}
	if in.IdempotencyKey != "" {
		return "decision-" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey)), nil
	}
	return mission.UID("decision-"), nil
}

func (s *App) postAsk(ctx context.Context, b bus.Store, r *mission.Record, in askInput) (bus.PostResult, error) {
	var zero bus.PostResult
	captain, err := busActor(captainName(*r))
	if err != nil {
		return zero, err
	}
	root := int64(0)
	if in.Step != "" {
		if _, err := stepIndex(r.Mission, in.Step); err != nil {
			return zero, err
		}
		if in.Attempt != "" {
			a, err := mission.FindAttempt(&r.State, in.Attempt)
			if err != nil {
				return zero, err
			}
			if a.Step != in.Step {
				return zero, mission.Problem("run_mismatch", "ask step does not match run %s", in.Attempt)
			}
		}
		root, err = s.stepThread(r, b, captain, in.Step)
		if err != nil {
			return zero, err
		}
		if err := decisionThread(ctx, b, *r, in.Step, root); err != nil {
			return zero, err
		}
	}
	chain, err := askDecisionChain(ctx, b, r.Handle, in)
	if err != nil {
		return zero, err
	}
	labels := map[string]string{"kind": "decision", "step": in.Step, "run": in.Attempt, "mission.handle": r.Handle, "mission.thread": strconv.FormatInt(root, 10), "mission.decision": chain}
	if in.Legacy != nil {
		labels["mission.legacy.id"], labels["mission.legacy.at"] = in.Legacy.ID, in.Legacy.At
		labels["mission.legacy.delivered_at"], labels["mission.legacy.delivered_to"] = in.Legacy.DeliveredAt, in.Legacy.DeliveredTo
	}
	target, channel, re := captain, "m/"+r.Handle, root
	switch in.To {
	case "commander":
		target, err = busActor("commander")
	case "general":
		target, err = busActor("")
		channel, re = "commander", 0
		labels["mission.reason"] = "decision"
	}
	if err != nil {
		return zero, err
	}
	if in.To == "commander" || in.To == "general" {
		if err := b.CreateChannel(ctx, "commander", false, target); err != nil {
			return zero, err
		}
	}
	text := "@" + target + " " + in.Text
	for _, option := range in.Options {
		text += "\n- " + option
	}
	if in.Recommend != "" {
		text += "\nRecommendation: " + in.Recommend
	}
	if in.To == "general" {
		text += fmt.Sprintf("\nStep: m/%s %s (mission read %d)", r.Handle, in.Step, root)
	}
	post := bus.PostInput{Author: in.Author, Channel: channel, Re: re, Text: text, Mentions: []string{target}, Labels: labels, Reserved: true, IdempotencyKey: in.IdempotencyKey}
	if in.Legacy != nil && in.Legacy.DeliveredAt != "" {
		post.Mentions = nil
	}
	if replay, err := decisionReplay(ctx, b, post); err != nil {
		return zero, err
	} else if replay != nil {
		return *replay, nil
	}
	return b.Post(ctx, post)
}

func (s *App) importAsks(ctx context.Context, b bus.Store, r *mission.Record) error {
	marker, err := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, ".asks-imported")
	if err != nil {
		return err
	}
	if _, err := platform.BoundedFile(marker, 1024); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	dir, err := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, "asks")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	author, err := busActor(captainName(*r))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path, err := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, "asks", entry.Name())
		if err != nil {
			return err
		}
		data, err := platform.BoundedFile(path, 1<<20)
		if err != nil {
			return err
		}
		var old Ask
		if err := json.Unmarshal(data, &old); err != nil {
			return mission.Problem("invalid_ask", "ask file %s cannot be read: %v", path, err)
		}
		if strings.TrimSpace(old.Text) == "" || old.Handle != "" && old.Handle != r.Handle {
			return mission.Problem("invalid_ask", "ask file %s has empty text or a different mission", path)
		}
		key := "asks-import/" + r.Mission.ID + "/" + entry.Name()
		imported, err := decisionPostByKey(ctx, b, author, key)
		if err != nil {
			return err
		}
		if imported == nil {
			step := platform.Fallback(old.Step, r.State.Current)
			run := platform.Fallback(old.Attempt, r.State.Steps[step].Attempt)
			post, err := s.postAsk(ctx, b, r, askInput{Text: old.Text, Step: step, Attempt: run, Author: author, To: "commander", IdempotencyKey: key, Legacy: &old})
			if err != nil {
				return err
			}
			imported = &post.Message
		}
		if imported.Labels["mission.legacy.delivered_at"] != "" {
			commander, err := busActor("commander")
			if err != nil {
				return err
			}
			if _, err := b.MarkRead(ctx, commander, []int64{imported.ID}); err != nil {
				return err
			}
		}
	}
	return platform.AtomicWrite(marker, []byte("imported\n"))
}

func decisionMessages(ctx context.Context, b bus.Store, handle string) ([]bus.Message, error) {
	var all []bus.Message
	for after := int64(0); ; {
		batch, err := b.Read(ctx, bus.ReadFilter{Labels: map[string]string{"mission.handle": handle}, After: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < 1000 {
			return all, nil
		}
		after = batch[len(batch)-1].ID
	}
}

func listAsks(ctx context.Context, b bus.Store, handle string) (askListing, error) {
	out := askListing{Handle: handle, Pending: []bus.Message{}, Delivered: []bus.Message{}}
	messages, err := decisionMessages(ctx, b, handle)
	if err != nil {
		return out, err
	}
	answers := map[string]int64{}
	for _, message := range messages {
		if message.Labels["kind"] == "answer" {
			key := message.Labels["mission.decision"]
			if key != "" {
				answers[key] = max(answers[key], message.ID)
			}
		}
	}
	for _, message := range messages {
		if message.Labels["kind"] != "decision" {
			continue
		}
		if message.Labels["mission.legacy.delivered_at"] != "" || answers[message.Labels["mission.decision"]] > message.ID {
			out.Delivered = append(out.Delivered, message)
		} else {
			out.Pending = append(out.Pending, message)
		}
	}
	return out, nil
}

func (s *App) askCount(r mission.Record) int {
	b, err := s.Bus()
	if err != nil {
		return 0
	}
	list, err := listAsks(context.Background(), b, r.Handle)
	if err != nil {
		return 0
	}
	return len(list.Pending)
}

func (s *App) asks(h string) (askListing, error) {
	r, err := s.load(h)
	if err != nil {
		return askListing{}, err
	}
	b, err := s.Bus()
	if err != nil {
		return askListing{}, err
	}
	if err := s.importAsks(context.Background(), b, &r); err != nil {
		return askListing{}, err
	}
	return listAsks(context.Background(), b, h)
}
