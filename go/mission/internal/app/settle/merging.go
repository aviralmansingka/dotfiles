package settle

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/pulls"
)

func (s *Settler) merging(ctx context.Context, r mission.Record) (done bool, err error) {
	if s.Reads == nil || r.State.PullRequestURL() == "" {
		return false, nil
	}
	repo, number, err := githubRef(r.State.PullRequestURL(), "")
	if err != nil {
		return false, err
	}
	status, err := s.Reads.Look(ctx, repo, number)
	if status.Merged {
		return true, s.merged(r, pullReason(number, status.Item))
	}
	if status.URL == "" || r.State.Status != mission.StatusMerging {
		return false, err
	}
	look := lookAt(status, err != nil)
	_, saved := s.Ledger.Update(r.Handle, func(current *mission.Record) error {
		if current.State.PullRequestURL() != r.State.PullRequestURL() || !current.LookedAt(look) {
			return mission.ErrNoWrite
		}
		return nil
	})
	return false, cmp.Or(saved, err)
}

func (s *Settler) merged(r mission.Record, note string) error {
	_, err := s.Ledger.Update(r.Handle, func(current *mission.Record) error {
		if !current.AwaitsMerge() || current.State.PullRequestURL() != r.State.PullRequestURL() {
			return mission.ErrNoWrite
		}
		return current.MergeDone(note)
	})
	return err
}

func lookAt(p pulls.Status, blind bool) mission.PullLook {
	look := mission.PullLook{Head: p.Head, Queued: p.Queued}
	trouble := func(t mission.Trouble, detail, reason string, args ...any) {
		look.Troubles = append(look.Troubles, t)
		look.Reasons = append(look.Reasons, fmt.Sprintf(reason, args...))
		look.Detail = cmp.Or(look.Detail, detail)
	}
	if p.Closed {
		trouble(mission.TroubleClosed, "the pull request was closed", "It was closed without merging.")
		return look
	}
	look.Gone = append(look.Gone, mission.TroubleClosed)
	switch p.Mergeable {
	case pulls.MergeableConflict:
		trouble(mission.TroubleConflict, "conflicts with "+p.Base, "It conflicts with %s.", p.Base)
	case pulls.MergeableClean:
		look.Gone = append(look.Gone, mission.TroubleConflict)
	}
	switch {
	case len(p.Failed) > 0:
		trouble(mission.TroubleChecks, "a check failed", "These checks failed: %s.", strings.Join(p.Failed, ", "))
	case p.Passed > 0 && !p.Running && !blind:
		look.Gone = append(look.Gone, mission.TroubleChecks)
	}
	if len(p.Changes) > 0 {
		trouble(mission.TroubleChanges, "changes requested", "%s requested changes.", strings.Join(p.Changes, ", "))
	} else if len(p.Stale) == 0 {
		look.Gone = append(look.Gone, mission.TroubleChanges)
	}
	switch {
	case look.Detail != "":
	case p.Queued:
		look.Detail = "in the merge queue"
	case p.Running:
		look.Detail = "checks running"
	case len(p.Stale) > 0:
		look.Detail = "waiting for " + strings.Join(p.Stale, ", ") + " to review again"
	case blind:
		look.Detail = "open, checks could not be read"
	case p.Mergeable == pulls.MergeableClean:
		look.Detail = "ready to merge"
	}
	return look
}
