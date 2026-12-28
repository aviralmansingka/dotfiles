package ledger

import (
	"fmt"

	"mission.local/prototype/internal/domain/mission"
)

func (s *Ledger) selectTracker(slug string) error {
	repo, err := s.Repos.Repo(slug)
	if err != nil {
		return err
	}
	s.tracked = s.Tracked != nil && s.Tracked(repo)
	return nil
}

func (s *Ledger) trackerEvents(r mission.Record, posts []ledgerPost, defined bool, decisions int) []mission.PendingSync {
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
			if a, err := mission.FindAttempt(&r.State, p.attempt); err == nil && a.Branch != "" && s.tracked {
				if branch, err := s.Checkouts.Branch(a.Cwd); err == nil {
					e.Commit, _ = s.Refs.Ref(a.Cwd, branch)
				}
			}
		case "checkpoint-accept", "checkpoint-revise":
			decisions++
			e.Kind, e.Decision = "checkpoint-decided", decisions
		case "started", "stopped", "resumed", "retried":
			e.Kind = map[string]string{"started": "start", "stopped": "stop", "resumed": "resume", "retried": "retry"}[p.event]
		case "parked", "unparked":
			e.Kind = "update"
		case "succeeded", "canceled":
			e.Kind = p.event
		case pullRequestEvent, pullRequestFailedEvent, pullRequestTroubleEvent, pullRequestStuckEvent:
			return nil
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

func (s *Ledger) syncTracker(r *mission.Record) {
	if !s.preparing && s.tracked {
		s.Flush(r)
	}
}

func (s Ledger) Flush(r *mission.Record) {
	if len(r.State.Outbox) == 0 || s.Push == nil {
		return
	}
	if err := s.Push(r.Handle); err != nil {
		s.Log(*r, "", fmt.Errorf("tracker sync pending (%T)", err))
	}
	if current, err := s.Records.Read(r.Handle); err == nil {
		r.State.Ticket, r.State.Outbox = current.State.Ticket, current.State.Outbox
	}
}
