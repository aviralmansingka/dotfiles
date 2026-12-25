package trackersync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

type verdict int

const (
	inStep verdict = iota
	takeTracker
	takeMission
	conflicting
)

const (
	KeepMission = "mission"
	KeepTracker = "tracker"

	conflictKey  = "conflict"
	matchAgain   = "the mission and this ticket match again"
	versionLimit = 6 << 10
)

func hasDefine(q []missions.Outbound) bool {
	return slices.ContainsFunc(q, func(o missions.Outbound) bool { return o.Event.Kind == defineKind })
}

func judge(t mission.Ticket, ours, theirs mission.Mission, defined bool) verdict {
	mine, other := specmd.Hash(ours), specmd.Hash(theirs)
	trackerMoved, missionMoved := other != t.BlockHash, mine != t.SpecHash
	if t.SpecHash == "" {
		missionMoved = defined
	}
	switch {
	case mine == other || !trackerMoved && !missionMoved:
		return inStep
	case !trackerMoved:
		return takeMission
	case !missionMoved:
		return takeTracker
	}
	return conflicting
}

func moved(err error) bool {
	var p *mission.DomainError
	return errors.As(err, &p) && p.Code == "revision_conflict"
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

type desk struct{ missions.Specs }

func (d desk) publish(ctx context.Context, handle string, m mission.Mission, t *mission.Ticket) (mission.Ticket, error) {
	out, err := d.Publish(ctx, missions.Spec{Handle: handle, Mission: m}, t)
	if err != nil {
		return out, err
	}
	if _, quiet := d.Specs.(readOnly); quiet {
		return out, nil
	}
	out.SpecHash = specmd.Hash(m)
	snap, err := d.Fetch(ctx, out, time.Time{})
	if err != nil {
		return out, err
	}
	if shown, _ := edited(snap, m); specmd.SameWords(shown, m) {
		out.BlockHash = specmd.Hash(shown)
	}
	if t != nil {
		out.Conflict = t.Conflict
	}
	return out, d.settled(ctx, &out, "the ticket now shows the mission's version")
}

func (d desk) mark(ctx context.Context, t *mission.Ticket, ours, theirs mission.Mission) error {
	mine, other := specmd.Hash(ours), specmd.Hash(theirs)
	if t.Conflict != nil && t.Conflict.Mission == mine && t.Conflict.Tracker == other {
		return nil
	}
	c := &mission.SpecConflict{Mission: mine, Tracker: other, At: mission.Now(), Changes: specmd.Diff(ours, theirs)}
	if err := d.Project(ctx, *t, missions.View{Notes: []missions.Note{{Key: conflictKey, Body: conflictNote(*c)}}}); err != nil {
		return err
	}
	t.Conflict = c
	return nil
}

func (d desk) settled(ctx context.Context, t *mission.Ticket, how string) error {
	if t.Conflict == nil {
		return nil
	}
	body := "**Spec conflict settled**: " + how + ".\n\n" + versions(*t.Conflict)
	if err := d.Project(ctx, *t, missions.View{Notes: []missions.Note{{Key: conflictKey, Body: body}}}); err != nil {
		return err
	}
	t.Conflict = nil
	return nil
}

func conflictNote(c mission.SpecConflict) string {
	return "**Spec conflict**: this ticket and the mission both changed since they last matched. " +
		"Neither version was overwritten, and the mission keeps running its own.\n\n" +
		"Comment `/keep tracker` to use this ticket's version, or `/keep mission` to use the mission's.\n\n" + versions(c)
}

func versions(c mission.SpecConflict) string {
	var b strings.Builder
	for _, ch := range c.Changes {
		fmt.Fprintf(&b, "### %s\n\n**Mission**\n\n%s\n\n**Tracker**\n\n%s\n\n", ch.Part, quoted(ch.Mission), quoted(ch.Tracker))
	}
	if b.Len() > 48<<10 {
		return strings.ToValidUTF8(b.String()[:48<<10], "") + "…"
	}
	return strings.TrimSpace(b.String())
}

func quoted(text string) string {
	if text == "" {
		return "> _nothing_"
	}
	if len(text) > versionLimit {
		text = strings.ToValidUTF8(text[:versionLimit], "") + "…"
	}
	return "> " + strings.ReplaceAll(text, "\n", "\n> ")
}

func (s *Sync) Keep(ctx context.Context, handle, side string) error {
	if side != KeepMission && side != KeepTracker {
		return mission.Problem("usage", "keep %s or %s", KeepMission, KeepTracker)
	}
	d, err := s.Missions.Mission(ctx, handle)
	if err != nil {
		return err
	}
	r, err := decode(d)
	if err != nil {
		return err
	}
	if err := r.RequireOpen(); err != nil {
		return err
	}
	if d.Ticket == nil || d.Ticket.Conflict == nil {
		return mission.Problem("no_conflict", "%s has no spec conflict", handle)
	}
	_, specs, err := s.tracker(ctx, r.Mission.Repo)
	if err != nil {
		return err
	}
	if specs == nil {
		return mission.Problem("no_tracker", "%s has no tracker", r.Mission.Repo)
	}
	ticket := *d.Ticket
	snap, err := specs.Fetch(ctx, ticket, time.Time{})
	if err != nil {
		return err
	}
	next, renamed := edited(snap, r.Mission)
	seen := *ticket.Conflict
	if specmd.Hash(next) != seen.Tracker || specmd.Hash(r.Mission) != seen.Mission {
		return mission.Problem("conflict_moved", "%s changed again after the conflict was shown; read the new versions first", handle)
	}
	if side == KeepTracker {
		if err := s.Commands.Redefine(handle, next, r.State.Revision); err != nil {
			return err
		}
		if err := (desk{specs}).settled(ctx, &ticket, "the mission now runs the tracker's version"); err != nil {
			return err
		}
		ticket.BlockHash, ticket.SpecHash = seen.Tracker, seen.Tracker
		if renamed {
			if ticket, err = (desk{specs}).publish(ctx, handle, next, &ticket); err != nil {
				return err
			}
		}
	} else if ticket, err = (desk{specs}).publish(ctx, handle, r.Mission, &ticket); err != nil {
		return err
	} else if _, quiet := specs.(readOnly); quiet {
		ticket.BlockHash, ticket.SpecHash, ticket.Conflict = seen.Tracker, seen.Mission, nil
	}
	ticket.Project = snap.Project
	if err := s.Outbox.AckOutbox(ctx, handle, "", &ticket); err != nil {
		return err
	}
	return s.Push(ctx, handle)
}
