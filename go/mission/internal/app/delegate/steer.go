package delegate

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type SteerInput struct {
	Sender   string
	Source   int64
	Action   string
	Mission  string
	Target   string
	Question int64
	Text     string
	Picks    []int
	Scratch  bool
	Project  string
}

type SteerOutcome struct {
	Action    string                `json:"action"`
	Mission   string                `json:"mission"`
	Target    string                `json:"target,omitempty"`
	Source    int64                 `json:"source"`
	By        string                `json:"by"`
	Through   string                `json:"through"`
	Status    mission.MissionStatus `json:"status"`
	Duplicate bool                  `json:"duplicate"`
	Link      string                `json:"link"`
	Say       string                `json:"say"`
}

type Steerer struct {
	Ledger   *ledger.Ledger
	Store    bus.Store
	Sorties  sortie.Sorties
	Runs     runs.Runs
	Review   *review.Review
	Projects func() ([]mission.Project, error)
}

func (s *Steerer) Steer(ctx context.Context, in SteerInput) (SteerOutcome, error) {
	if !slices.Contains(mission.OrderActions, in.Action) {
		return SteerOutcome{}, mission.Problem("usage", "%q is nothing the commander can do on the general's word", in.Action)
	}
	if err := mission.Allow(bus.DelegationProfile(in.Sender), mission.Action(in.Action+mission.DelegatedSuffix)); err != nil {
		return SteerOutcome{}, err
	}
	source, err := ownWord(ctx, s.Store, in.Source, in.Sender)
	if err != nil {
		return SteerOutcome{}, err
	}
	var question bus.Message
	if in.Action == mission.OrderAnswer {
		if question, err = requested(ctx, s.Store, in.Question); err != nil {
			return SteerOutcome{}, err
		}
		if question.Labels["kind"] != "decision" || question.Labels["mission.handle"] == "" {
			return SteerOutcome{}, mission.Problem("usage", "message #%d is no mission decision", in.Question)
		}
		in.Mission, in.Target = question.Labels["mission.handle"], strconv.FormatInt(question.ID, 10)
	}
	r, err := s.find(in.Mission)
	if err != nil {
		return SteerOutcome{}, err
	}
	if err := s.ownProject(r, in.Project, source.Channel); err != nil {
		return SteerOutcome{}, err
	}
	if old := r.State.OrderFrom(in.Source); old != nil {
		return s.replay(ctx, r, in, *old, question)
	}
	if in.Target, err = s.target(r, in); err != nil {
		return SteerOutcome{}, err
	}
	if err := s.fresh(ctx, r, in, source, question); err != nil {
		return SteerOutcome{}, err
	}
	order := &mission.Order{Action: in.Action, Target: in.Target, By: source.Author, Through: in.Sender, Message: source.ID, Note: ledger.TrimNote(cmp.Or(strings.TrimSpace(in.Text), source.Text))}
	if in.Action == mission.OrderAnswer {
		if order.Note, order.Pick, err = answerText(question, in, source); err != nil {
			return SteerOutcome{}, err
		}
	}
	if err := s.carryOut(ctx, r, in, order, question); err != nil {
		var de *mission.DomainError
		if errors.As(err, &de) && de.Code == "already_used" {
			if now, lerr := s.Ledger.Load(r.Handle); lerr == nil {
				if old := now.State.OrderFrom(in.Source); old != nil {
					return s.replay(ctx, now, in, *old, question)
				}
			}
		}
		return SteerOutcome{}, err
	}
	return s.outcome(r.Handle, *order, false)
}

func (s *Steerer) find(ref string) (mission.Record, error) {
	records, err := s.Ledger.Records.List()
	if err != nil {
		return mission.Record{}, err
	}
	r, err := resolveMissionRef(records, ref)
	var ambiguous *ambiguousError
	if errors.As(err, &ambiguous) {
		return r, mission.Problem("ambiguous_target", "%v; ask the general which one", ambiguous)
	}
	if err != nil {
		return r, err
	}
	return s.Ledger.Load(r.Handle)
}

func (s *Steerer) ownProject(r mission.Record, mine, chat string) error {
	projects, err := s.Projects()
	if err != nil {
		return err
	}
	if p, ok := bus.ChatProject(projects, chat); ok {
		mine = p.Name
	}
	theirs := mission.ProjectName(projects, r.Mission.Repo, r.Facets())
	if mine == "" || bus.CommanderChat(theirs) == bus.CommanderChat(mine) {
		return nil
	}
	return mission.Problem("other_project", "%s belongs to %s, not %s; the general tells %s's commander", r.Handle, theirs, mine, theirs)
}

func (s *Steerer) target(r mission.Record, in SteerInput) (string, error) {
	switch in.Action {
	case mission.OrderAccept:
		id, err := ledger.ReviewTarget(r, in.Target)
		if err == nil {
			return id, nil
		}
		for i := len(r.State.Decisions) - 1; i >= 0 && len(r.State.PendingReviews()) == 0; i-- {
			if d := r.State.Decisions[i]; in.Target == "" || d.Checkpoint == in.Target {
				return "", mission.Problem("already_decided", "%s of %s was already decided (%s) by %s: %s", d.Checkpoint, r.Handle, d.Decision, d.Actor, d.Note)
			}
		}
		return "", err
	case mission.OrderRetry:
		target := in.Target
		if target == "" {
			id, err := ledger.ReviewTarget(r, "")
			if err != nil {
				return "", err
			}
			target = id
		}
		for _, cp := range r.Mission.Checkpoints {
			if cp.ID == target {
				return cp.After, nil
			}
		}
		_, err := r.Mission.StepIndex(target)
		return target, err
	}
	return in.Target, nil
}

func (s *Steerer) fresh(ctx context.Context, r mission.Record, in SteerInput, source, question bus.Message) error {
	stale := func(what string) error {
		return mission.Problem("stale_request", "message #%d is older than %s; ask the general again", source.ID, what)
	}
	switch in.Action {
	case mission.OrderAnswer:
		if source.ID <= question.ID {
			return stale(fmt.Sprintf("decision #%d", question.ID))
		}
	case mission.OrderAccept, mission.OrderRetry:
		step, checkpoint := in.Target, ""
		for _, cp := range r.Mission.Checkpoints {
			if cp.ID == in.Target || cp.After == in.Target {
				step, checkpoint = cp.After, cp.ID
			}
		}
		if a, err := mission.FindAttempt(&r.State, r.State.Steps[step].Attempt); err == nil {
			if ended, err := time.Parse(time.RFC3339Nano, a.Ended); err == nil && source.CreatedAt.Before(ended) {
				return stale("the result of " + step)
			}
		}
		if r.State.Checkpoints[checkpoint].Status != mission.CheckpointPending {
			return nil
		}
		reached, err := s.last(ctx, r.Handle, map[string]string{ledger.CheckpointLabel: checkpoint})
		if err != nil {
			return err
		}
		if source.ID < reached {
			return stale("checkpoint " + checkpoint)
		}
	case mission.OrderResume, mission.OrderReopen, mission.OrderUnpark:
		for _, event := range map[string][]string{mission.OrderResume: {"stopped"}, mission.OrderReopen: {"failed", "canceled"}, mission.OrderUnpark: {"parked"}}[in.Action] {
			at, err := s.last(ctx, r.Handle, map[string]string{"mission.event": event, "step": ""})
			if err != nil {
				return err
			}
			if source.ID < at {
				return stale("the moment the mission was " + event)
			}
		}
	}
	return nil
}

func (s *Steerer) last(ctx context.Context, handle string, labels map[string]string) (int64, error) {
	for after := int64(0); ; {
		got, err := s.Store.Read(ctx, bus.ReadFilter{Channel: "m/" + handle, Labels: labels, After: after, Limit: 1000})
		if err != nil {
			return 0, err
		}
		if len(got) > 0 {
			after = got[len(got)-1].ID
		}
		if len(got) < 1000 {
			return after, nil
		}
	}
}

func answerText(question bus.Message, in SteerInput, source bus.Message) (text, pick string, err error) {
	opts, multi := bus.DecisionOptions(question)
	var labels []string
	for _, p := range in.Picks {
		if p < 1 || p > len(opts) {
			return "", "", mission.Problem("usage", "decision #%d has %d options, not %d", question.ID, len(opts), p)
		}
		labels = append(labels, opts[p-1].Label)
	}
	if len(labels) > 1 && !multi {
		return "", "", mission.Problem("usage", "decision #%d takes one option", question.ID)
	}
	text = cmp.Or(strings.TrimSpace(in.Text), strings.Join(labels, ", "), source.Text)
	return text, bus.FormatPicks(in.Picks), nil
}

func (s *Steerer) carryOut(ctx context.Context, r mission.Record, in SteerInput, o *mission.Order, question bus.Message) error {
	h := r.Handle
	s.Sorties.Order, s.Runs.Order = o, o
	var err error
	switch o.Action {
	case mission.OrderAnswer:
		return s.answer(ctx, r, o, question)
	case mission.OrderAccept:
		var out review.Outcome
		out, err = s.Review.Decide(review.Request{Handle: h, ID: o.Target, Decision: mission.RulingAccept, Note: o.Note, Actor: o.Voice(), Order: o})
		if err == nil && out.Already {
			return mission.Problem("already_decided", "%s of %s was already accepted", o.Target, h)
		}
	case mission.OrderRetry:
		_, err = s.Runs.Retry(h, o.Target, "", o.Note)
	case mission.OrderStop:
		_, err = s.Sorties.Stop(h, o.Note, "")
	case mission.OrderResume:
		_, err = s.Sorties.Resume(h, "")
	case mission.OrderReopen:
		from := ""
		if in.Scratch {
			from = "scratch"
		}
		_, err = s.Sorties.ReopenMission(h, from, "")
	case mission.OrderUnpark:
		_, err = sortie.Parking{Sorties: &s.Sorties}.Unpark(h, o.Note, "")
	case mission.OrderCancel:
		var out sortie.ClosedView
		out, err = s.Sorties.Cancel(h, o.Note)
		if err == nil && out.Already {
			return mission.Problem("already_decided", "%s is already %s", h, out.Status)
		}
	}
	return err
}

func (s *Steerer) answer(ctx context.Context, r mission.Record, o *mission.Order, question bus.Message) error {
	if first, err := s.answered(ctx, r, question, o.Message); err != nil {
		return err
	} else if first.ID != 0 {
		return review.AlreadyAnswered(question.ID, first.Author, first.Text)
	}
	labels := map[string]string{"kind": "answer", ThroughLabel: o.Through, SourceLabel: strconv.FormatInt(o.Message, 10)}
	if o.Pick != "" {
		labels[bus.LabelPick] = o.Pick
	}
	in := bus.PostInput{Channel: question.Channel, Re: cmp.Or(question.Re, question.ID), ReplyTo: question.ID, Author: o.By,
		Text: o.Note + "\n\n" + o.Voice(), Labels: labels, IdempotencyKey: "order/" + strconv.FormatInt(o.Message, 10) + "/" + r.Mission.ID}
	_, _, err := review.DecisionReply(ctx, s.Store, in, o, func() (review.Records, error) { return s.Ledger, nil })
	return ledger.BusError(err)
}

func (s *Steerer) answered(ctx context.Context, r mission.Record, question bus.Message, source int64) (bus.Message, error) {
	chain := question.Labels["mission.decision"]
	if chain == "" {
		return bus.Message{}, nil
	}
	got, err := s.Store.Read(ctx, bus.ReadFilter{Labels: map[string]string{"mission.handle": r.Handle, "mission.decision": chain, "kind": "answer"}, After: question.ID, Limit: 100})
	for _, m := range got {
		if m.Labels[SourceLabel] != strconv.FormatInt(source, 10) {
			return m, err
		}
	}
	return bus.Message{}, err
}

func (s *Steerer) replay(ctx context.Context, r mission.Record, in SteerInput, old mission.Order, question bus.Message) (SteerOutcome, error) {
	target := in.Target
	if in.Action == mission.OrderRetry && target != "" {
		target, _ = s.target(r, in)
	}
	if old.Action != in.Action || target != "" && target != old.Target {
		return SteerOutcome{}, mission.Problem("already_used", "message #%d was already used on %s: %s", in.Source, r.Handle, strings.TrimSpace(old.Action+" "+old.Target))
	}
	if old.Action == mission.OrderAnswer {
		if err := s.answer(ctx, r, &old, question); err != nil {
			return SteerOutcome{}, err
		}
	}
	return s.outcome(r.Handle, old, true)
}

func (s *Steerer) outcome(handle string, o mission.Order, duplicate bool) (SteerOutcome, error) {
	r, err := s.Ledger.Load(handle)
	if err != nil {
		return SteerOutcome{}, err
	}
	link := "m/" + handle
	if r.State.Ticket != nil && r.State.Ticket.URL != "" {
		link = r.State.Ticket.URL
	}
	return SteerOutcome{Action: o.Action, Mission: handle, Target: o.Target, Source: o.Message, By: o.By, Through: o.Through, Status: r.State.Status,
		Duplicate: duplicate, Link: link, Say: sayDone(r, o) + " " + link}, nil
}

func clip(text string, n int) string {
	r := []rune(singleLine(text))
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return string(r)
}

func sayDone(r mission.Record, o mission.Order) string {
	title := cmp.Or(r.Mission.Title, r.Handle)
	switch o.Action {
	case mission.OrderAnswer:
		return fmt.Sprintf("Answered #%s for %s: %s.", o.Target, title, strings.TrimRight(clip(o.Note, 120), "."))
	case mission.OrderAccept:
		return fmt.Sprintf("Approved %s of %s.", o.Target, title)
	case mission.OrderRetry:
		return fmt.Sprintf("Sent %s of %s back with your note.", o.Target, title)
	}
	done := map[string]string{mission.OrderStop: "Stopped", mission.OrderResume: "Resumed", mission.OrderReopen: "Reopened", mission.OrderUnpark: "Sent on", mission.OrderCancel: "Canceled"}
	return done[o.Action] + " " + title + "."
}
