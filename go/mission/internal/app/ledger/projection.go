package ledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const (
	pullRequestEvent        = "pull-request"
	pullRequestFailedEvent  = "pull-request-failed"
	pullRequestTroubleEvent = "pull-request-trouble"
	pullRequestStuckEvent   = "pull-request-stuck"
)

type ledgerPost struct {
	step, attempt, event, key, text string
	checkpoint                      string
	unparkActor                     string
}

type ledgerSnapshot struct {
	status            mission.MissionStatus
	pullRequest       mission.PullRequest
	sortie, decisions int
	orders            int
	steps             map[string]mission.StepState
	checkpoints       map[string]mission.CheckState
	attempts          map[string]bool
	events            map[string]bool
	holders           map[string]string
}

func snapshotLedger(r mission.Record) ledgerSnapshot {
	s := ledgerSnapshot{status: r.State.Status, sortie: r.State.Sortie, decisions: len(r.State.Decisions), orders: len(r.State.Orders), steps: maps.Clone(r.State.Steps), checkpoints: maps.Clone(r.State.Checkpoints), attempts: map[string]bool{}, events: map[string]bool{}, holders: map[string]string{}}
	for step := range r.State.Steps {
		s.holders[step] = holder(r, step)
	}
	if r.State.PullRequest != nil {
		s.pullRequest = *r.State.PullRequest
	}
	for _, a := range r.State.Attempts {
		s.attempts[a.ID] = true
		for _, ev := range a.Events {
			s.events[a.ID+"/"+ev.ID] = true
		}
	}
	return s
}

func (s ledgerSnapshot) voice(r mission.Record) string {
	if len(r.State.Orders) <= s.orders {
		return ""
	}
	return " by " + r.State.Orders[len(r.State.Orders)-1].Voice()
}

func (s ledgerSnapshot) voiced(r mission.Record, text string) string {
	if voice := s.voice(r); voice != "" {
		return strings.TrimSpace(voice) + ": " + text
	}
	return text
}

func (s ledgerSnapshot) posts(r mission.Record) []ledgerPost {
	var posts []ledgerPost
	add := func(step, attempt, event, key, text string) {
		posts = append(posts, ledgerPost{step: step, attempt: attempt, event: event, key: "ledger/" + r.Mission.ID + "/" + key, text: text})
	}
	for _, a := range r.State.Attempts {
		if !s.attempts[a.ID] {
			add(a.Step, a.ID, "claimed", a.ID+"/claimed", a.Agent+" claimed "+a.Step)
			if s.steps[a.Step].Attempt != "" {
				add(a.Step, a.ID, "retried", a.ID+"/retried", s.voiced(r, a.RetryNote))
			}
		}
		for _, ev := range a.Events {
			key := a.ID + "/" + ev.ID
			if s.events[key] {
				continue
			}
			name := ev.Type
			switch name {
			case "run-succeeded":
				name = "completed"
			case "run-failed":
				name = "failed"
			}
			add(a.Step, a.ID, name, key, ev.Summary)
		}
	}
	for _, cp := range r.Mission.Checkpoints {
		was, cs := s.checkpoints[cp.ID], r.State.Checkpoints[cp.ID]
		reached := cs.Status == mission.CheckpointPending && (was.Status != mission.CheckpointPending || was.Attempt != cs.Attempt)
		if was.Status == mission.CheckpointPending && (cs.Status != mission.CheckpointPending || reached) {
			add(cp.After, was.Attempt, checkpointResolvedEvent, fmt.Sprintf("%d/resolved/%s", r.State.Revision+1, cp.ID), checkpointResolution(r, s, cp))
			posts[len(posts)-1].checkpoint = cp.ID
		}
		if reached {
			key := fmt.Sprintf("%d/checkpoint/%s", r.State.Revision+1, cp.ID)
			add(cp.After, cs.Attempt, "checkpoint-reached", key, cp.ID+": "+cp.Question)
			add("", cs.Attempt, checkpointNoticeEvent, key+"/notice", "")
			posts[len(posts)-1].checkpoint = cp.ID
		}
	}
	for i := s.decisions; i < len(r.State.Decisions); i++ {
		d := r.State.Decisions[i]
		for _, cp := range r.Mission.Checkpoints {
			if cp.ID == d.Checkpoint {
				add(cp.After, d.Attempt, "checkpoint-"+string(d.Decision), fmt.Sprintf("decision/%d", i), d.Actor+": "+d.Note)
			}
		}
	}
	name := ""
	if s.status != r.State.Status {
		switch r.State.Status {
		case mission.StatusStopped, mission.StatusSucceeded, mission.StatusFailed, mission.StatusCanceled:
			name = string(r.State.Status)
		case mission.StatusParked:
			if s.status == mission.StatusStopped {
				name = "resumed"
			} else {
				name = "parked"
			}
		case mission.StatusRetrying:
			name = "retried"
		case mission.StatusRunning, mission.StatusWaiting, mission.StatusMerging:
			if s.status == mission.StatusStopped {
				name = "resumed"
			} else if s.status == mission.StatusParked {
				name = "unparked"
			} else if s.status == mission.StatusReady && r.State.Sortie > s.sortie {
				name = "started"
			} else if s.status.Finished() && r.State.Sortie > s.sortie {
				name = "retried"
			}
		}
	}
	if name != "" {
		text := r.Handle + " " + name + s.voice(r)
		if name == "succeeded" && r.State.Merge != nil && r.State.CloseNote != "" {
			text += ": " + r.State.CloseNote
		}
		if name == "parked" && r.State.Parked != nil {
			text = r.Handle + " parked · waits for " + r.State.Parked.Target
			if r.State.Parked.Note != "" {
				text += ": " + r.State.Parked.Note
			}
		}
		if name == "unparked" && r.State.UnparkNote != "" {
			text = s.voiced(r, r.State.UnparkNote)
		}
		add("", "", name, fmt.Sprintf("%d/mission/%s", r.State.Revision+1, name), text)
		if name == "unparked" {
			posts[len(posts)-1].unparkActor = r.State.UnparkActor
		}
	}
	if pr := r.State.PullRequest; pr != nil {
		switch {
		case pr.URL != "" && pr.URL != s.pullRequest.URL:
			add("", "", pullRequestEvent, "pull-request/"+pr.URL, "Every step is done. The mission ends when its pull request merges: "+pr.URL)
		case r.State.PullRequestFailed() && pr.Error != s.pullRequest.Error:
			what := "Every step is done, but the pull request did not open."
			if pr.URL != "" {
				what = "The fix is done, but its commits could not be pushed to " + pr.URL + "."
			}
			add("", "", pullRequestFailedEvent, fmt.Sprintf("%d/pull-request-failed", r.State.Revision+1), what+"\n\n```\n"+pr.Error+"\n```\n\nRetry with `"+mission.PullRequestCommand(r.Handle)+"`.")
		}
		look := func(event, what string) {
			if what != "" {
				add("", "", event, fmt.Sprintf("%d/%s", r.State.Revision+1, event), pr.URL+"\n"+what)
			}
		}
		look(pullRequestTroubleEvent, r.State.MergeNote)
		look(pullRequestStuckEvent, r.State.MergeStuck)
	}
	return posts
}

func committedProjection(err error) bool {
	var de *mission.DomainError
	return err == nil || errors.As(err, &de) && de.Code == "projection_failed"
}

func (s *Ledger) project(r *mission.Record, posts []ledgerPost) {
	if len(posts) == 0 || s.Bus == nil {
		return
	}
	b, err := s.Bus()
	author, actorErr := Actor(CaptainName(*r))
	if err == nil {
		err = actorErr
	}
	runFailed := slices.ContainsFunc(posts, func(p ledgerPost) bool { return p.event == "failed" && p.step != "" })
	for _, p := range posts {
		if err != nil {
			s.Log(*r, p.attempt, err)
			continue
		}
		if p.event == checkpointResolvedEvent {
			if e := resolveCheckpoint(context.Background(), b, *r, author, p); e != nil {
				s.Log(*r, p.attempt, e)
			}
			continue
		}
		if p.event == "claimed" {
			if e := registerCrew(context.Background(), b, *r, p.attempt); e != nil {
				s.Log(*r, p.attempt, e)
			}
		}
		root := int64(0)
		var e error
		if p.step != "" {
			root, e = s.StepThread(r, b, author, p.step)
			if e == nil && p.event == "claimed" {
				if e := errors.Join(followStep(context.Background(), b, *r, p, root), threadHolds{s}.hold(*r, root, holder(*r, p.step))); e != nil {
					s.Log(*r, p.attempt, e)
				}
			}
		}
		in := bus.PostInput{Channel: "m/" + r.Handle, Re: root, Author: author, Reserved: true, Unfollowed: Held(*r, p.step),
			Text: p.event + ": " + p.text, IdempotencyKey: p.key,
			Labels: map[string]string{"kind": "event", "step": p.step, "mission.event": p.event}}
		if strings.HasPrefix(p.event, pullRequestEvent) {
			in.Text = p.text
			in.Labels = map[string]string{"kind": pullRequestEvent, "mission.event": p.event}
		}
		sentOn := p.event == "unparked" && p.unparkActor != "" && p.unparkActor != CaptainName(*r)
		if sentOn || p.event == pullRequestTroubleEvent || p.event == "succeeded" && r.State.Merge != nil {
			if a, actorErr := Actor(""); actorErr == nil {
				in.Author = a
			}
			if c, actorErr := Actor(CaptainName(*r)); actorErr == nil {
				in.Mentions = []string{c}
			}
		}
		reason := ""
		switch {
		case p.event == "failed" && (p.step != "" || !runFailed):
			reason = bus.ReasonFailure
		case p.event == pullRequestFailedEvent || p.event == pullRequestStuckEvent:
			reason = bus.ReasonFailure
		case p.event == checkpointNoticeEvent:
			reason = bus.ReasonCheckpoint
			in.Text = CheckpointNotice(s.Files, s.Refs, *r, checkpointNamed(r.Mission, p.checkpoint))
			in.Labels = map[string]string{"kind": "checkpoint", "mission.event": "checkpoint-reached", HandleLabel: r.Handle, CheckpointLabel: p.checkpoint}
		}
		if e == nil && reason != "" {
			var general string
			general, e = Actor("")
			if e == nil {
				e = b.CreateChannel(context.Background(), in.Channel, false, general)
			}
			in.Mentions, in.Labels["mission.reason"] = []string{general}, reason
		}
		if e == nil {
			for _, id := range in.Mentions {
				if re := b.RegisterActor(context.Background(), id, ""); re != nil {
					e = re
					break
				}
			}
		}
		if e == nil {
			var id int64
			if id, e = PostOnce(context.Background(), b, in); e == nil {
				if event, detail := reported(*r, p, posts); event != "" {
					e = Report(context.Background(), s, b, *r, ReportedPost{ID: id, Author: in.Author, Event: event, Detail: detail})
				}
			}
		}
		if e != nil {
			s.Log(*r, p.attempt, e)
		}
	}
}

func registerCrew(ctx context.Context, b bus.Store, r mission.Record, attempt string) error {
	a, e := mission.FindAttempt(&r.State, attempt)
	if e != nil {
		return e
	}
	if _, e := mission.RoleOf(a.Agent); e != nil {
		return nil
	}
	for _, profile := range []string{a.Agent, "judge-" + r.Mission.Slug + "-1"} {
		id, e := Actor(profile)
		if e != nil {
			return e
		}
		if e := b.RegisterActor(ctx, id, ""); e != nil {
			return e
		}
	}
	return nil
}

func Held(r mission.Record, step string) bool {
	a, e := mission.FindAttempt(&r.State, r.State.Steps[step].Attempt)
	return e == nil && crewed(a.Agent)
}

func holder(r mission.Record, step string) string {
	a := r.State.Claim(step)
	if a == nil || a.Status == mission.AttemptStopped || r.State.Status.Finished() || !crewed(a.Agent) {
		return ""
	}
	return a.Agent
}

type threadHolds struct{ *Ledger }

func (s threadHolds) update(r mission.Record, before map[string]string, posts []ledgerPost) {
	if s.Bus == nil {
		return
	}
	for step, st := range r.State.Steps {
		held := holder(r, step)
		posted := slices.ContainsFunc(posts, func(p ledgerPost) bool { return p.step == step })
		if st.ThreadID == 0 || held == before[step] && !posted {
			continue
		}
		if e := s.hold(r, st.ThreadID, held); e != nil {
			s.Log(r, st.Attempt, e)
		}
	}
}

func (s threadHolds) hold(r mission.Record, thread int64, agent string) error {
	b, e := s.Bus()
	if e != nil {
		return e
	}
	author, e := Actor(CaptainName(r))
	if e == nil && agent != "" {
		agent, e = Actor(agent)
	}
	if e != nil {
		return e
	}
	return b.Hold(context.Background(), author, thread, agent)
}

func crewed(agent string) bool {
	role, e := mission.RoleOf(agent)
	return e == nil && role != mission.RoleGeneral
}

func followStep(ctx context.Context, b bus.Store, r mission.Record, p ledgerPost, thread int64) error {
	holder, e := mission.FindAttempt(&r.State, p.attempt)
	if e != nil || !crewed(holder.Agent) {
		return e
	}
	target := bus.FollowTarget{Thread: thread}
	for _, a := range r.State.Attempts {
		if a.Step != p.step || a.Agent == holder.Agent || !crewed(a.Agent) {
			continue
		}
		id, e := Actor(a.Agent)
		if e == nil {
			e = b.Unfollow(ctx, id, target)
		}
		if e != nil {
			return e
		}
	}
	id, e := Actor(holder.Agent)
	if e != nil {
		return e
	}
	return b.Follow(ctx, id, target)
}

func (s *Ledger) StepThread(r *mission.Record, b bus.Store, author, step string) (int64, error) {
	if id := r.State.Steps[step].ThreadID; id != 0 {
		return id, nil
	}
	title := step
	if i, e := r.Mission.StepIndex(step); e == nil {
		title += " " + r.Mission.Steps[i].Title
	}
	id, e := PostOnce(context.Background(), b, bus.PostInput{Channel: "m/" + r.Handle, Author: author, Text: r.Handle + " " + title,
		IdempotencyKey: "thread/" + r.Handle + "/" + step, Labels: map[string]string{"kind": "thread", "step": step}, Unfollowed: Held(*r, step)})
	if e != nil {
		return 0, e
	}
	current, e := s.Records.Update(r.Handle, s.Writer+": bus thread", func(current *mission.Record) error {
		if _, ok := current.State.Steps[step]; !ok {
			return mission.Problem("not_found", "step %s no longer exists", step)
		}
		var opened bool
		if id, opened = current.State.OpenThread(step, id); !opened {
			return mission.ErrNoWrite
		}
		return nil
	})
	if committedProjection(e) {
		*r = current
		if e != nil {
			s.Log(*r, r.State.Steps[step].Attempt, e)
		}
		return id, nil
	}
	return id, e
}

func (s *Ledger) Log(r mission.Record, attempt string, err error) {
	rel := filepath.Join("artifacts", fmt.Sprintf("sortie-%d", r.State.Sortie), "captain.log")
	if attempt != "" {
		if a, e := mission.FindAttempt(&r.State, attempt); e == nil {
			rel = filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "session.log")
		}
	}
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, filepath.ToSlash(rel))
	if e != nil || os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	if f, e := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); e == nil {
		fmt.Fprintf(f, "%s bus: %v\n", mission.Now(), err)
		f.Close()
	}
}

func PostOnce(ctx context.Context, b bus.Store, in bus.PostInput) (int64, error) {
	res, e := b.Post(ctx, in)
	var conflict *bus.IdempotencyConflict
	if errors.As(e, &conflict) {
		return conflict.OriginalID, nil
	}
	return res.Message.ID, e
}
