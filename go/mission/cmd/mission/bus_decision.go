package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/adapters/checks"
	"mission.local/prototype/internal/adapters/gitworktree"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/holotable"
)

type decisionBus struct {
	bus.Store
	Args platform.Args
}

func (b decisionBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	result, handled, err := cliDecisionReply(ctx, b.Store, b.Args, in)
	if handled || err != nil {
		return result, err
	}
	return b.Store.Post(ctx, in)
}

// Attachment passes the holotable's gf and ya through to the store.
func (b decisionBus) Attachment(ctx context.Context, ref string) (bus.Attachment, string, error) {
	if s, ok := b.Store.(holotable.AttachmentStore); ok {
		return s.Attachment(ctx, ref)
	}
	return bus.Attachment{}, "", fmt.Errorf("%w: this store keeps no attachment bytes", bus.ErrNotFound)
}

func (b decisionBus) HideUnfurls(ctx context.Context, actor string, id int64) error {
	if h, ok := b.Store.(bus.UnfurlHider); ok {
		return h.HideUnfurls(ctx, actor, id)
	}
	return fmt.Errorf("%w: this store keeps no link previews", bus.ErrNotFound)
}

func (b decisionBus) HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error) {
	if h, ok := b.Store.(bus.UnfurlHider); ok {
		return h.HiddenUnfurls(ctx, ids)
	}
	return map[int64]bool{}, nil
}

func (b decisionBus) SaveBlob(ctx context.Context, data []byte) (string, error) {
	if bl, ok := b.Store.(bus.Blobs); ok {
		return bl.SaveBlob(ctx, data)
	}
	return "", fmt.Errorf("%w: this store keeps no blobs", bus.ErrNotFound)
}

func (b decisionBus) ServerSendsDue() bool {
	d, ok := b.Store.(bus.DueSender)
	return ok && d.ServerSendsDue()
}

func (b decisionBus) BlobPath(sha string) string {
	if bl, ok := b.Store.(bus.Blobs); ok {
		return bl.BlobPath(sha)
	}
	return ""
}

func decisionPostByKey(ctx context.Context, b bus.Store, author, key string) (*bus.Message, error) {
	if key == "" {
		return nil, nil
	}
	for after := int64(0); ; {
		messages, err := b.Read(ctx, bus.ReadFilter{Author: author, After: after, Limit: 1000})
		if err != nil {
			return nil, err
		}
		for _, old := range messages {
			if old.IdempotencyKey == key {
				return &old, nil
			}
		}
		if len(messages) < 1000 {
			return nil, nil
		}
		after = messages[len(messages)-1].ID
	}
}

func sameDecisionMentions(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

func decisionReplay(ctx context.Context, b bus.Store, in bus.PostInput) (*bus.PostResult, error) {
	old, err := decisionPostByKey(ctx, b, in.Author, in.IdempotencyKey)
	if err != nil || old == nil {
		return nil, err
	}
	if old.Channel != in.Channel || old.Re != in.Re || old.ReplyTo != in.ReplyTo || old.Text != in.Text || !maps.Equal(old.Labels, in.Labels) || !sameDecisionMentions(old.Mentions, in.Mentions) {
		return nil, &bus.IdempotencyConflict{OriginalID: old.ID}
	}
	return &bus.PostResult{Message: *old, Duplicate: true}, nil
}

func decisionThread(ctx context.Context, b bus.Store, r mission.Record, step string, root int64) error {
	if root == 0 || r.State.Steps[step].ThreadID != root {
		return mission.Problem("run_mismatch", "decision does not match the stored step thread")
	}
	thread, err := b.Read(ctx, bus.ReadFilter{Thread: root, Limit: 1})
	if err != nil {
		return err
	}
	if len(thread) != 1 || thread[0].ID != root || thread[0].Re != 0 || thread[0].Channel != "m/"+r.Handle || thread[0].Labels["step"] != step {
		return mission.Problem("run_mismatch", "stored decision thread does not match the bus")
	}
	return nil
}

func cliDecisionReply(ctx context.Context, b bus.Store, args platform.Args, in bus.PostInput) (bus.PostResult, bool, error) {
	var zero bus.PostResult
	explicit := in.Labels["kind"] == "answer"
	if in.Re == 0 {
		if explicit {
			return zero, true, mission.Problem("usage", "an answer must reply to a decision")
		}
		return zero, false, nil
	}
	id := in.ReplyTo
	if id == 0 {
		id = in.Re
	}
	messages, err := b.Read(ctx, bus.ReadFilter{After: id - 1, Before: id + 1, Limit: 1})
	if err != nil {
		return zero, explicit, err
	}
	if len(messages) == 0 {
		return zero, explicit, bus.ErrNotFound
	}
	question := messages[0]
	if question.ID != in.Re && (explicit || !strings.Contains(in.Author, "/")) {
		roots, err := b.Read(ctx, bus.ReadFilter{Thread: in.Re, Limit: 1})
		if err != nil {
			return zero, false, err
		}
		if len(roots) > 0 && roots[0].Channel == "commander" && roots[0].Labels["mission.reason"] == "decision" {
			question = roots[0]
		}
	}
	general := question.Channel == "commander" && question.Re == 0 && question.Labels["mission.reason"] == "decision"
	if !explicit && (!general || strings.Contains(in.Author, "/") || !slices.Contains(question.Mentions, in.Author) || in.Labels["kind"] != "") {
		return zero, false, nil
	}
	if question.Labels["kind"] != "decision" || question.Labels["mission.handle"] == "" {
		return zero, true, mission.Problem("usage", "an answer must reply to a mission decision")
	}
	handle, run, step := question.Labels["mission.handle"], question.Labels["run"], question.Labels["step"]
	root, err := positiveID(question.Labels["mission.thread"], "decision thread")
	if err != nil {
		return zero, true, err
	}
	if in.Channel == "" {
		in.Channel = question.Channel
	}
	if in.Channel != question.Channel || in.Re != question.Re && in.Re != question.ID {
		return zero, true, mission.Problem("run_mismatch", "answer does not match its question thread")
	}
	if !general && (question.Channel != "m/"+handle || question.Re != root) {
		return zero, true, mission.Problem("run_mismatch", "decision does not match its mission thread")
	}
	if run == "" || in.Labels["run"] != "" && in.Labels["run"] != run || in.Labels["step"] != "" && in.Labels["step"] != step {
		return zero, true, mission.Problem("run_mismatch", "answer does not match the decision run")
	}
	if env := os.Getenv("MISSION_HANDLE"); env != "" && env != handle {
		return zero, true, mission.Problem("run_mismatch", "answer does not match MISSION_HANDLE")
	}
	if env := platform.Fallback(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT")); env != "" && env != run {
		return zero, true, mission.Problem("run_mismatch", "answer does not match MISSION_RUN")
	}
	if env := os.Getenv("MISSION_STEP"); env != "" && env != step {
		return zero, true, mission.Problem("run_mismatch", "answer does not match MISSION_STEP")
	}
	if strings.TrimSpace(in.Text) == "" {
		return zero, true, mission.Problem("usage", "answer text must not be empty")
	}
	if in.Labels == nil {
		in.Labels = map[string]string{}
	}
	in.Labels["kind"], in.Labels["step"], in.Labels["run"] = "answer", step, run
	in.Labels["mission.handle"], in.Labels["mission.thread"] = handle, strconv.FormatInt(root, 10)
	in.Labels["mission.question"] = strconv.FormatInt(question.ID, 10)
	in.Labels["mission.decision"] = question.Labels["mission.decision"]
	in.Reserved = true
	if err := bus.ValidLabels(in.Labels, true); err != nil {
		return zero, true, err
	}
	if in.IdempotencyKey == "" {
		data, _ := json.Marshal(in)
		in.IdempotencyKey = "decision-answer/" + mission.Digest(data)
	}
	if _, err := decisionReplay(ctx, b, in); err != nil {
		return zero, true, err
	}
	request := in
	request.Mentions = nil
	data, _ := json.Marshal(request)
	finger := mission.Digest(data)
	eventID := "decision/" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey))
	store, err := vaultfs.Open(platform.Fallback(args.Get("vault"), platform.Fallback(os.Getenv("MISSION_VAULT"), "~/vault")))
	if err != nil {
		return zero, true, err
	}
	s := newApp(store, checks.New(), hostCatalog{}, gitworktree.Workspace{}, "mission "+args.At(0))
	r, err := s.load(handle)
	if err != nil {
		return zero, true, err
	}
	if err := decisionThread(ctx, b, r, step, root); err != nil {
		return zero, true, err
	}
	_, err = s.update(handle, func(r *mission.Record) error {
		for _, attempt := range r.State.Attempts {
			for _, event := range attempt.Events {
				if event.ID == eventID {
					if attempt.ID != run || event.Fingerprint != finger {
						return mission.Problem("event_conflict", "answer idempotency key reused with different content")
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
		if a.Step != step || r.State.Steps[step].ThreadID != root {
			return mission.Problem("run_mismatch", "decision run or thread changed while answering")
		}
		if len(a.Events) >= 4096 {
			return mission.Problem("event_limit", "attempt event limit reached")
		}
		now := mission.Now()
		a.Events = append(a.Events, mission.Event{ID: eventID, Type: "decision", At: now, Tool: "mission", Actor: in.Author, Summary: in.Text, Fingerprint: finger})
		a.Updated = now
		return nil
	})
	if err != nil {
		return zero, true, err
	}
	result, err := b.Post(ctx, in)
	if err == nil && general {
		forward := in
		forward.Channel, forward.Re, forward.ReplyTo = "m/"+handle, root, 0
		forward.IdempotencyKey = "decision-forward/" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey))
		_, err = b.Post(ctx, forward)
	}
	if err != nil {
		result.Message.IdempotencyKey = in.IdempotencyKey
	}
	return result, true, err
}
