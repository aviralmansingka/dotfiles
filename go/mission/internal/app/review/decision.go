package review

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type Records interface {
	Load(handle string) (mission.Record, error)
	Update(handle string, fn func(*mission.Record) error) (mission.Record, error)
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

func DecisionReply(ctx context.Context, b bus.Store, in bus.PostInput, order *mission.Order, open func() (Records, error)) (bus.PostResult, bool, error) {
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
		if len(roots) > 0 && bus.IsCommanderChat(roots[0].Channel) && roots[0].Labels["mission.reason"] == "decision" {
			question = roots[0]
		}
	}
	general := bus.IsCommanderChat(question.Channel) && question.Re == 0 && question.Labels["mission.reason"] == "decision"
	if !explicit && (!general || strings.Contains(in.Author, "/") || !slices.Contains(question.Mentions, in.Author) || in.Labels["kind"] != "") {
		return zero, false, nil
	}
	if question.Labels["kind"] != "decision" || question.Labels["mission.handle"] == "" {
		return zero, true, mission.Problem("usage", "an answer must reply to a mission decision")
	}
	if general && bus.IsAgent(in.Author) {
		return zero, true, mission.Problem("forbidden", "decision #%d is the general's to answer; carry the general's own words with mission --as commander answer %d --source MESSAGE", question.ID, question.ID)
	}
	handle, run, step := question.Labels["mission.handle"], question.Labels["run"], question.Labels["step"]
	root, err := strconv.ParseInt(question.Labels["mission.thread"], 10, 64)
	if err != nil || root <= 0 {
		return zero, true, mission.Problem("usage", "decision thread requires a positive message id, got %q", question.Labels["mission.thread"])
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
	if env := cmp.Or(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT")); env != "" && env != run {
		return zero, true, mission.Problem("run_mismatch", "answer does not match MISSION_RUN")
	}
	if env := os.Getenv("MISSION_STEP"); env != "" && env != step {
		return zero, true, mission.Problem("run_mismatch", "answer does not match MISSION_STEP")
	}
	if strings.TrimSpace(in.Text) == "" {
		return zero, true, mission.Problem("usage", "answer text must not be empty")
	}
	if raw := in.Labels[bus.LabelPick]; raw != "" {
		opts, multi := bus.DecisionOptions(question)
		picks := bus.Picks(in.Labels)
		if len(picks) == 0 || len(picks) > 1 && !multi || slices.ContainsFunc(picks, func(p int) bool { return p > len(opts) }) {
			return zero, true, mission.Problem("usage", "answer pick %q does not fit the decision's %d options", raw, len(opts))
		}
	}
	if in.Labels = maps.Clone(in.Labels); in.Labels == nil {
		in.Labels = map[string]string{}
	}
	in.Labels["kind"], in.Labels["step"], in.Labels["run"] = "answer", step, run
	in.Labels["mission.handle"], in.Labels["mission.thread"] = handle, strconv.FormatInt(root, 10)
	in.Labels["mission.question"] = strconv.FormatInt(question.ID, 10)
	in.Labels["mission.decision"] = question.Labels["mission.decision"]
	var asker []string
	if id := question.Labels[askerLabel]; id != "" {
		asker = []string{id}
	}
	if !general {
		in.Mentions = append(slices.Clone(in.Mentions), asker...)
	}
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
	chain, followUp := question.Labels["mission.decision"], false
	eventID := "decision/" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey))
	s, err := open()
	if err != nil {
		return zero, true, err
	}
	r, err := s.Load(handle)
	if err != nil {
		return zero, true, err
	}
	if err := decisionThread(ctx, b, r, step, root); err != nil {
		return zero, true, err
	}
	_, err = s.Update(handle, func(r *mission.Record) error {
		if found, conflict := r.State.Replayed(eventID, run, finger); conflict {
			return mission.Problem("event_conflict", "answer idempotency key reused with different content")
		} else if found {
			return mission.ErrNoWrite
		}
		if old := r.State.Answered(chain); old != nil && (order != nil || old.Through != "") {
			if !explicit {
				followUp = true
				return mission.ErrNoWrite
			}
			return AlreadyAnswered(question.ID, old.Actor, old.Summary)
		}
		if err := r.State.Carry(order); err != nil {
			return err
		}
		if err := r.RequireOpen(); err != nil {
			return err
		}
		a, err := r.AskRun(step, run)
		if err != nil {
			return err
		}
		if a.Step != step || r.State.Steps[step].ThreadID != root {
			return mission.Problem("run_mismatch", "decision run or thread changed while answering")
		}
		if e := a.RoomForEvents(1); e != nil {
			return e
		}
		through := ""
		if order != nil {
			through = order.Through
		}
		a.RecordAnswer(eventID, in.Author, in.Text, finger, chain, through)
		if r.State.Question != "" && !r.State.Holds(*a) {
			return move(r, mission.Move{Event: "answer"}, "general")
		}
		return nil
	})
	if err != nil {
		return zero, true, err
	}
	if followUp {
		return zero, false, nil
	}
	result, err := b.Post(ctx, in)
	if err == nil && general {
		forward := in
		forward.Mentions = append(slices.Clone(in.Mentions), asker...)
		forward.Channel, forward.Re, forward.ReplyTo = "m/"+handle, root, 0
		forward.IdempotencyKey = "decision-forward/" + mission.Digest([]byte(in.Author+"\x00"+in.IdempotencyKey))
		_, err = b.Post(ctx, forward)
	}
	if err != nil {
		result.Message.IdempotencyKey = in.IdempotencyKey
	}
	return result, true, err
}

func AlreadyAnswered(question int64, by, text string) error {
	return mission.Problem("already_answered", "decision #%d was already answered by %s: %s", question, by, strings.Join(strings.Fields(text), " "))
}
