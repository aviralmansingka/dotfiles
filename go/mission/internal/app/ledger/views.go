package ledger

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

const ClosedStatus = mission.StatusCanceled

type PendingReview struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Evidence string `json:"evidence"`
}

type RecordView struct {
	mission.Record
	Revision      int            `json:"revision"`
	PendingReview *PendingReview `json:"pending_review"`
	NextCommand   *string        `json:"next_command"`
	PendingAsks   int            `json:"pending_asks"`
}

func ReviewOf(r mission.Record) *PendingReview {
	if r.State.Pending == "" {
		return nil
	}
	cs, ok := r.State.Checkpoints[r.State.Pending]
	if !ok || cs.Status != mission.CheckpointPending {
		return nil
	}
	pr := &PendingReview{ID: r.State.Pending, Evidence: cs.Evidence}
	for _, c := range r.Mission.Checkpoints {
		if c.ID == r.State.Pending {
			pr.Question = c.Question
			break
		}
	}
	return pr
}

func NextCommand(r mission.Record) *string {
	if pr := ReviewOf(r); pr != nil {
		line := mission.AcceptCommand(r.Handle, pr.ID, "")
		return &line
	}
	if r.State.PullRequestFailed() {
		line := mission.PullRequestCommand(r.Handle)
		return &line
	}
	return nil
}

func View(r mission.Record) RecordView {
	return RecordView{Record: r, Revision: r.State.Revision, PendingReview: ReviewOf(r), NextCommand: NextCommand(r)}
}

func ReviewTarget(r mission.Record, given string) (string, error) {
	ids := r.State.PendingReviews()
	pending := r.State.Pending
	if given != "" {
		for _, id := range ids {
			if id == given {
				return given, nil
			}
		}
		return "", mission.Problem("review_not_pending", "%s is not pending; inspect the mission with:\n  mission steps %s", given, r.Handle)
	}
	switch {
	case len(ids) == 1:
		return ids[0], nil
	case len(ids) > 1:
		var b strings.Builder
		b.WriteString("several reviews are pending; name one. Decide with:\n")
		for _, id := range ids {
			b.WriteString("  " + mission.AcceptCommand(r.Handle, id, "") + "\n")
		}
		return "", mission.Problem("review_ambiguous", "%s", strings.TrimRight(b.String(), "\n"))
	}
	pr := ""
	if pending != "" {
		pr = " " + pending
	}
	return "", mission.Problem("review_not_pending", "no review is pending%s; inspect the mission with:\n  mission steps %s", pr, r.Handle)
}
