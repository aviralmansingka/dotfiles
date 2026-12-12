package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/adapters/github"
	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/tracker"
)

func (s *App) selectTracker(slug string) error {
	repo, err := s.Repo.Repo(slug)
	if err != nil || s.Mirror != nil {
		return err
	}
	switch repo.Tracker {
	case "github":
		s.Mirror = &github.Tracker{Reader: s.Repo, Repo: repo.GitHubRepo}
	case "linear":
		s.Mirror = &linear.Tracker{Reader: s.Repo, Team: repo.LinearTeam, States: repo.LinearStates}
	}
	return nil
}

func (s App) preparingResult() *App {
	s.preparing = true
	return &s
}

func (s *App) trackerEvents(r mission.Record, posts []ledgerPost, defined bool, decisions int) []mission.PendingSync {
	var events []mission.PendingSync
	var failedAttempt string
	for _, p := range posts {
		e := mission.PendingSync{ID: p.key, Step: p.step, Attempt: p.attempt}
		switch p.event {
		case "claimed":
			e.Kind = "claim"
		case "completed", "failed":
			if p.step == "" {
				e.Kind, e.Attempt = p.event, failedAttempt
				break
			}
			e.Kind = "step-" + p.event
			if p.event == "failed" {
				failedAttempt = p.attempt
			}
			if a, err := mission.FindAttempt(&r.State, p.attempt); err == nil && a.Branch != "" && s.Mirror != nil {
				if branch, err := s.Catalog.Branch(a.Cwd); err == nil {
					e.Commit, _ = s.Catalog.Ref(a.Cwd, branch)
				}
			}
		case "checkpoint-accept", "checkpoint-revise":
			decisions++
			e.Kind, e.Decision = "checkpoint-decided", decisions
		case "started", "stopped", "resumed", "retried":
			e.Kind = map[string]string{"started": "start", "stopped": "stop", "resumed": "resume", "retried": "retry"}[p.event]
		case "succeeded", "canceled":
			e.Kind = p.event
		default:
			continue
		}
		events = append(events, e)
	}
	if len(events) == 0 && !s.preparing {
		kind := "update"
		if defined {
			kind = "define"
		}
		events = append(events, mission.PendingSync{ID: fmt.Sprintf("%s/%d/%s", r.Mission.ID, r.State.Revision+1, kind), Kind: kind})
	}
	return events
}

func (s *App) syncTracker(r *mission.Record, events []mission.PendingSync) {
	if s.preparing {
		return
	}
	if s.Mirror != nil {
		s.flushTracker(r)
		return
	}
	for _, p := range events {
		_, _ = s.Repo.Sync(tracker.Project(*r), tracker.Event{ID: p.ID, Kind: p.Kind, Step: p.Step})
	}
}

func (s App) flushTracker(r *mission.Record) {
	if len(r.State.Outbox) == 0 {
		return
	}
	if s.Mirror == nil {
		if err := s.selectTracker(r.Mission.Repo); err != nil || s.Mirror == nil {
			return
		}
	}
	err := s.Repo.Flush(r.Handle, func(current mission.Record, p mission.PendingSync) (*mission.Ticket, error) {
		return s.Mirror.Sync(tracker.Project(current), s.trackerEvent(current, p))
	})
	if err != nil {
		s.ledgerBusLog(*r, "", fmt.Errorf("tracker sync pending (%T)", err))
	}
	if current, err := s.Repo.Read(r.Handle); err == nil {
		r.State.Ticket, r.State.Outbox = current.State.Ticket, current.State.Outbox
	}
}

func (s *App) trackerEvent(r mission.Record, p mission.PendingSync) tracker.Event {
	e := tracker.Event{ID: p.ID, Kind: p.Kind, Step: p.Step, Commit: p.Commit}
	if p.Decision > 0 && p.Decision <= len(r.State.Decisions) {
		d := r.State.Decisions[p.Decision-1]
		e.Checkpoint, e.Actor, e.Decision, e.Note, e.EvidenceHash = d.Checkpoint, d.Actor, d.Decision, d.Note, d.EvidenceHash
		return e
	}
	if p.Kind == "backfill" {
		e.Kind = "step-completed"
		if i, err := stepIndex(r.Mission, p.Step); err == nil {
			e.Briefing = r.Mission.Steps[i].Title
		}
	}
	if p.Attempt == "" {
		return e
	}
	a, err := mission.FindAttempt(&r.State, p.Attempt)
	if err != nil {
		return e
	}
	st := attemptDefinition(r, *a)
	e.Actor, e.Machine = a.Agent, a.Machine
	e.Harness = platform.Fallback(a.Harness, platform.Fallback(st.Labels["harness"], "pi"))
	e.Model = platform.Fallback(a.Model, st.Labels["model"])
	if p.Kind == "retry" {
		e.Note = a.RetryNote
	}
	if p.Kind == "retry" || p.Kind == "claim" {
		return e
	}
	read := func(ev mission.Evidence) string {
		path, err := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, ev.Path)
		if err != nil {
			return ""
		}
		b, err := platform.BoundedFile(path, artifactLimit)
		if err != nil || mission.Digest(b) != ev.Hash {
			return ""
		}
		return string(b)
	}
	if a.Briefing && a.ArtifactHash != "" {
		brief := parseBriefing(read(mission.Evidence{Path: a.Artifact, Hash: a.ArtifactHash}))
		if p.Kind == "backfill" {
			e.Briefing = platform.Fallback(brief.sections["summary"], e.Briefing)
		} else {
			e.Briefing = brief.text
		}
	}
	if p.Kind == "backfill" {
		return e
	}
	for _, ev := range tracker.Evidence(*a) {
		e.Briefing = strings.ReplaceAll(e.Briefing, ev.Path, filepath.Base(ev.Path))
		ev.Path = filepath.Base(ev.Path)
		e.Evidence = append(e.Evidence, ev)
	}
	if n := len(a.Verifications); n > 0 {
		for _, result := range a.Verifications[n-1].Results {
			if len(result.Evidence) > 0 {
				log := result.Evidence[0]
				if p.Kind == "step-failed" && result.Verdict == "failed" && e.Excerpt == "" {
					_, output, _ := strings.Cut(read(log), "\n\n")
					text := strings.TrimSpace(output)
					e.Excerpt = strings.ToValidUTF8(text[max(0, len(text)-512):], "�")
				}
				result.Evidence = []mission.Evidence{{Hash: log.Hash}}
			}
			result.Summary = ""
			e.Results = append(e.Results, result)
		}
	}
	return e
}
